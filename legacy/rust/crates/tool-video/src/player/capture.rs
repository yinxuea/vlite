//! 截图：把当前帧写成 PNG，存在视频同目录。
//!
//! 帧是 BGRA（见 `frame.rs`），PNG 要 RGBA，所以这里只做通道交换。文件名带上
//! 媒体时间（`00-12-34`），同一位置连按两次也不会互相覆盖——重复时追加序号。
//!
//! **编码不在 UI 线程做**：PNG 是 deflate，720p 约 30–60ms，1080p 100ms 以上，
//! 4K 能到半秒。按键回调里同步编码等于按一下卡一下，所以整帧 `Arc<RenderImage>`
//! 直接搬进后台线程（UI 线程只多一次 Arc 计数，像素一个字节都不拷），编码与
//! 写盘都在那边。

use std::path::{Path, PathBuf};

#[cfg(test)]
use gpui_kit::RenderImage;

/// 每像素字节数。
const PIXEL_BYTES: usize = 4;

/// 把一帧 `RenderImage` 存成 PNG。**只给单测用**：正式路径在 UI 线程只取像素，
/// 编码走后台线程（见 `player.rs::capture`），不走这里。
#[cfg(test)]
pub(crate) fn save_png(
    frame: &RenderImage,
    dir: &Path,
    stem: &str,
    at: f64,
) -> Result<PathBuf, String> {
    let size = frame.size(0);
    let (width, height) = (size.width.0, size.height.0);
    let bytes = frame
        .as_bytes(0)
        .ok_or_else(|| "当前没有画面".to_string())?;
    write_bgra(bytes, width, height, dir, stem, at)
}

/// BGRA 像素 → PNG。可以放心在后台线程调用（纯计算 + 一次写盘）。
pub(crate) fn write_bgra(
    bgra: &[u8],
    width: i32,
    height: i32,
    dir: &Path,
    stem: &str,
    at: f64,
) -> Result<PathBuf, String> {
    // 1×1 是 `frame.rs` 的占位图：解码还没出画，或这一帧坏到只能回退。
    // 存一张 1×1 的空 PNG 只会让用户以为截图成功了。
    if (width, height) == (1, 1) {
        return Err("当前没有画面".to_string());
    }
    if width <= 0 || height <= 0 {
        return Err("当前没有画面".to_string());
    }
    let expected = width as usize * height as usize * PIXEL_BYTES;
    if bgra.len() < expected {
        return Err("帧数据不完整".to_string());
    }
    let rgba = to_rgba(&bgra[..expected]);
    let buffer = image::RgbaImage::from_raw(width as u32, height as u32, rgba)
        .ok_or_else(|| "帧尺寸异常".to_string())?;
    let path = unique_path(dir, stem, at);
    buffer
        .save(&path)
        .map_err(|e| format!("写入截图失败：{e}"))?;
    Ok(path)
}

/// BGRA → RGBA。只交换第 0 与第 2 字节，alpha 原样带过去（`frame.rs` 已拉满）。
fn to_rgba(bgra: &[u8]) -> Vec<u8> {
    let mut rgba = vec![0u8; bgra.len()];
    let (src, _) = bgra.as_chunks::<PIXEL_BYTES>();
    let (dst, _) = rgba.as_chunks_mut::<PIXEL_BYTES>();
    for (out, input) in dst.iter_mut().zip(src.iter()) {
        out[0] = input[2];
        out[1] = input[1];
        out[2] = input[0];
        out[3] = input[3];
    }
    rgba
}

/// 截图文件名：`<视频名>_<时-分-秒>.png`。同名时依次追加 `-2`、`-3`。
fn unique_path(dir: &Path, stem: &str, at: f64) -> PathBuf {
    let base = format!("{stem}_{}", stamp(at));
    let mut candidate = dir.join(format!("{base}.png"));
    let mut n = 2;
    while candidate.exists() {
        candidate = dir.join(format!("{base}-{n}.png"));
        n += 1;
    }
    candidate
}

/// 媒体时间 → 文件名里能用的 `hh-mm-ss`。
fn stamp(at: f64) -> String {
    let total = if at.is_finite() && at > 0.0 {
        at.floor() as u64
    } else {
        0
    };
    let (h, m, s) = (total / 3600, total / 60 % 60, total % 60);
    format!("{h:02}-{m:02}-{s:02}")
}

#[cfg(test)]
mod tests {
    use super::{save_png, stamp, to_rgba};
    use gpui_kit::RenderImage;

    /// 通道必须真的换过来：BGRA 写成 RGBA 不换，红蓝会互换（人脸变蓝）。
    #[test]
    fn bgra_becomes_rgba() {
        let bgra = vec![0x10, 0x20, 0x30, 0xFF, 0x40, 0x50, 0x60, 0x80];
        assert_eq!(
            to_rgba(&bgra),
            vec![0x30, 0x20, 0x10, 0xFF, 0x60, 0x50, 0x40, 0x80]
        );
    }

    #[test]
    fn stamp_is_filename_safe() {
        assert_eq!(stamp(0.0), "00-00-00");
        assert_eq!(stamp(65.9), "00-01-05");
        assert_eq!(stamp(3725.0), "01-02-05");
        assert_eq!(stamp(f64::NAN), "00-00-00");
    }

    /// 落盘一次真 PNG，再读回来核对尺寸与像素（编码链路整条走通）。
    ///
    /// 输入按**真实帧的口径**给：`RenderImage` 里装的是 BGRA（`frame.rs` 不换通道），
    /// 第 0 个像素的四个字节是 `[255,0,0]` = 蓝，存进 PNG 必须变成 `[0,0,255]`。
    #[test]
    fn png_roundtrip_keeps_size_and_pixels() {
        let dir = std::env::temp_dir().join(format!("vlite-capture-{}", std::process::id()));
        let _ = std::fs::create_dir_all(&dir);
        let frame = RenderImage::new(vec![image::Frame::new(
            image::RgbaImage::from_raw(2, 1, vec![255, 0, 0, 255, 0, 0, 255, 255]).expect("缓冲"),
        )]);
        let path = save_png(&frame, &dir, "clip", 65.0).expect("应能写出截图");
        assert!(path.ends_with("clip_00-01-05.png"));
        let back = image::open(&path).expect("应能读回截图").to_rgba8();
        assert_eq!(back.dimensions(), (2, 1));
        // BGRA 的蓝 → RGBA 的蓝；BGRA 的红 → RGBA 的红（通道换了，颜色不变）
        assert_eq!(back.get_pixel(0, 0).0, [0, 0, 255, 255]);
        assert_eq!(back.get_pixel(1, 0).0, [255, 0, 0, 255]);
        // 同一位置再存一次不能覆盖上一张
        let again = save_png(&frame, &dir, "clip", 65.0).expect("应能写出第二张");
        assert_ne!(again, path);
        let _ = std::fs::remove_dir_all(&dir);
    }
}
