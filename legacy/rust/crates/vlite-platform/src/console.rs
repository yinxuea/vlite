//! 控制台附着：让 GUI 子系统程序从终端启动时仍能输出命令行结果
//!
//! 主程序声明 `#![windows_subsystem = "windows"]`，双击启动时不会弹黑窗；
//! 但代价是没有自己的控制台。`--status` 等命令行输出需要先挂到父进程控制台。
//! 从资源管理器启动时附着会静默失败，也不会产生黑窗。

#[link(name = "kernel32")]
unsafe extern "system" {
    fn AttachConsole(process_id: u32) -> i32;
}

/// 挂到父进程的控制台（若存在）。
///
/// 必须在任何 stdout 使用之前调用：Rust 的 `io::stdout()` 在首次使用时才对
/// `STD_OUTPUT_HANDLE` 取一次句柄，先挂控制台它才能拿到有效句柄。
pub fn attach_parent_console() {
    /// ATTACH_PARENT_PROCESS
    const ATTACH_PARENT_PROCESS: u32 = 0xFFFF_FFFF;
    // 失败是正常情况（双击启动没有父控制台），不需要处理。
    // SAFETY: 无参数依赖，不持有任何 Rust 引用；失败只返回 0。
    unsafe {
        AttachConsole(ATTACH_PARENT_PROCESS);
    }
}
