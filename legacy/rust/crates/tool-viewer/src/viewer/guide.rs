//! 首次打开引导：让用户选滚轮怎么用。
//!
//! ## 为什么要有这一屏
//!
//! 滚轮的分工（缩放还是翻页）在设置页里只是**一行开关**。用户不知道有这回事，
//! 就永远不会去拨它——"有功能但没人知道"和"没有这个功能"对用户是一回事。
//! 第一次开查看器就把两种手感并排摆出来，选完即生效，顺手也把
//! "这里能配"告诉了他。
//!
//! ## 只弹一次
//!
//! 选完或者按 Esc 跳过，都写 `viewer_wheel_prompted = true`。
//! 不记的话每次开图都弹，比不弹更烦；而"问过一次就不再问"是这个弹层的
//! 全部意义——它不该变成每次都要点掉的干扰。
//!
//! ## 模态
//!
//! 遮罩吃掉左键按下，点击不会穿到画布上去（穿过去就是一次拖动或双击切档，
//! 用户只是想点一下选项，结果图被拽歪了）。

use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_ui::primitives::{badge, overlay, panel, panel_size, Tone};
use vlite_ui::Palette;

use super::Viewer;

/// 面板最大宽度。
const PANEL_MAX_W: f32 = 480.;
/// 面板最小宽度：再窄两条说明会折成三行，反而更难读。
const PANEL_MIN_W: f32 = 320.;

impl Viewer {
    /// 引导面板。关闭时什么都不画。
    pub(crate) fn render_guide(&self, p: &Palette, cx: &mut Context<Self>) -> AnyElement {
        if !self.wheel_guide_open {
            // 不占位的空节点：0×0 的绝对定位元素会被 R2 规则误判
            return div().hidden().into_any_element();
        }

        let (panel_w, _) = panel_size(self.view.viewport, PANEL_MIN_W, PANEL_MAX_W);
        let current = self.ctrl_wheel_zoom;

        overlay(p)
            // 模态：吃掉按下事件，别让点击穿到画布上开始拖动 / 双击切档
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|_, _, _, cx| cx.stop_propagation()),
            )
            .child(vlite_ui::motion::fade_slide_in(
                "viewer-guide-panel",
                panel(p, panel_w)
                    .child(
                        div()
                            .text_base()
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(p.text)
                            .child("滚轮怎么用？"),
                    )
                    .child(div().text_xs().text_color(p.text_muted).child(
                        "滚轮同一时刻只能干一件事，选一个顺手的。\
                             以后可以在「设置 → 图片查看器」里改。",
                    ))
                    .child(self.guide_option(
                        p,
                        true,
                        "Ctrl + 滚轮缩放",
                        "滚轮翻页。看图的常规手感。",
                        current,
                        cx,
                    ))
                    .child(self.guide_option(
                        p,
                        false,
                        "滚轮直接缩放",
                        "Ctrl + 滚轮翻页。习惯一路滚过去看下一张的人用。",
                        current,
                        cx,
                    ))
                    .child(
                        div()
                            .text_xs()
                            .text_color(p.text_muted)
                            .child("按 Esc 跳过，保持当前设置；再按一次关闭窗口。"),
                    ),
                vlite_ui::motion::BASE,
            ))
            .into_any_element()
    }

    /// 一个可点的选项。`chosen` 时标"当前"并加深描边。
    ///
    /// 返回 `impl IntoElement` 而不是 `Div`：`.id()` 之后类型变成 `Stateful<Div>`。
    fn guide_option(
        &self,
        p: &Palette,
        ctrl: bool,
        title: &'static str,
        note: &'static str,
        chosen: bool,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        // 悬停色先拷出来：`hover` 的回调要求 'static，闭包里不能再借 `&Palette`
        let hover_bg = p.surface_alt;
        let is_chosen = chosen == ctrl;

        div()
            // `on_click` 挂在 StatefulInteractiveElement 上，必须先给 id
            .id(("wheel-guide-option", usize::from(ctrl)))
            .px_4()
            .py_3()
            .rounded(p.radius_control)
            .border_1()
            .border_color(if is_chosen { p.primary } else { p.border })
            .bg(p.bg)
            .cursor_pointer()
            .hover(move |s| s.bg(hover_bg))
            .flex()
            .flex_col()
            .gap_1()
            .on_click(cx.listener(move |this, _, _, cx| this.choose_wheel_mode(ctrl, cx)))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(
                        div()
                            .text_sm()
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(p.text)
                            .child(title),
                    )
                    .when(is_chosen, |this| {
                        this.child(badge(p, "当前", Tone::Neutral))
                    }),
            )
            .child(div().text_xs().text_color(p.text_muted).child(note))
    }

    /// 选定一种滚轮分工：立刻生效，写盘，关掉引导。
    pub(crate) fn choose_wheel_mode(&mut self, ctrl: bool, cx: &mut Context<Self>) {
        self.ctrl_wheel_zoom = ctrl;
        self.wheel_guide_open = false;
        self.persist_wheel_choice(ctrl);
        cx.notify();
    }

    /// 跳过引导：保持当前设置，只是不再问。
    pub(crate) fn dismiss_wheel_guide(&mut self, cx: &mut Context<Self>) {
        self.wheel_guide_open = false;
        self.persist_wheel_choice(self.ctrl_wheel_zoom);
        cx.notify();
    }

    /// 把"选了什么"和"已经问过"一起写盘。
    ///
    /// 这里写 `viewer_ctrl_wheel_zoom` 是正当的：用户刚刚亲手点的。
    /// 和 `save_prefs` 那种顺手回写不一样——那种会拿过期副本覆盖设置页的改动。
    fn persist_wheel_choice(&self, ctrl: bool) {
        let mut config = vlite_core::config::Config::load();
        crate::prefs::update(&mut config, |p| {
            p.ctrl_wheel_zoom = ctrl;
            p.wheel_prompted = true;
        });
        // 后台落盘：失败只进日志（一次性偏好，不值得为它等 fsync）
        vlite_core::config::save_detached(config);
    }
}
