//! 图片查看器工具（阶段 4 从宿主拆出）。
//!
//! 只依赖 `vlite-core` / `vlite-ui` / `vlite-platform` / `vlite-tool-api` 与 `gpui-kit`，
//! 不认识宿主（`vlite` / `vlite-app`）；宿主只按 id 调用 `descriptor().open`。

// 工具层只做"读图 + 画图"，所有 Win32 调用都在 vlite-platform 里。
// 这里出现 unsafe 就意味着绕过了平台层抽象，直接编译失败比事后 review 更早。
#![forbid(unsafe_code)]

mod descriptor;
mod image;
mod prefs;
mod viewer;

pub use descriptor::{descriptor, open_image};
pub use viewer::Viewer;
