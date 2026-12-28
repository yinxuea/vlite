//! 幻灯片播放：按固定间隔自动翻到下一张。
//!
//! ## 为什么自己开线程而不是用协程定时器
//!
//! GPUI 的执行器没有 reactor：`smol::Timer` 这类依赖 reactor 唤醒的定时器
//! 会**永久挂住**（`docs/DEV.md` 记着这个坑）。所以计时放在独立线程里，
//! 到点通过 channel 把"该翻页了"的消息送回 UI 协程——线程睡眠不影响画面。
//!
//! 同一份 channel 写法在 `vlite_ui::dev_theme` 已经用了：线程只发信号，
//! 状态修改永远发生在 UI 线程。
//!
//! ## 停止的约定
//!
//! 用 `AtomicBool` 而不是"把消息队列关掉"：线程每 100ms 醒一次看这个标志，
//! 关窗或手动停止时立刻退出，不会留下一个还在计时的线程。
//! 停止**不重置**间隔——用户调好的 5 秒下次播放还应该是 5 秒。

use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::Duration;

use gpui_kit::prelude::*;

use super::Viewer;

/// 可选的播放间隔（毫秒）。2/3/5 秒是看图与看漫画的常用节奏。
pub(crate) const INTERVALS: [u64; 3] = [2000, 3000, 5000];

/// 默认间隔：3 秒。
const DEFAULT_INTERVAL: u64 = 3000;

/// 线程轮询步长。100ms 意味着一秒最多 10 次空转，CPU 开销可忽略，
/// 而停止响应的延迟不超过 0.1 秒。
const TICK: Duration = Duration::from_millis(100);

/// 幻灯片播放状态。
pub(crate) struct Slideshow {
    /// 播放中为 `true`。线程与 UI 线程共享这一个标志。
    playing: Arc<AtomicBool>,
    /// 播放间隔（毫秒）。切间隔时立即生效（重新起线程）。
    interval_ms: u64,
    /// 随机顺序。开着时每次跳到一个随机的下一张。
    shuffle: bool,
    /// 随机数状态（LCG）。不引 `rand`：这里只要"别每次都一样"，
    /// 不需要统计学意义上的随机。
    rng: u64,
}

impl Slideshow {
    pub(crate) fn new() -> Self {
        Self {
            playing: Arc::new(AtomicBool::new(false)),
            interval_ms: DEFAULT_INTERVAL,
            shuffle: false,
            // 用当前时间做种子：两次启动的播放顺序不同，但同一次播放可复现
            rng: std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .map(|d| d.as_nanos() as u64)
                .unwrap_or(0x9E37_79B9_7F4A_7C15),
        }
    }

    /// 当前是否在播放。
    pub(crate) fn is_playing(&self) -> bool {
        self.playing.load(Ordering::Relaxed)
    }

    /// 间隔的显示文本（"3 秒"）。
    pub(crate) fn interval_text(&self) -> String {
        format!("{} 秒", self.interval_ms / 1000)
    }

    /// 是否随机播放。
    pub(crate) fn is_shuffle(&self) -> bool {
        self.shuffle
    }

    /// 切换随机顺序。正在播放时立即生效：下一次翻页就按新规则走。
    pub(crate) fn toggle_shuffle(&mut self) {
        self.shuffle = !self.shuffle;
    }

    /// 下一张的下标。
    ///
    /// 随机模式下只要求"不等于当前这张"：真正的洗牌需要保存整条播放队列，
    /// 而看图时用户并不在意一轮里是否重复，跳过自己就够了。
    /// 线性同余 + 取模把"跳过当前"映射到 `0..len-1`，不会死循环。
    pub(crate) fn next_index(&mut self, current: usize, len: usize) -> usize {
        if len <= 1 {
            return 0;
        }
        if !self.shuffle {
            return (current + 1) % len;
        }
        self.rng = self
            .rng
            .wrapping_mul(6_364_136_223_846_793_005)
            .wrapping_add(1_442_695_040_888_963_407);
        let pick = (self.rng >> 33) as usize % (len - 1);
        if pick >= current {
            pick + 1
        } else {
            pick
        }
    }

    /// 停止播放。线程下一轮醒来就会退出。
    fn stop(&mut self) {
        self.playing.store(false, Ordering::Relaxed);
    }

    /// 切到下一个间隔档位（2 → 3 → 5 → 2）。
    fn next_interval(&mut self) {
        let current = INTERVALS
            .iter()
            .position(|ms| *ms == self.interval_ms)
            .unwrap_or(1);
        self.interval_ms = INTERVALS[(current + 1) % INTERVALS.len()];
    }
}

impl Default for Slideshow {
    fn default() -> Self {
        Self::new()
    }
}

impl Viewer {
    /// 空格 / 菜单：起停幻灯片。
    pub(crate) fn toggle_slideshow(&mut self, cx: &mut Context<Self>) {
        if self.slideshow.is_playing() {
            self.stop_slideshow(cx);
        } else {
            self.start_slideshow(cx);
        }
    }

    /// 停止播放。本来没在播就什么都不做，也不弹提示。
    pub(crate) fn stop_slideshow(&mut self, cx: &mut Context<Self>) {
        if !self.slideshow.is_playing() {
            return;
        }
        self.slideshow.stop();
        self.notice = Some("幻灯片已停止".to_string());
        cx.notify();
    }

    /// 开始播放。
    ///
    /// 只有一张图时不启动：翻页会原地转圈，用户看到的是"按了没反应"。
    pub(crate) fn start_slideshow(&mut self, cx: &mut Context<Self>) {
        if self.files.len() < 2 {
            self.notice = Some("只有一张图片，没有可播放的内容".to_string());
            cx.notify();
            return;
        }
        // 先停旧的：切间隔是"停 + 重新起"，不能同时跑两个计时线程
        self.slideshow.stop();

        let flag = Arc::new(AtomicBool::new(true));
        self.slideshow.playing = flag.clone();
        let interval = self.slideshow.interval_ms;
        self.notice = Some(format!("幻灯片播放中（每 {} 秒）", interval / 1000));

        let (tx, rx) = smol::channel::unbounded::<()>();
        std::thread::spawn(move || {
            let mut elapsed = 0u64;
            loop {
                std::thread::sleep(TICK);
                if !flag.load(Ordering::Relaxed) {
                    break;
                }
                elapsed += TICK.as_millis() as u64;
                if elapsed < interval {
                    continue;
                }
                elapsed = 0;
                // 接收端没了说明窗口已关，线程自行结束
                if tx.try_send(()).is_err() {
                    break;
                }
            }
        });

        cx.spawn(async move |entity, cx| {
            while rx.recv().await.is_ok() {
                let alive = entity.update(cx, |this, cx| {
                    if !this.slideshow.is_playing() {
                        return false;
                    }
                    this.advance_auto();
                    cx.notify();
                    true
                });
                // 实体已销毁（窗口关了）：结束协程
                if !matches!(alive, Ok(true)) {
                    break;
                }
            }
        })
        .detach();

        cx.notify();
    }

    /// 自动翻下一张（顺序或随机）。与手动翻页共用同一套重置规则。
    fn advance_auto(&mut self) {
        if self.files.is_empty() {
            return;
        }
        let next = self.slideshow.next_index(self.index, self.files.len());
        self.index = next.min(self.files.len() - 1);
        self.notice = None;
        self.validate_current();
        self.cancel_zoom_anim();
        self.view.reset();
    }

    /// 切换随机顺序。播放中切换不重启计时，下一次翻页就走新规则。
    pub(crate) fn toggle_slideshow_shuffle(&mut self, cx: &mut Context<Self>) {
        self.slideshow.toggle_shuffle();
        let text = if self.slideshow.is_shuffle() {
            "随机顺序：开"
        } else {
            "随机顺序：关"
        };
        self.notice = Some(text.to_string());
        cx.notify();
    }

    /// 切换播放间隔。播放中切换会立即按新间隔重新计时。
    pub(crate) fn cycle_slideshow_interval(&mut self, cx: &mut Context<Self>) {
        self.slideshow.next_interval();
        if self.slideshow.is_playing() {
            self.start_slideshow(cx);
        } else {
            let text = self.slideshow.interval_text();
            self.notice = Some(format!("播放间隔：{text}"));
            cx.notify();
        }
    }
}

/// 关窗时停掉计时线程。
///
/// 不写 `Drop` 的话，窗口关掉后线程还会每 100ms 醒一次，
/// 一直转到进程退出——多开几个窗口就是几个空转线程。
impl Drop for Viewer {
    fn drop(&mut self) {
        self.slideshow.stop();
    }
}

#[cfg(test)]
mod tests {
    use core::prelude::v1::test;

    use super::{Slideshow, DEFAULT_INTERVAL, INTERVALS};

    /// 默认 3 秒，文本与数值一致。
    #[test]
    fn default_interval_is_three_seconds() {
        let show = Slideshow::new();
        assert_eq!(show.interval_text(), "3 秒");
        assert_eq!(DEFAULT_INTERVAL, 3000);
    }

    /// 间隔循环：2 → 3 → 5 → 2，不会跑出档位表。
    #[test]
    fn interval_cycles_through_presets() {
        let mut show = Slideshow::new();
        show.interval_ms = INTERVALS[0];
        show.next_interval();
        assert_eq!(show.interval_ms, 3000);
        show.next_interval();
        assert_eq!(show.interval_ms, 5000);
        show.next_interval();
        assert_eq!(show.interval_ms, 2000);
    }

    /// 新建时不在播放；`stop` 之后标志必须为 false（线程靠它退出）。
    #[test]
    fn playing_flag_reflects_state() {
        let mut show = Slideshow::new();
        assert!(!show.is_playing());
        show.playing
            .store(true, std::sync::atomic::Ordering::Relaxed);
        assert!(show.is_playing());
        show.stop();
        assert!(!show.is_playing());
    }

    /// 关掉随机就是顺序翻页，末张回到第一张。
    #[test]
    fn sequential_next_wraps_around() {
        let mut show = Slideshow::new();
        assert_eq!(show.next_index(0, 4), 1);
        assert_eq!(show.next_index(3, 4), 0);
        assert_eq!(show.next_index(0, 1), 0);
    }

    /// 随机模式下永远不等于当前这张，也不会越界。
    #[test]
    fn shuffle_never_repeats_current_and_stays_in_range() {
        let mut show = Slideshow::new();
        show.toggle_shuffle();
        assert!(show.is_shuffle());
        let mut current = 0;
        for _ in 0..200 {
            let next = show.next_index(current, 5);
            assert!(next < 5, "越界：{next}");
            assert_ne!(next, current, "下一张还是当前这张");
            current = next;
        }
    }

    /// 随机顺序必须真的会跳着走：200 步里不应全是 +1。
    #[test]
    fn shuffle_actually_jumps_around() {
        let mut show = Slideshow::new();
        show.toggle_shuffle();
        let mut current = 0;
        let mut jumps = 0;
        for _ in 0..200 {
            let next = show.next_index(current, 10);
            if next != (current + 1) % 10 {
                jumps += 1;
            }
            current = next;
        }
        assert!(jumps > 100, "看着像顺序播放，只跳了 {jumps} 次");
    }
}
