//! 媒体层：Media Foundation 解码与 WASAPI 输出的平台适配。
//!
//! 工具只拿到纯数据（帧、PCM、时长），COM/句柄的生命周期全部关在本模块里。
//! 所有 `unsafe` 留在本目录；工具层不得直接声明 Win32。

mod mf;
mod rotate;
mod wasapi;

pub use mf::{probe, AudioReader, FrameFormat, VideoReader};
pub use wasapi::AudioOutput;

/// 打开媒体后一次探测得到的信息。视频播放器开窗前用它定窗口比例。
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct MediaInfo {
    /// 总时长（秒）。0 表示拿不到（部分流式封装）。
    pub duration: f64,
    /// 视频宽（像素）。没有视频轨时为 0。
    pub width: u32,
    /// 视频高（像素）。没有视频轨时为 0。
    pub height: u32,
    pub has_audio: bool,
}

/// 解码出的一帧。
///
/// `stride` 带符号：负数表示缓冲里是自底向上存的（MF RGB32 常见）。
/// `data` 的布局由解码路径决定：RGB32 是 `abs(stride)` 字节一行；
/// NV12 已在平台层转成 BGRA，stride 恒为正。
#[derive(Debug, Clone)]
pub struct VideoFrame {
    pub data: Vec<u8>,
    pub stride: i32,
    pub width: u32,
    pub height: u32,
    /// 展示时间（秒）
    pub pts: f64,
}

/// 一段解码后的 PCM（f32 交错）。
#[derive(Debug, Clone)]
pub struct AudioChunk {
    pub samples: Vec<f32>,
    pub sample_rate: u32,
    pub channels: u16,
    /// 这段 PCM 对应的媒体时间（秒）
    pub pts: f64,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct MediaError {
    pub message: String,
    /// 原始 HRESULT（有的话）。工具层靠它把“缺解码器”翻成人话。
    pub code: Option<u32>,
}

impl MediaError {
    pub fn new(message: impl Into<String>) -> Self {
        Self {
            message: message.into(),
            code: None,
        }
    }
}

impl std::fmt::Display for MediaError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.message)
    }
}

impl std::error::Error for MediaError {}

impl From<windows::core::Error> for MediaError {
    fn from(e: windows::core::Error) -> Self {
        Self {
            message: e.message(),
            code: Some(e.code().0 as u32),
        }
    }
}
