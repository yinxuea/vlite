//! VLite UI 设计系统
//!
//! 独立 crate，集中管理表现层基础设施：设计 token 访问（`tokens`）、
//! 布局原语（`primitives`）、自绘标题栏（`titlebar`）、窗口参数（`window`）、
//! 动效（`motion`）、开发期主题热重载（`dev_theme`），以及把平台层的显示器
//! 翻译成 gpui `DisplayId` 的适配（`display`）。
//!
//! 这里不放任何业务逻辑，也不认识 `Page`、`Config` 或工具 id；
//! 宿主和工具统一通过 `vlite_ui` 使用本 crate 的公共 API。

// 本模块是 `docs/DESIGN.md` 的代码投影：Palette 与 primitives 构成完整语义面。
// 部分 token 当前尚无调用点，属于规范的一部分而非冗余，因此整体放开 dead_code。
// 新增页面应优先复用这些原语，而不是另起一套局部样式。
#![allow(dead_code)]
// 设计系统里不需要与系统底层打交道：一旦有人在这里写 unsafe，
// 说明这层已经越界（应该下沉到 vlite-platform）。让编译器替我们守这条线。
#![forbid(unsafe_code)]

pub mod dev_theme;
pub mod display;
pub mod motion;
pub mod primitives;
pub mod scroll;
pub mod theme;
pub mod titlebar;
pub mod tokens;
pub mod window;

// ThemeKind 定义在 core（core 不依赖 UI 层），这里原样转出给宿主与工具
pub use tokens::Palette;
pub use vlite_core::config::ThemeKind;
