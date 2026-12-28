//! COM 线程模型：给需要 OLE 的 Win32 调用套一层 STA 初始化。
//!
//! 顺带收拢 shell 的 **PIDL 所有权**（[`pidl_from_path`] / [`free_pidl`]）：
//! 这类指针只能由 shell 分配、只能由 `CoTaskMemFree` 归还，散在多个模块里
//! 各写一份既容易漏释放，也会因为签名不一致而编译失败。
//!
//! `SHBrowseForFolderW`（带 `BIF_NEWDIALOGSTYLE`）、`SHOpenWithDialog` 都要求
//! 调用线程是 STA，否则表现为"函数返回失败、对话框不出现"——这类失败
//! 没有任何视觉线索，只能在代码里保证线程模型正确。
//!
//! 所以启动时会用 [`apartment`] 把当前线程的套间模型写进日志：
//! `0x80010106`（`RPC_E_CHANGED_MODE`）意味着线程早就是 MTA，
//! 属性页、打印这类进程内 shell 扩展**会静默不弹**。
//!
//! ## 为什么必须配对判断
//!
//! `CoInitializeEx` 返回 `S_FALSE`（值为 1）表示**本线程已经初始化过**。
//! 这时再调 `CoUninitialize` 会把别的代码的引用计数减掉，
//! 在一个线程可能被复用的执行器里，那是真正的随机崩溃。

use std::ffi::c_void;

/// `COINIT_APARTMENTTHREADED`：单线程套间，shell 对话框要的就是它。
const COINIT_APARTMENTTHREADED: u32 = 0x2;

#[link(name = "ole32")]
unsafe extern "system" {
    fn CoInitializeEx(reserved: *mut c_void, model: u32) -> i32;
    fn CoUninitialize();
    fn CoTaskMemFree(mem: *mut c_void);
}

#[link(name = "shell32")]
unsafe extern "system" {
    fn SHParseDisplayName(
        name: *const u16,
        bind_ctx: *mut c_void,
        pidl: *mut *mut c_void,
        attributes_in: u32,
        attributes_out: *mut u32,
    ) -> i32;
}

/// 在 STA 线程模型下跑一段可能用到 OLE 的代码。
///
/// 只初始化本线程一次；已经初始化过就原样执行，不碰引用计数。
pub(crate) fn with_ole<T>(run: impl FnOnce() -> T) -> T {
    // SAFETY: 空指针是 CoInitializeEx 的合法参数。
    let hr = unsafe { CoInitializeEx(std::ptr::null_mut(), COINIT_APARTMENTTHREADED) };
    // 记下这个返回值：`RPC_E_CHANGED_MODE`（负值）意味着本线程已经是 MTA，
    // shell 扩展会静默不弹——那正是"点了没反应"的典型现场，事后必须能查到。
    vlite_core::log::info(format!("COM 套间 hr={hr:#010x}"));
    // S_OK(0) 表示本次由我们初始化；S_FALSE(1) 表示之前就有了，不该由我们反初始化。
    let owned = hr == 0;
    let result = run();
    if owned {
        // SAFETY: 与上面的成功调用一一配对。
        unsafe { CoUninitialize() };
    }
    result
}

/// 探测**当前线程**的 COM 套间模型，返回 `CoInitializeEx` 的 HRESULT。
///
/// 只探测不改状态：若这次由我们初始化成功，立刻 `CoUninitialize` 把引用计数还原。
///
/// 三个取值就是三种命运：
/// - `0x00000000`（S_OK）：线程本来没初始化，我们要的 STA 成立；
/// - `0x00000001`（S_FALSE）：已经是 STA，shell 扩展能正常弹；
/// - `0x80010106`（`RPC_E_CHANGED_MODE`）：线程早就是 MTA 了，属性页/打印
///   这类进程内 shell 扩展**会静默不弹**——这是"点了没反应"最硬的一个证据。
///
/// 所以它在启动时打一行进日志：出问题时不必猜，直接看是哪种。
pub fn apartment() -> i32 {
    // SAFETY: 空指针是 CoInitializeEx 的合法参数。
    let hr = unsafe { CoInitializeEx(std::ptr::null_mut(), COINIT_APARTMENTTHREADED) };
    if hr >= 0 {
        // SAFETY: 与上面成功的初始化一一配对，引用计数还原。
        unsafe { CoUninitialize() };
    }
    hr
}

/// 把一个**以 0 结尾的 UTF-16 路径**转成 shell 的 item id list（PIDL）。
///
/// 失败（路径不存在、格式不认识）返回空指针。调用方拿到非空指针后
/// 必须用 [`free_pidl`] 归还——PIDL 是 shell 用 `CoTaskMemAlloc` 分配的，
/// 交给 Rust 的分配器会直接崩。
///
/// 这两个函数收在这里而不是各模块自己声明：`SHParseDisplayName` 曾同时在
/// `dialog` 和 `shell` 里各写一份，签名不一致时编译直接失败（E0428 那种）
/// ——同一个系统函数只该有一个声明。
pub(crate) fn pidl_from_path(name: &[u16]) -> *mut c_void {
    let mut pidl: *mut c_void = std::ptr::null_mut();
    // SAFETY: name 以 0 结尾（调用方约定）；pidl 由 shell 分配，失败时保持空。
    let hr = unsafe {
        SHParseDisplayName(
            name.as_ptr(),
            std::ptr::null_mut(),
            &mut pidl,
            0,
            std::ptr::null_mut(),
        )
    };
    if hr < 0 {
        return std::ptr::null_mut();
    }
    pidl
}

/// 归还 [`pidl_from_path`] 或 `SHBrowseForFolderW` 返回的 PIDL。
///
/// 空指针是合法输入（`CoTaskMemFree` 自己会忽略），
/// 调用方不必到处写 `if !pidl.is_null()`。
pub(crate) fn free_pidl(pidl: *mut c_void) {
    // SAFETY: 约定只传 shell 分配的指针或空指针。
    unsafe { CoTaskMemFree(pidl) };
}

#[cfg(test)]
mod tests {
    use super::with_ole;

    /// 嵌套调用不能崩：内层拿到 S_FALSE 时不反初始化。
    #[test]
    fn nested_calls_do_not_unbalance_ole() {
        let value = with_ole(|| with_ole(|| 42));
        assert_eq!(value, 42);
    }
}
