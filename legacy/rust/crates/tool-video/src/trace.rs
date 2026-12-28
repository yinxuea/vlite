//! 视频链路的统一日志前缀：会话号 + 进程启动后的相对秒数。
//!
//! 多开播放器时日志会交错，没有会话号就无法把 A 窗口的 seek 和 B 窗口的
//! 音频错误分开；只有挂钟时间戳也看不出"打开到第几秒才出首帧"。
//! 这里给每个窗口一个自增编号，并把所有视频日志收进同一个入口。
//!
//! 刻意不做逐帧日志：每帧写一次会把磁盘和日志轮转都拖垮，排障只需要
//! 状态迁移与失败路径。

use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::OnceLock;
use std::time::Instant;

static NEXT_SESSION: AtomicU64 = AtomicU64::new(1);
static START: OnceLock<Instant> = OnceLock::new();

/// 每个播放器窗口一个编号，日志里用 `s<N>` 标记。
pub(crate) fn next_session() -> u64 {
    NEXT_SESSION.fetch_add(1, Ordering::Relaxed)
}

/// 进程启动后的秒数，3 位小数。多开时靠 `s<N>` 区分窗口。
fn prefix(session: u64) -> String {
    let start = START.get_or_init(Instant::now);
    format!("s{session} +{:.3}s", start.elapsed().as_secs_f64())
}

pub(crate) fn info(session: u64, message: impl AsRef<str>) {
    vlite_core::log::info(format!("[video] {} {}", prefix(session), message.as_ref()));
}

pub(crate) fn warn(session: u64, message: impl AsRef<str>) {
    vlite_core::log::warn(format!("[video] {} {}", prefix(session), message.as_ref()));
}

pub(crate) fn error(session: u64, message: impl AsRef<str>) {
    vlite_core::log::error(format!("[video] {} {}", prefix(session), message.as_ref()));
}
