//! 工具入口页：完全由 `ToolDescriptor` 自描述生成。
//!
//! 页内两个 tab：一个是打开工具 + 最近文件，一个是文件关联（原独立集成页）。
//! 文件关联收进工具页后，侧栏不再为它单列一组；tab 属于窗口内临时状态，
//! 由 `ToolTab` 记录，切页默认回入口，深链「管理文件关联」才直达集成 tab。

use gpui_kit::component::button::{Button, ButtonVariants as _};
use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_ui::Palette;
use vlite_ui::motion;
use vlite_ui::primitives::{hint, page, tool_action_card};

use crate::app::{MainWindow, Page, ToolTab, tool_registry};
use crate::tools;

impl MainWindow {
    pub(crate) fn render_tool_page(
        &mut self,
        tool_id: &'static str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let p = Palette::new(&*cx);
        let Some(tool) = tool_registry::find(tool_id) else {
            return page().child(hint(&p, "这个工具在当前构建中未启用。"));
        };
        let tab = self.tool_tab;
        let body = match tab {
            ToolTab::Entry => self
                .render_tool_entry(tool_id, window, cx)
                .into_any_element(),
            ToolTab::Integration => self.render_integration(tool_id, cx).into_any_element(),
        };
        page()
            .child(self.render_tool_tabs(&p, tool.name, tool.integration_name, window, cx))
            // 切 tab 要能看到过渡：动画 id 带 tab，换 tab 即换 key，
            // 入场动画重新播一次。外层页面动画的 key 是 page.index()，
            // 同页内切 tab 它不变，指望不上它。
            .child(motion::fade_in(
                ("tool-tab-body", tab as usize),
                div().child(body),
                motion::BASE,
            ))
    }

    /// 页内 tab 条：紧凑下划线式。选中使用品牌色文字 + 2px 品牌下划线，
    /// 未选中灰字，底部一条淡分割线串起来——比整行分段按钮省一半高度。
    fn render_tool_tabs(
        &self,
        p: &Palette,
        entry_label: &'static str,
        integration_label: &'static str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let mut bar = div()
            .flex()
            .items_end()
            .gap_6()
            .border_b_1()
            .border_color(p.border);
        for (tab, label) in [
            (ToolTab::Entry, entry_label),
            (ToolTab::Integration, integration_label),
        ] {
            let active = self.tool_tab == tab;
            let (ink, underline) = self.tab_colors(p, tab, active, window, cx);
            let hover_ink = p.text;
            bar = bar.child(
                div()
                    .id(("tool-tab", tab as usize))
                    .flex()
                    .flex_col()
                    .items_center()
                    .gap_2()
                    .cursor_pointer()
                    .text_sm()
                    .text_color(ink)
                    .when(active, |this| this.font_weight(FontWeight::MEDIUM))
                    .when(!active, move |this| {
                        this.hover(move |s| s.text_color(hover_ink))
                    })
                    .on_click(cx.listener(move |this, _, _, cx| this.set_tool_tab(tab, cx)))
                    .child(label)
                    .child(div().w_full().h(px(2.)).rounded_full().bg(underline)),
            );
        }
        bar
    }

    /// tab 文字色与下划线色，都走 transition 从当前值平滑过渡，不瞬间跳色。
    /// 未选中的下划线用页面底色隐身但照样占位，切换时是"长出来"而非闪现。
    fn tab_colors(
        &self,
        p: &Palette,
        tab: ToolTab,
        active: bool,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> (Hsla, Hsla) {
        let idx = tab as usize;
        (
            motion::hover_bg(
                format!("tool-tab-ink-{idx}"),
                active,
                p.text_muted,
                p.brand,
                window,
                cx,
            ),
            motion::hover_bg(
                format!("tool-tab-line-{idx}"),
                active,
                p.bg,
                p.brand,
                window,
                cx,
            ),
        )
    }

    /// 入口 tab：工具自描述卡片 + 最近文件。
    fn render_tool_entry(
        &mut self,
        tool_id: &'static str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let p = Palette::new(&*cx);
        let Some(tool) = tool_registry::find(tool_id) else {
            return hint(&p, "这个工具在当前构建中未启用。");
        };
        div()
            .flex()
            .flex_col()
            .gap_6()
            .child(tool_action_card(
                &p,
                tools::icon_name(tool.icon),
                tool.name,
                tool.page.intro,
                div().child(
                    Button::new(format!("open-tool-{tool_id}"))
                        .primary()
                        .label(tool.page.action_label)
                        .on_click(cx.listener(move |this, _, window, cx| {
                            this.on_open_tool(Page::Tool(tool_id), window, cx);
                        })),
                ),
            ))
            .child(self.render_recent(window, cx))
    }
}
