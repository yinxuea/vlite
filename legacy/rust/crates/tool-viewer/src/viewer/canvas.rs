//! 画布：把当前图片按视图状态摆到画布上。
//!
//! 只负责"画"，不负责"改状态"——所有缩放/平移都先落在 [`View`] 上，
//! 这里再把它翻译成定位与尺寸。

use std::path::PathBuf;
use std::sync::Arc;

use gpui_kit::prelude::*;
use gpui_kit::Image;
use gpui_kit::*;

use vlite_ui::Palette;

use super::layout::Layout;
use super::scaled::ScaledImage;
use super::state::View;

/// 画布区域在窗口里的纵向偏移：上面是自绘标题栏。
///
/// 鼠标与滚轮事件的坐标是**窗口坐标**，换算成画布坐标要减掉这一段。
pub const CANVAS_TOP: f32 = vlite_ui::titlebar::HEIGHT;

/// 画布可用尺寸：窗口客户区减去界面框架。
///
/// 全屏时没有标题栏、缩略图条与底栏，画布从窗口顶端开始、占满整屏；
/// 普通模式下**哪几条带占位置由 [`Layout`] 按窗口高度与用户偏好决定**——
/// 窗口被拖矮时先收缩略图条、再收底栏，画布不会只剩一条缝。
///
/// 只有这一份实现：`viewer.rs` 的渲染与 `fullscreen.rs` 的切换都调它。
/// 两处各写一遍时，改了一处忘了另一处，切全屏后画面就会错位。
pub fn viewport(
    immersive: bool,
    window_size: (f32, f32),
    strip: bool,
    strip_height: f32,
) -> (f32, f32) {
    Layout::with_strip_height(window_size, immersive, strip, strip_height).viewport(window_size)
}

/// 画布上要画的三份图片数据。
///
/// - `shown`：当前真正画出来的图片（已解码完成）。`None` 表示还没有可画的图。
/// - `target`：用户翻到的目标图片。可能与 `shown` 不同——目标还在解码时，
///   画布继续显示 `shown`，这是不闪烁的关键。
/// - `target_path` / `source_known`：目标尺寸读不到时（TIFF 等）回落到
///   GPUI 的路径加载；首帧虽然还没解码，但尺寸已知，不能回落。
pub struct CanvasSource {
    pub shown: Option<Arc<ScaledImage>>,
    pub target: Option<Arc<ScaledImage>>,
    pub target_path: Option<PathBuf>,
    pub source_known: bool,
}

/// 画布内容。
///
/// - `source`：三份图片数据与回落信息（见 [`CanvasSource`]）。
/// - `rotated`：用户手动旋转后的图。`Some` 时优先画它。
/// - `view`：当前的缩放与平移状态。
/// - `error`：无法显示的原因。`Some` 时画错误提示而不是图片。
pub fn content(
    p: &Palette,
    source: CanvasSource,
    rotated: Option<Arc<Image>>,
    view: &View,
    error: Option<&str>,
) -> impl IntoElement {
    let CanvasSource {
        shown,
        target,
        target_path,
        source_known,
    } = source;
    match error {
        Some(reason) => error_panel(p, reason).into_any_element(),
        None => match rotated {
            Some(image) => rotated_image(image, view),
            None => match (shown, target) {
                // 尺寸读不到（TIFF 等）：算不出位置，交给 GPUI 自己适应窗口。
                // 首帧虽然 `view.source` 也还是 None，但 `pending_dims` 已经知道尺寸，
                // 不能走这里，否则又让 GPUI 全分辨率解一次。
                (_, _) if !source_known => match target_path {
                    Some(path) => img(path)
                        .max_w_full()
                        .max_h_full()
                        .object_fit(ObjectFit::Contain)
                        .into_any_element(),
                    None => empty_panel(p).into_any_element(),
                },
                // 目标图已经解码好：直接画它。`RenderImage` 同步可用，
                // 不需要再订阅 GPUI 的异步资源加载器。
                (_, Some(target)) => placed(&target, view).into_any_element(),
                // 目标还没好：继续画旧图，等 `ensure_scaled` 完成后再切。
                (Some(shown), None) => placed(&shown, view).into_any_element(),
                // 尺寸已知但还没有任何图块：正在解码（大图首开要等十几秒），
                // 不能写"没有可显示的图片"——那读起来像坏了。
                (None, None) if source_known => loading_panel(p).into_any_element(),
                (None, None) => empty_panel(p).into_any_element(),
            },
        },
    }
}

/// 把一块已解码的图块摆到画布上。
///
/// 图块只覆盖源图的一个矩形，位置要用它的 `region` 算，不能用整图的
/// `display_size()`——否则放大后只解了一小块，却被当成整图拉到全屏。
fn placed(image: &ScaledImage, view: &View) -> impl IntoElement {
    let scale = view.scale;
    let (ox, oy) = view.origin;
    let region = image.region;
    let x = ox + region.x as f32 * scale;
    let y = oy + region.y as f32 * scale;
    let w = region.width as f32 * scale;
    let h = region.height as f32 * scale;
    img(ImageSource::Render(image.render.clone()))
        .absolute()
        .left(px(x))
        .top(px(y))
        .w(px(w))
        .h(px(h))
        .object_fit(ObjectFit::Fill)
}

/// 手动旋转后的图：数据已在内存里，同步可取，不需要走资源缓存。
fn rotated_image(image: Arc<Image>, view: &View) -> AnyElement {
    let (w, h) = view.display_size();
    let (x, y) = view.origin;
    img(ImageSource::Image(image))
        .absolute()
        .left(px(x))
        .top(px(y))
        .w(px(w))
        .h(px(h))
        .object_fit(ObjectFit::Contain)
        .into_any_element()
}

/// 无法显示时的提示面板。
fn error_panel(p: &Palette, reason: &str) -> impl IntoElement {
    div()
        .flex_1()
        .flex()
        .flex_col()
        .items_center()
        .justify_center()
        .gap_2()
        .child(div().text_sm().text_color(p.text).child("无法显示这张图片"))
        .child(
            div()
                .text_xs()
                .text_color(p.text_muted)
                .child(reason.to_string()),
        )
}

/// 没有图片时的占位。
fn empty_panel(p: &Palette) -> impl IntoElement {
    div()
        .flex_1()
        .flex()
        .items_center()
        .justify_center()
        .text_sm()
        .text_color(p.text_muted)
        .child("没有可显示的图片")
}

/// 首图解码中的占位。慢图（大 BMP 要十几秒）期间它是唯一可见的反馈。
///
/// 带旋转的 Spinner 而不是一行干等文字：解码可能要十几秒，静态文案看着像卡死；
/// 转动明确表示"在干活"。时长与缓动由 Spinner 自带，不在此处写死（R10）。
fn loading_panel(p: &Palette) -> impl IntoElement {
    use gpui_kit::component::spinner::Spinner;
    use gpui_kit::component::Sizable;

    div()
        .flex_1()
        .flex()
        .flex_col()
        .items_center()
        .justify_center()
        .gap_3()
        .child(Spinner::new().with_size(px(22.)).color(p.brand))
        .child(div().text_sm().text_color(p.text_muted).child("正在解码…"))
}

#[cfg(test)]
mod tests {
    // 顶层有 `use gpui_kit::*` 的 glob 导入，会把 gpui 的同名 `test` 宏带进来，
    // 这里要标准库的内建属性，先遮住。
    use core::prelude::v1::test;

    use super::{viewport, CANVAS_TOP};
    use crate::viewer::{chrome_height, BAR_HEIGHT, STRIP_HEIGHT};

    /// 沉浸模式：画布占满整个客户区。
    #[test]
    fn immersive_canvas_fills_the_window() {
        assert_eq!(
            viewport(true, (800., 600.), true, STRIP_HEIGHT),
            (800., 600.)
        );
    }

    /// 普通模式：画布减掉标题栏、缩略图条与底栏，且与 chrome_height 同源。
    #[test]
    fn normal_canvas_excludes_chrome() {
        let (w, h) = viewport(false, (800., 600.), true, STRIP_HEIGHT);
        assert_eq!(w, 800.);
        assert!(
            (h - (600. - chrome_height())).abs() < 1e-4,
            "画布高度不对：{h}"
        );
        // 三个部分都要算进去：少算一段，画布就会压到底栏底下
        assert!((chrome_height() - (CANVAS_TOP + STRIP_HEIGHT + BAR_HEIGHT)).abs() < 1e-4);
    }

    /// 关掉缩略图条后画布变高：偏好必须真的换算成几何，而不只是不画。
    #[test]
    fn hidden_bands_give_height_back_to_canvas() {
        let full = viewport(false, (800., 600.), true, STRIP_HEIGHT);
        let hidden = viewport(false, (800., 600.), false, STRIP_HEIGHT);
        assert!(
            (hidden.1 - full.1 - STRIP_HEIGHT).abs() < 1e-4,
            "隐藏缩略图条应腾出 {STRIP_HEIGHT}px，实际 {}px",
            hidden.1 - full.1
        );
    }

    /// 窗口太矮时画布高度至少 1，不能算成 0 或负数。
    #[test]
    fn canvas_height_never_goes_negative() {
        assert_eq!(viewport(false, (800., 10.), true, STRIP_HEIGHT).1, 1.);
    }
}
