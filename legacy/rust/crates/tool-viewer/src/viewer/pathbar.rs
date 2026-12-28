//! 底栏左侧的完整地址段（目录 + 文件名）。
//!
//! 为什么放在底栏里，而不是自己一条带：
//!
//! - 曾经真的做过一条独立的 22px 路径栏，钉在窗口最底下。结果是窗口底部
//!   两条横线叠着，看着像"多了一层"，而且底下那条随时可能被窗口高度裁掉；
//! - 底栏（30px）本来就有一半是空的，地址放进来只是把"文件名"那一段换成
//!   完整路径，**信息没多占一像素**；
//! - 信息面板（`I`）能看全，但那是"点开才看"的一层，扫一眼路径还要开关一次。
//!
//! 显示策略：目录用次要色、可截断，文件名用主色、不截断——
//! 路径再长，最后一段（用户真正要找的那个名字）也始终看得见。
//!
//! 交互：整段可点，一点即复制完整路径。菜单里的"复制路径"走同一个方法，
//! 两个入口各写一份，迟早出现"菜单能复制、点路径没反应"。
//!
//! 空间不够时不显示"点击复制路径"这类提示：底栏宽度是共用的，
//! 提示会把路径本身挤成省略号，那就本末倒置了。点击后的提示条会回显完整路径。

use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_core::natural::display_path;
use vlite_ui::Palette;

use super::Viewer;

impl Viewer {
    /// 显示 / 隐藏底栏里的地址段。
    pub(crate) fn toggle_pathbar(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.pathbar_on = !self.pathbar_on;
        // 布局变了，画布高度跟着变：拖动起点记的是旧画布坐标，先结束这次拖动
        self.drag = None;
        self.reflow(window);
        self.notice = Some(
            if self.pathbar_on {
                "地址已显示（P 切换）"
            } else {
                "地址已隐藏（P 切换）"
            }
            .to_string(),
        );
        self.save_prefs();
        cx.notify();
    }

    /// 复制当前图片的完整路径到剪贴板。
    ///
    /// 菜单"复制路径"与地址段点击共用这一个方法：文案、成败判断只有一份。
    pub(crate) fn copy_current_path(&mut self, cx: &mut Context<Self>) {
        match self.current() {
            Some(path) => {
                let text = display_path(path);
                let ok = vlite_platform::clipboard::set_text(&text);
                self.notice = Some(if ok {
                    format!("已复制路径：{text}")
                } else {
                    "剪贴板被占用，复制失败".to_string()
                });
            }
            None => self.notice = Some("没有可复制的路径".to_string()),
        }
        cx.notify();
    }

    /// 底栏里的地址段。没有图片时也画（写"无图片"），
    /// 位置固定，用户不会看到底栏左端忽有忽无。
    pub(crate) fn render_path_segment(
        &mut self,
        p: &Palette,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let has_file = self.current().is_some();
        let (dir, name) = match self.current() {
            Some(path) => (
                path.parent().map(dir_with_sep).unwrap_or_default(),
                path.file_name()
                    .map(|n| n.to_string_lossy().to_string())
                    .unwrap_or_default(),
            ),
            None => (String::new(), "无图片".to_string()),
        };
        let palette = *p;

        let mut row = div()
            // 带 id 才是 Stateful：`hover` 挂在这类元素上
            .id("viewer-path")
            .flex()
            .items_center()
            // 先于右侧的尺寸信息被压缩：地址再重要，也不能把页码挤出去
            .flex_1()
            .min_w(px(0.))
            .gap_1()
            .px_1()
            .rounded(p.radius_control)
            .overflow_hidden()
            .text_xs()
            // 目录可收缩：长路径先省中间那段，文件名必须留着
            .child(
                div()
                    .min_w(px(0.))
                    .truncate()
                    .text_color(p.text_muted)
                    .child(dir),
            )
            .child(div().flex_shrink_0().text_color(p.text).child(name));

        if has_file {
            row = row
                .cursor_pointer()
                .hover(move |style| style.bg(palette.surface_alt))
                .on_click(cx.listener(|this, _: &ClickEvent, _, cx| this.copy_current_path(cx)));
        }
        row.into_any_element()
    }
}

/// 目录后面补一个反斜杠，让它和文件名连起来就是完整路径。
///
/// 盘根（`E:\`）本身已经带反斜杠，再补一个会得到 `E:\\`——
/// 虽然 Windows 不在意，但用户会以为路径坏了。
fn dir_with_sep(dir: &std::path::Path) -> String {
    let text = display_path(dir);
    if text.ends_with('\\') {
        text
    } else {
        format!("{text}\\")
    }
}

#[cfg(test)]
mod tests {
    // 顶层 `use gpui_kit::*` 把 gpui 的同名 `test` 宏带进了作用域，
    // 这里要的是标准库的内建 `#[test]`，必须先把它遮住。
    use core::prelude::v1::test;

    use super::dir_with_sep;

    /// 目录要补反斜杠，拼上文件名才是完整路径。
    #[test]
    fn dir_gets_trailing_separator() {
        assert_eq!(
            dir_with_sep(std::path::Path::new("E:/tmp/vlite")),
            "E:\\tmp\\vlite\\"
        );
    }

    /// 盘根已有反斜杠，不能再补一个。
    #[test]
    fn drive_root_keeps_single_separator() {
        assert_eq!(dir_with_sep(std::path::Path::new("E:\\")), "E:\\");
    }
}
