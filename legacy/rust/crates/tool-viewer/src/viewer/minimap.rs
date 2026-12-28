//! 右下角的导航图（minimap）：放大到看不全时，告诉用户"现在在看哪儿"。
//!
//! 只在图溢出视口时出现——整张图都看得见的时候，导航图没有任何信息量，
//! 反而白占一块画面。
//!
//! ## 为什么缩略图单独解一张
//!
//! 缩略图条用的是 64px（`thumb::THUMB_SIZE`），拉到 132 逻辑像素、
//! 150% 屏幕上就是 198 物理像素，放大三倍必然糊。导航图要让人一眼认出
//! "这是哪一块"，糊成色块就失去意义。所以单独按 [`THUMB_EDGE`] 解一张，
//! 只缓存当前图这一张——比把所有缩略图都提到 192px 省得多。
//!
//! ## 几何为什么全在这里
//!
//! 画在哪里、视口框多大、点一下跳到哪里，三件事共用同一套换算。
//! 分成几处写，改一个忘了另一个，就会出现"框和点击位置差一截"的错位。
//! 这些函数不碰 GPUI，可以直接单测。

use std::sync::Arc;

use gpui_kit::prelude::*;
use gpui_kit::*;
use gpui_kit::{Image, ObjectFit};

use vlite_ui::Palette;

use super::state::{clamp_offset, View};
use super::Viewer;

/// 导航图缩略图的目标边长（源像素）。比显示尺寸大一点，留给高 DPI 屏。
pub const THUMB_EDGE: u32 = 192;

impl Viewer {
    /// 右下角导航图。不需要显示时返回空元素，不占布局。
    ///
    /// 缩略图必须属于**当前**这张图：切图那一瞬间缓存里还是上一张，
    /// 直接画出来会出现"新图的视口框套在旧图的缩略图上"，比留白更让人困惑。
    pub(crate) fn render_minimap(&self, p: &Palette) -> impl IntoElement {
        let thumb = self.current().and_then(|path| match &self.minimap_thumb {
            Some((cached, image)) if cached == path => image.clone(),
            _ => None,
        });
        overlay(p, &self.view, thumb)
    }
}

/// 导航图内容区最长边（逻辑像素）。再大就挡住画面了。
const MAX_EDGE: f32 = 132.;

/// 与画布右下角的间距。
const MARGIN: f32 = 12.;

/// 外框描边宽度。
const BORDER: f32 = 1.;

/// 导航图内容区尺寸：等比缩到 [`MAX_EDGE`] 以内，不放大。
///
/// 不放大是因为小图根本不会显示导航图；真放大反而让 1px 的边框看着发虚。
pub fn frame_size(source: (u32, u32)) -> (f32, f32) {
    let (w, h) = (source.0.max(1) as f32, source.1.max(1) as f32);
    let scale = (MAX_EDGE / w.max(h)).min(1.0);
    ((w * scale).round().max(1.0), (h * scale).round().max(1.0))
}

/// 该不该显示：图必须溢出视口，而且视口得放得下导航图。
///
/// 视口太小时不画，否则导航图会盖住大半个画面，比没有更糟。
pub fn needed(view: &View) -> bool {
    let (iw, ih) = view.display_size();
    if iw <= 0.0 || ih <= 0.0 {
        return false;
    }
    let overflow = iw > view.viewport.0 + 0.5 || ih > view.viewport.1 + 0.5;
    if !overflow {
        return false;
    }
    let (fw, fh) = frame_size(view.source.unwrap_or((1, 1)));
    view.viewport.0 > fw + 2.0 * BORDER + 2.0 * MARGIN
        && view.viewport.1 > fh + 2.0 * BORDER + 2.0 * MARGIN
}

/// 外框（含描边）在画布里的位置与尺寸：`(x, y, w, h)`，贴右下角。
pub fn rect(view: &View) -> (f32, f32, f32, f32) {
    let (fw, fh) = frame_size(view.source.unwrap_or((1, 1)));
    let w = fw + 2.0 * BORDER;
    let h = fh + 2.0 * BORDER;
    (
        view.viewport.0 - MARGIN - w,
        view.viewport.1 - MARGIN - h,
        w,
        h,
    )
}

/// 视口在导航图上的矩形：`(x, y, w, h)`，相对内容区左上角。
///
/// 图在某个方向放得下时，该方向的框铺满整条——那不是"框太大"，
/// 而是"这个方向没有可滚动的余地"，如实画出来才对。
pub fn viewport_rect(view: &View, frame: (f32, f32)) -> (f32, f32, f32, f32) {
    let (iw, ih) = view.display_size();
    if iw <= 0.0 || ih <= 0.0 || frame.0 <= 0.0 || frame.1 <= 0.0 {
        return (0.0, 0.0, 0.0, 0.0);
    }
    let (fx, fy) = (frame.0 / iw, frame.1 / ih);
    let x = (-view.origin.0 * fx).clamp(0.0, frame.0);
    let y = (-view.origin.1 * fy).clamp(0.0, frame.1);
    // 夹进剩余空间：缩放到极限时浮点误差会让框多出零点几像素，越界就会被裁掉一条边
    let w = (view.viewport.0 * fx).clamp(0.0, frame.0 - x);
    let h = (view.viewport.1 * fy).clamp(0.0, frame.1 - y);
    (x, y, w, h)
}

/// 命中测试：画布坐标落在导航图上时，返回相对内容区的坐标。
///
/// 返回 `Some` 就表示这次按下该交给导航图，而不是拖动画面。
/// 放在这里而不是给导航图挂独立的事件处理：画布已经有一整套拖动状态机，
/// 多一个事件源就多一份"谁先收到"的不确定性；一次坐标判断更可控。
pub fn hit(view: &View, point: (f32, f32)) -> Option<(f32, f32)> {
    if !needed(view) {
        return None;
    }
    let (x, y, w, h) = rect(view);
    let inside = point.0 >= x && point.0 <= x + w && point.1 >= y && point.1 <= y + h;
    if !inside {
        return None;
    }
    let (fw, fh) = frame_size(view.source.unwrap_or((1, 1)));
    Some((
        (point.0 - x - BORDER).clamp(0.0, fw),
        (point.1 - y - BORDER).clamp(0.0, fh),
    ))
}

/// 点导航图上的某点后，图片左上角应该在哪（把该点移到视口中心）。
pub fn origin_for_point(view: &View, point: (f32, f32)) -> (f32, f32) {
    let (iw, ih) = view.display_size();
    let (fw, fh) = frame_size(view.source.unwrap_or((1, 1)));
    if iw <= 0.0 || ih <= 0.0 || fw <= 0.0 || fh <= 0.0 {
        return view.origin;
    }
    let target = ((point.0 / fw) * iw, (point.1 / fh) * ih);
    let origin = (
        view.viewport.0 / 2.0 - target.0,
        view.viewport.1 / 2.0 - target.1,
    );
    // 用自动夹取：导航图跳转是"重新定位"，不是拖拽，居中优先
    clamp_offset(origin, (iw, ih), view.viewport)
}

/// 画导航图。`thumb` 还没生成好时先画底块，不闪。
pub fn overlay(p: &Palette, view: &View, thumb: Option<Arc<Image>>) -> AnyElement {
    if !needed(view) {
        return div().into_any_element();
    }
    let frame = frame_size(view.source.unwrap_or((1, 1)));
    let (x, y, w, h) = rect(view);

    let mut frame_el = div()
        .absolute()
        .left(px(x))
        .top(px(y))
        .w(px(w))
        .h(px(h))
        .rounded(p.radius_control)
        .overflow_hidden()
        .border_1()
        .border_color(p.border)
        .bg(p.surface);

    if let Some(image) = thumb {
        frame_el = frame_el.child(thumb_layer(image, frame));
    }

    frame_el
        .child(
            div()
                .absolute()
                .left(px(BORDER))
                .top(px(BORDER))
                .w(px(frame.0))
                .h(px(frame.1))
                .child(view_indicator(p, view, frame)),
        )
        .into_any_element()
}

/// 视口框：主色 2px。图本身什么颜色都可能，只有主色能在明暗底上都站得住。
/// 框最小给 6px，否则缩到极限时它细成一条线，等于没画。
fn view_indicator(p: &Palette, view: &View, frame: (f32, f32)) -> Div {
    let (vx, vy, vw, vh) = viewport_rect(view, frame);
    div()
        .absolute()
        .left(px(vx))
        .top(px(vy))
        .w(px(vw.max(6.0).min(frame.0 - vx)))
        .h(px(vh.max(6.0).min(frame.1 - vy)))
        .border_2()
        .border_color(p.primary)
}

/// 导航图缩略也是异步解出来的：淡入，避免放大后突然蹦出一块。
fn thumb_layer(image: Arc<Image>, frame: (f32, f32)) -> impl IntoElement {
    vlite_ui::motion::fade_in(
        "minimap-thumb",
        div()
            .absolute()
            .left(px(BORDER))
            .top(px(BORDER))
            .w(px(frame.0))
            .h(px(frame.1))
            .child(
                img(image)
                    .w(px(frame.0))
                    .h(px(frame.1))
                    .object_fit(ObjectFit::Fill),
            ),
        vlite_ui::motion::BASE,
    )
}

#[cfg(test)]
mod tests {
    // 刻意不写 `use super::*`：`gpui_kit::*` 里也有一个 `test` 属性宏，
    // glob 进来会把 `#[test]` 抢过去，展开成 gpui 的异步测试宏再套 `#[test]`，
    // 直接撞上递归上限。只取真正要用的几何函数。
    use super::{frame_size, hit, needed, origin_for_point, rect, viewport_rect};
    use crate::viewer::state::{View, Zoom};

    /// 造一个"4000×3000 的图放在 800×600 视口里、放大到 2 倍"的视图。
    fn zoomed_view() -> View {
        let mut view = View::new();
        view.zoom = Zoom::Scale(2.0);
        view.source = Some((4000, 3000));
        view.scale_factor = 1.0;
        view.scale = 2.0;
        view.viewport = (800.0, 600.0);
        view.origin = (-1000.0, -500.0);
        view
    }

    /// 内容区最长边不超过上限，且保持宽高比。
    #[test]
    fn frame_keeps_aspect_and_respects_ceiling() {
        assert_eq!(frame_size((4000, 3000)), (132.0, 99.0));
        assert_eq!(frame_size((3000, 4000)), (99.0, 132.0));
        assert_eq!(frame_size((132, 66)), (132.0, 66.0));
    }

    /// 小图不放大：源本来就比上限小，就按原尺寸。
    #[test]
    fn frame_never_upscales_small_sources() {
        assert_eq!(frame_size((60, 40)), (60.0, 40.0));
        // 边长 0 的异常输入不能算出 0 尺寸的框（会除零）
        assert_eq!(frame_size((0, 0)), (1.0, 1.0));
    }

    /// 整图可见时不出导航图——没有信息量，白占地方。
    #[test]
    fn minimap_hidden_when_whole_image_visible() {
        let mut view = View::new();
        view.source = Some((4000, 3000));
        view.viewport = (800.0, 600.0);
        view.scale = 0.2; // 适应窗口：800×600
        view.origin = (0.0, 0.0);
        assert!(!needed(&view));
    }

    /// 溢出就显示，并且贴右下角、留 12px 边距。
    #[test]
    fn minimap_sits_in_the_bottom_right_corner() {
        let view = zoomed_view();
        assert!(needed(&view));
        let (x, y, w, h) = rect(&view);
        assert!((x + w - (800.0 - 12.0)).abs() < 1e-4, "右边距不对：{x}+{w}");
        assert!((y + h - (600.0 - 12.0)).abs() < 1e-4, "下边距不对：{y}+{h}");
        // 外框 = 内容区 + 两侧 1px 描边
        assert!((w - (132.0 + 2.0)).abs() < 1e-4);
    }

    /// 视口框换算：图片往左上拖了多少，框就往左上走多少。
    #[test]
    fn viewport_rect_follows_origin() {
        let view = zoomed_view();
        let frame = frame_size((4000, 3000));
        let (x, y, w, h) = viewport_rect(&view, frame);

        // 图片显示尺寸 8000×6000，视口 800×600 → 框占 1/10
        assert!((w - frame.0 / 10.0).abs() < 1e-4, "宽度不对：{w}");
        assert!((h - frame.1 / 10.0).abs() < 1e-4, "高度不对：{h}");
        // origin.x = -1000 → 已看过的部分 = 1000 / 8000 = 12.5%
        assert!((x - frame.0 * 0.125).abs() < 1e-4, "横向位置不对：{x}");
        // origin.y = -500 → 500 / 6000
        assert!(
            (y - frame.1 * (500.0 / 6000.0)).abs() < 1e-4,
            "纵向位置不对：{y}"
        );
    }

    /// 某个方向放得下时，框铺满那一条，而不是缩成一点。
    #[test]
    fn viewport_rect_fills_axis_that_fits() {
        let mut view = View::new();
        view.source = Some((1000, 4000));
        view.viewport = (800.0, 600.0);
        view.scale = 0.8; // 宽 800 正好铺满，高 3200 溢出
        view.origin = (0.0, -300.0);

        let frame = frame_size((1000, 4000));
        let (x, _, w, h) = viewport_rect(&view, frame);

        assert!((x - 0.0).abs() < 1e-4, "宽度放得下时不该偏移：{x}");
        assert!((w - frame.0).abs() < 1e-4, "宽度放得下时应铺满：{w}");
        assert!(h < frame.1, "高度溢出时框应短于整条：{h}");
    }

    /// 视口框不能超出导航图（浮点误差会多出零点几像素）。
    #[test]
    fn viewport_rect_never_overflows_the_frame() {
        let mut view = zoomed_view();
        // 拖到最右下角：origin = viewport - display
        view.origin = (800.0 - 8000.0, 600.0 - 6000.0);
        let frame = frame_size((4000, 3000));
        let (x, y, w, h) = viewport_rect(&view, frame);
        assert!(x + w <= frame.0 + 1e-4, "右边越界：{} > {}", x + w, frame.0);
        assert!(y + h <= frame.1 + 1e-4, "下边越界：{} > {}", y + h, frame.1);
    }

    /// 命中测试：框内返回相对坐标，框外返回 None。
    #[test]
    fn hit_only_inside_the_frame() {
        let view = zoomed_view();
        let (x, y, w, h) = rect(&view);
        let center = (x + w / 2.0, y + h / 2.0);
        let got = hit(&view, center).expect("中心点应在框内");
        let frame = frame_size((4000, 3000));
        assert!((got.0 - frame.0 / 2.0).abs() < 1e-3, "{got:?}");
        assert!((got.1 - frame.1 / 2.0).abs() < 1e-3, "{got:?}");
        assert!(hit(&view, (0.0, 0.0)).is_none(), "左上角不该命中");
    }

    /// 点导航图中心：视口应该移到图片正中间。
    #[test]
    fn clicking_center_centers_the_view() {
        let view = zoomed_view();
        let frame = frame_size((4000, 3000));
        let origin = origin_for_point(&view, (frame.0 / 2.0, frame.1 / 2.0));

        // 居中：origin = (viewport - display) / 2
        assert!(
            (origin.0 - (800.0 - 8000.0) / 2.0).abs() < 1e-3,
            "{origin:?}"
        );
        assert!(
            (origin.1 - (600.0 - 6000.0) / 2.0).abs() < 1e-3,
            "{origin:?}"
        );
    }

    /// 点左上角：图片左上角贴住视口左上角，不留白边。
    #[test]
    fn clicking_corner_clamps_to_the_edge() {
        let view = zoomed_view();
        let origin = origin_for_point(&view, (0.0, 0.0));
        assert_eq!(origin, (0.0, 0.0));
    }
}
