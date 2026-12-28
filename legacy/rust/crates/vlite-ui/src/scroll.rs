//! 垂直滚动容器原语：把「受限视口 + 可见滚动条」的正确结构集中在唯一一处。
//!
//! 底层 GPUI 的 `overflow_y_scroll()` 只滚动、不画条；要看得见条必须挂
//! component 的滚动条层。而滚动条 overlay 是 `absolute().inset_0()`，它必须
//! 挂在带 `relative` 的父级 frame 上，且 frame 自身要 `overflow_hidden`——
//! 否则它作为 flex item 时按内容高度撑开、不会收缩成受限视口，`overflow_y_scroll`
//! 没有可滚范围（表现就是「滚不动」）。内容侧要 `flex_none().min_h_full()`，
//! 短内容填满视口、长内容才撑开产生滚动。
//!
//! 这套结构对照 `gpui-component` 的 `Scrollable::render` 复刻；唯一差别是本原语
//! 接受调用方的外部 [`ScrollHandle`]，让查看器能用键盘改 offset 滚信息/帮助面板。
//! 任何地方都不要再手写这套结构（见 `audit.py` R15 与 AGENTS.md 踩坑记录）。

use gpui_kit::component::scroll::ScrollableElement as _;
use gpui_kit::prelude::*;
use gpui_kit::{div, Div, ElementId, ScrollHandle};

/// 把 `content` 装进一个垂直可滚、且滚动条常显的容器。
///
/// - `frame`：外层容器，尺寸/位置/边框/背景由调用方配置（如 `flex_1().min_h(0)`
///   或 `w(px(360.)).max_h(px(480.))`）；本函数负责补上滚动所需的结构样式。
/// - `id`：滚动区元素 id，切页/重开面板时要重置滚动位置就复用同一个 handle。
/// - `handle`：外部滚动句柄，滚轮、键盘滚动与滚动条共用同一份状态。
/// - `content`：实际内容；不要自带 `max_h`（会限制内容撑开），高度上限放 `frame`。
pub fn scrollable_y(
    frame: Div,
    id: impl Into<ElementId>,
    handle: &ScrollHandle,
    content: Div,
) -> impl IntoElement {
    frame
        // overflow_hidden 是关键：让 frame 这个 flex item 按可用高度收缩，
        // 而不是被内容撑开；少了它内部 overflow_y_scroll 就没有可滚范围。
        .relative()
        .flex()
        .flex_col()
        .overflow_hidden()
        .child(
            div()
                .id(id)
                .size_full()
                .flex()
                .flex_col()
                .overflow_y_scroll()
                .track_scroll(handle)
                .child(content.flex_none().min_h_full()),
        )
        // 滚动条挂 frame（relative + inset_0 才定位到视口），overlay 不占布局。
        .vertical_scrollbar(handle)
}

#[cfg(test)]
mod tests {
    use super::*;
    use gpui_kit::{px, Context, Window};

    struct ScrollCase {
        handle: ScrollHandle,
    }

    impl gpui_kit::Render for ScrollCase {
        fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
            // 视口固定 200 高，内容 600 高：只有视口真被 clamp，才滚得动。
            scrollable_y(
                div().w(px(200.)).h(px(200.)),
                "case",
                &self.handle,
                div().w_full().h(px(600.)),
            )
        }
    }

    fn draw(cx: &mut gpui_kit::VisualTestContext) {
        cx.run_until_parked();
        cx.update(|window, cx| {
            _ = window.draw(cx);
        });
    }

    #[gpui_kit::test]
    fn scrollable_y_clamps_viewport_and_scrolls(cx: &mut gpui_kit::TestAppContext) {
        let handle = ScrollHandle::new();
        let check = handle.clone();
        let (_, cx) = cx.add_window_view(|_, _| ScrollCase { handle });
        draw(cx);

        cx.update(|_, _| {
            // 内容 600 − 视口 200 = 400：max_offset 为正证明视口被 clamp。
            assert!(
                check.max_offset().y > px(0.),
                "视口未被限制，max_offset.y={:?}",
                check.max_offset().y
            );
        });

        // 真实滚轮事件：offset 必须跟着变，否则就是"滚不动"。
        // GPUI 语义：内容向下滚，offset.y 变负（位移方向相反）。
        cx.simulate_event(gpui_kit::ScrollEvent {
            position: gpui_kit::point(px(100.), px(100.)),
            delta: gpui_kit::ScrollDelta::Pixels(gpui_kit::point(px(0.), px(-120.))),
            ..Default::default()
        });
        draw(cx);
        cx.update(|_, _| {
            assert!(
                check.offset().y < px(0.),
                "发滚轮后 offset 没变，滚动失效：offset.y={:?}",
                check.offset().y
            );
        });
    }
}
