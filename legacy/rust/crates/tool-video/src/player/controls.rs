//! 控件条相关的纯逻辑与计时线程：自动隐藏判定、提示到期、100ms 心跳。
//!
//! GPUI 的执行器没有 reactor，`smol::Timer` 会永久挂住，所以计时必须自己开
//! 线程（见 AGENTS.md「踩过的坑」）。线程只负责按 100ms 发心跳，是否该隐藏
//! 由 UI 线程拿 [`AutoHide::should_hide`] 判定——判定要读播放状态，状态留在
//! UI 线程就够，不必为它加锁。

use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::{Duration, Instant};

/// 播放中空闲多久后自动隐藏控件。
pub(crate) const IDLE: Duration = Duration::from_millis(2500);

/// 一次性提示的显示时长。
pub(crate) const NOTICE_LIFETIME: Duration = Duration::from_millis(3000);

/// 计时线程的醒来间隔。
const TICK: Duration = Duration::from_millis(100);

/// 计时线程 → UI 线程的心跳事件。
pub(crate) enum UiEvent {
    /// 100ms 到点，UI 检查一次显隐与提示到期。
    Tick,
}

/// 自动隐藏：控件是否可见 + 最近一次用户活动的时间。
///
/// `new` 从**不可见**起步：没等到第一次活动就没什么可藏。开窗后调用方
/// 立刻 `bump` 一次，让控件亮出来（随后播放中 2.5s 无活动才隐藏）。
pub(crate) struct AutoHide {
    visible: bool,
    last_activity: Instant,
}

impl AutoHide {
    pub(crate) fn new(now: Instant) -> Self {
        Self {
            visible: false,
            last_activity: now,
        }
    }

    pub(crate) fn visible(&self) -> bool {
        self.visible
    }

    /// 记一次活动：控件出现，空闲计时从头开始。
    pub(crate) fn bump(&mut self, now: Instant) {
        self.visible = true;
        self.last_activity = now;
    }

    /// 计时线程判定到期后由 UI 落下可见态。
    pub(crate) fn hide(&mut self) {
        self.visible = false;
    }

    /// 播放中、控件可见、且空闲超过 [`IDLE`] 才隐藏。
    /// 暂停 / 播完时永不隐藏（`playing == false`）。
    pub(crate) fn should_hide(&self, now: Instant, playing: bool) -> bool {
        playing && self.visible && now.saturating_duration_since(self.last_activity) >= IDLE
    }
}

/// 100ms 心跳线程。Drop 时置停并 join（睡眠被切成 [`TICK`] 一段，关窗最多等一节）。
pub(crate) struct Ticker {
    stop: Arc<AtomicBool>,
    thread: Option<std::thread::JoinHandle<()>>,
}

impl Ticker {
    fn spawn(events: smol::channel::Sender<UiEvent>) -> Self {
        let stop = Arc::new(AtomicBool::new(false));
        let flag = Arc::clone(&stop);
        let thread = std::thread::Builder::new()
            .name("vlite-video-controls".into())
            .spawn(move || {
                while !flag.load(Ordering::Relaxed) {
                    std::thread::sleep(TICK);
                    // 接收端没了 = 窗口已经关了，别再空转
                    if events.try_send(UiEvent::Tick).is_err() {
                        return;
                    }
                }
            })
            .map_err(|e| vlite_core::log::error(format!("控件计时线程启动失败：{e}")))
            .ok();
        Self { stop, thread }
    }
}

impl Drop for Ticker {
    fn drop(&mut self) {
        self.stop.store(true, Ordering::Relaxed);
        if let Some(handle) = self.thread.take() {
            let _ = handle.join();
        }
    }
}

/// 起心跳线程，返回句柄（Drop 即停）与接收端。
pub(crate) fn spawn_ticker() -> (Ticker, smol::channel::Receiver<UiEvent>) {
    let (tx, rx) = smol::channel::unbounded();
    (Ticker::spawn(tx), rx)
}

#[cfg(test)]
mod tests {
    use std::time::Duration;

    use super::AutoHide;

    /// 没活动过不隐藏（visible=false）；bump 之后 2.5s 才隐藏；暂停永不隐藏。
    #[test]
    fn autohide_waits_two_and_a_half_seconds_only_while_playing() {
        let t0 = std::time::Instant::now();
        let mut a = AutoHide::new(t0);
        assert!(!a.should_hide(t0 + std::time::Duration::from_millis(2600), true));
        a.bump(t0);
        assert!(a.should_hide(t0 + std::time::Duration::from_millis(2600), true));
        // 暂停时永不隐藏
        assert!(!a.should_hide(t0 + std::time::Duration::from_millis(9000), false));
        // 到点前最后 100ms 内仍可见
        let mut b = AutoHide::new(t0);
        b.bump(t0);
        assert!(!b.should_hide(t0 + Duration::from_millis(2400), true));
    }
}
