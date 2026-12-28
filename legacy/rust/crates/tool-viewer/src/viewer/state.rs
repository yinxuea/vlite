//! 图片查看器的视图状态：缩放档位、实际倍率与平移偏移。
//!
//! 这里的函数**全是纯算术，不碰 GPUI**。缩放锚点与平移夹取必须能单测——
//! 它们是算术题，靠"手动拖一拖看对不对"验证不了。
//!
//! ## 坐标约定
//!
//! - **画布坐标**：原点在画布左上角，单位是逻辑像素（GPUI 的 `px`）。
//! - **源像素**：图片文件里的真实像素。
//! - `scale` = 逻辑像素 / 源像素，即"一个源像素在屏幕上占多少逻辑像素"。
//!
//! HiDPI 下 `scale_factor`（物理像素 / 逻辑像素）大于 1，所以
//! **1:1（源像素 = 物理像素）对应的 `scale` 是 `1 / scale_factor`**，不是 1。
//! 这是"100%"在 150% 缩放屏幕上仍然正确的关键。

/// 缩放档位。
#[derive(Clone, Copy, PartialEq, Debug)]
pub enum Zoom {
    /// 适应窗口：整图可见。
    FitWindow,
    /// 适应宽度：宽度铺满画布，高度可以溢出。
    FitWidth,
    /// 手动倍率。`1.0` = 1:1（一个源像素占一个物理像素）。
    Scale(f32),
}

/// 手动缩放的倍率下限（1%）与上限（6400%）。
///
/// 下限 1%：500MB 大图缩到 1% 才看得全景，5% 时还只能看到局部。
/// 上限 64 倍：ROI 解码只解视口覆盖的源区域，内存不随倍率增长；
/// 再往上插值也只是马赛克，没有新信息。
pub const FACTOR_MIN: f32 = 0.01;
pub const FACTOR_MAX: f32 = 64.0;

impl Zoom {
    /// 切换目标：适应窗口 ↔ 1:1。
    ///
    /// 双击画布与 `F` 键共用这条规则。写在 `Zoom` 上而不是各写一份，
    /// 是为了让"两个入口行为一致"成为类型层面的保证，而不是注释里的约定。
    /// 从适应宽度切过来也回适应窗口——用户想要的是"回到能看全图"。
    pub fn toggled_fit(self) -> Self {
        match self {
            Zoom::FitWindow => Zoom::Scale(1.0),
            _ => Zoom::FitWindow,
        }
    }
}

/// 一张图当前的呈现状态。
#[derive(Clone, Copy, Debug)]
pub struct View {
    /// 用户选的档位。
    pub zoom: Zoom,
    /// 当前生效的倍率（逻辑像素 / 源像素）。
    pub scale: f32,
    /// 手动等效倍率（相对 1:1）。
    ///
    /// 缩放档位是"用户意图"，这个数是"意图折算成 1:1 的倍数"。
    /// 从适应窗口档按 `+` 时要以它为基准，否则第一下会跳变
    /// （适应窗口的实际倍率可能是 8%，直接乘 1.25 也只有 10%）。
    pub factor: f32,
    /// 图片左上角在画布里的位置（逻辑像素）。
    pub origin: (f32, f32),
    /// 画布尺寸（逻辑像素）。平移夹取要用。
    pub viewport: (f32, f32),
    /// 屏幕缩放比例（物理像素 / 逻辑像素）。渲染时从窗口取。
    pub scale_factor: f32,
    /// 源像素尺寸（已按 EXIF 方向校正）。`None` 表示读不到。
    pub source: Option<(u32, u32)>,
    /// 上一次 [`View::settle`] 已经摆位过的源尺寸。
    ///
    /// 存在的理由：渲染每帧都跑，无条件夹取会把用户刚拖开的图按回正中，
    /// 表现就是"适应窗口时拖了跟没拖一样"。只在**换了图**（源尺寸变化、
    /// `reset` 清空本字段）时重新摆位。
    ///
    /// **不能把倍率也记进 key**：滚轮缩放会改倍率，那时若夹一次，图会被
    /// 按回视口里——用户把图拖到空白处再滚滚轮，画面会突然跳回去。
    /// 缩放是画布式操作，倍率变了也不夹取（见 [`View::zoom_by`]）。
    last_settled: Option<(u32, u32)>,
}

impl View {
    /// 新建一个视图：适应窗口、居中。
    pub fn new() -> Self {
        Self {
            zoom: Zoom::FitWindow,
            scale: 1.0,
            factor: 1.0,
            origin: (0.0, 0.0),
            viewport: (0.0, 0.0),
            scale_factor: 1.0,
            source: None,
            last_settled: None,
        }
    }

    /// 换图后回到初始状态：适应窗口、居中。
    ///
    /// 不重置的话，从 300% 翻到下一张会看到被裁掉一大半的画面。
    /// 同时清掉几何快照：两张同尺寸的图倍率一样，不清的话下一帧
    /// 会以为"几何没变"，于是接着上一张被拖开的位置，而不是居中。
    pub fn reset(&mut self) {
        self.zoom = Zoom::FitWindow;
        self.scale = 1.0;
        self.factor = 1.0;
        self.origin = (0.0, 0.0);
        self.last_settled = None;
    }

    /// 图片当前的显示尺寸（逻辑像素）。
    pub fn display_size(&self) -> (f32, f32) {
        match self.source {
            Some((w, h)) => (w as f32 * self.scale, h as f32 * self.scale),
            None => (0.0, 0.0),
        }
    }

    /// 按当前档位与画布几何重新算出实际倍率。
    ///
    /// 必须在知道画布尺寸之后调用——适应类档位的倍率取决于画布。
    pub fn resolve(&mut self, source: Option<(u32, u32)>, viewport: (f32, f32)) {
        self.source = source;
        self.viewport = viewport;
        let geometry = match (source, self.zoom) {
            // 小图"适应窗口"不放大超过 1:1（物理像素）：100×100 铺满窗口只会糊。
            // 窗口再大也不该超过原始清晰度——这是 f4 的验收口径。
            (Some(s), Zoom::FitWindow) => {
                fit_window_scale(s, viewport).min(actual_scale(self.scale_factor))
            }
            (Some(s), Zoom::FitWidth) => fit_width_scale(s, viewport.0),
            // 手动档不依赖几何；读不到尺寸时退回 1:1
            (_, Zoom::Scale(_)) | (None, _) => 1.0,
        };
        self.scale = scale_for(self.zoom, self.scale_factor, geometry);
        self.factor = match self.zoom {
            Zoom::Scale(f) => f,
            _ => self.scale * self.scale_factor,
        };
    }

    /// 把平移偏移夹回合理范围。
    pub fn clamp(&mut self) {
        let (iw, ih) = self.display_size();
        self.origin = clamp_offset(self.origin, (iw, ih), self.viewport);
    }

    /// 拖动平移：把图片左上角挪到 `origin` 并夹进合法范围。
    ///
    /// 用的是拖动专用的夹取（[`clamp_offset_panned`]），放得下的图也能挪，
    /// 所以"适应窗口"状态下按住左键同样有反馈。
    pub fn pan_to(&mut self, origin: (f32, f32)) {
        let (iw, ih) = self.display_size();
        self.origin = clamp_offset_panned(origin, (iw, ih), self.viewport);
    }

    /// 渲染收尾：**只在换了图的时候**重新摆位。
    ///
    /// 换图（`reset` 清掉快照）时夹一次，让新图首帧居中。其余情况什么都不做：
    /// - 用户拖开图之后每帧都夹取会把图按回正中，拖动等于失效；
    /// - 缩放改变了倍率，但那是画布式操作——光标锚点已经算好了新 origin，
    ///   再夹一次会把拖到空白处、正放大看的图突然弹回视口（见 [`View::zoom_by`]）。
    ///
    /// 窗口尺寸变化由 [`View::resize`] 自己夹；切档由 [`View::set_zoom`] 夹。
    pub fn settle(&mut self) {
        let Some(source) = self.source else {
            return;
        };
        if self.last_settled == Some(source) {
            return;
        }
        self.last_settled = Some(source);
        self.clamp();
    }

    /// 画布尺寸变了（窗口拖大拖小 / 进出全屏）。
    ///
    /// 手动档位要保住**画面中心对应的源像素**：正在看 300% 的某个角落，
    /// 把窗口拖大时那个角落不该被甩出视野。适应类档位不需要——
    /// 它们本来就该按新画布重铺，随后由 [`View::clamp`] 把整图居中。
    ///
    /// 必须在 [`View::resolve`] **之前**调用：这里用的是旧倍率，
    /// resolve 之后倍率就换成新档位的了。
    ///
    /// 首帧（视口还是 0）只记录尺寸，不做锚点换算——此时没有"旧中心"可言。
    pub fn resize(&mut self, viewport: (f32, f32)) {
        let old = self.viewport;
        self.viewport = viewport;

        let changed = (old.0 - viewport.0).abs() >= 0.5 || (old.1 - viewport.1).abs() >= 0.5;
        if !changed || old.0 <= 0. || old.1 <= 0. || self.scale <= 0. {
            return;
        }
        if matches!(self.zoom, Zoom::Scale(_)) {
            let center = (
                (old.0 / 2. - self.origin.0) / self.scale,
                (old.1 / 2. - self.origin.1) / self.scale,
            );
            self.origin = (
                viewport.0 / 2. - center.0 * self.scale,
                viewport.1 / 2. - center.1 * self.scale,
            );
        }
        self.clamp();
    }

    /// 按倍率缩放（倍数相对 1:1），保持光标下的源像素不动。
    ///
    /// `cursor` 是光标在画布里的位置。缩放前后光标下的源像素不变，
    /// 用户放大时想看的细节就不会跑掉。
    pub fn zoom_by(&mut self, factor: f32, cursor: (f32, f32)) {
        let old_scale = self.scale;
        let new_factor = (self.factor * factor).clamp(FACTOR_MIN, FACTOR_MAX);
        self.zoom = Zoom::Scale(new_factor);
        // 先按新档位算倍率，再用旧倍率做锚点换算
        let source = self.source;
        let viewport = self.viewport;
        self.resolve(source, viewport);
        // 不 clamp：画布式拖动下，缩放只做光标锚点换算，不能把用户拖开的位置
        // 按回视口里。首帧/换图的居中由 `settle()` 在几何变化时负责。
        self.origin = anchored_origin(cursor, self.origin, old_scale, self.scale);
    }

    /// 切换到指定档位，保持画面中心不动，并把图夹回视口。
    ///
    /// 与 [`View::zoom_by`] 不同：切档是明确的"重新摆好画面"操作，
    /// 用户按 F / 点工具栏就是想看整张图，不该沿用拖动留下的偏移。
    pub fn set_zoom(&mut self, zoom: Zoom) {
        let cursor = self.viewport_center();
        let old_scale = self.scale;
        self.zoom = zoom;
        let source = self.source;
        let viewport = self.viewport;
        self.resolve(source, viewport);
        self.origin = anchored_origin(cursor, self.origin, old_scale, self.scale);
        self.clamp();
    }

    /// 画布中心（缩放锚点用）。
    pub fn viewport_center(&self) -> (f32, f32) {
        (self.viewport.0 / 2.0, self.viewport.1 / 2.0)
    }
}

impl Default for View {
    fn default() -> Self {
        Self::new()
    }
}

/// 适应窗口的倍率（逻辑像素 / 源像素）。
pub fn fit_window_scale(source: (u32, u32), viewport: (f32, f32)) -> f32 {
    let (w, h) = (source.0.max(1) as f32, source.1.max(1) as f32);
    (viewport.0 / w).min(viewport.1 / h)
}

/// 适应宽度的倍率。
pub fn fit_width_scale(source: (u32, u32), viewport_width: f32) -> f32 {
    let w = source.0.max(1) as f32;
    viewport_width / w
}

/// 1:1（源像素 = 物理像素）对应的逻辑倍率。
pub fn actual_scale(scale_factor: f32) -> f32 {
    if scale_factor > 0.0 {
        1.0 / scale_factor
    } else {
        1.0
    }
}

/// 档位对应的逻辑倍率（逻辑像素 / 源像素）。
///
/// `Scale(f)` 里的 `f` 是相对 1:1 的倍数，所以要除以屏幕缩放比例；
/// 适应类档位直接用几何算出来的值。
pub fn scale_for(zoom: Zoom, scale_factor: f32, geometry_scale: f32) -> f32 {
    match zoom {
        Zoom::FitWindow | Zoom::FitWidth => geometry_scale,
        Zoom::Scale(f) => actual_scale(scale_factor) * f,
    }
}

/// 缩放后图片左上角的新位置：保持光标下的源像素不动。
///
/// 设光标在画布坐标 `cursor`，图片左上角在 `origin`，
/// 缩放前后倍率 `old → new`，则
/// `new_origin = cursor - (cursor - origin) * (new / old)`。
pub fn anchored_origin(
    cursor: (f32, f32),
    origin: (f32, f32),
    old_scale: f32,
    new_scale: f32,
) -> (f32, f32) {
    if old_scale <= 0.0 {
        return origin;
    }
    let ratio = new_scale / old_scale;
    (
        cursor.0 - (cursor.0 - origin.0) * ratio,
        cursor.1 - (cursor.1 - origin.1) * ratio,
    )
}

/// 夹取平移偏移（自动路径用）。
///
/// 自动路径 = 换图、切档、缩放、窗口尺寸变化。这些时刻用户没有"手正按着"，
/// 图放得下就该居中摆好，而不是停在上一张图留下的位置。
///
/// - 图片比视口小：该方向居中，不允许拖（拖了也没地方去）。
/// - 图片比视口大：贴边为准，不留白边（图像始终盖住视口）。
///
/// **拖动走 [`clamp_offset_panned`]**，两者不同，别混用。
pub fn clamp_offset(offset: (f32, f32), image: (f32, f32), viewport: (f32, f32)) -> (f32, f32) {
    (
        clamp_axis(offset.0, image.0, viewport.0),
        clamp_axis(offset.1, image.1, viewport.1),
    )
}

/// 单个轴的夹取。
fn clamp_axis(offset: f32, image: f32, viewport: f32) -> f32 {
    if image <= viewport {
        // 放得下：居中
        (viewport - image) / 2.0
    } else {
        // 放不下：图像左上角在 [-溢出量, 0] 之间，保证不露白边
        offset.clamp(viewport - image, 0.0)
    }
}

/// 拖动平移：画布式，**不夹取**。
///
/// 图片是画布上的一张内容，用户可以把它拖到任何位置、整张拖出视口。
/// 旧规则"图不许离开视口"在放大时勉强能用，但缩小后等于把图锁死，
/// 和画布的手感完全相反。想回正中，双击或按 `F` 切一次档即可。
///
/// 保留这个函数（而不是直接写 `origin = pos`）是为了让拖动入口和几何测试
/// 有同一个可测的落点；当前实现就是恒等变换。
pub fn clamp_offset_panned(
    offset: (f32, f32),
    _image: (f32, f32),
    _viewport: (f32, f32),
) -> (f32, f32) {
    offset
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 1:1 必须是"源像素 = 物理像素"，与屏幕缩放比例无关。
    ///
    /// 150% 缩放的屏幕上，1 个源像素占 1.5 个物理像素，
    /// 换算成逻辑像素就是 1/1.5 —— 这是 D3 的正解。
    #[test]
    fn actual_size_is_independent_of_dpi() {
        assert!((actual_scale(1.0) - 1.0).abs() < 1e-6);
        assert!((actual_scale(1.5) - 1.0 / 1.5).abs() < 1e-6);
        assert!((actual_scale(2.0) - 0.5).abs() < 1e-6); // 缩放比例异常时退化成 1:1，不能除出 NaN
        assert!((actual_scale(0.0) - 1.0).abs() < 1e-6);
    }

    /// 适应窗口取宽高两个方向里更紧的那个。
    #[test]
    fn fit_window_takes_the_tighter_axis() {
        // 1000x500 的图放进 400x400：宽度是瓶颈
        assert!((fit_window_scale((1000, 500), (400., 400.)) - 0.4).abs() < 1e-6);
        // 500x1000 的图放进 400x400：高度是瓶颈
        assert!((fit_window_scale((500, 1000), (400., 400.)) - 0.4).abs() < 1e-6);
    }

    /// 适应宽度只看宽度，高度不管。
    #[test]
    fn fit_width_ignores_height() {
        assert!((fit_width_scale((1000, 5000), 400.) - 0.4).abs() < 1e-6);
        assert!((fit_width_scale((1000, 100), 400.) - 0.4).abs() < 1e-6);
    }

    /// 缩放锚点：光标下的源像素在缩放前后位置不变。
    #[test]
    fn zoom_keeps_point_under_cursor_fixed() {
        // 图片左上角在画布 (100, 50)，光标在 (300, 250)
        let cursor = (300., 250.);
        let origin = (100., 50.);
        let old_scale = 1.0;
        let new_scale = 2.0;

        let new_origin = anchored_origin(cursor, origin, old_scale, new_scale);

        // 缩放前光标下的源像素
        let src_before = (
            (cursor.0 - origin.0) / old_scale,
            (cursor.1 - origin.1) / old_scale,
        );
        // 缩放后同一源像素应该在光标下
        let after = (
            new_origin.0 + src_before.0 * new_scale,
            new_origin.1 + src_before.1 * new_scale,
        );
        assert!((after.0 - cursor.0).abs() < 1e-4, "x 漂了：{after:?}");
        assert!((after.1 - cursor.1).abs() < 1e-4, "y 漂了：{after:?}");
    }

    /// 缩小也要保持锚点（缩放是双向的）。
    #[test]
    fn zoom_out_also_keeps_anchor() {
        let cursor = (300., 250.);
        let origin = (100., 50.);
        let new_origin = anchored_origin(cursor, origin, 2.0, 1.0);

        let src_before = ((cursor.0 - origin.0) / 2.0, (cursor.1 - origin.1) / 2.0);
        let after = (
            new_origin.0 + src_before.0 * 1.0,
            new_origin.1 + src_before.1 * 1.0,
        );
        assert!((after.0 - cursor.0).abs() < 1e-4);
        assert!((after.1 - cursor.1).abs() < 1e-4);
    }

    /// 图片比视口小：居中，拖不动。
    #[test]
    fn small_image_is_centered_and_cannot_drag() {
        let image = (100., 100.);
        let viewport = (400., 400.);
        let centered = clamp_offset((0., 0.), image, viewport);
        assert!((centered.0 - 150.).abs() < 1e-4);
        assert!((centered.1 - 150.).abs() < 1e-4);

        // 拖到任何位置都还是居中
        let dragged = clamp_offset((999., -999.), image, viewport);
        assert!((dragged.0 - 150.).abs() < 1e-4);
        assert!((dragged.1 - 150.).abs() < 1e-4);
    }

    /// 图片比视口大：不留白边。
    #[test]
    fn large_image_cannot_be_dragged_past_the_edges() {
        let image = (800., 600.);
        let viewport = (400., 400.);
        // 往右上拖到不能再拖
        let clamped = clamp_offset((9999., 9999.), image, viewport);
        assert_eq!(clamped, (0., 0.));
        // 往左下拖到不能再拖
        let clamped = clamp_offset((-9999., -9999.), image, viewport);
        assert_eq!(clamped, (400. - 800., 400. - 600.));
    }

    /// 拖动路径：画布式，图片可以拖到任意位置、整张拖出视口。
    #[test]
    fn panning_is_unbounded_like_a_canvas() {
        let image = (100., 100.);
        let viewport = (400., 400.);
        // 任意偏移都原样保留——没有边界，也允许整张图离开视口。
        for offset in [(9999., 9999.), (-9999., -9999.), (120., 40.)] {
            assert_eq!(clamp_offset_panned(offset, image, viewport), offset);
        }
    }

    /// 自动定位（换图/缩放/改窗口）仍夹取居中；拖动不夹。两者职责不同。
    #[test]
    fn automatic_clamp_still_centers_while_panning_is_free() {
        let image = (800., 600.);
        let viewport = (400., 400.);
        let offset = (9999., -9999.);
        assert_eq!(clamp_offset(offset, image, viewport), (0., 400. - 600.));
        assert_eq!(clamp_offset_panned(offset, image, viewport), offset);
    }

    /// `pan_to` 走拖动夹取：适应窗口的图也挪得动。
    #[test]
    fn pan_to_moves_a_fitting_image() {
        let mut view = View::new();
        view.source = Some((100, 100));
        view.scale = 1.0;
        view.viewport = (400., 400.);
        view.origin = (150., 150.);

        view.pan_to((170., 150.));

        assert_eq!(view.origin, (170., 150.));
    }

    /// 拖开之后，渲染收尾不能把它按回去。
    ///
    /// 渲染每帧都跑，旧代码每帧无条件 `clamp()`——适应窗口的图会被立刻居中，
    /// 用户看到的就是"按住左键拖不动"。这条断言锁住这个坑。
    #[test]
    fn settle_keeps_user_pan_when_geometry_is_unchanged() {
        let mut view = View::new();
        view.source = Some((100, 100));
        view.scale = 1.0;
        view.viewport = (400., 400.);

        // 首帧：几何第一次已知 → 居中
        view.settle();
        assert_eq!(view.origin, (150., 150.));

        // 用户拖开，下一帧几何没变 → 保持拖开的位置
        view.pan_to((170., 150.));
        view.settle();
        assert_eq!(view.origin, (170., 150.));

        // 换图后必须重新居中，而不是沿用上一张被拖开的位置
        view.reset();
        view.settle();
        assert_eq!(view.origin, (150., 150.));
    }

    /// 把图拖到白色区域（原点跑出视口）后缩放，不能再被夹回视口。
    ///
    /// 旧 `settle` 把倍率记进几何快照：滚轮一缩放倍率就变，于是夹一次，
    /// 画面突然跳回视野——用户想看的那块正好被弹走。这里锁住：
    /// 拖动 + 缩放都不夹，只有换图（`reset`）才重新摆位。
    #[test]
    fn zoom_after_panning_into_white_space_stays_put() {
        let mut view = View::new();
        view.zoom = Zoom::Scale(2.0);
        view.factor = 2.0;
        view.source = Some((800, 600));
        view.scale = 2.0;
        view.viewport = (400., 400.);
        view.settle();
        // 拖到画布外：左上角在 (−900, −500)，图片远离视口
        view.pan_to((-900., -500.));
        let panned = view.origin;
        assert!(panned.0 < -400. && panned.1 < -400.);

        // 在画布中心放大：锚点换算，不夹取
        view.zoom_by(2.0, (200., 200.));
        view.settle();
        assert_ne!(view.origin, panned, "缩放必须真的改变了倍率与位置");
        assert!(
            view.origin.0 < -400. && view.origin.1 < -400.,
            "缩放后图被弹回视口：{:?}",
            view.origin
        );

        // 连续几次 settle（渲染每帧都调）都不能把它按回来
        for _ in 0..3 {
            view.settle();
            assert!(view.origin.0 < -400. && view.origin.1 < -400.);
        }
    }

    /// 切档是重新摆画面，必须夹回视口（与比例缩放相反）。
    #[test]
    fn set_zoom_reframes_into_viewport() {
        let mut view = View::new();
        view.source = Some((800, 600));
        view.scale = 0.5;
        view.viewport = (400., 400.);
        view.settle();
        view.pan_to((-900., -500.));

        view.set_zoom(Zoom::FitWindow);
        // 800×600 图在 400×400 视口里缩到 400×300：x 刚好铺满、y 上下各留 50。
        assert_eq!(view.origin, (0., 50.), "适应窗口应把整张图居中");
    }

    /// 换图后视图回到初始状态。
    #[test]
    fn reset_returns_to_fit_window() {
        let mut view = View::new();
        view.zoom = Zoom::Scale(3.0);
        view.scale = 2.0;
        view.origin = (-100., -50.);
        view.reset();
        assert_eq!(view.zoom, Zoom::FitWindow);
        assert_eq!(view.scale, 1.0);
        assert_eq!(view.origin, (0., 0.));
    }

    /// 窗口拖大：正在看的那一点必须还在画面中心。
    ///
    /// 这是"自适应"的核心断言——只断言不崩溃是不够的，
    /// 缩放后画面漂走和崩溃一样让人找不到刚才的位置。
    #[test]
    fn resize_keeps_center_pixel_under_manual_zoom() {
        let mut view = View::new();
        view.zoom = Zoom::Scale(2.0);
        view.source = Some((1000, 1000));
        view.scale = 2.0;
        view.viewport = (400., 400.);
        // 中心画布坐标 (200,200) 对应源像素 (200 - (-300)) / 2 = 250
        view.origin = (-300., -300.);

        view.resize((600., 600.));

        // 新中心 (300,300) 仍应落在源像素 250 上：origin = 300 - 250 * 2
        assert!(
            (view.origin.0 + 200.).abs() < 1e-3,
            "x 漂了：{:?}",
            view.origin
        );
        assert!(
            (view.origin.1 + 200.).abs() < 1e-3,
            "y 漂了：{:?}",
            view.origin
        );
    }

    /// 适应类档位不锚定中心：rebuild 时它要按新画布重新铺满，
    /// 再由 clamp 居中。这里只锁住"resize 不擅自改 origin"——
    /// 图比视口大、原点又已在合法范围内，clamp 不会动它。
    #[test]
    fn resize_leaves_fit_modes_to_clamp() {
        let mut view = View::new();
        view.source = Some((1000, 1000));
        view.scale = 1.0;
        view.viewport = (400., 400.);
        // 图片 1000×1000 比视口大：原点必须落在 [-600, 0]（旧视口）里，
        // 取一个合法值才能区分"resize 改的"和"clamp 改的"
        view.origin = (-100., -80.);

        view.resize((800., 600.));

        assert_eq!(view.origin, (-100., -80.));
        assert_eq!(view.viewport, (800., 600.));
    }

    /// 首帧：视口从 0 变成真实尺寸，不能除以 0 算出 NaN。
    #[test]
    fn resize_from_zero_viewport_is_safe() {
        let mut view = View::new();
        view.zoom = Zoom::Scale(2.0);
        view.scale = 2.0;
        view.source = Some((100, 100));

        view.resize((300., 200.));

        assert_eq!(view.viewport, (300., 200.));
        assert!(view.origin.0.is_finite() && view.origin.1.is_finite());
    }

    /// 双击 / F 键：适应窗口 ↔ 1:1，其他档位一律回适应窗口。
    #[test]
    fn toggled_fit_switches_between_fit_and_actual() {
        assert_eq!(Zoom::FitWindow.toggled_fit(), Zoom::Scale(1.0));
        assert_eq!(Zoom::Scale(1.0).toggled_fit(), Zoom::FitWindow);
        // 任意手动倍率都回到能看全图的状态
        assert_eq!(Zoom::Scale(3.0).toggled_fit(), Zoom::FitWindow);
        // 适应宽度切过来也是回适应窗口，而不是去 1:1
        assert_eq!(Zoom::FitWidth.toggled_fit(), Zoom::FitWindow);
    }

    /// 手动等效倍率：适应类档位由几何决定，手动档就是自己。
    #[test]
    fn factor_maps_zoom_modes_to_manual_scale() {
        // 手动档的逻辑倍率 = 1:1 的逻辑倍率 × 手动倍数
        assert!((scale_for(Zoom::Scale(1.0), 1.5, 0.5) - 1.0 / 1.5).abs() < 1e-6);
        assert!((scale_for(Zoom::Scale(2.0), 1.5, 0.5) - 2.0 / 1.5).abs() < 1e-6);
        // 适应类档位直接用几何值
        assert!((scale_for(Zoom::FitWindow, 1.5, 0.25) - 0.25).abs() < 1e-6);
    }

    /// f4：小图"适应窗口"不放大超过 1:1（物理像素）。
    #[test]
    fn fit_window_never_upscales_past_actual_size() {
        // 100×100 铺到 1200×800 的窗口：150% 屏上最多 1/1.5 逻辑倍率
        let mut view = View::new();
        view.scale_factor = 1.5;
        view.resolve(Some((100, 100)), (1200.0, 800.0));
        assert!((view.scale - 1.0 / 1.5).abs() < 1e-6);

        // 100% 屏上最多 1:1
        let mut view = View::new();
        view.scale_factor = 1.0;
        view.resolve(Some((100, 100)), (1200.0, 800.0));
        assert!((view.scale - 1.0).abs() < 1e-6);

        // 大图不受影响：照常缩到窗口大小
        let mut view = View::new();
        view.scale_factor = 1.0;
        view.resolve(Some((4000, 3000)), (1000.0, 800.0));
        assert!(view.scale < 0.3);
    }
}
