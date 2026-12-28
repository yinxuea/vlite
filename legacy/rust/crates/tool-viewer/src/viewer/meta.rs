//! 图片元信息：尺寸、文件大小、格式、修改时间。
//!
//! 与 [`super::state`] 一样是纯逻辑，不依赖 GPUI——渲染里不做文件 IO，
//! 所以换图时把信息算好存起来，渲染时直接读。

use std::path::Path;

use crate::image::{ExifSummary, Format, Inspect};

/// 一张图片的元信息。
#[derive(Clone, Debug, PartialEq)]
pub struct ImageMeta {
    /// 显示宽度（源像素，已按 EXIF 方向校正）
    pub width: u32,
    /// 显示高度（源像素，已按 EXIF 方向校正）
    pub height: u32,
    /// 文件字节数
    pub bytes: u64,
    /// 格式名（PNG / JPEG / GIF …）
    pub format: &'static str,
    /// 修改时间的本地文本（`2026-12-07 10:42`）。读不到为 `None`。
    pub modified: Option<String>,
    /// EXIF 方向（1 表示不需要旋转）。信息面板要能说明"为什么是竖的"。
    pub orientation: u8,
    /// 常用拍摄参数（时间 / 相机 / 光圈 / 快门 / ISO）。没有的字段为 `None`。
    pub exif: ExifSummary,
}

impl ImageMeta {
    /// 从一次文件头探测结果构造，避免同一张图反复读盘。
    ///
    /// 尺寸读不到（异常 TIFF）返回 `None`——信息面板显示"无法读取图片信息"，
    /// 与旧行为一致。
    pub fn from_inspect(path: &Path, bytes: u64, inspect: Inspect) -> Option<Self> {
        let (width, height) = inspect.size?;
        Some(Self {
            width,
            height,
            bytes,
            format: format_label(inspect.format),
            modified: vlite_platform::filetime::modified_text(path),
            orientation: inspect.orientation,
            exif: inspect.exif,
        })
    }

    /// "1600 × 2400" 形式的尺寸文本。
    pub fn dimensions(&self) -> String {
        format!("{} × {}", self.width, self.height)
    }

    /// 像素总数（百万像素），保留一位小数。
    ///
    /// 用户判断"这张图能不能压"看的是像素量，不是宽高两个数。
    pub fn megapixels(&self) -> String {
        let mp = f64::from(self.width) * f64::from(self.height) / 1_000_000.0;
        format!("{mp:.1} MP")
    }

    /// 人类可读的文件大小（128 KB / 1.5 MB）。
    pub fn size_text(&self) -> String {
        const KB: f64 = 1024.0;
        const MB: f64 = 1024.0 * 1024.0;
        let bytes = self.bytes as f64;
        if bytes >= MB {
            format!("{:.1} MB", bytes / MB)
        } else if bytes >= KB {
            format!("{} KB", (bytes / KB).round() as u64)
        } else {
            format!("{} B", self.bytes)
        }
    }
}

/// 按嗅探出的格式给出展示名。认不出来时写"图片"，不硬编一个错的名字。
fn format_label(format: Option<Format>) -> &'static str {
    match format {
        Some(Format::Png) => "PNG",
        Some(Format::Jpeg) => "JPEG",
        Some(Format::Gif) => "GIF",
        Some(Format::Bmp) => "BMP",
        Some(Format::Webp) => "WebP",
        Some(Format::Tiff) => "TIFF",
        Some(Format::Ico) => "ICO",
        None => "图片",
    }
}
