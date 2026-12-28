//! 主窗口单实例。
//!
//! 只约束**主窗口**：带图片路径启动不受限——每个查看器窗口一个进程是设计，
//! 多开级联依赖它。第二个主窗口启动时把第一个拉到前台，然后自行退出。

use windows::core::w;
use windows::Win32::Foundation::{CloseHandle, GetLastError, ERROR_ALREADY_EXISTS};
use windows::Win32::System::Threading::CreateMutexW;

/// 尝试成为唯一的主窗口实例。成功（或互斥体建不出来）返回 true。
pub fn acquire_main() -> bool {
    // 句柄要活到进程结束：单实例靠它维持。存成 usize 避开 HANDLE 的 Send 限制。
    static KEEP: std::sync::OnceLock<usize> = std::sync::OnceLock::new();
    // SAFETY: CreateMutexW 只创建命名内核对象，不涉及内存安全。
    unsafe {
        let Ok(handle) = CreateMutexW(None, true, w!("Local\\VLite.MainWindow")) else {
            // 建不出互斥体（极少）：宁可多开，也别让应用整个打不开
            return true;
        };
        if GetLastError() == ERROR_ALREADY_EXISTS {
            let _ = CloseHandle(handle);
            return false;
        }
        let _ = KEEP.set(handle.0 as usize);
        true
    }
}

/// 把已在运行的主窗口拉到前台。找不到返回 false。
pub fn activate_main() -> bool {
    use windows::core::BOOL;
    use windows::Win32::Foundation::{HWND, LPARAM};
    use windows::Win32::UI::WindowsAndMessaging::{
        EnumWindows, GetWindowTextW, IsWindowVisible, SetForegroundWindow, ShowWindow, SW_RESTORE,
    };

    unsafe extern "system" fn find_vlite(hwnd: HWND, lparam: LPARAM) -> BOOL {
        // SAFETY: lparam 指向调用栈上的 found，枚举在本次调用内完成。
        let found = unsafe { &mut *(lparam.0 as *mut Option<HWND>) };
        if !unsafe { IsWindowVisible(hwnd) }.as_bool() {
            return BOOL(1);
        }
        let mut buf = [0u16; 32];
        // SAFETY: 缓冲区由本栈帧持有，长度如实传入。
        let len = unsafe { GetWindowTextW(hwnd, &mut buf) };
        let title = String::from_utf16_lossy(&buf[..len.max(0) as usize]);
        // 主窗口标题固定是 "VLite"（查看器标题是文件名，不会撞上）
        if title == "VLite" {
            *found = Some(hwnd);
            return BOOL(0); // FALSE：停止枚举
        }
        BOOL(1)
    }

    let mut found: Option<HWND> = None;
    // SAFETY: 回调只在本次调用内使用，lparam 指向栈上的 found。
    unsafe {
        let _ = EnumWindows(Some(find_vlite), LPARAM(&mut found as *mut _ as isize));
        if let Some(hwnd) = found {
            let _ = ShowWindow(hwnd, SW_RESTORE);
            let _ = SetForegroundWindow(hwnd);
            return true;
        }
    }
    false
}
