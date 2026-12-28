//! 播放引擎：一个共享原子状态 + 视频/音频两条线程。
//!
//! ## 线程模型
//!
//! - 视频线程（`decode.rs`）独占 `VideoReader`：读帧、按主时钟配速、发帧。
//! - 音频线程（`audio.rs`）独占 `AudioReader` + `AudioOutput`：写 PCM 并维护主时钟。
//!   两个 reader 都是 `!Send`，必须在各自线程里打开（COM 套间是按线程的），
//!   所以 `Engine::spawn` 只把路径与共享状态交给线程，UI 线程不碰任何媒体对象。
//! - UI 线程只读写本模块的原子量、收发有界 channel 事件（容量 3：再落后就丢帧）。
//!
//! ## 时钟
//!
//! `clock_us` 是唯一主时钟（媒体时间，微秒存整数避免浮点原子量）。
//! **谁写谁有**：有音频时只有音频线程写（每次 `write` 后按设备缓冲回推）；
//! 无音频（或音频半路结束）时只有视频线程写（每发一帧后置为该帧 pts）。
//!
//! seek 与暂停靠 `seek_gen` / `playing` 两个原子量广播，两条线程在 ≤5ms
//! 的轮询里各自处理，不互相等待。帧事件带 seek 代数，UI 丢掉旧代数的帧。

use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, AtomicU32, AtomicU64, Ordering};
use std::sync::Arc;

use gpui_kit::RenderImage;
use vlite_platform::media::MediaInfo;

use super::{audio, decode, speed::Speed};
use crate::trace;

/// 事件通道容量：UI 最多落后 16 帧，再多就丢帧而不是积压。
///
/// 从 3 → 16：吸收短时渲染抖动（GC、合成器卡顿、窗口切换），避免因瞬时
/// 积压导致解码线程频繁丢帧重读。16 帧 @60fps ≈ 266ms 缓冲，远大于
/// 典型的 GC/合成器停顿，能极大改善"放着放着卡一下"的体验。
const EVENT_CAPACITY: usize = 16;

/// 两条线程共享的原子状态。所有写都是 Relaxed（值本身自洽）：
/// 唯一的跨字段顺序要求是 seek 目标先写、代数后加，见 [`Engine::seek`]。
pub struct Shared {
    /// 窗口会话号，只用于日志关联（多开时区分两条线程属于哪个窗口）。
    pub session: u64,
    /// UI 的播放意图。暂停时冻结时钟，视频不再发帧，音频停流。
    pub playing: AtomicBool,
    /// 倍速档位索引（不是浮点位型）。单一真源见 `speed::Speed`。
    pub rate: AtomicU32,
    /// 倍速代数：切速时 +1，两条线程据此重锚各自的时钟 / 伸缩器。
    pub rate_gen: AtomicU64,
    /// 音量 0..=1（f32 位型）。
    pub volume: AtomicU32,
    /// 静音。与音量为 0 分开存：静音期间调音量，取消静音后立即恢复。
    pub muted: AtomicBool,
    /// 关窗/出错时的停止标志，线程看到就退出。
    pub stop: AtomicBool,
    /// seek 代数：每次 seek +1，两条线程各自比对本地记录决定是否重新定位。
    pub seek_gen: AtomicU64,
    /// seek 目标（秒的微秒值）。
    pub seek_target_us: AtomicU64,
    /// 主时钟（秒的微秒值）。
    pub clock_us: AtomicU64,
    /// 主时钟版本号。音频线程每次写时钟 +1；视频线程据此重新锚定插值，
    /// 否则音频时钟跳变会带出一段错误的墙钟补偿。
    pub clock_gen: AtomicU64,
    /// 音频线程是否在跑（设备打开成功且未结束）。决定谁来推动主时钟。
    pub has_audio: AtomicBool,
    /// 视频线程是否已经送出第一帧。音频起流要等它，否则开局会"先听到声音
    /// 再看到画面"（音频设备比 D3D 初始化 + 首次 seek 快得多）。
    pub video_ready: AtomicBool,
    /// 已经送到 UI 的帧数（排障用，见 `player::log_state`）。
    pub frames: AtomicU64,
    /// 因为 UI 跟不上被丢掉的帧数。`frames` 不动而它猛涨 = 渲染拖不动。
    pub dropped: AtomicU64,
    /// 解码 + 转图的累计微秒数。除以 (frames + dropped) 就是每帧平均成本。
    pub decode_us: AtomicU64,
    /// 时钟平滑：上一帧的平滑时钟值（微秒），用于消除音频每 21ms 一次的台阶累积。
    #[allow(dead_code, reason = "视频工具暂未启用；平滑时钟保留给恢复播放器时接入")]
    pub prev_clock_us: AtomicU64,
}

impl Shared {
    /// 初始值：起点即暂停（由 UI 调 `set_playing(true)` 开播），
    /// 时钟与 seek 目标都落在续播位置。
    fn new(info: MediaInfo, start_at: f64, volume: f32, session: u64) -> Self {
        let start_us = seconds_to_us(start_at);
        Self {
            session,
            playing: AtomicBool::new(false),
            rate: AtomicU32::new(Speed::ONE.index()),
            rate_gen: AtomicU64::new(0),
            volume: AtomicU32::new(volume.to_bits()),
            muted: AtomicBool::new(false),
            stop: AtomicBool::new(false),
            seek_gen: AtomicU64::new(0),
            seek_target_us: AtomicU64::new(start_us),
            clock_us: AtomicU64::new(start_us),
            clock_gen: AtomicU64::new(0),
            // 探测报告有音轨就按"有音频"起步：首帧先等音频时钟，
            // 避免开播头几帧被墙钟抢跑；音频线程失败会立刻把它落下。
            has_audio: AtomicBool::new(info.has_audio),
            video_ready: AtomicBool::new(false),
            frames: AtomicU64::new(0),
            dropped: AtomicU64::new(0),
            decode_us: AtomicU64::new(0),
            prev_clock_us: AtomicU64::new(start_us),
        }
    }

    /// 主时钟（秒）。
    ///
    /// 使用平滑过滤消除音频每 21ms 一次的台阶累积，提供更平稳的
    /// 媒体时间基准，尤其在切速、暂停恢复、seek 后的平过过渡期最有用。
    #[allow(dead_code, reason = "视频工具暂未启用；平滑时钟保留给恢复播放器时接入")]
    pub fn clock_smooth(&self) -> f64 {
        let raw = self.clock();
        let prev = self.prev_clock_us.load(Ordering::Relaxed) as f64 / 1e6;
        let alpha: f64 = 0.15; // 平滑系数：15% 新值 + 85% 旧值
        let smooth = prev * (1.0 - alpha) + raw * alpha;
        // 更新 prev 以供下一次使用
        self.prev_clock_us
            .store((raw * 1e6) as u64, Ordering::Relaxed);
        smooth
    }

    /// 主时钟（秒）。
    pub fn clock(&self) -> f64 {
        self.clock_us.load(Ordering::Relaxed) as f64 / 1e6
    }

    /// 写主时钟。负数与 NaN 一律落到 0：别把 u64 写成一串荒唐值。
    ///
    /// 使用 SeqCst 确保写入时钟与增代数的操作具有全局可见性，
    /// 与 seek_target_us 的 SeqCst 存储配合，保证线程感知到新的目标位置。
    pub fn set_clock(&self, seconds: f64) {
        self.clock_us
            .store(seconds_to_us(seconds), Ordering::SeqCst);
        self.clock_gen.fetch_add(1, Ordering::SeqCst);
    }

    /// 主时钟版本号。seek / 每块音频写入都会推进它。
    pub fn clock_gen(&self) -> u64 {
        self.clock_gen.load(Ordering::SeqCst)
    }

    /// 当前 seek 目标（秒）。
    pub fn seek_target(&self) -> f64 {
        self.seek_target_us.load(Ordering::Relaxed) as f64 / 1e6
    }

    pub fn playing(&self) -> bool {
        self.playing.load(Ordering::Relaxed)
    }

    pub fn stopping(&self) -> bool {
        self.stop.load(Ordering::Relaxed)
    }

    pub fn has_audio(&self) -> bool {
        self.has_audio.load(Ordering::Relaxed)
    }

    /// 第一帧已经送到 UI，音频可以起流了。
    pub fn mark_video_ready(&self) {
        self.video_ready.store(true, Ordering::Relaxed);
    }

    pub fn video_ready(&self) -> bool {
        self.video_ready.load(Ordering::Relaxed)
    }

    pub fn volume(&self) -> f32 {
        f32::from_bits(self.volume.load(Ordering::Relaxed))
    }

    pub fn muted(&self) -> bool {
        self.muted.load(Ordering::Relaxed)
    }

    /// 当前倍速（0.25–3×）。内部只存档位索引，杜绝浮点比较误差。
    pub fn rate(&self) -> f64 {
        Speed::from_index(self.rate.load(Ordering::Relaxed)).value()
    }

    pub fn rate_gen(&self) -> u64 {
        self.rate_gen.load(Ordering::Acquire)
    }
}

/// 秒 → 微秒原子值。非有限值与非正数一律折到 0。
fn seconds_to_us(seconds: f64) -> u64 {
    if !seconds.is_finite() || seconds <= 0.0 {
        return 0;
    }
    (seconds * 1e6) as u64
}

/// 解码线程 → UI 线程的事件。
pub enum PlayerEvent {
    /// 解出一帧。`gen` 与最近一次 [`Engine::seek`] 的返回值对不上，
    /// 就说明它是 seek 前在途的旧帧，UI 必须丢弃。
    Frame {
        gen: u64,
        image: Arc<RenderImage>,
        pts: f64,
    },
    /// 正常播放到结尾。UI 保留最后一帧并显示「重播」。
    /// 两条线程**不退出**：留在原地等 seek，重播不重开 reader / 设备。
    Ended,
    /// 无法继续播放。UI 必须以错误面板覆盖最后一帧，并停掉引擎。
    Error(String),
    /// 音频不可用（无设备 / 音频解码失败 / 格式突变）。
    /// 视频静音继续，UI 只给一条一次性提示。
    AudioUnavailable(String),
}

/// 一次播放的生命周期句柄：持有共享状态、事件接收端与两条线程的 join 句柄。
pub struct Engine {
    shared: Arc<Shared>,
    events: smol::channel::Receiver<PlayerEvent>,
    threads: Vec<std::thread::JoinHandle<()>>,
    /// 总时长（秒）。0 表示未知，seek 只保证 ≥0。
    duration: f64,
}

/// 引擎启动日志集中在这里，避免 `spawn` 被格式串挤成巨函数。
fn log_spawn(session: u64, path: &std::path::Path, info: MediaInfo, start_at: f64, volume: f32) {
    trace::info(
        session,
        format!(
            "engine spawn path={} duration={:.3}s audio={} start={:.3}s volume={:.2}",
            path.display(),
            info.duration,
            info.has_audio,
            start_at,
            volume
        ),
    );
}

impl Engine {
    /// 起两条线程。`info` 来自开窗前的 `probe`；线程启动失败会以
    /// [`PlayerEvent::Error`] 报给 UI，而不是静默什么都不发生。
    pub fn spawn(path: PathBuf, info: MediaInfo, start_at: f64, volume: f32, session: u64) -> Self {
        log_spawn(session, &path, info, start_at, volume);
        let shared = Arc::new(Shared::new(info, start_at, volume, session));
        let (tx, events) = smol::channel::bounded(EVENT_CAPACITY);
        let mut threads: Vec<std::thread::JoinHandle<()>> = Vec::with_capacity(2);

        // seek 代数快照必须在起线程**之前**取：线程先打开 reader/音频设备
        // （可能几百毫秒），这期间用户按下的 seek 会让 `seek_gen` 前进。
        // 若线程打开完才读快照，这次 seek 会被当成"已处理"而永久丢失
        // （音频侧随后第一块 write 还会把时钟拨回起点）。用启动前快照，
        // 第一次循环就能检出待处理 seek 并补做。
        let initial_gen = shared.seek_gen.load(Ordering::Acquire);

        let video = {
            let path = path.clone();
            let shared = Arc::clone(&shared);
            let tx = tx.clone();
            move || decode::run(path, start_at, initial_gen, shared, tx)
        };
        match std::thread::Builder::new()
            .name("vlite-video-decode".into())
            .spawn(video)
        {
            Ok(handle) => threads.push(handle),
            Err(e) => {
                trace::error(session, format!("视频解码线程启动失败：{e}"));
                let _ = tx.try_send(PlayerEvent::Error(format!("视频解码线程启动失败：{e}")));
            }
        }

        let audio = {
            let shared = Arc::clone(&shared);
            let tx = tx.clone();
            move || audio::run(path, start_at, initial_gen, shared, tx)
        };
        match std::thread::Builder::new()
            .name("vlite-video-audio".into())
            .spawn(audio)
        {
            Ok(handle) => threads.push(handle),
            Err(e) => {
                // 音频起不来只影响声音：视频照播，提示一条就够
                trace::error(session, format!("音频线程启动失败：{e}"));
                let _ = tx.try_send(PlayerEvent::AudioUnavailable(format!(
                    "音频线程启动失败：{e}"
                )));
            }
        }

        Self {
            shared,
            events,
            threads,
            duration: info.duration.max(0.0),
        }
    }

    /// 事件接收端。UI 的泵拿它收帧 / 错误 / 结尾。
    pub fn events(&self) -> &smol::channel::Receiver<PlayerEvent> {
        &self.events
    }

    /// 设置播放意图。暂停/恢复的线程侧动作由两条线程自己观察。
    pub fn set_playing(&self, playing: bool) {
        self.shared.playing.store(playing, Ordering::Relaxed);
    }

    /// 跳到 `seconds`（秒），返回新的 seek 代数（UI 用它过滤旧帧）。
    ///
    /// 顺序有要求：先写目标、最后加代数——线程以 Acquire 读代数，
    /// 看到新代数时目标必然已可见。时钟立即跳到目标，UI 位置马上正确。
    /// 实现细节：seek_target_us 用 SeqCst 存储，与 seek_gen 的 Acquire 读形成
    /// 莞而后世的 happens-before 关系，确保线程升级时钟时必然看到新目标。
    pub fn seek(&self, seconds: f64) -> u64 {
        let target = self.clamp_target(seconds);
        trace::info(
            self.shared.session,
            format!("seek request target={target:.3}s (asked {seconds:.3}s)"),
        );
        self.shared
            .seek_target_us
            .store(seconds_to_us(target), Ordering::SeqCst);
        self.shared.set_clock(target);
        self.shared.seek_gen.fetch_add(1, Ordering::AcqRel) + 1
    }

    /// 设置倍速并广播一次变化。值真的变了才 +1：重复点同一档不该让
    /// 视频线程误以为时钟基准变了（那会让画面跳一下）。
    /// 广播一个档位。值真变了才 +1 代数，避免重复切速造成无谓的重锚。
    pub fn set_speed(&self, speed: Speed) {
        let index = speed.index();
        let previous = self.shared.rate.swap(index, Ordering::Relaxed);
        if previous != index {
            let gen = self.shared.rate_gen.fetch_add(1, Ordering::AcqRel) + 1;
            trace::info(
                self.shared.session,
                format!(
                    "speed changed {}x -> {}x, gen={gen} clock={:.3}s",
                    Speed::from_index(previous).value(),
                    speed.value(),
                    self.shared.clock(),
                ),
            );
        }
    }

    /// 共享状态的只读句柄：进度落盘线程只订阅时钟，不写播放控制。
    pub fn shared(&self) -> &Arc<Shared> {
        &self.shared
    }

    /// 设置音量 0..=1。越界值夹回来，NaN 忽略。
    pub fn set_volume(&self, volume: f32) {
        if volume.is_finite() {
            self.shared
                .volume
                .store(volume.clamp(0.0, 1.0).to_bits(), Ordering::Relaxed);
        }
    }

    pub fn set_muted(&self, muted: bool) {
        self.shared.muted.store(muted, Ordering::Relaxed);
    }

    /// 停掉两条线程并等待退出。正常 ≤20ms（播放 / 暂停循环是 ≤5ms 轮询，
    /// 结尾等重播是 ≤10ms 轮询）；设备异常时 Wasapi `write` 的 stall 检测
    /// 上限是 10 × 20ms，join 会被拖到 ~200ms，这是真实上界。
    ///
    /// **幂等**：`finish_close` 显式调一次，紧接着 `Drop` 又调一次。早先用
    /// 无条件日志，日志里每次关窗都出现两行 `engine stop requested`，看着像
    /// 停了两次——实际是第二次只 join 了一个空列表。用 `stop` 标志本身做
    /// 门槛：它已经是"线程该退出"，`swap` 一次就知道是不是第一回。
    pub fn stop(&mut self) {
        if self.shared.stop.swap(true, Ordering::Relaxed) {
            return;
        }
        trace::info(self.shared.session, "engine stop requested");
        for handle in self.threads.drain(..) {
            let _ = handle.join();
        }
    }

    /// seek 上界：时长已知就夹进 [0, duration]，未知只保证 ≥0。
    fn clamp_target(&self, seconds: f64) -> f64 {
        if !seconds.is_finite() {
            return 0.0;
        }
        if self.duration > 0.0 {
            seconds.clamp(0.0, self.duration)
        } else {
            seconds.max(0.0)
        }
    }
}

impl Drop for Engine {
    /// 窗口关掉而没人显式 stop 时，线程不能残留。
    fn drop(&mut self) {
        self.stop();
    }
}

#[cfg(test)]
mod tests {
    use std::sync::Arc;

    use vlite_platform::media::MediaInfo;

    use super::super::speed::{Speed, MAX, MIN};
    use super::{seconds_to_us, Engine, Shared};

    fn info(duration: f64, has_audio: bool) -> MediaInfo {
        MediaInfo {
            duration,
            width: 2,
            height: 2,
            has_audio,
        }
    }

    /// 不跑线程的 Engine：seek/set_* 的原子语义都能单测。
    fn idle_engine(duration: f64) -> Engine {
        let (tx, events) = smol::channel::bounded(1);
        drop(tx);
        Engine {
            shared: Arc::new(Shared::new(info(duration, false), 0.0, 1.0, 0)),
            events,
            threads: Vec::new(),
            duration,
        }
    }

    /// 时钟走微秒原子量：往返精度足够（解码时间本身是毫秒级），
    /// 非法值一律折到 0 而不是写出一串荒唐的 u64。
    #[test]
    fn clock_roundtrips_and_sanitizes() {
        let shared = Shared::new(info(10.0, false), 1.5, 0.8, 0);
        assert!((shared.clock() - 1.5).abs() < 1e-6);
        shared.set_clock(42.25);
        assert!((shared.clock() - 42.25).abs() < 1e-6);
        shared.set_clock(-3.0);
        assert_eq!(shared.clock(), 0.0);
        shared.set_clock(f64::NAN);
        assert_eq!(shared.clock(), 0.0);
        assert_eq!(seconds_to_us(f64::INFINITY), 0);
    }

    /// 初始状态：暂停、音量与探测结果就位。播放由 UI 显式开启。
    #[test]
    fn initial_state_is_paused_with_probed_audio() {
        let shared = Shared::new(info(10.0, true), 2.0, 0.6, 0);
        assert!(!shared.playing());
        assert!(shared.has_audio());
        assert!((shared.volume() - 0.6).abs() < 1e-6);
        assert!((shared.seek_target() - 2.0).abs() < 1e-6);
    }

    /// seek：代数递增、目标夹进时长、时钟立即跳过去。
    #[test]
    fn seek_bumps_generation_and_clamps_to_duration() {
        let engine = idle_engine(10.0);
        assert_eq!(engine.seek(99.0), 1);
        assert!((engine.shared.clock() - 10.0).abs() < 1e-6);
        assert_eq!(engine.seek(-4.0), 2);
        assert_eq!(engine.shared.clock(), 0.0);
    }

    /// 时长未知（0）时只挡负数，不能把用户拖到的位置掐成 0。
    #[test]
    fn unknown_duration_keeps_positive_targets() {
        let engine = idle_engine(0.0);
        assert_eq!(engine.seek(99.0), 1);
        assert!((engine.shared.clock() - 99.0).abs() < 1e-6);
    }

    /// 音量与倍速都夹进合法区间；静音独立存储。
    #[test]
    fn volume_is_clamped_and_mute_is_independent() {
        let engine = idle_engine(10.0);
        engine.set_volume(1.7);
        assert_eq!(engine.shared.volume(), 1.0);
        engine.set_volume(-0.2);
        assert_eq!(engine.shared.volume(), 0.0);
        engine.set_muted(true);
        assert!(engine.shared.muted());
    }

    /// 倍速变化只广播一次：同一档重复设置不该让两条线程反复重锚。
    #[test]
    fn rate_change_bumps_generation_once() {
        let engine = idle_engine(10.0);
        assert_eq!(engine.shared.rate(), 1.0);
        engine.set_speed(Speed::from_value(9.0));
        assert_eq!(engine.shared.rate(), MAX, "范围夹到档位上界");
        assert_eq!(engine.shared.rate_gen(), 1);
        engine.set_speed(Speed::from_value(MAX));
        assert_eq!(engine.shared.rate_gen(), 1);
        engine.set_speed(Speed::from_value(MIN));
        assert_eq!(engine.shared.rate_gen(), 2);
        engine.set_speed(Speed::from_value(f64::NAN));
        // 非法值归到 1×（不是 0.25×）：宁可回到正常速度也不把用户甩成慢放。
        // 从 0.25 变到 1 是一次真实切换，代数也要跟着 +1。
        assert_eq!(engine.shared.rate(), 1.0);
        assert_eq!(engine.shared.rate_gen(), 3);
    }
}
