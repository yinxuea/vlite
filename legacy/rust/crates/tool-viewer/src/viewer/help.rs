//! 快捷键帮助：按 `?` 或 `H` 弹出一张快捷键清单。
//!
//! 底栏放不下全部快捷键（三十来字），但用户得知道"0/1/2/F/空格"这些键存在，
//! 否则等于没有。
//!
//! ## 自适应
//!
//! - **宽度**：面板取"画布宽 − 48"，上限 560，不低于 240
//! - **列数**：画布够宽（≥ 560）排两列，窄了排一列——两列在 400 宽的窗口里
//!   会挤成两坨，不如一列读起来顺
//! - **高度**：超过画布高度时面板内部滚动，不做"画到窗口外"
//!
//! 键位只有一份来源（`keys::SHORTCUTS` + 本窗口的生效键位表），
//! 这里只负责排版。用户改过键位后，面板显示的就是改过之后的键。

use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_ui::primitives::{overlay, panel, panel_size};
use vlite_ui::Palette;

use super::keys::SHORTCUTS;
use super::Viewer;

/// 面板最大宽度。
const PANEL_MAX_W: f32 = 560.;
/// 面板最小宽度：再窄按键列就会把说明挤没。
const PANEL_MIN_W: f32 = 240.;
/// 排两列所需的最小画布宽度。
const TWO_COLUMN_MIN_W: f32 = 560.;
/// 按键列的宽度（"← ↑ PgUp" 这类最长键名刚好放得下）。
const KEY_COL_W: f32 = 84.;

impl Viewer {
    /// 打开 / 关闭帮助。
    pub(crate) fn toggle_help(&mut self, cx: &mut Context<Self>) {
        self.help_open = !self.help_open;
        cx.notify();
    }

    /// 帮助面板。关闭时什么都不画。
    pub(crate) fn render_help(&self, p: &Palette) -> impl IntoElement {
        if !self.help_open {
            // 关闭时用一个不占位的空节点，而不是 0×0 的绝对定位元素：
            // 后者会被 R2 规则误判它"设过固定宽度又 size_full"。
            return div().hidden().into_any_element();
        }

        // 画布尺寸在本帧 `resolve` 之后已经是最新的，直接取，不再问窗口
        let (panel_w, max_h) = panel_size(self.view.viewport, PANEL_MIN_W, PANEL_MAX_W);

        // 遮住画布：帮助是模态的，不该让人以为还能操作下面的图
        // 滚动结构统一交给 scrollable_y（保证受限视口 + 常显滚动条），
        // 外层 carrier 只承载淡入动画。
        let body = div()
            .flex()
            .flex_col()
            .gap_3()
            .child(
                div()
                    .text_sm()
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(p.text)
                    .child("快捷键"),
            )
            .child(div().text_xs().child(self.shortcut_grid(p, panel_w)))
            .child(
                div()
                    .text_xs()
                    .text_color(p.text_muted)
                    .child(wheel_hint(self.ctrl_wheel_zoom)),
            )
            .child(
                div()
                    .text_xs()
                    .text_color(p.text_muted)
                    .child(format!("按 {} 或 Esc 关闭", self.keys.keys_of("help"))),
            );
        let carrier = div()
            .id("viewer-help-panel")
            .child(vlite_ui::scroll::scrollable_y(
                panel(p, panel_w).max_h(px(max_h)),
                "viewer-help",
                &self.help_scroll,
                body,
            ));
        overlay(p)
            .child(vlite_ui::motion::fade_slide_in_stateful(
                "viewer-help-anim",
                carrier,
                vlite_ui::motion::BASE,
            ))
            .into_any_element()
    }

    /// 快捷键网格：按列切分，一列时全给，两列时对半分。
    fn shortcut_grid(&self, p: &Palette, panel_w: f32) -> Div {
        let columns = column_count(self.view.viewport.0, panel_w);
        let per_column = SHORTCUTS.len().div_ceil(columns);
        let mut grid = div().flex().gap_6().w_full();
        for chunk in SHORTCUTS.chunks(per_column.max(1)) {
            let mut column = div().flex_1().min_w(px(0.)).flex().flex_col().gap_1();
            for def in chunk {
                // 显示的是**生效键位**：用户把"下一张"改成 J 之后，
                // 帮助里还写着 → 就成了自相矛盾的文档。
                let keys = self.keys.keys_of(def.action);
                column = column.child(
                    div()
                        .flex()
                        .items_center()
                        .gap_2()
                        .child(
                            div()
                                .w(px(KEY_COL_W))
                                .flex_shrink_0()
                                .text_color(p.text)
                                .child(keys),
                        )
                        .child(
                            div()
                                .min_w(px(0.))
                                .truncate()
                                .text_color(p.text_muted)
                                .child(def.label),
                        ),
                );
            }
            grid = grid.child(column);
        }
        grid
    }
}

/// 底部的滚轮说明。滚轮分工能改（设置页 / 首次引导），这里不能写死：
/// 关掉之后还印着"Ctrl+滚轮缩放"，等于给了用户一份错的说明书。
fn wheel_hint(ctrl_wheel_zoom: bool) -> String {
    format!(
        "左键拖动平移 · {} · 点 Alt 取色：移动实时预览、单击画布锁定、按 C 复制当前色、点色值复制该格式 · 右键操作菜单",
        if ctrl_wheel_zoom {
            "Ctrl+滚轮以光标为锚点缩放"
        } else {
            "滚轮以光标为锚点缩放"
        }
    )
}

/// 排几列。
///
/// 判据用**画布宽度**而不是面板宽度：面板宽上限 560，
/// 1200 宽的窗口与 700 宽的窗口都会得到 560 宽的面板，
/// 但后者两侧只剩 70px，排两列会挤。
fn column_count(canvas_w: f32, panel_w: f32) -> usize {
    if canvas_w >= TWO_COLUMN_MIN_W && panel_w >= PANEL_MIN_W * 1.6 {
        2
    } else {
        1
    }
}

#[cfg(test)]
mod tests {
    // 顶层 `use gpui_kit::*` 把 gpui 的同名 `test` 宏带进了作用域，
    // 这里要的是标准库的内建 `#[test]`，必须先把它遮住。
    use core::prelude::v1::test;

    use super::column_count;

    /// 宽画布排两列，窄画布排一列。
    #[test]
    fn columns_follow_canvas_width() {
        assert_eq!(column_count(1200., 560.), 2);
        assert_eq!(column_count(560., 512.), 2);
        assert_eq!(column_count(500., 452.), 1);
        assert_eq!(column_count(380., 332.), 1);
    }

    /// 极窄：即便面板被下限撑到 240，也只能一列。
    #[test]
    fn narrow_canvas_never_uses_two_columns() {
        assert_eq!(column_count(280., 240.), 1);
    }
}
