//! 跨页面复用的布局原语
//!
//! 只放"多个页面都要用、且形状完全一样"的东西。出现第二次重复再往这里加，
//! 不为单次使用提前抽象。
//!
//! 所有原语都接收 [`Palette`] 而不是 `&App`：调用方在渲染函数开头取一次色，
//! 之后整个 builder 链复用同一份快照，避免反复查主题，也避免借用冲突。

use gpui_kit::assets::IconName;
use gpui_kit::component::{Icon, Sizable as _};
use gpui_kit::prelude::*;
use gpui_kit::{div, px, Div, FontWeight, IntoElement, SharedString};

use super::tokens::Palette;

/// 页面内容容器：纵向排列，区块间距 24(xl)。
pub fn page() -> Div {
    div().flex().flex_col().gap_6()
}

/// 内容卡片：卡片表面 + 1px 描边 + 卡片圆角 + 16(lg) 内边距。
pub fn card(p: &Palette) -> Div {
    div()
        .rounded(p.radius_card)
        .border_1()
        .border_color(p.border)
        .bg(p.surface)
        .p_4()
}

/// 纵向内容卡片：卡片表面 + 纵向排列 + 16 间距。
///
/// 设置页、仪表盘、集成页反复出现 `card(&p).flex().flex_col().gap_4()`，
/// 散在各页时改一处间距就会让几张卡片节奏不一致，收成一个原语。
pub fn card_col(p: &Palette) -> Div {
    card(p).flex().flex_col().gap_4()
}

/// 卡片标题：16 号、字重 500。
pub fn card_title(p: &Palette, text: impl Into<SharedString>) -> Div {
    div()
        .text_base()
        .font_weight(FontWeight::MEDIUM)
        .text_color(p.text)
        .child(text.into())
}

/// 页面主标题：20 号、字重 500。
pub fn page_title(p: &Palette, text: impl Into<SharedString>) -> Div {
    div()
        .text_xl()
        .font_weight(FontWeight::MEDIUM)
        .text_color(p.text)
        .child(text.into())
}

/// 说明文字：14 号、次要色。
pub fn hint(p: &Palette, text: impl Into<SharedString>) -> Div {
    div().text_sm().text_color(p.text_muted).child(text.into())
}

/// 工具图标块：40×40 品牌淡底 + 20 号品牌色线条图标。
///
/// 工具卡片与工具入口页共用，保证两处图标底色与尺寸一致。
/// 品牌淡底让图标从灰白卡片里"跳"出来，同时不抢主按钮的视觉权重。
pub fn tool_icon(p: &Palette, icon: IconName) -> Div {
    icon_tile(p, icon, 40., 20.)
}

/// 自定义尺寸的图标块：`size` 为方块边长，`icon_size` 为图标边长。
pub fn icon_tile(p: &Palette, icon: IconName, size: f32, icon_size: f32) -> Div {
    div()
        .w(px(size))
        .h(px(size))
        .flex_shrink_0()
        .rounded(p.radius_control)
        .bg(p.brand_soft)
        .flex()
        .items_center()
        .justify_center()
        .child(Icon::new(icon).with_size(px(icon_size)).text_color(p.brand))
}

/// 工具入口页的快捷操作卡：图标 + 标题/说明 + 右侧主操作。
///
/// 图片 / 视频这类"打开某类文件"的页面结构完全一样，收成一个原语，
/// 改版时不会出现两张卡间距或字号不一致。
pub fn tool_action_card(
    p: &Palette,
    icon: IconName,
    title: impl Into<SharedString>,
    note: impl Into<SharedString>,
    action: impl IntoElement,
) -> Div {
    card(p)
        .relative()
        .overflow_hidden()
        .p_6()
        .flex()
        .items_center()
        .gap_4()
        // 右上角一团品牌淡色光晕，给入口页一点呼吸感；被 overflow_hidden 裁在卡片内
        .child(
            div()
                .absolute()
                .right(px(-48.))
                .top(px(-72.))
                .w(px(220.))
                .h(px(220.))
                .rounded_full()
                .bg(p.brand_soft),
        )
        .child(icon_tile(p, icon, 48., 24.))
        .child(
            div()
                .flex_1()
                .min_w(px(0.))
                .flex()
                .flex_col()
                .gap_1()
                .child(card_title(p, title))
                .child(hint(p, note)),
        )
        .child(div().flex_shrink_0().child(action))
}

/// 键值行：左侧标签次要色，右侧值主色。
pub fn kv_row(p: &Palette, key: impl Into<SharedString>, value: impl Into<SharedString>) -> Div {
    div()
        .flex()
        .justify_between()
        .items_center()
        .py_2()
        .text_sm()
        .child(div().text_color(p.text_muted).child(key.into()))
        .child(div().text_color(p.text).child(value.into()))
}

/// 水平分隔线（1px，常规描边色）。
pub fn divider(p: &Palette) -> Div {
    div().h(px(1.)).w_full().bg(p.border)
}

/// 状态徽标：状态色淡底 + 圆点 + 文字，胶囊形。
///
/// **状态色必须成对使用**（填充 + 其上的文字），见 `docs/DESIGN.md` 2.4。
/// 圆点让状态在扫视时先被看到，文字再补语义。
pub fn badge(p: &Palette, text: impl Into<SharedString>, tone: Tone) -> Div {
    // 同一色相做"淡底 + 实色文字"，保证状态组内一致且对比可读
    let (fill, ink) = match tone {
        Tone::Success => (p.success.opacity(0.16), p.success),
        Tone::Warning => (p.warning.opacity(0.16), p.warning),
        Tone::Danger => (p.danger.opacity(0.16), p.danger),
        Tone::Neutral => (p.surface_alt, p.text_muted),
    };
    div()
        .self_start()
        .flex()
        .items_center()
        .gap_1()
        .px_2()
        .py_1()
        .rounded_full()
        .bg(fill)
        .text_xs()
        .text_color(ink)
        .child(div().w(px(6.)).h(px(6.)).rounded_full().bg(ink))
        .child(text.into())
}

/// 徽标语义。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Tone {
    Success,
    Warning,
    Danger,
    Neutral,
}

/// 浮层遮罩的不透明度。
///
/// 定成常量而不是各写各的：帮助、信息、首次引导三处曾经分别是 0.85 / 0.85 / 0.88，
/// 同一个角色在用户眼里变成"有时深一点"，而没人会去对比三个文件的数值。
const OVERLAY_OPACITY: f32 = 0.85;

/// 浮层面板与画布边缘的留白。
const PANEL_INSET: f32 = 48.;

/// 浮层面板的高度下限：再矮就没有内容可读了。
const PANEL_MIN_H: f32 = 160.;

/// 浮层遮罩：铺满父容器、半透明、内容居中。
///
/// 只给**居中模态**用（帮助 / 信息 / 首次引导）。菜单是另一种浮层——它跟着光标
/// 定位、还要 `occlude()` 挡住遮罩，别套这个。
///
/// 点空白处要不要关掉、要不要吃掉事件，由调用方在这个 `Div` 上挂 handler：
/// 信息面板点空白即关，首次引导则只 `stop_propagation`（避免误关后再也看不到）。
pub fn overlay(p: &Palette) -> Div {
    div()
        .absolute()
        .size_full()
        .flex()
        .items_center()
        .justify_center()
        .bg(p.bg.opacity(OVERLAY_OPACITY))
}

/// 浮层面板：卡片表面 + 1px 描边 + 卡片圆角 + 24/16 内边距 + 纵向 12 间距。
///
/// 要滚动时在**外面**接 `.id(..).max_h(..).overflow_y_scroll().track_scroll(..)`：
/// `.id()` 会把它变成 `Stateful<Div>`，滚动能力挂在那上面。
pub fn panel(p: &Palette, width: f32) -> Div {
    div()
        .w(px(width))
        .rounded(p.radius_card)
        .border_1()
        .border_color(p.border)
        .bg(p.surface)
        .px_6()
        .py_4()
        .flex()
        .flex_col()
        .gap_3()
}

/// 浮层面板的尺寸：宽度按画布留白后夹进 `[min_w, max_w]`，高度取画布留白后的上限。
///
/// 宽度下限是"再窄就读不下去"，上限是"再宽一行文字就太长"；
/// 高度只给上限，面板自己按内容长。
pub fn panel_size(canvas: (f32, f32), min_w: f32, max_w: f32) -> (f32, f32) {
    (
        (canvas.0 - PANEL_INSET).clamp(min_w, max_w),
        (canvas.1 - PANEL_INSET).max(PANEL_MIN_H),
    )
}

#[cfg(test)]
mod tests {
    // 顶层 `use gpui_kit::*` 的 glob 会把 gpui 的同名 `test` 宏带进来，
    // 这里要的是标准库的内建属性，先遮住。
    use core::prelude::v1::test;

    use super::{panel_size, PANEL_MIN_H};

    /// 宽画布取上限，窄画布取下限，中间按留白算。
    #[test]
    fn panel_width_clamps_between_bounds() {
        assert_eq!(panel_size((1400., 900.), 240., 560.).0, 560.);
        assert_eq!(panel_size((700., 900.), 240., 560.).0, 560.);
        // 700 - 48 = 652，超上限；400 - 48 = 352，落在区间内
        assert_eq!(panel_size((400., 900.), 240., 560.).0, 352.);
        // 200 - 48 = 152，低于下限
        assert_eq!(panel_size((200., 900.), 240., 560.).0, 240.);
    }

    /// 高度只给上限，且不能塌成负数——矮画布里面板仍然可读。
    #[test]
    fn panel_height_never_collapses() {
        assert_eq!(panel_size((900., 600.), 240., 560.).1, 552.);
        assert_eq!(panel_size((900., 100.), 240., 560.).1, PANEL_MIN_H);
        assert_eq!(panel_size((900., 0.), 240., 560.).1, PANEL_MIN_H);
    }
}
