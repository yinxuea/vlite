//! 系统光标：拖动平移期间换成"四向移动"，全屏空闲时可整体隐藏。
//!
//! 隐藏走 [`set_hidden`]，只在状态翻转时调 `ShowCursor`，避免显示计数失衡。
//!
//! ## 为什么不用 GPUI 的 `cursor_grab()` / `cursor_grabbing()`
//!
//! 两处断点，都在同一条链路上：
//!
//! 1. **映射丢了**。`gpui-fast-windows` 的 `load_cursor` 只认 IBeam / Crosshair /
//!    PointingHand / 各种 Resize / No，`OpenHand` 与 `ClosedHand` 落进兜底分支，
//!    一律变成 `IDC_ARROW`。写 `.cursor_grab()` 在视觉上等于 `.cursor_default()`。
//! 2. **换不动**。鼠标按下时平台会 `SetCapture`，捕获期间 Windows 不再发
//!    `WM_SETCURSOR`；而 GPUI 收到"光标样式变了"只更新缓存，只有"有光标 ↔
//!    无光标"翻转时才真的调 `SetCursor`。所以样式从箭头换成别的，一个字都不会生效。
//!
//! 于是这里直接调 `SetCursor`。捕获期间没有 `WM_SETCURSOR` 来覆盖它；
//! 松手时 `ReleaseCapture` 会让系统重新发 `WM_SETCURSOR`，GPUI 的悬停样式
//! 自动接回来。**这就是本模块只提供"设置"、不提供"恢复"的原因**——
//! 自己记一份状态再还原，反而会和 GPUI 抢着设光标，谁最后写谁生效，结果不确定。
//!
//! 悬停（没按住）时的光标改不了：那时 `WM_SETCURSOR` 每次都来，GPUI 会立刻
//! 把箭头设回去。所以"能拖"的提示只能靠拖动本身的手感，不能靠悬停光标。

use std::ffi::c_void;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::OnceLock;

#[link(name = "user32")]
unsafe extern "system" {
    fn LoadCursorW(instance: *mut c_void, name: *const u16) -> *mut c_void;
    fn SetCursor(cursor: *mut c_void) -> *mut c_void;
    fn ShowCursor(show: i32) -> i32;
}

/// `IDC_SIZEALL`：四向箭头，Windows 上"抓住并移动"的通用光标。
///
/// 系统没有"握拳手"光标；`IDC_HAND` 是带食指的链接手，拿来表示平移会误导
/// （用户会以为要点开什么）。四向箭头是各家看图软件拖动画面的通行选择。
const IDC_SIZEALL: usize = 32646;

/// 加载一次并缓存 `IDC_SIZEALL` 的句柄。
///
/// 缓存的是 `usize` 而不是裸指针：`OnceLock` 里的类型要 `Send + Sync`，
/// 裸指针两个都不是。句柄本身是系统共享资源，进程退出前一直有效。
fn size_all() -> *mut c_void {
    static CURSOR: OnceLock<usize> = OnceLock::new();
    let cached = *CURSOR.get_or_init(|| {
        // SAFETY: `IDC_SIZEALL` 是 MAKEINTRESOURCE 形式的系统资源 id，
        // 这个"指针"只被 `LoadCursorW` 当作数值比较，不会被解引用。
        let handle = unsafe { LoadCursorW(std::ptr::null_mut(), IDC_SIZEALL as *const u16) };
        handle as usize
    });
    cached as *mut c_void
}

/// 显示"移动"光标。
///
/// 拖动平移的每一帧都调一次：`SetCursor` 很便宜，而捕获期间没有任何东西会
/// 覆盖它，重复调用是幂等的。句柄取不到时静默返回——光标不变不影响拖动本身，
/// 为此中断拖动反而更糟。
pub fn move_cursor() {
    let cursor = size_all();
    if cursor.is_null() {
        return;
    }
    // SAFETY: 句柄来自 `LoadCursorW`，是系统共享资源，调用期间始终有效。
    unsafe {
        SetCursor(cursor);
    }
}

/// 全屏空闲时藏光标，任何活动时还回来。
///
/// **只在状态翻转时调用 `ShowCursor`**：它是按线程的**显示计数**，每多调一次
/// TRUE 就多需要一次 FALSE 才重新显示；重复调用 FALSE 会把计数越挖越深，
/// 之后无论怎么还都显示不出来。用原子量记住当前状态，重复调用直接返回。
///
/// 计数是整个线程共享的（GPUI 自己从不调 `ShowCursor`，不会和我们抢），
/// 所以它只适合"本进程同时只有一个窗口持有隐藏权"——当前只有视频播放器用。
/// 窗口失焦 / 退全屏 / 关窗时必须用 `set_hidden(false)` 还回来。
pub fn set_hidden(hidden: bool) {
    static HIDDEN: AtomicBool = AtomicBool::new(false);
    if HIDDEN.swap(hidden, Ordering::Relaxed) == hidden {
        return;
    }
    // SAFETY: 只操作本线程的显示计数，没有指针参数，不会越界。
    unsafe {
        // BOOL 是 i32：TRUE 显示、FALSE 隐藏
        ShowCursor(i32::from(!hidden));
    }
}
