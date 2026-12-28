//! VLite 平台适配层
//!
//! 承接所有与 Windows 系统打交道、但不涉及 UI 渲染的细节：
//! `fta` 与 `registry` 共同构成文件关联（association）能力，
//! `window` 提供窗口几何：多显示器识别（物理像素）与纯数值的摆放计算（逻辑像素），`console` 处理控制台附着，
//! `com` 管 STA 线程模型（shell 对话框要用），
//! `dialog` 封装系统对话框（纯 Win32，不起任何子进程），
//! `filetime` 给本地化的修改时间，`image_decode` 用 WIC 按目标边长缩放解码图片，
//! `clipboard` 往剪贴板写文本 / 文件 / 位图，`shell` 做定位、打开与回收站删除，
//! `cursor` 在拖动平移时强制换成"移动"光标（GPUI 的手形光标在 Windows 上不生效），
//! 并为全屏播放提供光标隐藏（`set_hidden`，按翻转调用 `ShowCursor`），
//! `media` 封装 Media Foundation：媒体探测与视频解码（RGB32 优先、NV12 兜底）。
//!
//! 依赖方向：本层可以依赖 `vlite-core`，上层（宿主 / UI / 工具）可以依赖本层；
//! 本层不得依赖 UI、宿主或工具。

pub mod clipboard;
pub(crate) mod com;
pub mod console;
pub mod cursor;
pub mod dialog;
pub mod filetime;
pub mod fta;
pub mod image_decode;
pub mod media;
pub mod registry;
pub mod shell;
pub mod single_instance;
pub mod window;

/// 探测当前线程的 COM 套间模型（见 [`com::apartment`]）。
///
/// 只暴露这一个诊断口径，`with_ole` 这类内部工具留在 crate 内，
/// 免得上层自己写一套不配对的 `CoInitializeEx`。
pub use com::apartment;
