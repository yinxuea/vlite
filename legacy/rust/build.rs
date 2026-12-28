//! 构建脚本：把应用图标嵌入 exe 资源。
//!
//! Windows 下窗口/任务栏/Alt-Tab 的图标来自 exe 的 RT_ICON 资源，
//! 而不是 WindowOptions（它的 icon 字段只在 X11 生效）。
//!
//! gpui 已经通过 `windows-manifest` feature 嵌入了 RT_MANIFEST，
//! 所以这里只提供 ICON，并用 `manifest_optional()` 不重复塞 manifest。

fn main() {
    println!("cargo:rerun-if-changed=assets/vlite.ico");
    println!("cargo:rerun-if-changed=assets/vlite.rc");

    #[cfg(windows)]
    embed_resource::compile("assets/vlite.rc", embed_resource::NONE)
        .manifest_optional()
        .expect("嵌入应用图标失败");
}
