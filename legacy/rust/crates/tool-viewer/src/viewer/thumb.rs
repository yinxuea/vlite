//! 缩略图生成：用 WIC 直接按 64×64 解码，不碰原图分辨率。
//!
//! ## 为什么需要自己生成
//!
//! 缩略图条上显示的是 64×64 的小图，但 GPUI 的 `img(path)` 对本地文件
//! 会做**全分辨率解码**——一张 16000×16000 的图会解出约 1GB 像素，
//! 再缩到 64px 显示。那 1GB 除了让内存瞬间翻倍，没有任何价值。
//!
//! ## 这里的做法
//!
//! [`vlite_platform::image_decode`] 用 Windows WIC 的 `IWICBitmapScaler`
//! 在解码阶段就缩到目标边长，工具层只做 EXIF 方向校正和 PNG 编码。
//! GPUI 拿到的是已经是 64px 的小图，解码成本可以忽略。
//!
//! 为什么不用 GPUI 的图片缓存去共享大图：缓存是按**资源路径**缓存的，
//! 大图和缩略图是两份不同的数据，共享不了。

use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::sync::Arc;

use gpui_kit::{Image, ImageFormat};

/// 缩略图的目标边长（像素）。与 `strip.rs` 的 `THUMB` 保持一致。
pub const THUMB_SIZE: u32 = 64;

/// 生成缩略图的 PNG 字节。
///
/// 读不到或解不出来时返回 `None`：调用方渲染占位块，
/// 而不是让 GPUI 去解一张可能损坏的原图。
pub fn thumbnail_png(path: &Path, size: u32) -> Option<Vec<u8>> {
    // WIC 在解码阶段就缩到 size 见方以内；不再 `read` + `load_from_memory` 解全图。
    let decoded = match vlite_platform::image_decode::decode_scaled(path, size) {
        Ok(decoded) => decoded,
        // Win10 的 WIC 默认没有 WebP 解码器：image crate 整帧解码再缩。
        Err(_) if super::scaled::is_webp(path) => decode_webp_via_image_crate(path, size)?,
        Err(_) => return None,
    };
    // 平台层产出的是 BGRA（GPU 纹理顺序），而 PNG 文件规定 R,G,B,A 顺序。
    // 这条路径必须换回来；一张 64×64 就是 4096 次交换，可以忽略——
    // 主图那条路（每次拖动/缩放都要重解）才是不能白做的地方。
    let mut rgba_bytes = decoded.bgra;
    for pixel in rgba_bytes.as_chunks_mut::<4>().0 {
        pixel.swap(0, 2);
    }
    let rgba = image::RgbaImage::from_raw(decoded.width, decoded.height, rgba_bytes)?;
    let image = image::DynamicImage::ImageRgba8(rgba);
    // WIC 不自动应用 EXIF 方向：不校正的话手机竖拍照片的缩略图会躺倒。
    let image = super::orient::oriented(image, crate::image::exif_orientation(path));

    let mut out = std::io::Cursor::new(Vec::new());
    image.write_to(&mut out, image::ImageFormat::Png).ok()?;
    Some(out.into_inner())
}

/// WebP 缩略图兜底：image crate 整帧解码再缩到目标边长（BGRA）。
///
/// 与主图兜底共用同一像素预算：宁可没有缩略图，也不在低配机上赌内存。
fn decode_webp_via_image_crate(
    path: &Path,
    size: u32,
) -> Option<vlite_platform::image_decode::DecodedImage> {
    if let Some((w, h)) = crate::image::image_size(path) {
        if w as u64 * h as u64 > super::scaled::MAX_FALLBACK_PIXELS {
            return None;
        }
    }
    let image = image::open(path).ok()?;
    let (w, h) = vlite_platform::image_decode::fit_into(image.width(), image.height(), size);
    if w == 0 || h == 0 {
        return None;
    }
    let scaled = image.resize_exact(w, h, image::imageops::FilterType::Triangle);
    let mut bgra = scaled.into_rgba8().into_raw();
    for pixel in bgra.as_chunks_mut::<4>().0 {
        pixel.swap(0, 2);
    }
    Some(vlite_platform::image_decode::DecodedImage {
        width: w,
        height: h,
        bgra,
    })
}

/// 把缩略图字节包装成 GPUI 能渲染的图片。
///
/// 用 `Image::from_bytes` 而不是自己拼 `RenderImage`：后者要构造
/// `image::Frame` 之类的内部类型，跨版本很容易坏。
pub fn to_gpu_image(png: Vec<u8>) -> Image {
    Image::from_bytes(ImageFormat::Png, png)
}

/// 缩略图缓存：按路径存已生成的小图。
///
/// 生成是**异步**的：解码一张大图要几十到几百毫秒，放在渲染路径里
/// 会让窗口卡住。渲染时先看缓存，命中就画；没命中就发起一次生成，
/// 生成完再通知重绘。
///
/// 同一张图只生成一次：`inflight` 记录正在生成中的路径，
/// 避免每帧重复发起（渲染每帧都要走一遍）。
#[derive(Default)]
pub struct ThumbCache {
    /// 已生成好的缩略图。
    ready: HashMap<PathBuf, Arc<Image>>,
    /// 正在生成中的路径。已经在这里的不再重复发起。
    inflight: std::collections::HashSet<PathBuf>,
}

impl ThumbCache {
    pub fn new() -> Self {
        Self::default()
    }

    /// 取缓存里的缩略图。
    pub fn get(&self, path: &Path) -> Option<Arc<Image>> {
        self.ready.get(path).cloned()
    }

    /// 标记为"正在生成"，返回是否标记成功。
    ///
    /// 返回 false 表示已经有人在做了，调用方不要再发起一次。
    pub fn begin(&mut self, path: &Path) -> bool {
        self.inflight.insert(path.to_path_buf())
    }

    /// 生成完成，写入缓存。
    pub fn finish(&mut self, path: &Path, image: Image) {
        self.inflight.remove(path);
        self.ready.insert(path.to_path_buf(), Arc::new(image));
    }

    /// 生成失败（文件没了 / 解不出来）。只清掉"生成中"标记。
    ///
    /// 不写缓存：失败的图每次渲染都会重试一次，但重试很便宜
    /// （读文件失败或魔数不对，几微秒就返回）。
    pub fn fail(&mut self, path: &Path) {
        self.inflight.remove(path);
    }

    /// 丢掉不在给定集合里的缓存条目。
    ///
    /// 目录内容变了（用户删了图、或打开了另一个目录）时调用，
    /// 免得缓存无限增长。
    pub fn retain(&mut self, keep: &std::collections::HashSet<PathBuf>) {
        self.ready.retain(|path, _| keep.contains(path));
        self.inflight.retain(|path| keep.contains(path));
    }
}

#[cfg(test)]
mod tests {
    use core::prelude::v1::test;

    use super::*;

    /// 造一张 400x300 的 PNG，验证缩略图流程。
    fn make_png(path: &std::path::Path, w: u32, h: u32) {
        let mut img = image::RgbImage::new(w, h);
        for (x, y, pixel) in img.enumerate_pixels_mut() {
            *pixel = image::Rgb([(x % 256) as u8, (y % 256) as u8, 128]);
        }
        img.save(path).expect("保存测试图失败");
    }

    /// 缩略图必须真的变小：这是整个优化的前提。
    ///
    /// 如果缩略图还是原尺寸，说明降采样没生效，
    /// 那 GPUI 依然要按原图解码，CPU 开销一点没省。
    #[test]
    fn thumbnail_is_smaller_than_source() {
        let dir = std::env::temp_dir().join("vlite-thumb-size");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("big.png");
        make_png(&path, 400, 300);

        let png = thumbnail_png(&path, THUMB_SIZE).expect("应能生成缩略图");
        let decoded = image::load_from_memory(&png).expect("缩略图应是合法 PNG");

        assert!(
            decoded.width() <= THUMB_SIZE && decoded.height() <= THUMB_SIZE,
            "缩略图应不超过 {}px，实际 {}x{}",
            THUMB_SIZE,
            decoded.width(),
            decoded.height()
        );
        // 等比缩放：400x300 -> 64x48
        assert_eq!(decoded.width(), 64);
        assert_eq!(decoded.height(), 48);

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 缩略图字节必须远小于原图字节——这是省下 CPU 的直接体现。
    #[test]
    fn thumbnail_bytes_are_far_smaller() {
        let dir = std::env::temp_dir().join("vlite-thumb-bytes");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("big.png");
        make_png(&path, 800, 600);

        let original = std::fs::metadata(&path).expect("应能读到原图").len();
        let png = thumbnail_png(&path, THUMB_SIZE).expect("应能生成缩略图");

        assert!(
            (png.len() as u64) < original / 4,
            "缩略图应显著小于原图：{} vs {}",
            png.len(),
            original
        );

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 文件不存在时返回 None，不能 panic。
    ///
    /// 缩略图是锦上添花，画不出来不影响主图显示，
    /// 但绝不能因为一个坏文件让整个查看器崩掉。
    #[test]
    fn missing_file_returns_none() {
        let missing = std::env::temp_dir().join("vlite-thumb-does-not-exist.png");
        assert!(thumbnail_png(&missing, THUMB_SIZE).is_none());
    }

    /// 内容不是图片时返回 None，同上：不能崩。
    #[test]
    fn invalid_content_returns_none() {
        let dir = std::env::temp_dir().join("vlite-thumb-invalid");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("fake.png");
        std::fs::write(&path, b"this is not an image").expect("写入失败");

        assert!(thumbnail_png(&path, THUMB_SIZE).is_none());

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 包装成 GPUI 图片后仍然带着 PNG 格式标记。
    #[test]
    fn wrapped_image_keeps_png_format() {
        let dir = std::env::temp_dir().join("vlite-thumb-wrap");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("a.png");
        make_png(&path, 100, 100);

        let png = thumbnail_png(&path, THUMB_SIZE).expect("应能生成缩略图");
        let image = to_gpu_image(png);

        assert_eq!(image.format, ImageFormat::Png);

        let _ = std::fs::remove_dir_all(&dir);
    }
}
