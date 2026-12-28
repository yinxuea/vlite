//! 画布左右两侧的翻页箭头：鼠标进入图片区域就浮现，点击切换上一张/下一张。
//!
//! 只用鼠标就能翻图，不必先想起快捷键；底栏那对小箭头（`‹ ›`）仍在，
//! 这里给的是"大目标、贴着图片边缘"的快捷方式。
//!
//! 显隐由画布的 hover 统一驱动（`Viewer::canvas_hovered`），两个箭头一起
//! 淡入淡出；按钮自身不抢 hover，鼠标移到按钮上时不会让另一个消失。
//!
//! ## 为什么不挂 `on_click`
//!
//! 画布自己有一整套左键拖动 + 双击切档的状态机。箭头若是普通 `on_click`，
//! 它底下的 `mouse_down` 会冒泡去启动拖动，双击还会触发切档。所以这里在
//! `mouse_down` 的**冒泡阶段**就 `stop_propagation`，并在同一处翻页——
//! 一次点击只做一件事。

use gpui_kit::assets::IconName;
use gpui_kit::component::{Icon, Sizable as _};
use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_ui::Palette;

use super::menu::MenuAction;
use super::Viewer;

/// 圆形按钮边长（逻辑像素）。够大好点，又不至于盖住图片主体。
const EDGE: f32 = 44.;
/// 距画布左右边缘的间距。
const MARGIN: f32 = 16.;
/// hover 时底色的不透明度（不碰 `Palette`，只调 alpha）。
const HOT_ALPHA: f32 = 0.85;

impl Viewer {
    /// 左右翻页箭头。`files` 不足两张时不渲染——没有可翻的目标。
    ///
    /// 铺满画布的一层 flex，左右各放一个箭头、垂直居中。这层容器本身不挂
    /// 任何鼠标事件，不会拦住画布的拖动；只有两个圆形按钮接收点击。
    pub(crate) fn render_nav_arrows(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        if self.files.len() < 2 {
            return div().into_any_element();
        }
        // 鼠标在画布内就显示两个箭头；离开画布一起淡出。
        let visible = self.canvas_hovered;
        div()
            .absolute()
            .left(px(0.))
            .right(px(0.))
            .top(px(0.))
            .bottom(px(0.))
            .flex()
            .items_center()
            .justify_between()
            .px(px(MARGIN))
            .child(self.nav_arrow(p, true, visible, window, cx))
            .child(self.nav_arrow(p, false, visible, window, cx))
            .into_any_element()
    }

    /// 单侧箭头。左（prev）在前、右（next）在后，由容器的 `justify_between` 分到两端。
    fn nav_arrow(
        &self,
        p: &Palette,
        prev: bool,
        hovered: bool,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let id = if prev { "nav-prev" } else { "nav-next" };
        // 图标和底色一起淡入：不 hover 时整个按钮（含箭头）完全隐形，
        // 否则只剩一个孤零零的 chevron 挂在画布上。
        let (bg, ink) = arrow_tones(id, p, hovered, window, cx);
        let action = if prev {
            MenuAction::Prev
        } else {
            MenuAction::Next
        };
        div()
            .id(id)
            .flex_shrink_0()
            .w(px(EDGE))
            .h(px(EDGE))
            .flex()
            .items_center()
            .justify_center()
            .rounded_full()
            .border_1()
            .border_color(p.border.alpha(if hovered { 1. } else { 0. }))
            .bg(bg)
            .cursor_pointer()
            .child(
                Icon::new(if prev {
                    IconName::ChevronLeft
                } else {
                    IconName::ChevronRight
                })
                .with_size(px(24.))
                .text_color(ink),
            )
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(move |this, _, window, cx| {
                    // 吞掉这次 mouse_down，别让画布当成拖动/双击起点。
                    cx.stop_propagation();
                    this.on_menu_action(action, window, cx);
                }),
            )
    }
}

/// 底色与图标色一起做淡入过渡，返回 `(底色, 图标色)`。
fn arrow_tones(
    id: &'static str,
    p: &Palette,
    hovered: bool,
    window: &mut Window,
    cx: &mut Context<Viewer>,
) -> (Hsla, Hsla) {
    let bg = vlite_ui::motion::hover_bg(
        id,
        hovered,
        p.surface.alpha(0.),
        p.surface.alpha(HOT_ALPHA),
        window,
        cx,
    );
    let ink = vlite_ui::motion::hover_bg(
        format!("nav-ink-{id}"),
        hovered,
        p.text.alpha(0.),
        p.text,
        window,
        cx,
    );
    (bg, ink)
}
