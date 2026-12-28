//! 宿主与工具共用的窗口创建参数。
//!
//! VLite 的所有窗口都自绘标题栏：Windows 下必须把
//! `appears_transparent` 设为 `true` 才会隐藏系统标题栏，否则界面上会出现两条标题栏。
//! 这个开关曾经分别写在主窗口和图片查看器里，漏掉一处就会出现"一个窗口正常、
//! 另一个窗口顶着系统条"的返工；现在只在这里写一次。
//!
//! 本模块只负责 GPUI 的窗口参数，不认识 `Config`、工具 id 或几何偏好：
//! 在哪个显示器、什么位置、多大尺寸由调用方算好后传进来。

use gpui_kit::{
    px, size, DisplayId, SharedString, TitlebarOptions, Window, WindowBounds, WindowOptions,
};

/// 组装一个 VLite 窗口的参数。
///
/// - `title` 仍写进系统标题：任务栏与 Alt-Tab 用它，自绘标题栏只是视觉层。
/// - `resizable` 关掉时 Windows 会去掉 `WS_THICKFRAME | WS_MAXIMIZEBOX`，
///   所以自绘标题栏也不能画最大化按钮。
/// - `display_id` 必须显式给出；为空时 GPUI 会按主屏建窗并用主屏缩放校验 bounds，
///   多显示器下算好的坐标会被悄悄丢弃。
/// - `min_size` 是客户区最小尺寸。可缩放的窗口**必须给**：没有下限时用户能把
///   窗口拖到只剩标题栏，工具自己的底栏被挤成一条缝，看上去像界面坏了。
pub fn options(
    title: impl Into<SharedString>,
    bounds: WindowBounds,
    resizable: bool,
    display_id: Option<DisplayId>,
    min_size: Option<(f32, f32)>,
) -> WindowOptions {
    WindowOptions {
        titlebar: Some(TitlebarOptions {
            title: Some(title.into()),
            appears_transparent: true,
            traffic_light_position: None,
        }),
        window_bounds: Some(bounds),
        display_id,
        is_resizable: resizable,
        window_min_size: min_size.map(|(w, h)| size(px(w), px(h))),
        focus: true,
        show: true,
        ..WindowOptions::default()
    }
}

/// 客户区尺寸（逻辑像素）。
///
/// 布局、菜单定位、缩略图条都要用它。虽然只是两行，但在三个文件里各写一遍时，
/// 很容易有一处拿成 `window_bounds()` 的外框尺寸，导致浮层定位差一条标题栏。
pub fn client_size(window: &Window) -> (f32, f32) {
    let size = window.bounds().size;
    (size.width.as_f32(), size.height.as_f32())
}
