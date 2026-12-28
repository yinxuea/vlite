//! 仪表盘与全页框架：侧栏、顶栏、仪表盘 Hero 与工具卡片。

use gpui_kit::assets::IconName;
use gpui_kit::component::button::{Button, ButtonVariants as _};
use gpui_kit::component::{Icon, Sizable as _};
use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_platform::registry;
use vlite_ui::primitives::{Tone, badge, card_title, hint, tool_icon};
use vlite_ui::{Palette, motion};

use crate::app::{MainWindow, Page, ToolEntry, ToolTab, pages};
use crate::tools;

/// 侧栏宽度：分组标题 + 图标 + 四字标签，216 刚好不挤。
const SIDEBAR_WIDTH: f32 = 216.;

/// 仪表盘工具卡片的边长。正方形一格一个工具，比横向长条省高度。
const TOOL_CARD_SIZE: f32 = 180.;

/// 侧栏导航分组：工作台 / 工具 / 系统。
///
/// 工具组按构建时启用的工具动态生成，空组渲染时跳过。
/// 文件关联已收进工具页的第二个 tab，不再单列一组。
fn nav_groups() -> [(&'static str, Vec<Page>); 3] {
    let all = pages();
    let tool_pages: Vec<Page> = all
        .iter()
        .copied()
        .filter(|p| matches!(p, Page::Tool(_)))
        .collect();
    [
        ("工作台", vec![Page::Dashboard]),
        ("工具", tool_pages),
        ("系统", vec![Page::Settings]),
    ]
}

impl MainWindow {
    /// 侧边导航。自绘分组导航：选中态用品牌淡底 + 品牌图标，
    /// 底部是文件关联进度卡，点一下直达集成页。
    pub(crate) fn render_sidebar(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let p = Palette::new(&*cx);
        let mut nav = div().flex_1().min_h(px(0.)).flex().flex_col().gap_6();
        for (label, pages) in nav_groups() {
            if pages.is_empty() {
                continue;
            }
            nav = nav.child(self.render_nav_group(&p, label, pages, cx));
        }
        div()
            .w(px(SIDEBAR_WIDTH))
            .flex_shrink_0()
            .h_full()
            .flex()
            .flex_col()
            .bg(p.sidebar)
            .border_r_1()
            .border_color(p.border)
            .px_3()
            .pt_3()
            .pb_4()
            .child(nav)
            .child(self.render_sidebar_status(&p, cx))
    }

    /// 一组导航：小标题 + 若干导航项。
    fn render_nav_group(
        &self,
        p: &Palette,
        label: &'static str,
        pages: Vec<Page>,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let mut group = div().flex().flex_col().gap_1().child(
            div()
                .px_3()
                .pb_1()
                .text_xs()
                .text_color(p.text_muted)
                .child(label),
        );
        for page in pages {
            group = group.child(self.nav_item(p, page, cx));
        }
        group
    }

    /// 单个导航项：左侧图标 + 标签，选中态品牌淡底。
    fn nav_item(&self, p: &Palette, page: Page, cx: &mut Context<Self>) -> impl IntoElement {
        let active = self.page == page;
        let ink = if active { p.brand } else { p.text_muted };
        let hover_bg = p.surface_alt;
        let hover_ink = p.text;
        div()
            .id(("nav", page.index()))
            .flex()
            .items_center()
            .gap_3()
            .h(px(36.))
            .px_3()
            .rounded(p.radius_control)
            .cursor_pointer()
            .bg(if active { p.brand_soft } else { p.sidebar })
            .text_color(ink)
            .when(active, |this| this.font_weight(FontWeight::MEDIUM))
            .when(!active, move |this| {
                this.hover(move |s| s.bg(hover_bg).text_color(hover_ink))
            })
            .on_click(cx.listener(move |this, _, _, cx| this.set_page(page, cx)))
            .child(Icon::new(page.icon()).with_size(px(16.)).text_color(ink))
            .child(div().text_sm().child(page.label()))
    }

    /// 侧栏底部状态卡：文件关联进度 + 版本号，点击进入第一个工具的文件关联 tab。
    fn render_sidebar_status(&self, p: &Palette, cx: &mut Context<Self>) -> impl IntoElement {
        let taken = self.taken_count();
        let total = self.status.len();
        let ratio = if total == 0 {
            0.
        } else {
            (taken as f32 / total as f32).clamp(0., 1.)
        };
        let active = matches!(self.page, Page::Tool(_)) && self.tool_tab == ToolTab::Integration;
        let target = crate::app::pages().into_iter().find_map(|p| match p {
            Page::Tool(id) => Some(id),
            _ => None,
        });
        let hover_bg = p.bg;
        div()
            .id("sidebar-status")
            .flex()
            .flex_col()
            .gap_2()
            .p_3()
            .rounded(p.radius_card)
            .border_1()
            .border_color(if active { p.brand_border } else { p.border })
            .bg(p.surface)
            .cursor_pointer()
            .hover(move |s| s.bg(hover_bg))
            .on_click(cx.listener(move |this, _, _, cx| {
                if let Some(id) = target {
                    this.open_tool_integration(id, cx);
                }
            }))
            .child(
                div()
                    .flex()
                    .items_center()
                    .justify_between()
                    .child(div().text_xs().text_color(p.text_muted).child("文件关联"))
                    .child(
                        div()
                            .text_xs()
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(p.text)
                            .child(format!("{taken}/{total}")),
                    ),
            )
            .child(
                div()
                    .h(px(4.))
                    .w_full()
                    .rounded_full()
                    .bg(p.surface_alt)
                    .child(div().h_full().w(relative(ratio)).rounded_full().bg(p.brand)),
            )
            .child(
                div()
                    .text_xs()
                    .text_color(p.text_muted)
                    .child(format!("v{} · 工具底座", vlite_core::APP_VERSION)),
            )
    }

    pub(crate) fn render_dashboard(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let p = Palette::new(&*cx);
        vlite_ui::primitives::page()
            .child(self.render_hero(&p, cx))
            .child(self.render_tool_section(window, cx, &p))
            .child(self.render_recent(window, cx))
    }

    /// 仪表盘 Hero：左侧标语与主操作，右侧三块统计。
    fn render_hero(&self, p: &Palette, cx: &mut Context<Self>) -> impl IntoElement {
        let installed = registry::installed_tools().len();
        let taken = self.taken_count();
        let total = self.status.len();
        let recent = self.config.recent_files.len();
        div()
            .relative()
            .overflow_hidden()
            .rounded(p.radius_card)
            .border_1()
            .border_color(p.border)
            .bg(p.surface)
            .p_6()
            .flex()
            .items_center()
            .gap_6()
            .child(
                div()
                    .absolute()
                    .right(px(-56.))
                    .top(px(-96.))
                    .w(px(260.))
                    .h(px(260.))
                    .rounded_full()
                    .bg(p.brand_soft),
            )
            .child(self.hero_copy(p, cx))
            .child(
                div()
                    .flex()
                    .gap_3()
                    .flex_shrink_0()
                    .child(stat_tile(p, installed.to_string(), "已注册工具"))
                    .child(stat_tile(p, format!("{taken}/{total}"), "已接管类型"))
                    .child(stat_tile(p, recent.to_string(), "最近文件")),
            )
    }

    /// Hero 左侧：标语、说明与操作行。
    fn hero_copy(&self, p: &Palette, cx: &mut Context<Self>) -> impl IntoElement {
        let primary_page = pages()
            .into_iter()
            .find(|page| matches!(page, Page::Tool(_)));
        div()
            .flex_1()
            .min_w(px(0.))
            .flex()
            .flex_col()
            .gap_3()
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(badge(p, "工具底座", Tone::Neutral))
                    .child(
                        div()
                            .text_xs()
                            .text_color(p.text_muted)
                            .child("本地运行 · 无网络 · 无遥测"),
                    ),
            )
            .child(
                div()
                    .text_xl()
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(p.text)
                    .child("把常用工具，放在一个地方"),
            )
            .child(
                div()
                    .text_sm()
                    .text_color(p.text_muted)
                    .child("拖入文件即可打开；文件关联与工具都集中在一个轻量窗口里。"),
            )
            .child(self.hero_actions(p, cx, primary_page))
    }

    /// Hero 操作行：打开工具（主操作）+ 设为默认 + 管理文件关联。
    fn hero_actions(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        primary_page: Option<Page>,
    ) -> impl IntoElement {
        let hover_bg = p.surface_alt;
        div()
            .flex()
            .items_center()
            .gap_3()
            .pt_2()
            .when_some(primary_page, |this, page| {
                this.child(
                    Button::new("hero-open")
                        .primary()
                        .label(page.action_label().unwrap_or("打开工具…"))
                        .on_click(cx.listener(move |this, _, window, cx| {
                            this.on_open_tool(page, window, cx)
                        })),
                )
            })
            .child(
                Button::new("hero-defaults")
                    .label("设为默认")
                    .on_click(cx.listener(|this, _, _, cx| this.on_defaults(cx))),
            )
            .child(
                div()
                    .id("hero-manage")
                    .px_2()
                    .py_1()
                    .rounded(p.radius_control)
                    .text_sm()
                    .text_color(p.link)
                    .cursor_pointer()
                    .hover(move |s| s.bg(hover_bg))
                    .on_click(cx.listener(|this, _, _, cx| {
                        let target = crate::app::pages().into_iter().find_map(|p| match p {
                            Page::Tool(id) => Some(id),
                            _ => None,
                        });
                        if let Some(id) = target {
                            this.open_tool_integration(id, cx);
                        }
                    }))
                    .child("管理文件关联 →"),
            )
    }

    /// 左侧工具区：小标题 + 卡片网格。
    fn render_tool_section(
        &self,
        window: &mut Window,
        cx: &mut Context<Self>,
        p: &Palette,
    ) -> impl IntoElement {
        let hovered = self.hover_card;
        // 正方形卡片自动换行：一个卡片一个工具，行数随启用工具数增长，
        // 不再让每张卡横向铺满整行白占高度。
        let mut grid = div().flex().flex_wrap().gap_4();
        for (idx, entry) in self.tools.iter().enumerate() {
            grid = grid.child(self.render_tool_card(window, cx, p, idx, entry, hovered));
        }
        div()
            .flex()
            .flex_col()
            .gap_3()
            .child(
                div()
                    .flex()
                    .items_center()
                    .justify_between()
                    .child(card_title(p, "工具"))
                    .child(
                        div()
                            .text_xs()
                            .text_color(p.text_muted)
                            .child(format!("{} 个可用", self.tools.len())),
                    ),
            )
            .child(if self.tools.is_empty() {
                div()
                    .child(hint(p, "当前构建未包含任何工具。"))
                    .into_any_element()
            } else {
                grid.into_any_element()
            })
    }

    /// 单张工具卡片：图标 + 名称/描述 + 状态徽标与入口提示。
    fn render_tool_card(
        &self,
        window: &mut Window,
        cx: &mut Context<Self>,
        p: &Palette,
        idx: usize,
        entry: &ToolEntry,
        hovered: Option<usize>,
    ) -> impl IntoElement {
        let page = entry.page;
        let hot = hovered == Some(idx);
        // hover 底色与描边都做插值过渡：GPUI 没有 CSS transition，靠 transition() 按 id 记住上一帧
        let bg = motion::hover_bg(
            format!("card-bg-{idx}"),
            hot,
            p.surface,
            p.surface_alt,
            window,
            cx,
        );
        let edge = motion::hover_bg(
            format!("card-edge-{idx}"),
            hot,
            p.border,
            p.brand_border,
            window,
            cx,
        );
        div()
            .id(format!("card-{}", entry.id))
            .w(px(TOOL_CARD_SIZE))
            .h(px(TOOL_CARD_SIZE))
            .flex_shrink_0()
            .rounded(p.radius_card)
            .border_1()
            .border_color(edge)
            .bg(bg)
            .p_4()
            .cursor_pointer()
            .on_hover(cx.listener(move |this, over: &bool, _window, cx| {
                let next = if *over { Some(idx) } else { None };
                if this.hover_card != next {
                    this.hover_card = next;
                    cx.notify();
                }
            }))
            .on_click(cx.listener(move |this, _, window, cx| this.on_open_tool(page, window, cx)))
            .child(tool_card_body(p, entry))
    }
}

/// 正方形卡片内容：图标在上，名称/说明居中，状态与"打开 →"贴在底部。
fn tool_card_body(p: &Palette, entry: &ToolEntry) -> impl IntoElement {
    let (mark, tone) = if entry.installed {
        ("已注册", Tone::Success)
    } else {
        ("未注册", Tone::Neutral)
    };
    div()
        .h_full()
        .flex()
        .flex_col()
        .justify_between()
        .gap_2()
        .child(tool_icon(p, tools::icon_name(entry.icon)))
        .child(
            div()
                .flex()
                .flex_col()
                .gap_1()
                .child(card_title(p, entry.name))
                .child(hint(p, entry.description)),
        )
        .child(
            div()
                .flex()
                .items_center()
                .justify_between()
                .gap_2()
                .child(badge(p, mark, tone))
                .child(
                    div()
                        .flex()
                        .items_center()
                        .gap_1()
                        .text_xs()
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(p.brand)
                        .child("打开")
                        .child(
                            Icon::new(IconName::ArrowRight)
                                .with_size(px(12.))
                                .text_color(p.brand),
                        ),
                ),
        )
}

/// Hero 里的统计块：大数字 + 说明。
fn stat_tile(p: &Palette, value: String, label: &'static str) -> impl IntoElement {
    div()
        .w(px(108.))
        .p_3()
        .rounded(p.radius_control)
        .border_1()
        .border_color(p.border)
        .bg(p.bg)
        .flex()
        .flex_col()
        .gap_1()
        .child(
            div()
                .text_xl()
                .font_weight(FontWeight::MEDIUM)
                .text_color(p.text)
                .child(value),
        )
        .child(div().text_xs().text_color(p.text_muted).child(label))
}
