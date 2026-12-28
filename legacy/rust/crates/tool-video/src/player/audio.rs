//! 音频线程：解码 PCM → 保调倍速 / 增益 → WASAPI 写入，并维护主时钟。
//!
//! `AudioReader` / `AudioOutput` 都是 `!Send`：必须在**本线程**创建，
//! 不能从 UI 线程传进来（COM 套间与设备句柄都绑线程）。
//!
//! 本线程负责四件事：
//! - 暂停时停流（`pause()`）、恢复时重新起跑；`write` 在停流后立即报错，
//!   所以**绝不能在暂停时写**；
//! - seek 时重新定位、清空设备里的旧位置数据并重置伸缩器；暂停中只定位，
//!   恢复时再 flush（flush 会顺带把流启动，暂停中调用等于让设备空转）；
//! - 切速时重置 `Stretch`、给 5ms 淡入淡出，避免爆音；1× 时完全旁路伸缩，
//!   不改一个样本；
//! - 维护主时钟：`clock = 已写入的媒体终点 − 设备缓冲/伸缩延迟对应的媒体时长`。
//!
//! 读到 EOS **不退出线程**：只落下时钟所有权（视频改按墙钟走），线程留在
//! 原地等 seek（重播 / 回拖），否则重播要重新打开设备，几百毫秒没声音。
//!
//! 音频出任何问题都不等于播放失败：一律降级为 [`PlayerEvent::AudioUnavailable`]，
//! 视频侧继续按墙钟走（见 `decode.rs`）。音频先于视频结束同样只关音频。

use std::path::{Path, PathBuf};
use std::sync::atomic::Ordering;
use std::sync::Arc;
use std::time::{Duration, Instant};

use std::num::{NonZeroU16, NonZeroU32};

use smol::channel::Sender;
use vlite_platform::media::{AudioChunk, AudioOutput, AudioReader};
use wsola::TimeStretch;

use super::decode::{needs_seek, seek_is_current};
use super::engine::{PlayerEvent, Shared};
use crate::trace;

/// 暂停时的醒来间隔：恢复 / seek / stop 的响应延迟上限。
const POLL: Duration = Duration::from_millis(5);

/// 结尾等待 seek 的醒来间隔（与解码线程同一量级）。
const EOS_POLL: Duration = Duration::from_millis(10);

/// 切速与改音量时的淡入淡出时长（秒）。5ms 足够消掉阶跃，又听不出延迟。
const RAMP_SECONDS: f64 = 0.005;

/// 音频统计的窗口长度。排"声音卡"时看的是这两件事：
/// `write` 有没有堵（设备没及时消费）、解码块的 PTS 有没有缺口（源端断流）。
const STATS_PERIOD: Duration = Duration::from_secs(5);

/// 5ms 对应的帧数（至少 1 帧）。
fn ramp_frames(sample_rate: u32) -> usize {
    ((RAMP_SECONDS * f64::from(sample_rate.max(1))).round() as usize).max(1)
}

/// 线性增益斜坡。一步等于一帧（左右声道共用同一个增益，避免声像摆动）。
#[derive(Debug, Clone)]
pub(crate) struct GainRamp {
    value: f32,
    target: f32,
    step: f32,
}

impl GainRamp {
    pub(crate) fn new(value: f32) -> Self {
        let value = value.clamp(0.0, 1.0);
        Self {
            value,
            target: value,
            step: 0.0,
        }
    }

    /// 在 `frames` 帧内走到新目标。
    pub(crate) fn target(&mut self, target: f32, frames: usize) {
        self.target = target.clamp(0.0, 1.0);
        self.step = (self.target - self.value) / frames.max(1) as f32;
    }

    /// 切速 / seek 时先压到 0 再淡入到原目标，避免波形阶跃爆音。
    pub(crate) fn fade(&mut self, frames: usize) {
        let target = self.target;
        self.value = 0.0;
        self.step = target / frames.max(1) as f32;
    }

    #[cfg(test)]
    pub(crate) fn value(&self) -> f32 {
        self.value
    }

    pub(crate) fn target_value(&self) -> f32 {
        self.target
    }

    /// 走一步。到点后钉在目标上，不因为浮点误差来回抖。
    pub(crate) fn next(&mut self) -> f32 {
        self.value = if self.value < self.target {
            (self.value + self.step).min(self.target)
        } else {
            (self.value + self.step).max(self.target)
        };
        self.value
    }

    /// 把斜坡铺到一整块 PCM 上（按帧推进，声道共享增益）。
    pub(crate) fn apply(&mut self, samples: &mut [f32], channels: u16) {
        let per_frame = usize::from(channels.max(1));
        for frame in samples.chunks_mut(per_frame) {
            let gain = self.next();
            for sample in frame {
                *sample *= gain;
            }
        }
    }
}

/// 线程主体。错误与"音频不可用"都通过 channel 报给 UI，本函数不 panic。
///
/// 上报用 `force_send`（满时挤掉最旧一条）：关窗时 UI 线程在 join 本线程，
/// 阻塞发送会变成死锁。
pub(crate) fn run(
    path: PathBuf,
    start_at: f64,
    initial_gen: u64,
    shared: Arc<Shared>,
    tx: Sender<PlayerEvent>,
) {
    let result = audio_loop(&path, start_at, initial_gen, &shared);
    // 线程无论以何种方式退出（EOS / 无音轨 / 出错），主时钟都不再由音频推进：
    // 标志必须落下，否则视频线程会一直等一个不再前进的时钟。
    shared.has_audio.store(false, Ordering::Relaxed);
    if let Err(message) = result {
        trace::warn(shared.session, format!("audio thread stopped: {message}"));
        let _ = tx.force_send(PlayerEvent::AudioUnavailable(message));
    }
}

/// 流、seek 代数、切速代数与本地 DSP 状态。
struct SinkState {
    /// 已处理到的 seek 代数（初值 = `Engine::spawn` 起线程前的快照）。
    last_gen: u64,
    /// 已处理到的倍速代数。
    last_rate_gen: u64,
    /// 设备流是否处于 Start 状态。
    running: bool,
    /// 暂停中收到的 seek 留给恢复时 flush。
    needs_flush: bool,
    /// 1× 时为 `None`（完全旁路），其它档位持有 WSOLA 伸缩器。
    stretch: Option<TimeStretch>,
    /// 音量 / 静音 / 切速的增益斜坡。
    gain: GainRamp,
    /// 排障统计（每 [`STATS_PERIOD`] 打一行，打完清零）。
    stats: AudioStats,
    /// 等首帧的最晚时刻。超时也起流：视频彻底打不开时不能让音频永远沉默。
    video_wait_until: Instant,
    /// 首块日志只打一次（统计窗口每 5 秒清零，不能用 stats.chunks 判断）。
    logged_first_chunk: bool,
}

/// 音频写入与解码块的时间统计。只记数，不影响播放。
struct AudioStats {
    at: Instant,
    writes: u64,
    write_ms: f64,
    max_write_ms: f64,
    chunks: u64,
    frames: u64,
    gaps: u32,
    gap_ms: f64,
    /// 写之前设备缓冲已空（唱空）的次数。
    underruns: u32,
    last_end: f64,
}

impl Default for AudioStats {
    fn default() -> Self {
        Self {
            at: Instant::now(),
            writes: 0,
            write_ms: 0.0,
            max_write_ms: 0.0,
            chunks: 0,
            frames: 0,
            gaps: 0,
            gap_ms: 0.0,
            underruns: 0,
            last_end: 0.0,
        }
    }
}

impl SinkState {
    fn new(last_gen: u64, rate: f64, volume: f32, sample_rate: u32, channels: u16) -> Self {
        Self {
            last_gen,
            last_rate_gen: 0,
            running: false,
            needs_flush: false,
            stretch: new_stretch(rate, sample_rate, channels),
            gain: GainRamp::new(volume),
            stats: AudioStats {
                at: Instant::now(),
                ..AudioStats::default()
            },
            video_wait_until: Instant::now() + Duration::from_secs(5),
            logged_first_chunk: false,
        }
    }

    /// 倍速代数变了：**原地改 tempo**，不重建伸缩器。
    ///
    /// 重建会丢掉 WSOLA 的预热状态（它要先吃几帧才出声），于是每切一次速
    /// 都静音一小段。tempo 是连续参数，改它也不会产生波形阶跃，所以这里
    /// 不再 fade——淡入只用于 seek 那种真正 discontinuous 的跳变。
    fn apply_rate(&mut self, rate: f64, sample_rate: u32, channels: u16) {
        match self.stretch.as_mut() {
            Some(stretch) => stretch.set_tempo(rate as f32),
            None => self.stretch = new_stretch(rate, sample_rate, channels),
        }
    }
}

/// 建一个伸缩器。1× 也建：这样来回切换倍速永远不需要重建，
/// `stretch_chunk` 在 1× 时旁路输出，但仍把样本喂进去保持预热。
fn new_stretch(rate: f64, sample_rate: u32, channels: u16) -> Option<TimeStretch> {
    if sample_rate == 0 || channels == 0 {
        return None;
    }
    let (Some(rate_hz), Some(ch)) = (NonZeroU32::new(sample_rate), NonZeroU16::new(channels))
    else {
        return None;
    };
    match TimeStretch::new(rate_hz, ch) {
        Ok(mut stretch) => {
            stretch.set_tempo(rate as f32);
            Some(stretch)
        }
        Err(e) => {
            vlite_core::log::error(format!("倍速伸缩器初始化失败：{e}"));
            None
        }
    }
}

/// 设备缓冲时长（毫秒）。0.25× 每块拉伸后约 85ms PCM，100ms 缓冲只剩 15ms
/// 余量，写线程长期堵在等设备、设备很容易唱空；放宽到 300ms 后媒体时间的滞后
/// 仍只有 300ms × 0.25 = 75ms（时钟按 rate 回推），音画不会错开。
fn device_buffer_ms(rate: f64) -> i64 {
    if rate < 0.75 {
        300
    } else {
        100
    }
}

/// 主循环。`initial_gen` 是 `Engine::spawn` 起线程之前的 seek 代数快照：
/// 打开 reader/设备期间用户按下的 seek 必须在第一轮就补做，否则会被当成
/// 已处理，首块 `write` 还会把时钟拨回起点。
fn audio_loop(path: &Path, start_at: f64, initial_gen: u64, shared: &Shared) -> Result<(), String> {
    // 没有音频轨：静音播放，不是错误
    let Some((mut reader, sample_rate, channels)) =
        AudioReader::open(path).map_err(|e| e.message)?
    else {
        trace::info(shared.session, "audio no track, video uses wall clock");
        return Ok(());
    };
    let rate = shared.rate();
    let mut output =
        AudioOutput::open(sample_rate, channels, device_buffer_ms(rate)).map_err(|e| e.message)?;
    trace::info(
        shared.session,
        format!(
            "audio device opened {sample_rate}Hz/{channels}ch buffer={:.3}s",
            output.buffer_seconds()
        ),
    );
    if start_at > 0.0 {
        reader.seek(start_at).map_err(|e| e.message)?;
    }
    // 设备打开成功才置 true：探测说有音轨但设备/解码器缺失时保持墙钟配速
    shared.has_audio.store(true, Ordering::Relaxed);
    let mut state = SinkState::new(initial_gen, rate, shared.volume(), sample_rate, channels);
    // 续播时 reader 已经定位到 start_at，伸缩器也要跟着丢掉起点前的状态。
    if start_at > 0.0 {
        state.apply_rate(rate, sample_rate, channels);
    }

    loop {
        if shared.stopping() {
            return Ok(());
        }
        sync_rate(&mut state, shared, sample_rate, channels);
        if handle_seek(
            &mut reader,
            &mut output,
            shared,
            &mut state,
            sample_rate,
            channels,
        )? {
            continue;
        }
        if !pump_audio(
            &mut reader,
            &mut output,
            shared,
            &mut state,
            sample_rate,
            channels,
        )? {
            return Ok(());
        }
    }
}

/// 暂停 / 起流 / 读一块 PCM。返回 `false` 表示线程该退出（stop）。
fn pump_audio(
    reader: &mut AudioReader,
    output: &mut AudioOutput,
    shared: &Shared,
    state: &mut SinkState,
    sample_rate: u32,
    channels: u16,
) -> Result<bool, String> {
    if !shared.playing() {
        if state.running {
            output.pause();
            state.running = false;
        }
        std::thread::sleep(POLL);
        return Ok(true);
    }
    if !state.running {
        // 开局音频设备比 D3D + 首次 seek 快得多，不等首帧就会"先出声后出画"
        if !shared.video_ready() && Instant::now() < state.video_wait_until {
            std::thread::sleep(POLL);
            return Ok(true);
        }
        // 首帧已到：把音频 reader 重新定位到视频的**实际**落点。
        // 此时流还没 Start，重定位的耗时用户听不到。
        if state.needs_flush {
            output.flush();
            state.needs_flush = false;
        } else {
            output.start();
        }
        state.running = true;
        // 与 video 的 "first frame" 行对照，确认不会先出声后出画
        trace::info(
            shared.session,
            format!("audio stream started at clock={:.3}s", shared.clock()),
        );
    }
    // 音轨先结束不结束视频：外层只落 has_audio 标志
    match reader.read().map_err(|e| e.message)? {
        Some(chunk) => {
            write_chunk(output, &chunk, sample_rate, channels, shared, state)?;
            Ok(true)
        }
        None => {
            shared.has_audio.store(false, Ordering::Relaxed);
            wait_after_end(shared, state.last_gen);
            Ok(true)
        }
    }
}

/// 音轨播完后等 seek / stop。seek 到达后回到主循环，由 `handle_seek` 重定位；
/// 停止则主循环顶部退出。
fn wait_after_end(shared: &Shared, last_gen: u64) {
    trace::info(shared.session, "audio EOS, waiting for seek/stop");
    loop {
        if shared.stopping() || needs_seek(last_gen, shared.seek_gen.load(Ordering::Acquire)) {
            return;
        }
        std::thread::sleep(EOS_POLL);
    }
}

/// 切速：两条线程各记自己的代数，只处理变化的那一次。
fn sync_rate(state: &mut SinkState, shared: &Shared, sample_rate: u32, channels: u16) {
    let gen = shared.rate_gen();
    if gen == state.last_rate_gen {
        return;
    }
    state.last_rate_gen = gen;
    trace::info(
        shared.session,
        format!("audio rate applied {:.2} gen={gen}", shared.rate()),
    );
    state.apply_rate(shared.rate(), sample_rate, channels);
}

/// 观察 seek 代数：变了就重定位、时钟跳到目标。
///
/// 播放中立即 `flush`（停旧流、清缓冲、重新起跑）；暂停中只记一笔，
/// 等恢复时再 flush——暂停期间让流跑起来就违背了"暂停即无声"。
/// 返回 `true` 表示处理过 seek，调用方回到循环顶部。
fn handle_seek(
    reader: &mut AudioReader,
    output: &mut AudioOutput,
    shared: &Shared,
    state: &mut SinkState,
    sample_rate: u32,
    channels: u16,
) -> Result<bool, String> {
    let gen = shared.seek_gen.load(Ordering::Acquire);
    if !needs_seek(state.last_gen, gen) {
        return Ok(false);
    }
    state.last_gen = gen;
    let target = shared.seek_target();
    // 只认最后一次 seek 的时钟写入：定位期间用户可能已经拖到别处去了
    if seek_is_current(gen, shared) {
        shared.set_clock(target);
    }
    reader.seek(target).map_err(|e| e.message)?;
    // 定位成功 = 又有时钟可用了。EOS 后回拖 / 重播必须把它抬回来，
    // 否则视频会一直按墙钟走，与音频渐渐错开。
    shared.has_audio.store(true, Ordering::Relaxed);
    trace::info(
        shared.session,
        format!(
            "audio seek done target={target:.3}s gen={gen} playing={}",
            shared.playing()
        ),
    );
    state.apply_rate(shared.rate(), sample_rate, channels);
    // seek 才是真正的不连续跳变，这里保留淡入防爆音
    state.gain.fade(ramp_frames(sample_rate));
    // seek 期间的 flush 会顺带 Start 流；首帧没到之前只记账不起流
    if shared.playing() && (shared.video_ready() || Instant::now() >= state.video_wait_until) {
        output.flush();
        state.running = true;
        state.needs_flush = false;
    } else {
        state.needs_flush = true;
    }
    Ok(true)
}

/// 写一块 PCM 并推进主时钟。
///
/// 格式（采样率/声道）中途变化时停音频：把不匹配的采样写进设备
/// 会变成噪音乃至爆音，宁可静音。
fn write_chunk(
    output: &mut AudioOutput,
    chunk: &AudioChunk,
    sample_rate: u32,
    channels: u16,
    shared: &Shared,
    state: &mut SinkState,
) -> Result<(), String> {
    if chunk.sample_rate != sample_rate || chunk.channels != channels {
        return Err(format!(
            "音频格式中途变化（{sample_rate}Hz/{channels}ch → {}Hz/{}ch），已停止音频",
            chunk.sample_rate, chunk.channels
        ));
    }
    log_first_chunk(chunk, shared, state);
    let desired = gain_of(shared.volume(), shared.muted());
    if (state.gain.target_value() - desired).abs() > 1e-4 {
        state.gain.target(desired, ramp_frames(sample_rate));
    }
    let rate = shared.rate();
    let (mut pcm, consumed_end, latency_frames) =
        stretch_chunk(chunk, sample_rate, channels, rate, &mut state.stretch);
    state.gain.apply(&mut pcm, channels);
    track_stats(output, chunk, sample_rate, channels, state);
    let write_started = Instant::now();
    if !pcm.is_empty() {
        output.write(&pcm).map_err(|e| e.message)?;
    }
    let elapsed_ms = write_started.elapsed().as_secs_f64() * 1000.0;
    state.stats.writes += 1;
    state.stats.write_ms += elapsed_ms;
    state.stats.max_write_ms = state.stats.max_write_ms.max(elapsed_ms);
    if state.stats.at.elapsed() >= STATS_PERIOD {
        log_stats(shared, &state.stats);
        state.stats = AudioStats {
            at: Instant::now(),
            ..AudioStats::default()
        };
    }
    // 主时钟 = 已消费的媒体终点 − 设备缓冲/WSOLA 延迟对应的媒体时长
    //
    // 在 set_clock 后额外做一次平滑过滤（由 engine::clock_smooth 调用），
    // 省得每帧都在这里平滑开销大且难以确证效果好坏。
    // 真正的平滑由 engine.rs 中的 clock_smooth() 在 render loop 里对外提供。
    shared.set_clock(clock_after_chunk(
        consumed_end,
        output.buffer_seconds(),
        rate,
        latency_frames,
        sample_rate,
    ));
    Ok(())
}

/// 1× 直接过；其它档位喂给 WSOLA 再按 `in_frames / rate` 取输出。
///
/// WSOLA 需要先攒够一帧才能出声，头 1–2 块 PCM 可能只有静音——这是伸缩器
/// 的固有延迟，时钟按"已消费的输入"算，所以不会因此让画面抢跑。
/// 返回 `(输出采样, 已消费到的媒体时间, 输出延迟帧数)`。
fn stretch_chunk(
    chunk: &AudioChunk,
    sample_rate: u32,
    channels: u16,
    rate: f64,
    stretch: &mut Option<TimeStretch>,
) -> (Vec<f32>, f64, usize) {
    let per_frame = usize::from(channels.max(1));
    let in_frames = chunk.samples.len() / per_frame;
    let pushed_end = chunk.pts + in_frames as f64 / f64::from(sample_rate.max(1));
    let Some(stretcher) = stretch.as_mut() else {
        return (chunk.samples.clone(), pushed_end, 0);
    };
    stretcher.push(&chunk.samples);
    let min = stretcher.min_output_buff_size();
    let hop = (min / per_frame).max(1);
    if (rate - 1.0).abs() < 1e-4 {
        // 1×：输出原样，但仍喂输入并 pull 丢弃，保持伸缩器预热且缓冲不无限增长。
        // 这样切到非 1× 的第一块就有输出，不会静音。
        stretcher.set_tempo(1.0);
        let mut scratch = vec![0.0f32; min * 2];
        let _ = stretcher.pull(&mut scratch);
        return (chunk.samples.clone(), pushed_end, 0);
    }
    // 目标输出帧数 = 输入帧数 / rate；ceil 而不是 round——round 会少要一个 hop，
    // 设备拿不到足够的样本就唱空（切速瞬间的"咔"）。
    let steps = ((in_frames as f64 / rate) / hop as f64).ceil().max(1.0) as usize;
    let mut out = vec![0.0f32; min.saturating_mul(steps)];
    let written = stretcher.pull(&mut out).unwrap_or(0);
    out.truncate(written);
    let buffered = stretcher.buffered() as f64 / f64::from(sample_rate.max(1));
    let consumed_end = (pushed_end - buffered).max(chunk.pts);
    (out, consumed_end, hop)
}

/// 缓冲里的声音还没播出来，主时钟要按倍率回推这段媒体时间。
pub(crate) fn clock_after_chunk(
    media_end: f64,
    buffer_seconds: f64,
    rate: f64,
    latency_frames: usize,
    sample_rate: u32,
) -> f64 {
    let latency_seconds = latency_frames as f64 / f64::from(sample_rate.max(1));
    (media_end - (buffer_seconds + latency_seconds) * rate).max(0.0)
}

/// 音频首块日志只打一次，用来和视频的 seek 落点对照。
fn log_first_chunk(chunk: &AudioChunk, shared: &Shared, state: &mut SinkState) {
    if state.logged_first_chunk {
        return;
    }
    state.logged_first_chunk = true;
    trace::info(
        shared.session,
        format!(
            "audio first chunk pts={:.3}s rate={:.2}",
            chunk.pts,
            shared.rate()
        ),
    );
}

/// 统计解码块缺口与设备唱空。两者相加就能区分"源断了"还是"设备没喂上"。
fn track_stats(
    output: &AudioOutput,
    chunk: &AudioChunk,
    sample_rate: u32,
    channels: u16,
    state: &mut SinkState,
) {
    let st = &mut state.stats;
    let in_frames = chunk.samples.len() / channels.max(1) as usize;
    if st.last_end > 0.0 && chunk.pts > st.last_end + 0.005 {
        st.gaps += 1;
        st.gap_ms += (chunk.pts - st.last_end) * 1000.0;
    }
    st.last_end = chunk.pts + in_frames as f64 / f64::from(sample_rate.max(1));
    st.chunks += 1;
    st.frames += in_frames as u64;
    // 首块之前缓冲本来就是空的，不算欠载
    if st.writes > 0 && output.padding_frames() == 0 {
        st.underruns += 1;
    }
}

/// 每 [`STATS_PERIOD`] 一行的音频统计。写到统一日志前缀，和 `state` 行按时间对齐。
fn log_stats(shared: &Shared, st: &AudioStats) {
    let writes = st.writes.max(1);
    let avg = st.write_ms / writes as f64;
    let per_chunk = if st.chunks > 0 {
        st.frames as f64 / st.chunks as f64
    } else {
        0.0
    };
    trace::info(
        shared.session,
        format!(
            "audio stats chunks={} frames/chunk={per_chunk:.0} writes={} avg_write={avg:.1}ms              max_write={:.1}ms gaps={} gap_total={:.1}ms underruns={} clock={:.3}s",
            st.chunks,
            st.writes,
            st.max_write_ms,
            st.gaps,
            st.gap_ms,
            st.underruns,
            shared.clock(),
        ),
    );
}

/// 当前增益：静音直接 0，否则音量（夹进 0..=1）。倍速不折进增益。
fn gain_of(volume: f32, muted: bool) -> f32 {
    if muted {
        0.0
    } else {
        volume.clamp(0.0, 1.0)
    }
}

#[cfg(test)]
mod tests {
    use super::{
        clock_after_chunk, gain_of, ramp_frames, stretch_chunk, AudioChunk, GainRamp, SinkState,
    };

    /// 切速不能重建伸缩器：重建会丢预热状态，切完第一块就是静音/咔哒。
    #[test]
    fn rate_change_keeps_stretcher_primed() {
        let mut state = SinkState::new(0, 1.0, 1.0, 48_000, 2);
        assert!(state.stretch.is_some(), "1× 也要建伸缩器，切速才无缝");
        let samples: Vec<f32> = (0..2048).map(|i| (i as f32 * 0.05).sin() * 0.2).collect();
        let chunk = AudioChunk {
            samples,
            sample_rate: 48_000,
            channels: 2,
            pts: 0.0,
        };
        // 1× 路上喂几块，保持预热
        for _ in 0..4 {
            let (out, _, _) = stretch_chunk(&chunk, 48_000, 2, 1.0, &mut state.stretch);
            assert!(!out.is_empty(), "1× 旁路必须原样出声");
        }
        let stretcher = state.stretch.as_ref().expect("伸缩器存在");
        assert_eq!(stretcher.tempo(), 1.0);
        state.apply_rate(1.5, 48_000, 2);
        let stretcher = state.stretch.as_ref().expect("切速后伸缩器仍在");
        assert_eq!(stretcher.tempo(), 1.5, "原地改 tempo，不重建");
        // 切速后的第一块必须有输出（预热状态没丢）
        let (out, _, _) = stretch_chunk(&chunk, 48_000, 2, 1.5, &mut state.stretch);
        assert!(!out.is_empty(), "切速后第一块不能是静音");

        // 来回切：1.5 → 0.75 → 1× → 3×，每一档第一块都必须有声音
        for rate in [0.75, 1.0, 3.0] {
            state.apply_rate(rate, 48_000, 2);
            assert_eq!(
                state.stretch.as_ref().expect("伸缩器一直在").tempo(),
                rate as f32
            );
            let (out, _, _) = stretch_chunk(&chunk, 48_000, 2, rate, &mut state.stretch);
            assert!(!out.is_empty(), "{rate}x 切速后第一块不能是静音");
        }
    }

    /// 增益斜坡单调走到目标，不越过；淡入从 0 起。
    #[test]
    fn gain_ramp_reaches_target_without_overshoot() {
        let mut g = GainRamp::new(1.0);
        g.target(0.0, 20);
        let first = g.next();
        assert!(first < 1.0 && first > 0.9);
        for _ in 0..30 {
            g.next();
        }
        assert_eq!(g.value(), 0.0);

        g.target(0.8, 8);
        g.fade(8);
        assert_eq!(g.value(), 0.0);
        for _ in 0..8 {
            g.next();
        }
        assert_eq!(g.value(), 0.8);
        assert!(g.value() <= 1.0);
    }

    /// 48kHz 下 5ms = 240 帧。
    #[test]
    fn ramp_frames_cover_five_milliseconds() {
        assert_eq!(ramp_frames(48_000), 240);
        assert_eq!(ramp_frames(0), 1);
    }

    /// 倍速越高，同样长的设备缓冲代表的媒体时间越长，时钟回推越多。
    #[test]
    fn audio_clock_subtracts_buffer_by_rate() {
        assert!((clock_after_chunk(10.0, 0.02, 1.0, 0, 48_000) - 9.98).abs() < 1e-9);
        assert!((clock_after_chunk(10.0, 0.02, 2.0, 0, 48_000) - 9.96).abs() < 1e-9);
        assert!((clock_after_chunk(10.0, 0.0, 2.0, 240, 48_000) - 9.99).abs() < 1e-9);
        assert_eq!(clock_after_chunk(1.0, 5.0, 1.0, 0, 48_000), 0.0);
    }

    /// 静音就是 0；音量越界夹回；正常值原样。
    #[test]
    fn gain_is_zero_when_muted_and_clamped() {
        assert_eq!(gain_of(0.8, true), 0.0);
        assert_eq!(gain_of(0.8, false), 0.8);
        assert_eq!(gain_of(1.0, false), 1.0);
        assert_eq!(gain_of(1.7, false), 1.0);
        assert_eq!(gain_of(-0.2, false), 0.0);
    }
}
