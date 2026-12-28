//! 极简文件日志
//!
//! GUI 程序没有控制台，出错时用户看不到任何东西，排障只能靠猜。
//! 这里只做一件事：把关键事件追加到 `<数据目录>\vlite.log`，
//! 而数据目录默认就是 exe 同级（见 [`crate::data_dir`]）——日志躺在程序旁边，
//! 用户想看一眼、想删掉都不用去系统目录里翻。
//!
//! 刻意不引日志框架：需求只有"写一行带时间戳的话"，加依赖不划算。
//! 也刻意不做异步/缓冲：这些调用都发生在启动、配置读写、注册表操作这类
//! 低频路径上，同步追加一次的系统调用开销可以忽略。

use std::io::Write;
use std::path::PathBuf;
use std::sync::{Mutex, OnceLock};

/// 超过这个大小就把旧日志转存为 `vlite.log.1`，避免无限增长。
const MAX_BYTES: u64 = 512 * 1024;

/// 常开句柄：每次写都 open/close 在机械盘上是三次系统调用，且都在调用线程上。
/// 打开句柄后每行只剩一次 write；刻意不做应用层缓冲——强杀进程时不能丢尾行。
static LOG: OnceLock<Mutex<Option<(std::fs::File, u64)>>> = OnceLock::new();

pub fn log_path() -> PathBuf {
    crate::data_dir().join("vlite.log")
}

fn write(level: &str, message: &str) {
    let path = log_path();
    if let Some(parent) = path.parent() {
        let _ = std::fs::create_dir_all(parent);
    }
    let line = format!("[{}] {level} {message}\n", local_timestamp());
    let Ok(mut guard) = LOG.get_or_init(|| Mutex::new(None)).lock() else {
        return;
    };
    let too_big = guard
        .as_ref()
        .is_some_and(|(_, written)| *written > MAX_BYTES);
    if guard.is_none() || too_big {
        if too_big {
            // 先关句柄再改名：Windows 不允许重命名被打开的文件
            *guard = None;
            let _ = std::fs::rename(&path, path.with_extension("log.1"));
        }
        let existing = std::fs::metadata(&path).map(|m| m.len()).unwrap_or(0);
        match std::fs::OpenOptions::new()
            .create(true)
            .append(true)
            .open(&path)
        {
            Ok(file) => *guard = Some((file, existing)),
            Err(_) => return,
        }
    }
    if let Some((file, written)) = guard.as_mut() {
        if file.write_all(line.as_bytes()).is_ok() {
            *written += line.len() as u64;
        } else {
            // 句柄失效（文件被删/盘满）：丢掉，下次写重建
            *guard = None;
        }
    }
}

#[repr(C)]
#[derive(Default)]
struct SystemTime {
    year: u16,
    month: u16,
    day_of_week: u16,
    day: u16,
    hour: u16,
    minute: u16,
    second: u16,
    milliseconds: u16,
}

#[allow(
    unsafe_code,
    reason = "vlite-core 不能依赖 windows-sys / vlite-platform：取本地时间只需这一处 kernel32 声明"
)]
#[link(name = "kernel32")]
unsafe extern "system" {
    fn GetLocalTime(time: *mut SystemTime);
}

/// 本地时间。直接问 Win32，省掉一个日期库：日志里出现 UTC 时间会让人对不上现场。
#[allow(
    unsafe_code,
    reason = "唯一调用点：SYSTEMTIME 是栈上局部变量，见 SAFETY 注释"
)]
fn local_timestamp() -> String {
    let mut t = SystemTime::default();
    // SAFETY: GetLocalTime 只向传入的 SYSTEMTIME 写入，结构按 Win32 定义布局，
    // 指针指向栈上局部变量，调用期间有效。
    unsafe {
        GetLocalTime(&mut t);
    }
    format!(
        "{:04}-{:02}-{:02} {:02}:{:02}:{:02}",
        t.year, t.month, t.day, t.hour, t.minute, t.second
    )
}

pub fn info(message: impl AsRef<str>) {
    write("INFO ", message.as_ref());
}

pub fn warn(message: impl AsRef<str>) {
    write("WARN ", message.as_ref());
}

pub fn error(message: impl AsRef<str>) {
    write("ERROR", message.as_ref());
}
