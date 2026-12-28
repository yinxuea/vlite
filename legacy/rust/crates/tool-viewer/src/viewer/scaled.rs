//! 主图按视口区域解码与缓存。
//!
//! GPUI 的 `img(path)` 会把本地文件整张解成 RGBA：16000×16000 就是约 1GB。
//! 早期做法是按视口边长整图缩放，放大到 1:1 就解 8192²（约 268MB），
//! 而视口里其实只看得见这张巨图的一小块——内存全花在看不见的像素上。
//!
//! 现在改成**按视口区域解码**（ROI）：算出画布覆盖的源图像素矩形，只把这一块
//! 解成视口大小的纹理。放大到 6400% 时源区域反而更小，输出仍只有视口大小，
//! 内存恒定。拖动超出已解码区域才重解一块；缩放缩小时视口覆盖变大，
//! 也只在超出时重解，不会把旧的大图一直留在缓存里。
//!
//! 每张图只保留一份图块：新块就绪后替换旧块，解码在后台线程，完成回调只写
//! 缓存并通知重绘。

use std::collections::{HashMap, HashSet};
use std::path::{Path, PathBuf};
use std::sync::Arc;

use gpui_kit::RenderImage;

use super::state::{View, Zoom};
use vlite_platform::image_decode::PixelRect;

/// 视口区域外扩比例：小幅拖动/缩放时命中已有图块，不用重解。
pub const REGION_MARGIN: f32 = 0.5;

/// 输出纹理的最大边长（物理像素）。视口通常远小于此，仅作安全上限。
pub const MAX_REGION_EDGE: u32 = 4096;

/// 邻居预取只解到这一档：切过去先秒开，再按真实倍率补清晰度。
pub const PREFETCH_EDGE: u32 = 512;

/// 一份解码好的图块。
pub struct ScaledImage {
    /// 已经处理成 BGRA 的 GPUI 纹理数据，渲染时不再走 PNG 编解码。
    pub render: Arc<RenderImage>,
    /// 这块纹理对应的源图区域（显示坐标系）。渲染时按它定位。
    pub region: PixelRect,
    /// 解码时**请求的视图密度**（输出/源，即 `needed_density`）。
    ///
    /// 不能用"输出宽/区域宽"代替：区域带 0.5×margin，那样算出来的值永远
    /// 低于视图要求，`covers` 会一直判不够、无限重解（实测放大后每帧一解）。
    pub density: f32,
}

/// 当前视图需要解码的源区域 + 输出尺寸。
///
/// 纯函数：给定视图状态与源尺寸就能算，不碰 GPUI，可单测。
///
/// 视口左上、右下两点反投影到源坐标，得到可见矩形；四周外扩 `REGION_MARGIN`
/// 缓冲拖动。输出边长按可见矩形的物理像素算——与缩放倍率无关，所以内存恒定。
pub fn needed_region(view: &View, source: (u32, u32)) -> (PixelRect, u32, u32) {
    let (width, height) = source;
    if width == 0 || height == 0 {
        return (
            PixelRect {
                x: 0,
                y: 0,
                width: 1,
                height: 1,
            },
            1,
            1,
        );
    }
    // `view.scale` 才是「逻辑像素 / 源像素」。不能用 zoom 档位里的倍率
    // （那是相对 1:1 的倍数），HiDPI 下两者差一个 scale_factor。
    let scale = view.scale.max(f32::EPSILON);
    // 画布左上角对应的源坐标：origin 是图片左上角在画布里的位置。
    // 适应窗口时图片居中、origin 为正，反投影出负数——clamped_to 会夹回图内。
    let cx = -view.origin.0 / scale;
    let cy = -view.origin.1 / scale;
    let visible_w = view.viewport.0 / scale;
    let visible_h = view.viewport.1 / scale;
    // 外扩后夹进源图；小数取整时宁可多取一行/列，避免边缘露出上一块图的接缝。
    let x = (cx - visible_w * REGION_MARGIN).floor().max(0.0) as u32;
    let y = (cy - visible_h * REGION_MARGIN).floor().max(0.0) as u32;
    let x1 = (cx + visible_w * (1.0 + REGION_MARGIN)).ceil() as u32;
    let y1 = (cy + visible_h * (1.0 + REGION_MARGIN)).ceil() as u32;
    let region = PixelRect {
        x,
        y,
        width: x1.saturating_sub(x).max(1),
        height: y1.saturating_sub(y).max(1),
    }
    .clamped_to(source);

    // 输出按「可见区域」的物理像素算，不按外扩后的区域——外扩只是缓冲，
    // 没必要为它多付分辨率。再留 15% 余量给小幅缩放。
    let visible_phys_w = visible_w * scale * view.scale_factor * 1.15;
    let visible_phys_h = visible_h * scale * view.scale_factor * 1.15;
    let out_w = clamp_edge(visible_phys_w);
    let out_h = clamp_edge(visible_phys_h);
    (region, out_w, out_h)
}

fn clamp_edge(value: f32) -> u32 {
    if !value.is_finite() || value < 1.0 {
        return 1;
    }
    (value as u64).min(MAX_REGION_EDGE as u64) as u32
}

/// 缓存的图块能否服务当前请求。
///
/// 两个条件缺一不可：区域要完全覆盖（否则露出没解的区域），密度要够
/// （否则放大后糊）。密度不足时即使区域够也要重解——这正是放大时升清晰度。
pub fn covers(cached: &ScaledImage, region: PixelRect, density: f32) -> bool {
    if !cached.region.contains(region) {
        return false;
    }
    cached.density + f32::EPSILON >= density
}

/// 当前视图要求的采样密度（输出像素 / 源像素）。
pub fn needed_density(view: &View) -> f32 {
    // 输出像素 / 源像素，和 zoom 档位无关——适应窗口时也可以很低。
    (view.scale * view.scale_factor).max(f32::EPSILON)
}

/// 目标图还没显示时的预算：按 **commit 之后**的视图算 ROI 与密度。
///
/// commit 时换图会 reset 到适应窗口、首图沿用当前档位；在提交前用旧倍率
/// 解出来的块必被丢弃（实测每次开图因此白解一次，弱机上 ≈0.5-0.8s）。
/// `first` 区分两种情形：首图的档位已经就位（默认适应窗口，关掉 fit 时是
/// 1:1），换图则一律按适应窗口。
pub fn needed_region_pending(
    view: &View,
    source: (u32, u32),
    first: bool,
) -> (PixelRect, u32, u32, f32) {
    let mut target = *view;
    if !first {
        target.zoom = Zoom::FitWindow;
        target.origin = (0.0, 0.0);
    }
    target.resolve(Some(source), view.viewport);
    target.clamp();
    let (region, out_w, out_h) = needed_region(&target, source);
    (region, out_w, out_h, needed_density(&target))
}

/// 切图预览：新图按"适应窗口"整图解一版低清图，让翻页立刻有画面。
pub fn preview_edge_for(viewport: (f32, f32), scale_factor: f32, source: (u32, u32)) -> u32 {
    let (width, height) = source;
    if width == 0 || height == 0 {
        return 1;
    }
    let fit = (viewport.0 / width as f32).min(viewport.1 / height as f32);
    clamp_edge(width.max(height) as f32 * fit * scale_factor * 1.15)
}

/// 整图低清的输出像素尺寸：把 `cap` 当作**长边**，短边按源图宽高比算。
///
/// 底图覆盖整图、由 `placed()` 按 region 宽高摆位；若输出是 cap×cap 正方形，
/// 非正方形图会被拉伸变形。这里保证输出与源图同比例，density 两轴一致。
pub fn base_out_size(source: (u32, u32), cap: u32) -> (u32, u32) {
    let (w, h) = source;
    if w == 0 || h == 0 {
        return (1, 1);
    }
    let scale = cap as f32 / w.max(h) as f32;
    (clamp_edge(w as f32 * scale), clamp_edge(h as f32 * scale))
}

/// 从文件解码源图的指定区域，直接构造 GPUI 的纹理数据。
///
/// 不走 PNG：`image` crate 编码大图在 debug 构建里要几十秒。
/// 平台层已经按 GPU 纹理顺序（BGRA）产出像素，这里**一个通道都不换**——
/// `RenderImage::as_bytes()` 交给 `UpdateSubresource` 的是原始字节，
/// 而渲染目标就是 `B8G8R8A8`。中间做任何交换都是白费一次全缓冲读写。
/// 取消令牌：共享代数 + 本次的代数。代数对不上说明请求已作废。
pub type CancelToken<'a> = Option<(&'a std::sync::atomic::AtomicU64, u64)>;

pub fn decode_region_to_image(
    path: &Path,
    region: PixelRect,
    source: (u32, u32),
    out_w: u32,
    out_h: u32,
    density: f32,
    cancel: CancelToken<'_>,
) -> Result<ScaledImage, String> {
    // ICO 不走 WIC：WIC 的 ICO 解码器不认 PNG 载荷条目（0x88982F60），
    // 而且只解第一帧——多尺寸图标会拿到最小的那张（BACKLOG B-04）。
    // image crate 按"位深 + 面积"挑最佳帧，PNG/BMP 载荷都支持。
    if is_ico(path) {
        return decode_ico(path, region, source, out_w, out_h, density, cancel);
    }
    // EXIF 旋转会改变像素坐标：ROI 是「显示坐标」下的区域，旋转后对不上。
    // 带旋转的图退回整图解码（bmp/png 无 EXIF，只有手机 JPEG 会走这里）。
    let orientation = crate::image::exif_orientation(path);
    let (decoded, region) = if orientation != 1 {
        let edge = out_w.max(out_h).min(MAX_REGION_EDGE);
        decode_rotated_whole(path, source, orientation, edge, cancel)?
    } else {
        let decoded = match vlite_platform::image_decode::decode_region(
            path, region, source, out_w, out_h, cancel,
        ) {
            Ok(decoded) => decoded,
            // Win10 的 WIC 默认没有 WebP 解码器（要装 Store 扩展才有）：
            // 静态 WebP 退回 image crate 整帧解码，再按 ROI 裁切缩放。
            Err(_) if is_webp(path) => {
                decode_webp_fallback(path, region, source, out_w, out_h, cancel)?
            }
            Err(reason) => return Err(reason),
        };
        (decoded, region)
    };
    // `RgbaImage` 只是个"每像素 4 字节"的容器，通道顺序由使用者约定：
    // 这里装的是 BGRA，正是 GPUI 期望的顺序。类型名有误导，注释说清楚。
    let buffer = image::RgbaImage::from_raw(decoded.width, decoded.height, decoded.bgra)
        .ok_or_else(|| "解码后的像素尺寸与缓冲区不匹配".to_string())?;
    let image = image::DynamicImage::ImageRgba8(buffer);
    // WIC 不自动应用 EXIF 方向，和缩略图走同一条校正路径。
    // 方向变换是逐像素搬移，与通道顺序无关，BGRA 照样正确。
    let image = super::orient::oriented(image, orientation);
    let frame = image::Frame::new(image.into_rgba8());
    Ok(ScaledImage {
        render: Arc::new(RenderImage::new(vec![frame])),
        region,
        density,
    })
}

/// 旋转图退回整幅解码。
///
/// WIC 裁的是**原始文件**的整幅：拿交换后的显示尺寸去裁会越界失败
/// （旋转 TIFF/JPEG 都踩过）。返回的 region 仍按显示坐标记账，canvas 靠它摆位。
fn decode_rotated_whole(
    path: &Path,
    source: (u32, u32),
    orientation: u8,
    edge: u32,
    cancel: CancelToken<'_>,
) -> Result<(vlite_platform::image_decode::DecodedImage, PixelRect), String> {
    let raw = if crate::image::swaps_axes(orientation) {
        (source.1, source.0)
    } else {
        source
    };
    let whole_raw = PixelRect {
        x: 0,
        y: 0,
        width: raw.0,
        height: raw.1,
    };
    let decoded =
        vlite_platform::image_decode::decode_region(path, whole_raw, raw, edge, edge, cancel)?;
    let whole_display = PixelRect {
        x: 0,
        y: 0,
        width: source.0,
        height: source.1,
    };
    Ok((decoded, whole_display))
}

/// 按扩展名判 ICO。嗅探逻辑在 `vlite-core`，这里只做解码分岔。
fn is_ico(path: &Path) -> bool {
    path.extension()
        .is_some_and(|e| e.eq_ignore_ascii_case("ico"))
}

/// 按扩展名判 WebP（解码分岔条件，嗅探在 `vlite-core`）。
pub(crate) fn is_webp(path: &Path) -> bool {
    path.extension()
        .is_some_and(|e| e.eq_ignore_ascii_case("webp"))
}

/// image crate 整帧解码的像素预算：超过就不试，免得把内存打满。
/// 32MP ≈ 128MB 的 RGBA 峰值，4-8GB 低配机还能接受；再大交给系统解码器。
pub(crate) const MAX_FALLBACK_PIXELS: u64 = 32_000_000;

/// ICO 专用解码：image crate 解最佳帧，整图后按 ROI 裁剪并缩放到目标尺寸。
fn decode_ico(
    path: &Path,
    region: PixelRect,
    source: (u32, u32),
    out_w: u32,
    out_h: u32,
    density: f32,
    cancel: CancelToken<'_>,
) -> Result<ScaledImage, String> {
    let decoded = decode_via_image_crate(path, region, source, out_w, out_h, "ICO", cancel)?;
    let buffer = image::RgbaImage::from_raw(decoded.width, decoded.height, decoded.bgra)
        .ok_or_else(|| "ICO 缩放后尺寸不匹配".to_string())?;
    Ok(ScaledImage {
        render: Arc::new(RenderImage::new(vec![image::Frame::new(buffer)])),
        region,
        density,
    })
}

/// 静态 WebP 兜底：WIC 没有解码器时整帧解出，再按 ROI 比例裁切缩放。
fn decode_webp_fallback(
    path: &Path,
    region: PixelRect,
    source: (u32, u32),
    out_w: u32,
    out_h: u32,
    cancel: CancelToken<'_>,
) -> Result<vlite_platform::image_decode::DecodedImage, String> {
    if source.0 as u64 * source.1 as u64 > MAX_FALLBACK_PIXELS {
        return Err("图片过大，且当前系统缺少 WebP 解码器，无法解码".to_string());
    }
    decode_via_image_crate(path, region, source, out_w, out_h, "WebP", cancel)
}

/// 用 image crate 整幅解码，按 ROI 比例裁切并缩放到目标尺寸（BGRA 输出）。
///
/// ICO 与静态 WebP 共用：前者是 WIC 不认 PNG 载荷，后者是 Win10 没有解码器。
fn decode_via_image_crate(
    path: &Path,
    region: PixelRect,
    source: (u32, u32),
    out_w: u32,
    out_h: u32,
    label: &str,
    cancel: CancelToken<'_>,
) -> Result<vlite_platform::image_decode::DecodedImage, String> {
    if let Some((token, generation)) = cancel {
        if token.load(std::sync::atomic::Ordering::Relaxed) != generation {
            return Err(vlite_platform::image_decode::DECODE_CANCELLED.to_string());
        }
    }
    let decoded = image::open(path).map_err(|e| format!("{label}解码失败：{e}"))?;
    let (actual_w, actual_h) = (decoded.width().max(1), decoded.height().max(1));
    // image crate 挑的帧可能与目录声明尺寸不同：ROI 按比例映射到实际帧
    let map = |v: u32, from: u32, to: u32| ((v as u64 * to as u64) / from.max(1) as u64) as u32;
    let x = map(region.x, source.0, actual_w).min(actual_w - 1);
    let y = map(region.y, source.1, actual_h).min(actual_h - 1);
    let w = map(region.width, source.0, actual_w).clamp(1, actual_w - x);
    let h = map(region.height, source.1, actual_h).clamp(1, actual_h - y);
    let scaled = decoded.crop_imm(x, y, w, h).resize_exact(
        out_w,
        out_h,
        image::imageops::FilterType::Triangle,
    );
    // RGBA → BGRA（GPU 纹理顺序）：只换通道，alpha 保留
    let mut bgra = scaled.into_rgba8().into_raw();
    for px in bgra.as_chunks_mut::<4>().0 {
        px.swap(0, 2);
    }
    Ok(vlite_platform::image_decode::DecodedImage {
        width: out_w,
        height: out_h,
        bgra,
    })
}

/// 解码整图的一版低清预览（邻居预取 / 缩放兜底底图用）。
///
/// `cap` 是长边像素，短边按源图比例算（见 [`base_out_size`]）——正方形的
/// cap×cap 会把非正方形图拉伸变形，而这张图会铺满视口，变形一眼可见。
pub fn decode_preview(path: &Path, source: (u32, u32), cap: u32) -> Result<ScaledImage, String> {
    let (out_w, out_h) = base_out_size(source, cap);
    decode_region_to_image(
        path,
        PixelRect {
            x: 0,
            y: 0,
            width: source.0,
            height: source.1,
        },
        source,
        out_w,
        out_h,
        // 密度 = 输出/源，两轴因等比而一致。
        out_w as f32 / source.0.max(1) as f32,
        // 预取不进取消体系：它小、快，被打断反而浪费
        None,
    )
}

/// 选一块能无缝服务当前视口的图块。
///
/// 缩放慢/露空的根因：缓存每图只留一块高分辨率 ROI，放大时它只覆盖一小块源区域，
/// 缩小到看见更大范围时旧块盖不住，必须重解一张大区域（WIC 解大图很慢），期间
/// 画布没有能覆盖视口的块 → 空白 / 残影。
///
/// 解法是**双层缓存**：高 ROI（`detail`）负责锐利，整图低清（`base`）负责兜底。
/// 选块规则：
/// 1. `detail` 覆盖当前区域且密度够 → 用它（最锐利）。
/// 2. 否则 `base` 覆盖当前区域 → 用它。缩小后需要的**密度反而更低**，
///    覆盖整图的低清底图密度通常就够；即使略糊，也比空白强，且零解码延迟。
/// 3. 只有连 `base` 都盖不住（缩放超出源图范围、拖到白区）才返回 `None`。
///
/// 纯函数、可单测：把"何时能免解码"变成可由断言锁住的规则，而不是靠肉眼盯动画。
pub fn pick_tile<'a>(
    view: &View,
    source: (u32, u32),
    detail: Option<&'a Arc<ScaledImage>>,
    base: Option<&'a Arc<ScaledImage>>,
) -> Option<&'a Arc<ScaledImage>> {
    let (region, _, _) = needed_region(view, source);
    let density = needed_density(view);
    if let Some(detail) = detail {
        if covers(detail, region, density) {
            return Some(detail);
        }
    }
    // 底图覆盖整图：区域条件一定满足，只需密度够。缩小时密度需求下降，
    // 一次解码的整图底图能服务所有"缩小"档，正是消除重解的关键。
    if let Some(base) = base {
        if base.region.contains(region) && base.density + f32::EPSILON >= density {
            return Some(base);
        }
    }
    None
}

/// 在途主图解码：请求参数 + 起跑时间（"解码中"提示按持续时间决定显不显示）。
struct InflightDecode {
    region: PixelRect,
    density: f32,
    started: std::time::Instant,
}

/// 主图缓存：高 ROI 图块 + 一张整图低清底图。
#[derive(Default)]
pub struct ScaledCache {
    /// 当前视口的高分辨率图块，每路径一份。
    ready: HashMap<PathBuf, Arc<ScaledImage>>,
    /// 整图低清底图：覆盖全图、密度低。缩小/回退时兜底，避免重解大区域。
    /// 只留一张——它服务的是"当前正在看的图"，换图即替换。
    base: Option<(PathBuf, Arc<ScaledImage>)>,
    /// 底图解码在途的标记：防止每帧重复起解码任务。
    base_pending: Option<PathBuf>,
    inflight: HashSet<PathBuf>,
    /// 主图解码在途时记录的请求，用于判断它是否已作废。
    /// 只由 `begin_main` 记录；预取等旁路解码不进这张表。
    inflight_req: HashMap<PathBuf, InflightDecode>,
}

impl ScaledCache {
    pub fn new() -> Self {
        Self::default()
    }

    pub fn get(&self, path: &Path) -> Option<Arc<ScaledImage>> {
        self.ready.get(path).cloned()
    }

    /// 当前图的整图底图（路径匹配才返回，换图后旧的不会误用）。
    pub fn base_for(&self, path: &Path) -> Option<Arc<ScaledImage>> {
        self.base
            .as_ref()
            .filter(|(p, _)| p == path)
            .map(|(_, image)| Arc::clone(image))
    }

    /// 底图是否已就绪或正在解码。避免每帧重复派发。
    pub fn base_ready_or_pending(&self, path: &Path) -> bool {
        self.base_for(path).is_some() || self.base_pending.as_deref() == Some(path)
    }

    /// 标记底图开始解码。返回 false 表示已在队列里。
    pub fn begin_base(&mut self, path: &Path) -> bool {
        if self.base_ready_or_pending(path) {
            return false;
        }
        self.base_pending = Some(path.to_path_buf());
        true
    }

    /// 底图解码完成。返回被替换的旧底图（若换过图），交给调用方释放纹理。
    pub fn finish_base(&mut self, path: &Path, image: ScaledImage) -> Option<Arc<ScaledImage>> {
        self.base_pending = None;
        self.base
            .replace((path.to_path_buf(), Arc::new(image)))
            .map(|(_, old)| old)
    }

    /// 底图解码失败，清掉在途标记以免永远卡住。
    pub fn fail_base(&mut self, path: &Path) {
        if self.base_pending.as_deref() == Some(path) {
            self.base_pending = None;
        }
    }

    /// 标记为"正在解码"，同一张图重复发起时返回 false。
    pub fn begin(&mut self, path: &Path) -> bool {
        self.inflight.insert(path.to_path_buf())
    }

    /// 主图解码入队：同时记录请求参数，供"在途是否已作废"判断。
    pub fn begin_main(&mut self, path: &Path, region: PixelRect, density: f32) -> bool {
        if !self.begin(path) {
            return false;
        }
        self.inflight_req.insert(
            path.to_path_buf(),
            InflightDecode {
                region,
                density,
                started: std::time::Instant::now(),
            },
        );
        true
    }

    /// 在途的主图解码能否服务当前请求。
    ///
    /// `Some(true)` 等它跑完即可；`Some(false)` 说明几何在它跑的过程中又变了，
    /// 该取消重排（大图一轮解码是秒级，等完再重解最贵）；`None` 表示没有
    /// 可取消的在途主图解码（例如是预取在占位）。
    pub fn inflight_serves(&self, path: &Path, region: PixelRect, density: f32) -> Option<bool> {
        self.inflight_req
            .get(path)
            .map(|req| req.region.contains(region) && req.density + f32::EPSILON >= density)
    }

    /// 在途主图解码已持续多久；没有在途主图解码返回 `None`。
    ///
    /// 底栏"解码中…"用它决定显不显示：几百毫秒内就完的解码不该闪一下提示，
    /// 慢盘/大图上等久了才值得让用户知道在等什么。
    pub fn inflight_elapsed(&self, path: &Path) -> Option<std::time::Duration> {
        self.inflight_req.get(path).map(|req| req.started.elapsed())
    }

    /// 解码完成入缓存。返回被替换的旧图块——调用方必须把它的 GPUI 图集
    /// 纹理释放掉（`App::drop_image` 是唯一释放入口），否则显存只增不减。
    pub fn finish(&mut self, path: &Path, image: ScaledImage) -> Option<Arc<ScaledImage>> {
        self.inflight.remove(path);
        self.inflight_req.remove(path);
        self.ready.insert(path.to_path_buf(), Arc::new(image))
    }

    /// 动图驱动的帧替换：覆盖已就绪的图块，不碰在途标记——
    /// 帧不是 `begin_main` 入队的，走 `finish` 会误清别的请求状态。
    /// 返回被替换的旧图块，释放纹理的责任同 [`ScaledCache::finish`]。
    pub fn set_frame(&mut self, path: &Path, image: ScaledImage) -> Option<Arc<ScaledImage>> {
        self.ready.insert(path.to_path_buf(), Arc::new(image))
    }

    pub fn fail(&mut self, path: &Path) {
        self.inflight.remove(path);
        self.inflight_req.remove(path);
    }

    /// 换目录后丢掉不再属于当前列表的缓存。返回被淘汰的图块，
    /// 调用方负责释放它们的图集纹理（同 [`ScaledCache::finish`]）。
    pub fn retain(&mut self, keep: &HashSet<PathBuf>) -> Vec<Arc<ScaledImage>> {
        let mut removed = Vec::new();
        self.ready.retain(|path, image| {
            let keep_it = keep.contains(path);
            if !keep_it {
                removed.push(Arc::clone(image));
            }
            keep_it
        });
        self.inflight.retain(|path| keep.contains(path));
        self.inflight_req.retain(|path, _| keep.contains(path));
        // 底图只服务当前图；当前图不在保留集里时一并淘汰。
        if self
            .base
            .as_ref()
            .is_some_and(|(path, _)| !keep.contains(path))
        {
            if let Some((_, old)) = self.base.take() {
                removed.push(old);
            }
        }
        if self
            .base_pending
            .as_ref()
            .is_some_and(|path| !keep.contains(path))
        {
            self.base_pending = None;
        }
        removed
    }
}

#[cfg(test)]
mod tests {
    use super::{covers, needed_density, needed_region, preview_edge_for, View, MAX_REGION_EDGE};
    use crate::viewer::state::Zoom;
    use vlite_platform::image_decode::PixelRect;

    fn view_at(zoom: Zoom, scale: f32) -> View {
        let mut view = View::new();
        view.viewport = (1200.0, 600.0);
        view.scale_factor = 1.0;
        view.zoom = zoom;
        view.scale = scale;
        view
    }

    #[test]
    fn zoomed_in_region_is_small_and_output_stays_viewport_sized() {
        let source = (13220, 13240);
        // 适应窗口：整图可见，源区域接近全图，输出约视口大小。
        let view = view_at(Zoom::FitWindow, 0.045);
        let (whole, w1, h1) = needed_region(&view, source);
        assert!(whole.width > 10000 && w1 <= MAX_REGION_EDGE && h1 <= MAX_REGION_EDGE);
        assert!(
            w1 <= 2000 && h1 <= 1200,
            "输出不该超过视口物理像素太多：{w1}x{h1}"
        );

        // 放大 64 倍：源区域缩到视口的 1/64，输出仍约视口大小。
        let view = view_at(Zoom::Scale(64.0), 64.0);
        let (roi, w2, h2) = needed_region(&view, source);
        assert!(
            roi.width < 200,
            "放大时只需很小一块源区域，实际 {}",
            roi.width
        );
        assert!(w2 <= 2000 && h2 <= 1200, "放大不该让输出变大：{w2}x{h2}");
    }

    #[test]
    fn covers_checks_both_region_and_density() {
        let cached = super::ScaledImage {
            render: std::sync::Arc::new(gpui_kit::RenderImage::new(vec![image::Frame::new(
                image::RgbaImage::new(100, 100),
            )])),
            region: PixelRect {
                x: 0,
                y: 0,
                width: 1000,
                height: 1000,
            },
            density: 1.0,
        };
        let inside = PixelRect {
            x: 100,
            y: 100,
            width: 200,
            height: 200,
        };
        assert!(covers(&cached, inside, 1.0));
        assert!(!covers(&cached, inside, 2.0), "放大后密度不够必须重解");
        let outside = PixelRect {
            x: 900,
            y: 900,
            width: 200,
            height: 200,
        };
        assert!(!covers(&cached, outside, 1.0), "超出已解码区域必须重解");
    }

    /// 从 1% 到 6400%，输出纹理尺寸必须几乎不变——这是"放大内存不涨"的
    /// 算术保证。任何一档蹿到几千像素都会让内存翻几十倍。
    #[test]
    fn output_size_stays_flat_across_all_zoom_levels() {
        let source = (13220, 13240);
        let mut sizes = Vec::new();
        for factor in [0.01_f32, 0.1, 1.0, 16.0, 64.0] {
            let scale = factor; // scale_factor = 1
            let mut view = view_at(Zoom::Scale(factor), scale);
            view.viewport = (1200.0, 600.0);
            let (_, out_w, out_h) = needed_region(&view, source);
            sizes.push((out_w, out_h));
            assert!(
                out_w <= 2000 && out_h <= 1100,
                "{factor} 倍时输出过大：{out_w}x{out_h}"
            );
        }
        let first = sizes[0];
        for (i, size) in sizes.iter().enumerate().skip(1) {
            let ratio = (size.0 as f32 / first.0 as f32).max(size.1 as f32 / first.1 as f32);
            assert!(
                ratio < 1.5,
                "第 {i} 档输出涨了 {ratio:.1}x：{size:?} vs {first:?}"
            );
        }
    }

    #[test]
    fn needed_density_follows_actual_scale() {
        let view = view_at(Zoom::FitWindow, 0.04);
        assert!((needed_density(&view) - 0.04).abs() < 1e-6);
        let view = view_at(Zoom::Scale(64.0), 64.0);
        assert!((needed_density(&view) - 64.0).abs() < 1e-6);
    }

    #[test]
    fn preview_edge_ignores_zoom_and_caps() {
        // 预览按适应窗口算，不受上一张图 64 倍倍率影响。
        let edge = preview_edge_for((1200.0, 600.0), 1.0, (16000, 16000));
        assert!(edge < 1000, "翻页预览不该按高倍率解大图：{edge}");
        assert!(edge <= MAX_REGION_EDGE);
    }

    /// 静态 WebP 兜底：WIC 缺解码器时整帧解出、按 ROI 裁切缩放，输出 BGRA。
    #[test]
    fn webp_fallback_decodes_static_file() {
        let dir = std::env::temp_dir().join("vlite-webp-fallback");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("still.webp");
        let rgba = image::RgbaImage::from_pixel(3, 2, image::Rgba([10, 20, 30, 255]));
        let file = std::fs::File::create(&path).unwrap();
        let mut writer = std::io::BufWriter::new(file);
        image::codecs::webp::WebPEncoder::new_lossless(&mut writer)
            .encode(rgba.as_raw(), 3, 2, image::ExtendedColorType::Rgba8)
            .unwrap();
        drop(writer);

        let region = PixelRect {
            x: 0,
            y: 0,
            width: 3,
            height: 2,
        };
        let decoded =
            super::decode_webp_fallback(&path, region, (3, 2), 3, 2, None).expect("兜底解码");
        assert_eq!((decoded.width, decoded.height), (3, 2));
        assert_eq!(
            &decoded.bgra[0..4],
            &[30, 20, 10, 255],
            "RGBA(10,20,30) → BGRA 通道顺序"
        );

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 替换 / 淘汰必须把旧图块交还（它的图集纹理由调用方用 drop_image 释放）。
    #[test]
    fn replaced_and_pruned_tiles_are_returned_for_release() {
        use std::collections::HashSet;
        use std::path::PathBuf;

        fn tile() -> super::ScaledImage {
            super::ScaledImage {
                render: std::sync::Arc::new(gpui_kit::RenderImage::new(vec![image::Frame::new(
                    image::RgbaImage::new(4, 4),
                )])),
                region: PixelRect {
                    x: 0,
                    y: 0,
                    width: 4,
                    height: 4,
                },
                density: 1.0,
            }
        }

        let mut cache = super::ScaledCache::new();
        let path = PathBuf::from("a.png");
        assert!(
            cache.finish(&path, tile()).is_none(),
            "首次入缓存没有旧图块"
        );
        assert!(cache.finish(&path, tile()).is_some(), "替换必须交还旧图块");
        assert!(
            cache.set_frame(&path, tile()).is_some(),
            "帧替换必须交还旧图块"
        );
        let removed = cache.retain(&HashSet::new());
        assert_eq!(removed.len(), 1, "淘汰必须交还旧图块");
    }

    /// 整图低清输出按源图比例：长边=cap，短边不拉伸。
    #[test]
    fn base_out_size_preserves_aspect_ratio() {
        // 4000×2000，cap 1000 → 1000×500，不是 1000×1000。
        assert_eq!(super::base_out_size((4000, 2000), 1000), (1000, 500));
        // 竖图反过来。
        assert_eq!(super::base_out_size((2000, 4000), 1000), (500, 1000));
        // 正方形仍是正方形。
        assert_eq!(super::base_out_size((3000, 3000), 800), (800, 800));
        // 零尺寸不能除零。
        assert_eq!(super::base_out_size((0, 100), 1000), (1, 1));
    }

    /// 在途解码的服务判定：区域覆盖且密度够 → 等；否则 → 该取消重排（B-02）。
    #[test]
    fn inflight_serves_checks_region_and_density() {
        let mut cache = super::ScaledCache::new();
        let path = std::path::PathBuf::from("a.png");
        let region = PixelRect {
            x: 0,
            y: 0,
            width: 100,
            height: 100,
        };
        assert!(cache.begin_main(&path, region, 0.5));
        assert!(
            !cache.begin_main(&path, region, 0.5),
            "同一张图在途时不应重复入队"
        );

        let inside = PixelRect {
            x: 10,
            y: 10,
            width: 20,
            height: 20,
        };
        assert_eq!(cache.inflight_serves(&path, inside, 0.5), Some(true));
        assert_eq!(
            cache.inflight_serves(&path, inside, 2.0),
            Some(false),
            "密度不够应判作废"
        );
        // 起跑时间可查：底栏"解码中…"按持续时间决定显不显示
        assert!(cache.inflight_elapsed(&path).is_some());

        cache.fail(&path);
        assert_eq!(cache.inflight_serves(&path, inside, 0.5), None);
        assert!(cache.inflight_elapsed(&path).is_none());
    }

    /// 造一块指定区域与密度的图块，喂给 pick_tile 测试。
    fn tile_with(region: PixelRect, density: f32) -> super::ScaledImage {
        super::ScaledImage {
            render: std::sync::Arc::new(gpui_kit::RenderImage::new(vec![image::Frame::new(
                image::RgbaImage::new(2, 2),
            )])),
            region,
            density,
        }
    }

    /// 高 ROI 覆盖视口且密度够：选它（锐利），不用底图。
    #[test]
    fn pick_tile_prefers_covering_detail() {
        let mut view = view_at(Zoom::FitWindow, 0.5);
        view.source = Some((100, 100));
        view.viewport = (100., 100.);
        // 视口需要的源区域是整图 100×100（外扩后夹到源图）。
        let whole = PixelRect {
            x: 0,
            y: 0,
            width: 100,
            height: 100,
        };
        let detail = std::sync::Arc::new(tile_with(whole, 0.5));
        let base = std::sync::Arc::new(tile_with(whole, 0.1));
        let picked = super::pick_tile(&view, (100, 100), Some(&detail), Some(&base));
        assert!(std::ptr::eq(picked.unwrap(), &detail), "应选高密度 detail");
    }

    /// 缩小后 detail 只覆盖一小块、盖不住视口：底图覆盖整图且密度够 → 选底图。
    /// 这就是"缩小免重解、无空白"的核心断言。
    #[test]
    fn pick_tile_falls_back_to_base_when_zoom_out() {
        let mut view = view_at(Zoom::FitWindow, 0.05);
        view.source = Some((2000, 2000));
        view.viewport = (100., 100.);
        // detail 是放大时解的小块（只覆盖左上角 200×200）。
        let small_detail = std::sync::Arc::new(tile_with(
            PixelRect {
                x: 0,
                y: 0,
                width: 200,
                height: 200,
            },
            0.5,
        ));
        // base 覆盖整图，密度 0.05 正好够适应窗口。
        let base = std::sync::Arc::new(tile_with(
            PixelRect {
                x: 0,
                y: 0,
                width: 2000,
                height: 2000,
            },
            0.05,
        ));
        let picked = super::pick_tile(&view, (2000, 2000), Some(&small_detail), Some(&base));
        assert!(std::ptr::eq(picked.unwrap(), &base), "盖不住时应选整图底图");
    }

    /// 放大到 detail 密度需求超过底图，detail 盖不住也没底图可用 → None（正常重解）。
    #[test]
    fn pick_tile_returns_none_when_base_density_insufficient() {
        let mut view = view_at(Zoom::Scale(8.0), 4.0);
        view.source = Some((2000, 2000));
        view.viewport = (100., 100.);
        // 可见源区域约 25px（100/4），外扩后 region 约 37px。detail 只盖 0..10，
        // 盖不住视口；base 密度 0.05 又远低于需要的 4.0 → 没有能服务的块。
        let small_detail = std::sync::Arc::new(tile_with(
            PixelRect {
                x: 0,
                y: 0,
                width: 10,
                height: 10,
            },
            4.0,
        ));
        let base = std::sync::Arc::new(tile_with(
            PixelRect {
                x: 0,
                y: 0,
                width: 2000,
                height: 2000,
            },
            0.05,
        ));
        assert!(super::pick_tile(&view, (2000, 2000), Some(&small_detail), Some(&base)).is_none());
    }

    /// 底图缓存：begin 去重、路径匹配、换图替换、失败清标记。
    #[test]
    fn base_cache_replaces_on_new_image_and_releases_old() {
        use std::path::PathBuf;
        let mut cache = super::ScaledCache::new();
        let a = PathBuf::from("a.png");
        let b = PathBuf::from("b.png");
        assert!(cache.begin_base(&a));
        assert!(!cache.begin_base(&a), "同图底图在途不应重复入队");
        let old = cache.finish_base(
            &a,
            tile_with(
                PixelRect {
                    x: 0,
                    y: 0,
                    width: 4,
                    height: 4,
                },
                0.1,
            ),
        );
        assert!(old.is_none(), "首次底图没有旧块");
        assert!(cache.base_for(&a).is_some());
        assert!(cache.base_for(&b).is_none(), "路径不匹配不能返回底图");

        let old = cache.finish_base(
            &b,
            tile_with(
                PixelRect {
                    x: 0,
                    y: 0,
                    width: 4,
                    height: 4,
                },
                0.1,
            ),
        );
        assert!(old.is_some(), "换图底图应替换旧图并交还它");
        assert!(cache.base_for(&a).is_none());
        assert!(cache.base_for(&b).is_some());
    }
}
