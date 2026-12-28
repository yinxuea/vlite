//! 视频播放器工具。只依赖 core/ui/platform/tool-api 与 gpui-kit，不认识宿主。

// 工具层不声明 Win32；MF/WASAPI 全在 vlite-platform::media。
#![forbid(unsafe_code)]

mod descriptor;
mod player;
mod prefs;
mod trace;

pub use descriptor::{descriptor, open_video};
