//! 宿主页面集合：每个文件承载主窗口的一类页面渲染。
//!
//! `MainWindow` 的状态与方法留在 `app.rs` / `host.rs`，这里只通过跨文件
//! `impl` 块分组渲染逻辑，避免把导航、最近文件和系统集成混在同一文件里。

pub mod dashboard;
pub mod integration;
pub mod recent;
pub mod settings;
pub mod tool;
