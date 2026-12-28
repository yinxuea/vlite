//! 图片信息：底栏左侧显示当前图片的**地址**、尺寸、大小与格式。
//!
//! 提示（notice）优先于信息——出错的当下要先把原因说清楚。
//!
//! 底栏宽度随窗口变化，信息按**三档密度**取舍（见 [`density_for`]）：
//! 宁可少显示一项，也不让文字互相挤压、被截成半个字。
//!
//! 地址（目录 + 文件名）是左侧第一段，由 `pathbar.rs` 画。它旁边才是尺寸信息：
//! 早期版本把地址做成独立的一条 22px 带挂在底栏下面，看着像"多了一层"，
//! 现在两者同处一行，`P` 只控制地址那一段显不显示。

use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_ui::primitives::{badge, Tone};
use vlite_ui::Palette;

use super::meta::ImageMeta;
use super::Viewer;

/// 地址段大约吃掉的宽度。
///
/// 有了它，尺寸信息的可用宽度要按 `视口宽 − 这一段` 来算密度，
/// 否则宽窗口里看着"放得下"，实际一渲染地址和尺寸互相挤成省略号。
const PATH_RESERVE: f32 = 300.;

/// 底栏信息的显示密度。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum Density {
    /// 尺寸 · 格式 · 大小
    Full,
    /// 尺寸 · 格式
    Compact,
    /// 只留尺寸
    Minimal,
}

/// 视口宽度（与是否显示地址）→ 密度。
///
/// 断点按"实际占宽"定，不是随手取的整数：
/// - **520**：全量一段约为 200px（尺寸 90 + 格式 40 + 大小 60 + 间隔），
///   右侧缩放与页码约 100px，再加上地址段刚好放得下。
/// - **420**：再窄就该丢掉体积，只留最能判断图片的信息——尺寸。
///
/// 档位仍然只有三档（DESIGN 第 6 节）：窄到放不下时不做"第四档"，
/// 而是让地址段自己被压缩——目录整段省略，文件名留着，尺寸信息照旧
/// 因为它 `flex_shrink_0`。地址再重要，也不该把"我在看多大"挤没。
///
/// 右侧的缩放百分比与页码**任何密度下都不隐藏**：它们是"我在看哪张、看多大"，
/// 比文件名更接近用户当下的问题。
pub(crate) fn density_for(viewport_w: f32, with_path: bool) -> Density {
    let avail = (viewport_w - if with_path { PATH_RESERVE } else { 0. }).max(0.);
    if avail >= 520. {
        Density::Full
    } else if avail >= 420. {
        Density::Compact
    } else {
        Density::Minimal
    }
}

impl Viewer {
    /// 底栏左侧内容：有提示显示提示，否则显示地址与图片信息。
    pub(crate) fn render_info(&mut self, p: &Palette, cx: &mut Context<Self>) -> impl IntoElement {
        match &self.notice {
            // 提示优先：出错的当下先说清楚原因，元信息让位。
            // 淡入 + 轻移，避免一条文字硬生生插进底栏。
            Some(note) => vlite_ui::motion::fade_slide_in(
                "viewer-notice",
                div()
                    .flex_1()
                    .min_w(px(0.))
                    .truncate()
                    .text_xs()
                    .text_color(p.text_muted)
                    .child(note.clone()),
                vlite_ui::motion::FAST,
            )
            .into_any_element(),
            None => self.info_line(p, cx).into_any_element(),
        }
    }

    /// 地址 + 图片信息。
    ///
    /// 整行"可伸缩 + 最小宽 0"：地址再长也只在目录部分省略，
    /// 不会把右侧的尺寸、缩放倍率与页码挤出可视区。
    fn info_line(&mut self, p: &Palette, cx: &mut Context<Self>) -> impl IntoElement {
        let with_path = self.pathbar_on;
        let density = density_for(self.view.viewport.0, with_path);
        // 先把依赖 `self.meta` 的纯计算落成 owned 值：`render_path_segment` 要
        // `&mut self`（复制路径时写提示条），`meta` 的借用不能横跨它。
        let meta_line = meta_text(self.meta.as_ref(), density);
        let portrait = is_portrait(self.meta.as_ref());

        let mut row = div()
            .flex_1()
            .min_w(px(0.))
            .flex()
            .items_center()
            .gap_3()
            .overflow_hidden()
            .text_xs()
            .text_color(p.text_muted);

        if with_path {
            row = row.child(self.render_path_segment(p, cx));
        }
        // 主信息不参与收缩：它被切掉就失去意义了，省略只留给地址的目录段
        row = row.child(div().flex_shrink_0().child(meta_line));
        // 竖拍标记：只有真拿到尺寸才给，不显示猜出来的信息
        if portrait && density != Density::Minimal {
            row = row.child(badge(p, "竖", Tone::Neutral).self_center());
        }
        row
    }
}

/// 图片信息文本，按密度裁剪：读不到元信息时给出占位说明，不显示空白。
fn meta_text(meta: Option<&ImageMeta>, density: Density) -> String {
    match meta {
        Some(meta) => match density {
            Density::Full => format!(
                "{} · {} · {}",
                meta.dimensions(),
                meta.format,
                meta.size_text()
            ),
            Density::Compact => format!("{} · {}", meta.dimensions(), meta.format),
            Density::Minimal => meta.dimensions(),
        },
        None => "无法读取图片信息".to_string(),
    }
}

/// 图片是不是竖着显示的。
///
/// `ImageMeta` 里的宽高是**已按 EXIF 方向校正**的显示尺寸，
/// 所以宽小于高就等于竖着显示，不用再单独去读 EXIF 标签。
fn is_portrait(meta: Option<&ImageMeta>) -> bool {
    match meta {
        Some(meta) => meta.width > 0 && meta.height > 0 && meta.width < meta.height,
        None => false,
    }
}

#[cfg(test)]
mod tests {
    // 顶层 `use gpui_kit::*;` 把 gpui 的同名 `test` 宏（UI 测试用的）带进了作用域，
    // 这里要的是标准库的内建 `#[test]`，必须先把它遮住。
    use core::prelude::v1::test;

    use super::density_for;
    use super::is_portrait;
    use super::meta_text;
    use super::Density;
    // ImageMeta 由文件顶部的 `use super::meta::ImageMeta;` 引进来，
    // 测试模块再写一遍路径会指向 `viewer::info::meta`（不存在）。
    use super::ImageMeta;

    /// 造一份元信息：宽高与字节数都可控。
    fn meta(width: u32, height: u32, bytes: u64) -> ImageMeta {
        ImageMeta {
            width,
            height,
            bytes,
            format: "JPEG",
            modified: None,
            orientation: 1,
            exif: Default::default(),
        }
    }

    /// 信息行是"尺寸 · 格式 · 大小"，顺序固定。
    #[test]
    fn meta_text_lists_dimensions_format_and_size() {
        let m = meta(1600, 2400, 128 * 1024);
        assert_eq!(
            meta_text(Some(&m), Density::Full),
            "1600 × 2400 · JPEG · 128 KB"
        );
    }

    /// 紧凑档砍掉体积，只留尺寸与格式——
    /// 这两项决定"图能不能看清"，体积不决定。
    #[test]
    fn compact_density_drops_size() {
        let m = meta(1600, 2400, 128 * 1024);
        assert_eq!(meta_text(Some(&m), Density::Compact), "1600 × 2400 · JPEG");
    }

    /// 极简档只留尺寸，且读不到元信息时仍给占位说明，不能是空字符串。
    #[test]
    fn minimal_density_keeps_only_dimensions() {
        let m = meta(1600, 2400, 128 * 1024);
        assert_eq!(meta_text(Some(&m), Density::Minimal), "1600 × 2400");
        assert_eq!(meta_text(None, Density::Minimal), "无法读取图片信息");
    }

    /// 密度断点：520 / 420 / 200 三档，边界值归入更宽的一档。
    ///
    /// 不含地址时，再怎么窄也至少留一档——底栏只剩信息，不能被压成空白。
    #[test]
    fn density_breakpoints() {
        assert_eq!(density_for(900., false), Density::Full);
        assert_eq!(density_for(520., false), Density::Full);
        assert_eq!(density_for(519., false), Density::Compact);
        assert_eq!(density_for(420., false), Density::Compact);
        assert_eq!(density_for(419., false), Density::Minimal);
        assert_eq!(density_for(0., false), Density::Minimal);
    }

    /// 带地址时，地址段预留的宽度要从可用宽度里扣掉，
    /// 否则宽窗口里看着放得下、一渲染就互相挤成省略号。
    #[test]
    fn path_segment_shifts_the_breakpoints() {
        // 900 − 300 = 600 → 全量
        assert_eq!(density_for(900., true), Density::Full);
        // 819 − 300 = 519 → 紧凑；正好卡在断点下面
        assert_eq!(density_for(819., true), Density::Compact);
        // 719 − 300 = 419 → 极简
        assert_eq!(density_for(719., true), Density::Minimal);
        // 499 − 300 = 199 → 仍然是极简，不做第四档；地址段自己被压
        assert_eq!(density_for(499., true), Density::Minimal);
    }

    /// 宽小于高才是竖拍；正方形与横图都不算。
    #[test]
    fn portrait_means_taller_than_wide() {
        assert!(is_portrait(Some(&meta(1200, 1600, 1024))));
        assert!(!is_portrait(Some(&meta(1600, 1200, 1024))));
        assert!(!is_portrait(Some(&meta(1000, 1000, 1024))));
    }

    /// 尺寸读不到时不能判成竖拍：那是猜出来的信息。
    #[test]
    fn unknown_size_is_not_treated_as_portrait() {
        assert!(!is_portrait(None));
        assert!(!is_portrait(Some(&meta(0, 1600, 1024))));
    }
}
