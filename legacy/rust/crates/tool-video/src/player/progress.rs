//! 续播进度的读取、落盘与周期保存线程。
//!
//! 策略（阈值 / 完成清除 / TTL / LRU）在 `crate::prefs` 的 `VideoPrefs` 里，
//! 这里负责"什么时候写"和"怎么安全地写"：每次都重新 load 配置，只改自己的
//! `tool_data["video"].progress`，不能拿开窗时的旧副本覆盖掉别的窗口刚写的
//! 最近文件或键位。
//!
//! 落盘一律走后台队列（`save_detached`）：写配置带 fsync，机械盘上偶发秒级，
//! 不能让 10 秒一次的计时把画面卡住。关窗时的最后一次写入例外——进程要退，
//! 后台队列活不过它，玩家窗口会同步等一小段时间（见 `player::save_with_budget`）。

use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::{Duration, Instant};

use vlite_core::config::{now_unix, save_detached, Config};

use super::engine::Shared;
use crate::trace;

/// 计时线程轮询间隔。它只做算术与原子读，100ms 足够。
const POLL: Duration = Duration::from_millis(100);

/// 播放中最短落盘间隔（ROADMAP：最多 30s 一次）。
const FLUSH_PERIOD: Duration = Duration::from_secs(30);

/// 距上次落盘至少推进这么久才值得再写一次。
const MIN_ADVANCE: f64 = 3.0;

/// 打开文件时读续播点。策略在 `prefs`，这里只负责传当前时间。
pub(crate) fn resume_point(config: &Config, path: &Path) -> Option<f64> {
    crate::prefs::get(config).resume(path, now_unix())
}

/// 把一条进度写回配置（后台落盘）。暂停 / seek / 播完都走这里。
pub(crate) fn record(session: u64, path: &Path, seconds: f64, duration: f64) {
    trace::info(
        session,
        format!(
            "progress write seconds={seconds:.3}s duration={duration:.3}s path={}",
            path.display()
        ),
    );
    save_detached(with_progress(Config::load(), path, seconds, duration));
}

/// 往一份配置里记进度并返回。关窗时要连同窗口几何一起同步写，故单独暴露。
pub(crate) fn with_progress(
    mut config: Config,
    path: &Path,
    seconds: f64,
    duration: f64,
) -> Config {
    crate::prefs::update(&mut config, |p| {
        p.record(path, seconds, duration, now_unix())
    });
    config
}

/// 播放中每 10 秒落一次盘。停止标志由关窗钩子置位，线程最多等 [`POLL`]。
pub(crate) struct ProgressSaver {
    session: u64,
    stop: Arc<AtomicBool>,
    thread: Option<std::thread::JoinHandle<()>>,
}

impl ProgressSaver {
    pub(crate) fn spawn(shared: Arc<Shared>, path: PathBuf, duration: f64) -> Self {
        let stop = Arc::new(AtomicBool::new(false));
        let flag = Arc::clone(&stop);
        let session = shared.session;
        trace::info(session, "progress saver started");
        let thread = std::thread::Builder::new()
            .name("vlite-video-progress".into())
            .spawn(move || {
                let mut last = shared.clock();
                let mut written = Instant::now();
                loop {
                    if flag.load(Ordering::Relaxed) {
                        return;
                    }
                    std::thread::sleep(POLL);
                    if !save_if_due(&shared, &path, duration, &mut last, &mut written) {
                        return;
                    }
                }
            })
            .map_err(|e| vlite_core::log::error(format!("进度保存线程启动失败：{e}")))
            .ok();
        Self {
            session,
            stop,
            thread,
        }
    }

    /// 幂等：`finish_close` 显式停一次，`Drop` 再停一次（见 `engine::Engine::stop`）。
    pub(crate) fn stop(&mut self) {
        if self.stop.swap(true, Ordering::Relaxed) {
            return;
        }
        trace::info(self.session, "progress saver stopped");
        if let Some(handle) = self.thread.take() {
            let _ = handle.join();
        }
    }
}

/// 播放中且距上次写入 ≥10s、时钟前进 ≥1s 才落盘。`false` = 线程该退出。
fn save_if_due(
    shared: &Shared,
    path: &Path,
    duration: f64,
    last: &mut f64,
    written: &mut Instant,
) -> bool {
    if shared.stopping() {
        return false;
    }
    if !shared.playing() || written.elapsed() < FLUSH_PERIOD {
        return true;
    }
    let at = shared.clock();
    if at - *last < MIN_ADVANCE {
        return true;
    }
    record(shared.session, path, at, duration);
    *last = at;
    *written = Instant::now();
    true
}

impl Drop for ProgressSaver {
    fn drop(&mut self) {
        self.stop();
    }
}

#[cfg(test)]
mod tests {
    use std::path::Path;

    use super::resume_point;
    use vlite_core::config::{now_unix, Config};

    /// 无记录返回 None；刚记过的位置能续播；看完的记录不再续播。
    #[test]
    fn resume_follows_video_policy() {
        let path = Path::new("C:/Media/clip.mp4");
        let mut config = Config::default();
        assert_eq!(resume_point(&config, path), None);
        crate::prefs::update(&mut config, |p| p.record(path, 30.0, 120.0, now_unix()));
        assert_eq!(resume_point(&config, path), Some(30.0));
        crate::prefs::update(&mut config, |p| p.record(path, 119.0, 120.0, now_unix()));
        assert_eq!(resume_point(&config, path), None);
    }
}
