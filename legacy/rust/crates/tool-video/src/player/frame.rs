//! 解码帧 → GPUI 渲染图。
//!
//! 解码后端给的是 BGRA（MF 的 RGB32），而 `RenderImage` 在 gpui 里同样按
//! BGRA 解释，所以这里**不换通道**，只做三件事：负 stride 翻转、alpha 拉满、
//! 尺寸异常时退回空图。解码数据来自外部文件，任何不自洽都只表现为"没有画面"，
//! 不允许 panic。
//!
//! ## 为什么按值收 `VideoFrame`
//!
//! 每一帧都是一块 1280×720 ≈ 3.7MB（1080p 8MB）的缓冲。按引用收就得先新分配
//! 一块、再把每行拷过去——纯搬运，一秒 30 次。按值收则：行距正好等于行宽
//! （解码器最常见的输出）时直接把这块缓冲交出去，一次拷贝都不做；只有带行距
//! 填充或自底向上时才重新排版。720p30 下省掉的 memcpy 约 110MB/s。

use std::sync::Arc;

use gpui_kit::RenderImage;
use vlite_platform::media::VideoFrame;

/// 每像素字节数：BGRA / RGBA 都是 4。
const PIXEL_BYTES: usize = 4;

/// 第 4 字节（alpha）的下标。
const ALPHA: usize = 3;

/// 把解码出来的一帧转成 GPUI 的渲染图。
pub fn to_render_image(frame: VideoFrame) -> Arc<RenderImage> {
    let VideoFrame {
        mut data,
        stride,
        width,
        height,
        ..
    } = frame;
    let width = width as usize;
    let height = height as usize;
    // 负 stride = 缓冲自底向上存，翻转标记必须在取绝对值之前留下
    let bottom_up = stride < 0;
    let stride = stride.unsigned_abs() as usize;
    let row_bytes = width * PIXEL_BYTES;
    // 尺寸 / 缓冲长度不自洽时回退空图：坏数据只该表现为"没有画面"。
    if width == 0 || height == 0 || stride < row_bytes || data.len() < stride.saturating_mul(height)
    {
        return placeholder();
    }

    let mut pixels = if stride == row_bytes && !bottom_up {
        // 行距等于行宽且正向：布局已经是紧凑的，直接复用这块缓冲（零拷贝）
        data.truncate(row_bytes * height);
        data
    } else {
        repack(&data, stride, row_bytes, height, bottom_up)
    };
    opaque(&mut pixels);
    render_image(width, height, pixels)
}

/// 带行距填充或自底向上时的重新排版：按行搬到紧凑的正向布局。
fn repack(data: &[u8], stride: usize, row_bytes: usize, height: usize, bottom_up: bool) -> Vec<u8> {
    let mut out = vec![0u8; row_bytes * height];
    for y in 0..height {
        // 画面第 y 行在源缓冲里的行号：自底向上时是 height-1-y
        let src_row = if bottom_up { height - 1 - y } else { y };
        let start = src_row * stride;
        out[y * row_bytes..(y + 1) * row_bytes].copy_from_slice(&data[start..start + row_bytes]);
    }
    out
}

/// 把 alpha 拉满。
///
/// 解码出的第 4 字节是填充位，值不确定；不拉满会得到半透明画面（严重时全黑）。
/// 按 4 字节一组走 `as_chunks_mut`，编译器能把它向量化，比逐像素算下标快得多。
fn opaque(pixels: &mut [u8]) {
    for pixel in pixels.as_chunks_mut::<PIXEL_BYTES>().0 {
        pixel[ALPHA] = 0xFF;
    }
}

/// 尺寸装不进 `u32` 或缓冲长度对不上时同样回退空图。
fn render_image(width: usize, height: usize, pixels: Vec<u8>) -> Arc<RenderImage> {
    let (Ok(w), Ok(h)) = (u32::try_from(width), u32::try_from(height)) else {
        return placeholder();
    };
    let Some(buffer) = image::RgbaImage::from_raw(w, h, pixels) else {
        return placeholder();
    };
    Arc::new(RenderImage::new(vec![image::Frame::new(buffer)]))
}

/// 1×1 透明占位图：没有可画内容时的兜底。
fn placeholder() -> Arc<RenderImage> {
    Arc::new(RenderImage::new(vec![image::Frame::new(
        image::RgbaImage::new(1, 1),
    )]))
}

#[cfg(test)]
mod tests {
    use super::to_render_image;
    use vlite_platform::media::VideoFrame;

    fn frame(data: Vec<u8>, stride: i32, width: u32, height: u32) -> VideoFrame {
        VideoFrame {
            data,
            stride,
            width,
            height,
            pts: 0.0,
        }
    }

    #[test]
    fn negative_stride_is_flipped_top_down() {
        // 1x2、stride=-4：文件里第一行是画面**下**半行
        let data = vec![
            0x10, 0x20, 0x30, 0x00, // 源第 0 行（BGRA）
            0x40, 0x50, 0x60, 0x00, // 源第 1 行
        ];
        let image = to_render_image(frame(data, -4, 1, 2));
        let bytes = image.as_bytes(0).expect("帧存在");
        assert_eq!(
            &bytes[0..4],
            &[0x40, 0x50, 0x60, 0xFF],
            "上半行应取源第 1 行"
        );
        assert_eq!(&bytes[4..8], &[0x10, 0x20, 0x30, 0xFF]);
    }

    /// 行距大于行宽（带 8 字节填充）时按行压紧，填充字节不能进画面。
    #[test]
    fn padded_rows_are_compacted() {
        let data = vec![
            1, 2, 3, 0, 0xAA, 0xAA, 0xAA, 0xAA, // 第 0 行 + 4 字节填充
            4, 5, 6, 0, 0xAA, 0xAA, 0xAA, 0xAA, // 第 1 行 + 填充
        ];
        let image = to_render_image(frame(data, 8, 1, 2));
        let bytes = image.as_bytes(0).expect("帧存在");
        assert_eq!(&bytes[0..4], &[1, 2, 3, 0xFF]);
        assert_eq!(&bytes[4..8], &[4, 5, 6, 0xFF]);
    }

    /// 紧凑布局走零拷贝分支：内容原样保留，alpha 一律拉满。
    #[test]
    fn compact_rows_keep_content_and_force_opaque() {
        let data = vec![10, 20, 30, 0, 40, 50, 60, 0];
        let image = to_render_image(frame(data, 8, 2, 1));
        let bytes = image.as_bytes(0).expect("帧存在");
        assert_eq!(bytes, &[10, 20, 30, 0xFF, 40, 50, 60, 0xFF]);
    }

    /// 缓冲长度与尺寸对不上时回退 1×1 空图，而不是越界切片 panic。
    #[test]
    fn broken_buffer_falls_back_to_placeholder() {
        let image = to_render_image(frame(vec![0u8; 8], -4, 4, 2));
        assert_eq!(image.as_bytes(0).map(<[u8]>::len), Some(4), "应为 1×1 占位");
        assert_eq!(image.size(0).width, gpui_kit::DevicePixels(1));
    }
}
