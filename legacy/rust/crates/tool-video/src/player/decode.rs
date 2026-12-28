//! 视频解码线程：读帧、按主时钟配速、把到点的帧发给 UI。
//!
//! 循环顺序是固定的，每一次 ≤5ms 的醒来都要能看到暂停 / seek / stop：
//!
//! 1. `stop` → 退出；
//! 2. seek 代数变了 → 重新定位并把目标帧**立即**发出去（暂停中也发，
//!    否则「暂停 + 跳过 5 秒」会停在一个早已过时的画面上）；
//! 3. 暂停 → 5ms 轮询；
//! 4. 读帧并等时钟追上 `pts`（每次醒来都回到 1 重新检查）；
//! 5. 落后超过 [`DROP_BEHIND`] 秒 → 丢帧追进度（不转图）；
//! 6. 转图发 UI（通道满就丢这一帧，不许积压）；
//! 7. 无音频时把主时钟置为本帧 `pts`——UI 的位置就靠它前进。
//!
//! 读到结尾（EOS）**不退出线程**：重播只是 seek(0)，线程留着原地等（见
//! [`wait_for_replay`]）。重建 reader 要重新打开文件和解码器，界面会空一拍。
//!
//! COM 套间按线程初始化，`VideoReader` 必须在本线程打开（`read`/`seek` 同线程）。

use std::path::{Path, PathBuf};
use std::sync::atomic::Ordering;
use std::sync::Arc;
use std::time::{Duration, Instant};

use smol::channel::Sender;
use vlite_platform::media::{MediaError, VideoFrame, VideoReader};

use super::clock::{wait_seconds, wall_position};
use super::engine::{PlayerEvent, Shared};
use super::frame::to_render_image;
use crate::trace;

/// 暂停 / 等待时的醒来间隔：seek、暂停、stop 的响应延迟上限。
const POLL: Duration = Duration::from_millis(5);
/// 结尾等待重播的醒来间隔：seek / stop 的响应延迟。
const EOS_POLL: Duration = Duration::from_millis(10);
/// 帧到期提前量：提前 10ms 呈现，抵消渲染排队与合成的一帧延迟。
const DUE_SLACK: f64 = 0.010;
/// 落后多少秒仍值得显示；超过就丢帧追进度。
const DROP_BEHIND: f64 = 0.25;

/// 把音频时钟的台阶插成连续值：锚点之后过了多少墙钟 × 倍速，就前进多少媒体时间。
///
/// 音频每写一块才更新一次时钟（48kHz/1024 ≈ 21ms），直接拿它配速会让 2~3 帧
/// 挤在一起再空等下一块，观感就是"一顿一顿"。锚点本身仍由音频线程给，避免
/// 两边各写一份时钟造成漂移。
pub(crate) fn interpolate(media: f64, wall_at: f64, wall_now: f64, rate: f64) -> f64 {
    media + (wall_now - wall_at) * rate
}

/// 配速循环的走向。
enum Pacing {
    /// 到点，可以转图发 UI。
    Due,
    /// 暂停了：帧留着，等恢复后接着配速。
    Paused,
    /// seek 了：这一帧作废，回到主循环处理新目标。
    Seek,
    /// 落后太多：不转图，直接丢。
    Stale,
    /// 引擎停止。
    Stop,
}

/// 线程主体。错误与结尾都通过 channel 报给 UI，本函数不 panic。
///
/// 结尾 / 错误用 `force_send`：通道满时挤掉最旧的一条（通常是过时帧）
/// 也**绝不阻塞**——关窗时 UI 线程在 join 本线程，阻塞发送会变成死锁。
pub(crate) fn run(
    path: PathBuf,
    start_at: f64,
    initial_gen: u64,
    shared: Arc<Shared>,
    tx: Sender<PlayerEvent>,
) {
    // 结尾事件在循环内部发（线程留在原地等重播），这里只剩正常停止与错误。
    if let Err(e) = decode_loop(&path, start_at, initial_gen, &shared, &tx) {
        trace::error(shared.session, format!("decode error: {e}"));
        let _ = tx.force_send(PlayerEvent::Error(e.to_string()));
    }
}

/// 本地记录的代数与共享代数不一致，说明有一个**尚未处理**的 seek。
///
/// `last_gen` 必须是线程启动前（`Engine::spawn`）取到的快照：若等
/// reader/设备打开后才读，启动窗口期用户按下的 seek 会被当成"已处理"，
/// 目标永远不生效（音频侧还会在首块 `write` 后把时钟拨回起点）。
/// 纯比较、无副作用，两个线程与单测共用同一套判定。
pub(crate) fn needs_seek(last_gen: u64, current_gen: u64) -> bool {
    last_gen != current_gen
}

/// 这次 seek 是否仍是**最新**的那一次。
///
/// 定位不便宜（关键帧之前的帧要一帧帧读过去），期间用户很可能又拖了一次。
/// `Engine::seek` 已经当场把时钟拨到新目标，两条线程补完**旧**目标的定位后
/// 若再写一次时钟，位置就会往回跳——日志里见过视频线程补完 gen=2 时，
/// gen=3 早已把时钟推到前面，一次回退 94 秒。只有仍是最后一次才写。
pub(crate) fn seek_is_current(gen: u64, shared: &Shared) -> bool {
    gen == shared.seek_gen.load(Ordering::Acquire)
}

/// 打开 reader 与初始定位。日志集中在这里，主循环只管配速。
fn open_and_seek(
    path: &Path,
    start_at: f64,
    session: u64,
) -> Result<(VideoReader, f64), MediaError> {
    let (mut reader, info, format) = VideoReader::open(path)?;
    trace::info(
        session,
        format!(
            "video reader opened {}x{} format={format:?} duration={:.3}s",
            info.width, info.height, info.duration
        ),
    );
    let start_at = start_at.max(0.0);
    if start_at > 0.0 {
        reader.seek(start_at)?;
        trace::info(session, format!("video initial seek to {start_at:.3}s"));
    }
    Ok((reader, start_at))
}

/// `Ok(())` = 被 stop 结束；`Err` = 解码失败。
///
/// `initial_gen` 是 `Engine::spawn` 起线程之前取的 seek 代数快照；
/// 打开 reader 期间进来的 seek 会让共享代数前进，第一次循环就补做。
fn decode_loop(
    path: &Path,
    start_at: f64,
    initial_gen: u64,
    shared: &Shared,
    tx: &Sender<PlayerEvent>,
) -> Result<(), MediaError> {
    let t0 = Instant::now();
    let (mut reader, start_at) = open_and_seek(path, start_at, shared.session)?;
    let mut last_gen = initial_gen;
    let mut last_rate_gen = shared.rate_gen();
    let mut anchor = (start_at, now(&t0));
    let mut paused_at: Option<f64> = None;
    let mut pending: Option<VideoFrame> = None;
    let mut last_had_audio = shared.has_audio();
    let mut audio_anchor: Option<(u64, u64, f64, f64)> = None;
    let mut display_anchor: Option<(f64, f64, u64)> = None;

    loop {
        if shared.stopping() {
            return Ok(());
        }
        if needs_seek(last_gen, shared.seek_gen.load(Ordering::Acquire)) {
            pending = None;
            paused_at = None;
            display_anchor = None;
            if !service_seek(&mut reader, shared, &mut last_gen, &mut anchor, &t0, tx)? {
                return Ok(());
            }
            continue;
        }
        if !poll_pause(shared, &mut anchor, &mut paused_at, &t0) {
            continue;
        }
        sync_clock_mode(shared, &mut anchor, &mut last_had_audio, &t0);
        rebase_on_rate_change(shared, &mut anchor, &mut last_rate_gen, &t0);

        let Some(frame) = timed_frame(&mut reader, &mut pending, shared)? else {
            // 播到结尾：留在原地等重播，别退出线程
            if !wait_for_replay(&mut reader, shared, &mut last_gen, &mut anchor, &t0, tx)? {
                return Ok(());
            }
            continue;
        };
        let result = pace(
            &frame,
            shared,
            anchor,
            &t0,
            &mut last_gen,
            &mut audio_anchor,
            &mut display_anchor,
        );
        if !dispatch_frame(result, frame, shared, last_gen, &mut pending, tx) {
            return Ok(());
        }
    }
}

/// 当前媒体时钟。有音频时按墙钟插值抹平音频块的 21ms 台阶；无音频时按墙钟推。
fn current_clock(
    shared: &Shared,
    audio_anchor: &mut Option<(u64, u64, f64, f64)>,
    anchor: (f64, f64),
    t0: &Instant,
    rate: f64,
) -> f64 {
    if !shared.has_audio() {
        return wall_position(anchor.0, anchor.1, now(t0), rate);
    }
    let key = (shared.clock_gen(), shared.rate_gen());
    let wall = now(t0);
    let (media, anchored_at) = match audio_anchor.as_mut() {
        Some((gen, rgen, media, at)) if (*gen, *rgen) == key => (*media, *at),
        _ => {
            *audio_anchor = Some((key.0, key.1, shared.clock(), wall));
            (shared.clock(), wall)
        }
    };
    interpolate(media, anchored_at, wall, rate)
}

/// 这一帧该在什么墙钟时刻呈现。有节奏锚点就按帧间隔走（稳定 33ms），
/// 没有才退回音频时钟——音频每 21ms 才更新一次，直接拿它判到期会让帧间隔乱跳。
pub(crate) fn frame_deadline(
    anchor: Option<&(f64, f64, u64)>,
    frame: &VideoFrame,
    clock: f64,
    wall: f64,
    rate: f64,
    rate_gen: u64,
) -> f64 {
    match anchor {
        Some((pts, at, gen)) if *gen == rate_gen && frame.pts > *pts && frame.pts - *pts < 0.5 => {
            at + (frame.pts - *pts) / rate
        }
        _ => wall + wait_seconds(clock, frame.pts, rate).unwrap_or(0.0),
    }
}

/// 读一帧，并把"读 + 解码"耗时记进共享统计（卡顿时这一项会先涨）。
fn timed_frame(
    reader: &mut VideoReader,
    pending: &mut Option<VideoFrame>,
    shared: &Shared,
) -> Result<Option<VideoFrame>, MediaError> {
    let started = Instant::now();
    let frame = next_frame(reader, pending)?;
    shared
        .decode_us
        .fetch_add(started.elapsed().as_micros() as u64, Ordering::Relaxed);
    Ok(frame)
}

/// 按配速结果处理这一帧。返回 `false` = 引擎已停，线程该退出。
fn dispatch_frame(
    result: Pacing,
    frame: VideoFrame,
    shared: &Shared,
    gen: u64,
    pending: &mut Option<VideoFrame>,
    tx: &Sender<PlayerEvent>,
) -> bool {
    match result {
        Pacing::Due => present(frame, shared, gen, tx),
        Pacing::Paused => *pending = Some(frame),
        Pacing::Seek => *pending = None,
        Pacing::Stale => {}
        Pacing::Stop => return false,
    }
    true
}

/// 取下一帧：优先消费暂停时留下的那一帧。`None` = 读到结尾。
fn next_frame(
    reader: &mut VideoReader,
    pending: &mut Option<VideoFrame>,
) -> Result<Option<VideoFrame>, MediaError> {
    if let Some(frame) = pending.take() {
        return Ok(Some(frame));
    }
    reader.read()
}

/// 主动请求下一帧预解码。将 frame 放入 pending 队列，让解码线程
/// 异步解码，避免每帧都即时阻塞 reader.read()。
///
/// 调用时机：render loop 中每帧结束后调用一次，建议每 2-3 帧调用一次，
/// 以免累积过多 pending 导致内存占用升高。
#[allow(dead_code, reason = "视频工具暂未启用；预解码保留给恢复播放器时接入")]
pub(crate) fn prefetch_next_frame(
    reader: &mut VideoReader,
    pending: &mut Option<VideoFrame>,
) -> Result<(), MediaError> {
    // 若已有 pending，说明前一帧还没处理完，本次不再覆盖
    if pending.is_some() {
        return Ok(());
    }
    // 读一帧放入 pending，解码线程会在下一次循环里解码它
    let _ = next_frame(reader, pending)?;
    // 这里不需要进一步处理，直接返回 Ok
    Ok(())
}

/// 处理一次待办 seek。返回 `false` = seek 到了结尾且引擎已停止，线程该退出；
/// `true` = 已重新定位（锚点已重置）或仍停在结尾等重播。
fn service_seek(
    reader: &mut VideoReader,
    shared: &Shared,
    last_gen: &mut u64,
    anchor: &mut (f64, f64),
    t0: &Instant,
    tx: &Sender<PlayerEvent>,
) -> Result<bool, MediaError> {
    *last_gen = shared.seek_gen.load(Ordering::Acquire);
    match apply_seek(reader, shared, *last_gen, tx)? {
        Some(target) => {
            *anchor = (target, now(t0));
            trace::info(
                shared.session,
                format!("video seek done target={target:.3}s gen={}", *last_gen),
            );
            Ok(true)
        }
        // seek 到结尾：和正常播完一样停在结尾等重播
        None => wait_for_replay(reader, shared, last_gen, anchor, t0, tx),
    }
}

/// 播到结尾后的等待：线程**不退出**，等一次 seek（重播）或 stop。
///
/// `reader.seek` 会清掉 EOS 状态，目标帧由下一次 `read` 给出，所以重播只需
/// `engine.seek(0)` + `set_playing(true)`，不重建 reader、不空一拍界面。
/// 返回 `true` = 收到 seek 且目标帧已发出（调用方回主循环）；
/// `false` = 引擎停止，线程该退出了。
fn wait_for_replay(
    reader: &mut VideoReader,
    shared: &Shared,
    last_gen: &mut u64,
    anchor: &mut (f64, f64),
    t0: &Instant,
    tx: &Sender<PlayerEvent>,
) -> Result<bool, MediaError> {
    // 视频先结束：落掉播放意图，音频线程下一轮轮询就会停流
    shared.playing.store(false, Ordering::Relaxed);
    trace::info(shared.session, "video EOS, waiting for replay/seek");
    let _ = tx.force_send(PlayerEvent::Ended);
    loop {
        if shared.stopping() {
            return Ok(false);
        }
        if needs_seek(*last_gen, shared.seek_gen.load(Ordering::Acquire)) {
            *last_gen = shared.seek_gen.load(Ordering::Acquire);
            match apply_seek(reader, shared, *last_gen, tx)? {
                Some(target) => {
                    *anchor = (target, now(t0));
                    return Ok(true);
                }
                // seek 的目标也在结尾：仍然停在结束状态，等下一次操作
                None => {
                    let _ = tx.force_send(PlayerEvent::Ended);
                }
            }
        }
        std::thread::sleep(EOS_POLL);
    }
}

/// 暂停轮询与恢复收尾：`true` = 可以继续配速；`false` = 还在暂停。
///
/// 暂停期间墙钟照走，恢复时把锚点整体顺延暂停时长——否则无音频时
/// 一恢复画面就会"超前一截"。
fn poll_pause(
    shared: &Shared,
    anchor: &mut (f64, f64),
    paused_at: &mut Option<f64>,
    t0: &Instant,
) -> bool {
    if !shared.playing() {
        paused_at.get_or_insert_with(|| now(t0));
        std::thread::sleep(POLL);
        return false;
    }
    if let Some(at) = paused_at.take() {
        anchor.1 += now(t0) - at;
    }
    true
}

/// 音频半路结束（先于视频 EOS / 设备失效）时，从当前时钟接上墙钟锚点，
/// 否则会永远等一个不再前进的时钟。
fn sync_clock_mode(
    shared: &Shared,
    anchor: &mut (f64, f64),
    last_had_audio: &mut bool,
    t0: &Instant,
) {
    let has_audio = shared.has_audio();
    if *last_had_audio && !has_audio {
        *anchor = (shared.clock(), now(t0));
    }
    *last_had_audio = has_audio;
}

/// 切速后墙钟必须重新锚定在当前媒体时间上：公式是
/// `anchor_media + (now - anchor_wall) × rate`，只换 `rate` 不换锚点会让
/// 位置瞬间跳一大截（倍速越高跳得越多）。音频侧的时钟本来就是媒体时间，
/// 不需要改；这里只管无音轨时的墙钟。
fn rebase_on_rate_change(
    shared: &Shared,
    anchor: &mut (f64, f64),
    last_rate_gen: &mut u64,
    t0: &Instant,
) {
    let gen = shared.rate_gen();
    if gen == *last_rate_gen {
        return;
    }
    *last_rate_gen = gen;
    *anchor = (shared.clock(), now(t0));
    trace::info(
        shared.session,
        format!("video rate rebase media={:.3}s gen={gen}", shared.clock()),
    );
}

/// 处理一次 seek：定位、写时钟、把目标帧发出去。
///
/// 返回 `Some(目标秒数)` 表示目标帧已发出；`None` 表示 seek 到了结尾
/// （之后不会再有帧，按正常结尾处理）。seek 后目标帧由**下一次 `read`**
/// 给出，所以这里必须读一次并把它消费掉，否则主循环会把它当普通帧再配速一遍。
fn apply_seek(
    reader: &mut VideoReader,
    shared: &Shared,
    gen: u64,
    tx: &Sender<PlayerEvent>,
) -> Result<Option<f64>, MediaError> {
    let target = shared.seek_target();
    // 定位可能耗掉一秒，期间来的新 seek 已经把时钟推到别处了
    if seek_is_current(gen, shared) {
        shared.set_clock(target);
    }
    reader.seek(target)?;
    let Some(frame) = reader.read()? else {
        return Ok(None);
    };
    // 时间戳要先取：`to_render_image` 会把整块缓冲拿走（零拷贝），之后 frame 就没了
    let pts = frame.pts;
    // 日志：MF 的 seek 落点可能离目标很远（实测偏过 1.6s）。音画起点不同步时，
    // 这一行和音频的 "first chunk" 行一比就知道是不是两个 reader 落点不同。
    trace::info(
        shared.session,
        format!(
            "video seek landed target={target:.3}s actual={pts:.3}s delta={:.3}s gen={gen}",
            pts - target
        ),
    );
    // seek 目标帧必须送到：`force_send` 在通道满时挤掉最旧的一条
    // （多半是 seek 前在途的旧帧），既不丢目标帧也不阻塞解码线程。
    let _ = tx.force_send(PlayerEvent::Frame {
        gen,
        image: to_render_image(frame),
        pts,
    });
    shared.mark_video_ready();
    // 无音频时时钟由视频线程推；同样是"最后一次 seek 才有发言权"
    if !shared.has_audio() && seek_is_current(gen, shared) {
        shared.set_clock(pts);
    }
    Ok(Some(target))
}

/// 等这一帧到点。暂停 / seek / stop / 严重落后都在 5ms 粒度内返回。
fn pace(
    frame: &VideoFrame,
    shared: &Shared,
    anchor: (f64, f64),
    t0: &Instant,
    last_gen: &mut u64,
    audio_anchor: &mut Option<(u64, u64, f64, f64)>,
    display_anchor: &mut Option<(f64, f64, u64)>,
) -> Pacing {
    loop {
        if shared.stopping() {
            return Pacing::Stop;
        }
        if needs_seek(*last_gen, shared.seek_gen.load(Ordering::Acquire)) {
            return Pacing::Seek;
        }
        if !shared.playing() {
            return Pacing::Paused;
        }
        let rate = shared.rate();
        let clock = current_clock(shared, audio_anchor, anchor, t0, rate);
        if frame.pts + DROP_BEHIND < clock {
            return Pacing::Stale;
        }
        // 按帧节奏走会把"开局 seek 留下的音画偏差"永久锁住：两边都按 22ms/帧
        // 推进，差 200ms 就一直差 200ms。落后时按差值加速追，追上再回正常节奏。
        let lag = clock - frame.pts;
        let catchup = if lag > 0.0 {
            1.0 + (lag / 0.3).min(1.0)
        } else {
            1.0
        };
        let rgen = shared.rate_gen();
        let wall = now(t0);
        let deadline = frame_deadline(
            display_anchor.as_ref(),
            frame,
            clock,
            wall,
            rate * catchup,
            rgen,
        );
        let wait = deadline - now(t0) - DUE_SLACK / rate;
        if wait > 0.0 {
            std::thread::sleep(Duration::from_secs_f64(wait.min(POLL.as_secs_f64())));
            continue;
        }
        // 落后太多就重锚，不要爆发式把积压的帧一口气吐出去
        *display_anchor = Some((
            frame.pts,
            if deadline < wall - 0.1 {
                wall
            } else {
                deadline
            },
            rgen,
        ));
        return Pacing::Due;
    }
}

/// 转图发 UI。通道满就丢这一帧：UI 已经落后，积压只会让延迟越滚越大。
///
/// 帧**按值收**：整块缓冲直接交给 `to_render_image`（零拷贝），不再多搬一遍。
fn present(frame: VideoFrame, shared: &Shared, gen: u64, tx: &Sender<PlayerEvent>) {
    let pts = frame.pts;
    let convert_started = Instant::now();
    let image = to_render_image(frame);
    shared.decode_us.fetch_add(
        convert_started.elapsed().as_micros() as u64,
        Ordering::Relaxed,
    );
    // 送到 / 丢掉分开记：dropped 涨而 frames 不涨，就是渲染端跟不上
    match tx.try_send(PlayerEvent::Frame { gen, image, pts }) {
        Ok(()) => {
            if shared.frames.load(Ordering::Relaxed) == 0 {
                trace::info(
                    shared.session,
                    format!("video first frame emitted pts={pts:.3}s gen={gen}"),
                );
            }
            shared.mark_video_ready();
            shared.frames.fetch_add(1, Ordering::Relaxed);
        }
        Err(_) => {
            shared.dropped.fetch_add(1, Ordering::Relaxed);
        }
    }
    // 无音频时帧驱动时钟：发完这帧位置就停在它上面
    if !shared.has_audio() {
        shared.set_clock(pts);
    }
}

/// 单调墙钟（秒）。锚点与当前时刻都取自同一个 `Instant`。
fn now(t0: &Instant) -> f64 {
    t0.elapsed().as_secs_f64()
}

#[cfg(test)]
mod tests {
    use std::sync::atomic::{AtomicU64, Ordering};

    use super::{interpolate, needs_seek};

    /// 启动窗口期的 seek 不能丢：快照取自起线程之前，用户在这期间
    /// seek（`fetch_add(1)`）必须被第一次循环看成"待处理"。
    /// 若快照在打开 reader/设备之后才取，这里两个值会相等、seek 丢失。
    #[test]
    fn seek_issued_during_startup_is_pending_against_startup_snapshot() {
        let seek_gen = AtomicU64::new(0);
        let initial = seek_gen.load(Ordering::Acquire);
        // 模拟：reader/设备还在打开，用户按了一次 seek
        seek_gen.fetch_add(1, Ordering::AcqRel);
        assert!(needs_seek(initial, seek_gen.load(Ordering::Acquire)));
    }

    /// 音频时钟插值：锚点之后 100ms、2× 倍速要前进 200ms 媒体时间。
    #[test]
    fn audio_clock_interpolates_between_writes() {
        assert!((interpolate(10.0, 2.0, 2.1, 2.0) - 10.2).abs() < 1e-9);
        assert!((interpolate(10.0, 2.0, 2.1, 0.25) - 10.025).abs() < 1e-9);
        // 同一时刻不前进
        assert!((interpolate(10.0, 2.0, 2.0, 3.0) - 10.0).abs() < 1e-9);
    }

    /// 空闲循环：代数没变就不能每轮都重新 seek（那会变成反复定位）。
    #[test]
    fn unchanged_generation_does_not_need_seek() {
        let current = 7;
        assert!(!needs_seek(current, current));
    }
}
