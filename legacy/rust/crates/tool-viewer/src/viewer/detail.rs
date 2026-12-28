//! 图片信息面板：把这张图的全部已知信息放在一处。
//!
//! 为什么不是塞进底栏：底栏只有 30px 高、宽度有限，放不下路径与修改时间。
//! 用户在"这张图到底多大、什么时候改的、为什么显示成竖的"这类问题上，
//! 需要的是一个能读的表，而不是一行会被截断的文本。
//!
//! 数据来自 [`super::meta::ImageMeta`]——换图时采集，这里只排版，
//! 渲染路径不做文件 IO。

use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_core::natural::display_path;
use vlite_ui::primitives::{overlay, panel, panel_size};
use vlite_ui::Palette;

use super::meta::ImageMeta;
use super::Viewer;

/// 面板最大宽度。
const PANEL_MAX_W: f32 = 520.;
/// 面板最小宽度：再窄"完整路径"就只剩省略号。
const PANEL_MIN_W: f32 = 300.;
/// 信息行标签列的宽度。
const LABEL_W: f32 = 64.;

impl Viewer {
    /// 打开 / 关闭信息面板。
    pub(crate) fn toggle_detail(&mut self, cx: &mut Context<Self>) {
        self.detail_open = !self.detail_open;
        cx.notify();
    }

    /// 信息面板。关闭时什么都不画。
    pub(crate) fn render_detail(&self, p: &Palette, cx: &mut Context<Self>) -> AnyElement {
        if !self.detail_open {
            // 不占位的空节点：0×0 的绝对定位元素会被 R2 规则误判
            return div().hidden().into_any_element();
        }

        let (panel_w, max_h) = panel_size(self.view.viewport, PANEL_MIN_W, PANEL_MAX_W);
        let table = detail_table(p, self.detail_rows());

        // 外层 carrier 承载淡入动画与点击拦截；滚动结构统一交给 scrollable_y，
        // 它保证 frame 收缩成受限视口、滚动条常显（见 vlite-ui/src/scroll.rs）。
        let body = div()
            .flex()
            .flex_col()
            .gap_3()
            .child(
                div()
                    .text_sm()
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(p.text)
                    .child("图片信息"),
            )
            .child(table)
            .child(
                div()
                    .text_xs()
                    .text_color(p.text_muted)
                    .child("按 I 或 Esc 关闭"),
            );
        let carrier = div()
            .id("viewer-detail-panel")
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|_, _: &MouseDownEvent, _, cx| cx.stop_propagation()),
            )
            .child(vlite_ui::scroll::scrollable_y(
                panel(p, panel_w).max_h(px(max_h)),
                "viewer-detail",
                &self.detail_scroll,
                body,
            ));
        overlay(p)
            // 点空白处关掉：面板是"看一眼就走"，面板本身要拦住冒泡
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|this, _: &MouseDownEvent, _, cx| this.toggle_detail(cx)),
            )
            .child(vlite_ui::motion::fade_slide_in_stateful(
                "viewer-detail-anim",
                carrier,
                vlite_ui::motion::BASE,
            ))
            .into_any_element()
    }

    /// 面板里的信息行：文件、位置、元信息、顺序。
    fn detail_rows(&self) -> Vec<(String, String)> {
        let mut rows: Vec<(String, String)> = Vec::new();
        rows.push(("文件名".to_string(), self.current_title()));
        if let Some(path) = self.current() {
            rows.push(("位置".to_string(), display_path(path)));
        }
        match self.meta.as_ref() {
            Some(meta) => rows.extend(meta_rows(meta)),
            None => rows.push(("尺寸".to_string(), "无法读取图片信息".to_string())),
        }
        rows.push((
            "顺序".to_string(),
            format!(
                "第 {} 张，共 {} 张",
                if self.files.is_empty() {
                    0
                } else {
                    self.index + 1
                },
                self.files.len()
            ),
        ));
        rows
    }
}

/// 两列表格：标签列定宽，值列吃掉剩余宽度并允许换行。
fn detail_table(p: &Palette, rows: Vec<(String, String)>) -> Div {
    let mut table = div().flex().flex_col().gap_2().w_full();
    for (label, value) in rows {
        table = table.child(
            div()
                .flex()
                .items_start()
                .gap_3()
                .text_xs()
                .child(
                    div()
                        .w(px(LABEL_W))
                        .flex_shrink_0()
                        .text_color(p.text_muted)
                        .child(label),
                )
                .child(div().flex_1().min_w(px(0.)).text_color(p.text).child(value)),
        );
    }
    table
}

/// 元信息对应的行。调用方负责处理 `None`。
fn meta_rows(meta: &ImageMeta) -> Vec<(String, String)> {
    let mut rows = vec![
        ("尺寸".to_string(), meta.dimensions()),
        ("像素".to_string(), meta.megapixels()),
        (
            "格式".to_string(),
            format!("{} · {}", meta.format, meta.size_text()),
        ),
    ];
    rows.push((
        "修改时间".to_string(),
        meta.modified
            .clone()
            .unwrap_or_else(|| "读不到".to_string()),
    ));
    // 拍摄参数：有则显示，无则不留空行（S4 的验收口径）
    for (label, value) in [
        ("拍摄时间", &meta.exif.datetime),
        ("相机", &meta.exif.camera),
        ("快门", &meta.exif.shutter),
        ("光圈", &meta.exif.aperture),
        ("ISO", &meta.exif.iso),
    ] {
        if let Some(v) = value {
            rows.push((label.to_string(), v.clone()));
        }
    }
    rows.push(("方向".to_string(), orientation_text(meta.orientation)));
    rows
}

/// EXIF 方向的说明。1 是最常见的情况，直说"正常"而不是列数字。
fn orientation_text(orientation: u8) -> String {
    match orientation {
        2 => "水平镜像".to_string(),
        3 => "旋转 180°".to_string(),
        4 => "垂直镜像".to_string(),
        5 => "转置（镜像 + 旋转）".to_string(),
        6 => "顺时针 90°（竖拍）".to_string(),
        7 => "反转置（镜像 + 旋转）".to_string(),
        8 => "逆时针 90°（竖拍）".to_string(),
        _ => "正常".to_string(),
    }
}

#[cfg(test)]
mod tests {
    use core::prelude::v1::test;

    use super::orientation_text;

    /// 1 与未知值都显示"正常"：列一串数字用户看不懂。
    #[test]
    fn orientation_reads_like_plain_language() {
        assert_eq!(orientation_text(1), "正常");
        assert_eq!(orientation_text(0), "正常");
        assert_eq!(orientation_text(6), "顺时针 90°（竖拍）");
        assert_eq!(orientation_text(8), "逆时针 90°（竖拍）");
    }
}
