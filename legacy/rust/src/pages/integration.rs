//! 工具页的「文件关联」tab：只管一个工具的文件关联。
//!
//! 原独立集成页收进工具页后，这里只渲染 tab 内容，不再自带 `page()` 外壳
//! （外层 `render_tool_page` 已包）。状态行只列该工具的扩展名；
//! 注册 / 设为默认 / 移除都只作用于当前工具，不做全局连带。

use gpui_kit::component::button::{Button, ButtonVariants as _};
use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_ui::primitives::{Tone, badge, card_col, card_title, hint, tool_icon};
use vlite_ui::{Palette, motion};

use crate::app::MainWindow;
use crate::tool_registry;
use crate::tools;

impl MainWindow {
    pub(crate) fn render_integration(
        &mut self,
        tool_id: &'static str,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let p = Palette::new(&*cx);
        let Some(tool) = tool_registry::find(tool_id) else {
            return hint(&p, "这个工具在当前构建中未启用。");
        };
        let installed = self.tools.iter().any(|t| t.id == tool_id && t.installed);
        let exts = tool.extensions;
        let hint_text = if self.config.aggressive_default {
            "注册写入 HKCU，不需要管理员权限。设为默认会直接接管本工具的文件类型，失败时回退到系统设置页。"
        } else {
            "注册写入 HKCU，不需要管理员权限。默认程序需在系统设置页确认一次——这是 Windows 的限制。"
        };

        // tab 内容不再自带 page() 外壳：外层 render_tool_page 已经包了。
        let mut col = div().flex().flex_col().gap_6().child(
            card_col(&p)
                .child(self.integration_head(&p, tool.name, tool.icon, installed, exts))
                .child(hint(&p, hint_text))
                .child(self.render_install_buttons(tool_id, installed, cx)),
        );
        if self.confirm_uninstall {
            col = col.child(self.render_confirm_uninstall(tool_id, &p, cx));
        }
        col.child(self.render_status_card(tool_id, exts, &p, cx))
    }

    /// 页面头部：工具图标 + 名称 + 注册状态 + 扩展名一览。
    fn integration_head(
        &self,
        p: &Palette,
        name: &str,
        icon: vlite_tool_api::ToolIcon,
        installed: bool,
        exts: &[&str],
    ) -> impl IntoElement {
        let (mark, tone) = if installed {
            ("已注册", Tone::Success)
        } else {
            ("未注册", Tone::Neutral)
        };
        let ext_list = exts
            .iter()
            .map(|e| format!(".{e}"))
            .collect::<Vec<_>>()
            .join(" · ");
        div()
            .flex()
            .items_center()
            .gap_4()
            .child(tool_icon(p, tools::icon_name(icon)))
            .child(
                div()
                    .flex_1()
                    .min_w(px(0.))
                    .flex()
                    .flex_col()
                    .gap_1()
                    .child(card_title(p, name))
                    .child(hint(p, ext_list)),
            )
            .child(badge(p, mark, tone))
    }

    /// 本工具关联状态：顶部摘要 + 只属于这一个工具的扩展名行。
    fn render_status_card(
        &self,
        tool_id: &'static str,
        exts: &[&str],
        p: &Palette,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let want: Vec<String> = exts
            .iter()
            .map(|e| format!(".{}", e.trim_start_matches('.')))
            .collect();
        let indices: Vec<usize> = self
            .status
            .iter()
            .enumerate()
            .filter(|(_, (ext, _))| want.iter().any(|w| w.eq_ignore_ascii_case(ext)))
            .map(|(i, _)| i)
            .collect();
        let taken = indices
            .iter()
            .filter(|i| self.status_ours.get(**i).copied().unwrap_or(false))
            .count();
        let mut rows = div().flex().flex_col().gap_1();
        for i in indices {
            let ext = self.status[i].0.clone();
            let prog = self.status[i].1.clone();
            rows = rows.child(self.render_status_row(p, i, &ext, &prog, cx));
        }
        // 工具已启用但从未注册过时，状态表是空的：给个可操作的指引，
        // 而不是留一张空卡让人以为坏了。
        if !want.is_empty() && self.status.is_empty() {
            rows = rows.child(hint(p, "尚未注册文件关联。点上方「注册文件关联」开始。"));
        }
        let _ = tool_id;
        card_col(p)
            .child(status_summary(p, taken, want.len()))
            .child(rows)
    }

    /// 单个扩展名的状态行：扩展名标签 / 状态徽标 / 当前程序 / 行内操作。
    fn render_status_row(
        &self,
        p: &Palette,
        i: usize,
        ext: &str,
        prog: &str,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        // 以系统实际解析结果为准，而不是 UserChoice 里写了什么
        let taken = self.status_ours.get(i).copied().unwrap_or(false);
        let tone = if taken { Tone::Success } else { Tone::Neutral };
        div()
            .flex()
            .items_center()
            .justify_between()
            .gap_3()
            .px_3()
            .py_2()
            .rounded(p.radius_control)
            .bg(p.bg)
            .text_sm()
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_3()
                    .child(ext_chip(p, ext))
                    .child(badge(p, if taken { "已接管" } else { "其他程序" }, tone)),
            )
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_3()
                    .min_w(px(0.))
                    .child(
                        div()
                            .min_w(px(0.))
                            .max_w(px(220.))
                            .truncate()
                            .text_xs()
                            .text_color(p.text_muted)
                            .child(prog.to_string()),
                    )
                    // 行内操作：接管 / 还原，只影响这一行
                    .child(self.association_action(p, cx, i, ext, taken)),
            )
    }

    /// 行内操作按钮：已接管显示"还原"，否则显示"接管"。
    ///
    /// "还原"始终可点：有备份记录就写回原程序，没有记录就撤掉本应用的登记
    /// 让系统回落默认程序——不能因为当年没记下来就把按钮变灰锁死。
    fn association_action(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        i: usize,
        ext: &str,
        taken: bool,
    ) -> AnyElement {
        let hover_bg = p.surface_alt;
        if taken {
            let ext_for = ext.to_string();
            div()
                .id(("restore", i))
                .px_2()
                .py_1()
                .rounded(p.radius_control)
                .text_xs()
                .cursor_pointer()
                // 用可点击文字色，不能拿 accent——那是悬停底色，亮色主题下当字是隐身
                .text_color(p.link)
                .hover(move |s| s.bg(hover_bg).text_color(p.danger))
                .on_click(cx.listener(move |this, _, _, cx| this.restore_association(&ext_for, cx)))
                .child("还原")
                .into_any_element()
        } else {
            let ext_for = ext.to_string();
            div()
                .id(("take", i))
                .px_2()
                .py_1()
                .rounded(p.radius_control)
                .text_xs()
                .cursor_pointer()
                .text_color(p.link)
                .hover(move |s| s.bg(hover_bg))
                .on_click(cx.listener(move |this, _, _, cx| this.take_over_one(&ext_for, cx)))
                .child("接管")
                .into_any_element()
        }
    }

    /// 本工具的三个操作按钮。未安装时只有「注册」，避免对着空清单点移除。
    fn render_install_buttons(
        &self,
        tool_id: &'static str,
        installed: bool,
        cx: &mut Context<Self>,
    ) -> Div {
        let defaults_label = if self.config.aggressive_default {
            "设为默认程序"
        } else {
            "打开默认应用设置"
        };
        let mut row = div()
            .flex()
            .gap_3()
            // 本屏唯一主按钮
            .child(
                Button::new(format!("install-{tool_id}"))
                    .primary()
                    .label("注册文件关联")
                    .on_click(cx.listener(move |this, _, _, cx| this.on_install_tool(tool_id, cx))),
            );
        if installed {
            row = row
                .child(
                    Button::new(format!("defaults-{tool_id}"))
                        .label(defaults_label)
                        .on_click(
                            cx.listener(move |this, _, _, cx| this.on_defaults_tool(tool_id, cx)),
                        ),
                )
                .child(
                    Button::new(format!("uninstall-{tool_id}"))
                        .danger()
                        .label("移除注册")
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.confirm_uninstall = true;
                            cx.notify();
                        })),
                );
        }
        row
    }

    /// 危险操作的二次确认条（DESIGN.md 第 6 节），只作用于当前工具。
    fn render_confirm_uninstall(
        &self,
        tool_id: &'static str,
        p: &Palette,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        // 危险条是"突然出现"的区块，用淡入 + 少量位移入场，
        // 避免一条红色警告硬生生插入视线（DESIGN.md 第 12 节）
        motion::fade_slide_in(
            format!("confirm-bar-{tool_id}"),
            div()
                .flex()
                .items_center()
                .gap_3()
                .rounded(p.radius_card)
                .border_1()
                .border_color(p.danger)
                .bg(p.danger.opacity(0.06))
                .p_4()
                .child(
                    div()
                        .flex_1()
                        .text_sm()
                        .text_color(p.text)
                        .child("确认移除本工具的全部注册？不会影响其他工具与已安装的软件。"),
                )
                .child(
                    Button::new("confirm-no")
                        .label("取消")
                        .on_click(cx.listener(|this, _, _, cx| {
                            this.confirm_uninstall = false;
                            cx.notify();
                        })),
                )
                .child(
                    Button::new("confirm-yes")
                        .danger()
                        .label("确认移除")
                        .on_click(
                            cx.listener(move |this, _, _, cx| this.on_uninstall_tool(tool_id, cx)),
                        ),
                ),
            motion::FAST,
        )
    }
}

/// 扩展名标签：像一枚小键帽，和行底色拉开层次。
fn ext_chip(p: &Palette, ext: &str) -> impl IntoElement {
    div()
        .px_2()
        .py_1()
        .rounded(p.radius_control)
        .border_1()
        .border_color(p.border)
        .bg(p.surface)
        .text_xs()
        .font_weight(FontWeight::MEDIUM)
        .text_color(p.text)
        .child(ext.to_string())
}

/// 状态卡顶部：标题 + 已接管计数 + 细进度条。
fn status_summary(p: &Palette, taken: usize, total: usize) -> impl IntoElement {
    let ratio = if total == 0 {
        0.
    } else {
        (taken as f32 / total as f32).clamp(0., 1.)
    };
    div()
        .flex()
        .flex_col()
        .gap_3()
        .child(
            div()
                .flex()
                .items_center()
                .justify_between()
                .child(card_title(p, "当前关联状态"))
                .child(
                    div()
                        .text_xs()
                        .text_color(p.text_muted)
                        .child(format!("已接管 {taken} / {total}")),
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
}
