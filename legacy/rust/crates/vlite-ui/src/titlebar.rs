//! 自绘标题栏
//!
//! 去掉系统标题栏，窗口顶部由本项目绘制：左侧品牌标识 + 拖拽区，右侧最小化/最大化/关闭。
//!
//! 三个控件不写 `on_click`：`window_control_area` 会把区域映射到 Windows 的
//! `HTCAPTION / HTMINBUTTON / HTMAXBUTTON / HTCLOSE`，点击由系统命中测试处理。
//! 图标只负责外观，尺寸固定 14px。
//!
//! 窗口参数必须配 `appears_transparent: true`，否则系统仍会画自己的标题栏
//! （见 `main.rs::window_options`）。

use gpui_kit::assets::IconName;
use gpui_kit::component::{Icon, Sizable as _};
use gpui_kit::prelude::*;
use gpui_kit::*;

use super::tokens::Palette;

/// 标题栏高度，与内容区顶栏同高，避免窗口顶部出现两种高度带
pub const HEIGHT: f32 = 40.;

/// 窗口控件单个按钮宽度（Windows 标准 46px 命中区）
const CONTROL_WIDTH: f32 = 46.;

/// 图标边长
const ICON_SIZE: f32 = 14.;

/// 品牌标识边长
const MARK_SIZE: f32 = 22.;

/// 绘制窗口标题栏。
///
/// `title` 由调用方决定：主窗口用应用名，查看器用文件名。
/// 主窗口会额外显示"工具底座"副标；查看器里标题是文件名，只显示品牌标识 + 文件名。
pub fn app_titlebar(
    p: &Palette,
    title: impl Into<SharedString>,
    window: &Window,
) -> impl IntoElement {
    let title = title.into();
    let is_app = title.as_ref() == "VLite";
    let maximized = window.is_maximized();
    // 不可缩放的窗口里 Windows 没有 WS_MAXIMIZEBOX，最大化按钮点了也只会变成"拖动"，
    // 所以干脆不画——留一个无效按钮比没有按钮更糟。
    let resizable = window.is_resizable();

    div()
        .h(px(HEIGHT))
        .flex_shrink_0()
        .flex()
        .items_center()
        .bg(p.sidebar)
        .border_b_1()
        .border_color(p.border)
        // 左侧：整块可拖拽 + 可双击最大化（由 HTCAPTION 提供）。
        .child(title_area(p, title, is_app))
        .child(control(p, WindowControlArea::Min, IconName::Minus, false))
        .when(resizable, |this| {
            this.child(control(
                p,
                WindowControlArea::Max,
                if maximized {
                    IconName::Copy
                } else {
                    IconName::Square
                },
                false,
            ))
        })
        .child(control(p, WindowControlArea::Close, IconName::Close, true))
}

/// 左侧可拖拽区：品牌标识 + 标题（主窗口带"工具底座"副标）。
///
/// 必须允许收缩（`min_w(0)`）并让标题自己省略：文件名可以很长，
/// 不设这两条它会把右侧的窗口控件挤出可视区——控件被挤走 = 关不掉窗口。
fn title_area(p: &Palette, title: SharedString, is_app: bool) -> impl IntoElement {
    div()
        .flex_1()
        .min_w(px(0.))
        .h_full()
        .flex()
        .items_center()
        .gap_2()
        .pl_4()
        .pr_2()
        .window_control_area(WindowControlArea::Drag)
        .child(brand_mark(p))
        .child(
            div()
                .min_w(px(0.))
                .truncate()
                .text_sm()
                .font_weight(FontWeight::MEDIUM)
                .text_color(p.text)
                .child(title),
        )
        .when(is_app, |this| {
            this.child(
                div()
                    .flex_shrink_0()
                    .text_xs()
                    .text_color(p.text_muted)
                    .child("工具底座"),
            )
        })
}

/// 品牌标识：品牌色圆角方块 + 白色 V。
///
/// 用文字而不是额外图标：V 是品牌首字母，且不依赖图标资源表。
fn brand_mark(p: &Palette) -> impl IntoElement {
    div()
        .w(px(MARK_SIZE))
        .h(px(MARK_SIZE))
        .flex_shrink_0()
        .rounded(p.radius_control)
        .bg(p.brand)
        .flex()
        .items_center()
        .justify_center()
        .text_xs()
        .font_weight(FontWeight::MEDIUM)
        .text_color(p.brand_text)
        .child("V")
}

/// 单个窗口控件。
///
/// `is_close` 决定悬停底色：关闭用危险色，其余用中性交互色。
fn control(
    p: &Palette,
    area: WindowControlArea,
    icon: IconName,
    is_close: bool,
) -> impl IntoElement {
    let hover_bg = if is_close { p.danger } else { p.accent };
    div()
        .id(("win-ctl", is_close as usize))
        .w(px(CONTROL_WIDTH))
        .h_full()
        .flex()
        .items_center()
        .justify_center()
        .cursor_pointer()
        .window_control_area(area)
        .hover(move |s| s.bg(hover_bg))
        .child(
            Icon::new(icon)
                .with_size(px(ICON_SIZE))
                .text_color(p.text_muted),
        )
}
