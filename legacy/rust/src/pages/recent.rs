//! 最近打开文件列表：文件图标块、目录副标题、缺失条目置灰、行内移除与清空确认。

use std::path::Path;

use gpui_kit::assets::IconName;
use gpui_kit::component::button::{Button, ButtonVariants as _};
use gpui_kit::component::{Icon, Sizable as _};
use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_ui::primitives::{card, card_title};
use vlite_ui::{Palette, motion};

use crate::app::MainWindow;
use crate::tools::icon_for_path;

impl MainWindow {
    pub(crate) fn render_recent(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let p = Palette::new(&*cx);
        let count = self.config.recent_files.len();
        let has_items = count > 0;

        let mut col = card(&p)
            .flex()
            .flex_col()
            .gap_2()
            .child(recent_header(&p, cx, has_items, count));

        if !has_items {
            col = col.child(empty_recent(&p));
        } else {
            let mut rows = div().flex().flex_col().gap_1();
            for (idx, path) in self
                .config
                .recent_files
                .iter()
                .take(self.config.recent_limit)
                .enumerate()
            {
                rows = rows.child(self.render_recent_row(window, cx, &p, idx, path));
            }
            col = col.child(rows);
        }

        if self.confirm_clear_recent {
            col = col.child(clear_confirm(&p, cx));
        }

        col
    }

    /// 单条最近文件行：图标块 + 文件名/目录，悬停出现"移除"。
    fn render_recent_row(
        &self,
        window: &mut Window,
        cx: &mut Context<Self>,
        p: &Palette,
        idx: usize,
        path: &Path,
    ) -> impl IntoElement {
        let target = path.to_path_buf();
        // 文件已被删除/移动的条目置灰，不再有悬停底色；但仍允许悬停显示"移除"
        let missing = self.missing_recent.get(idx).copied().unwrap_or(false);
        let hovered = self.hover_recent == Some(idx);
        let is_hovered = hovered && !missing;
        let bg = motion::hover_bg(
            format!("recent-bg-{idx}"),
            is_hovered,
            p.surface,
            p.surface_alt,
            window,
            cx,
        );

        div()
            // 用索引而非路径做 id：路径含反斜杠与中文，不稳定
            .id(("recent", idx))
            .flex()
            .items_center()
            .gap_3()
            .px_3()
            .py_2()
            .rounded(p.radius_control)
            .bg(bg)
            .cursor_pointer()
            .on_hover(cx.listener(move |this, over: &bool, _window, cx| {
                let next = if *over { Some(idx) } else { None };
                if this.hover_recent != next {
                    this.hover_recent = next;
                    cx.notify();
                }
            }))
            .on_click(
                cx.listener(move |this, _, _, cx| this.on_recent_clicked(target.clone(), idx, cx)),
            )
            .child(recent_row_body(p, path, missing))
            // 移除按钮只在悬停该项时出现，不常驻噪音
            .when(hovered, |this| {
                this.child(self.recent_remove_button(p, cx, idx))
            })
    }

    /// 悬停时出现的行内"移除"。
    fn recent_remove_button(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        idx: usize,
    ) -> impl IntoElement {
        let hover_bg = p.bg;
        let danger = p.danger;
        div()
            .id(("recent-remove", idx))
            .px_2()
            .py_1()
            .rounded(p.radius_control)
            .text_xs()
            .text_color(p.text_muted)
            .cursor_pointer()
            .hover(move |s| s.bg(hover_bg).text_color(danger))
            .on_click(cx.listener(move |this, _, _, cx| {
                cx.stop_propagation();
                this.remove_recent(idx, cx);
            }))
            .child("移除")
    }
}

/// 行内容：文件图标块 + 文件名 / 目录两行。
fn recent_row_body(p: &Palette, path: &Path, missing: bool) -> impl IntoElement {
    let file_name = path
        .file_name()
        .map(|name| name.to_string_lossy().to_string())
        .unwrap_or_else(|| path.to_string_lossy().to_string());
    let dir = path
        .parent()
        .map(|parent| parent.to_string_lossy().to_string())
        .unwrap_or_default();
    let title = if missing {
        format!("{file_name}（已不存在）")
    } else {
        file_name
    };
    div()
        .flex_1()
        .min_w(px(0.))
        .flex()
        .items_center()
        .gap_3()
        .child(file_tile(p, path, missing))
        .child(
            div()
                .flex_1()
                .min_w(px(0.))
                .flex()
                .flex_col()
                .gap_1()
                .child(
                    div()
                        .text_sm()
                        .truncate()
                        .text_color(if missing { p.text_muted } else { p.text })
                        .child(title),
                )
                .child(
                    div()
                        .text_xs()
                        .truncate()
                        .text_color(p.text_muted)
                        .child(dir),
                ),
        )
}

/// 文件类型图标块：按扩展名路由到工具，图标取自 descriptor 的语义图标；
/// 路由不到用通用文件图标。
fn file_tile(p: &Palette, path: &Path, missing: bool) -> impl IntoElement {
    let icon = icon_for_path(path);
    let ink = if missing { p.text_muted } else { p.brand };
    let fill = if missing { p.surface_alt } else { p.brand_soft };
    div()
        .w(px(32.))
        .h(px(32.))
        .flex_shrink_0()
        .rounded(p.radius_control)
        .bg(fill)
        .flex()
        .items_center()
        .justify_center()
        .child(Icon::new(icon).with_size(px(16.)).text_color(ink))
}

/// 标题行 + 数量 + 清空入口（批量破坏操作，必须二次确认，见 DESIGN.md 的破坏性操作约定）。
fn recent_header(p: &Palette, cx: &mut Context<MainWindow>, has_items: bool, count: usize) -> Div {
    let hover_bg = p.surface_alt;
    let danger = p.danger;
    div()
        .flex()
        .items_center()
        .justify_between()
        .px_2()
        .pt_1()
        .child(
            div()
                .flex()
                .items_center()
                .gap_2()
                .child(card_title(p, "最近打开"))
                .when(has_items, |this| {
                    this.child(
                        div()
                            .text_xs()
                            .text_color(p.text_muted)
                            .child(format!("共 {count} 项")),
                    )
                }),
        )
        .when(has_items, |this| {
            this.child(
                div()
                    .id("recent-clear")
                    .px_2()
                    .py_1()
                    .rounded(p.radius_control)
                    .text_xs()
                    .text_color(p.text_muted)
                    .cursor_pointer()
                    .hover(move |s| s.bg(hover_bg).text_color(danger))
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.confirm_clear_recent = true;
                        cx.notify();
                    }))
                    .child("清空"),
            )
        })
}

/// 空状态：图标 + 一句引导。
fn empty_recent(p: &Palette) -> impl IntoElement {
    div()
        .flex()
        .flex_col()
        .items_center()
        .gap_2()
        .py_8()
        .child(
            div()
                .w(px(40.))
                .h(px(40.))
                .rounded_full()
                .bg(p.surface_alt)
                .flex()
                .items_center()
                .justify_center()
                .child(
                    Icon::new(IconName::Inbox)
                        .with_size(px(18.))
                        .text_color(p.text_muted),
                ),
        )
        .child(
            div()
                .text_sm()
                .text_color(p.text_muted)
                .child("还没有打开过文件"),
        )
        .child(
            div()
                .text_xs()
                .text_color(p.text_muted)
                .child("把文件拖进窗口，或从上方工具卡片打开"),
        )
}

/// 清空最近记录的确认条。
fn clear_confirm(p: &Palette, cx: &mut Context<MainWindow>) -> impl IntoElement {
    motion::fade_slide_in(
        "clear-recent-bar",
        div()
            .flex()
            .items_center()
            .gap_3()
            .rounded(p.radius_card)
            .border_1()
            .border_color(p.danger)
            .bg(p.danger.opacity(0.06))
            .p_3()
            .child(
                div()
                    .flex_1()
                    .text_sm()
                    .text_color(p.text)
                    .child("清空最近打开记录？文件本身不会被删除。"),
            )
            .child(
                Button::new("clear-no")
                    .label("取消")
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.confirm_clear_recent = false;
                        cx.notify();
                    })),
            )
            .child(
                Button::new("clear-yes")
                    .danger()
                    .label("清空")
                    .on_click(cx.listener(|this, _, _, cx| this.clear_recents(cx))),
            ),
        motion::FAST,
    )
}
