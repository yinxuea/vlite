//! 设计 token 访问层
//!
//! 这是全项目**唯一**的颜色来源。所有渲染代码从这里取色。
//! 禁止出现 `rgb(0x...)` / `hsla(...)` 字面量——语义定义见 `docs/DESIGN.md`。
//!
//! 用法：
//! ```ignore
//! let p = Palette::new(cx);
//! div().bg(p.surface).text_color(p.text)
//! ```

use gpui_kit::component::ActiveTheme as _;
use gpui_kit::{rgb, App, Hsla, Pixels};

/// 一帧的语义色与度量快照。
///
/// 每次渲染取一次，builder 链里只引用局部变量，避免反复调用 `cx.theme()`。
/// 全部字段随主题（亮/暗）自动切换。
#[derive(Clone, Copy, Debug)]
pub struct Palette {
    /// 窗口最底层背景
    pub bg: Hsla,
    /// 侧边导航栏底色
    pub sidebar: Hsla,
    /// 卡片 / 面板 / 浮层表面
    pub surface: Hsla,
    /// 次级填充（选中项、标签底）
    pub surface_alt: Hsla,
    /// 主文字
    pub text: Hsla,
    /// 次要文字（说明、描述、时间戳）
    pub text_muted: Hsla,
    /// 常规描边
    pub border: Hsla,
    /// 交互态填充（悬停）。**只能当底色，不能当文字色**：
    /// 亮色主题下它是近白的 `neutral-100`，当文字等于隐形。
    pub accent: Hsla,
    /// 交互态上的文字
    pub accent_text: Hsla,
    /// 可点击文字（"改"、"接管"、"重置"这类行内操作）
    ///
    /// 亮/暗两侧都是近正文色（`neutral-950` / `neutral-50`），保证小字号下
    /// 对比够；"可点"的提示交给 `cursor_pointer` 与悬停底色，不靠颜色差。
    pub link: Hsla,
    /// 主操作色
    pub primary: Hsla,
    /// 主操作色上的文字
    pub primary_text: Hsla,
    /// 品牌强调色：用于选中态图标、图标块、箭头、强调文字。
    ///
    /// 亮色为靛蓝 `#4f46e5`，暗色提亮为 `#818cf8`，保证两套主题下都能当文字色。
    pub brand: Hsla,
    /// 品牌强调色的淡底（选中导航项、图标块、装饰光晕）
    pub brand_soft: Hsla,
    /// 品牌强调色的描边（悬停卡片边框、录制态按键槽）
    pub brand_border: Hsla,
    /// 品牌色底上的文字（白色）
    pub brand_text: Hsla,
    /// 成功态
    pub success: Hsla,
    /// 成功态上的文字
    pub success_text: Hsla,
    /// 警告态
    pub warning: Hsla,
    /// 危险态（删除、不可逆操作）
    pub danger: Hsla,
    /// 危险态上的文字
    pub danger_text: Hsla,
    /// 焦点环
    pub ring: Hsla,
    /// 卡片圆角
    pub radius_card: Pixels,
    /// 控件圆角（按钮、输入框、导航项）
    pub radius_control: Pixels,
}

impl Palette {
    /// 从当前主题取一份快照。
    pub fn new(cx: &App) -> Self {
        let theme = cx.theme();
        let dark = theme.mode.is_dark();
        // 品牌色不跟 `primary` 走：暗色主题里 primary 是按钮底色（偏深），
        // 当文字/图标放在深色卡片上对比不够，所以单独提亮一档。
        let brand = if dark {
            Hsla::from(rgb(0x818cf8))
        } else {
            Hsla::from(rgb(0x4f46e5))
        };
        Self {
            bg: theme.background,
            sidebar: theme.sidebar,
            surface: theme.popover,
            surface_alt: theme.secondary,
            text: theme.foreground,
            text_muted: theme.muted_foreground,
            border: theme.border,
            accent: theme.accent,
            accent_text: theme.accent_foreground,
            link: theme.link,
            primary: theme.primary,
            primary_text: theme.primary_foreground,
            brand,
            brand_soft: brand.opacity(if dark { 0.16 } else { 0.09 }),
            brand_border: brand.opacity(if dark { 0.38 } else { 0.28 }),
            brand_text: Hsla::from(rgb(0xffffff)),
            success: theme.success,
            success_text: theme.success_foreground,
            warning: theme.warning,
            danger: theme.danger,
            danger_text: theme.danger_foreground,
            ring: theme.ring,
            radius_card: theme.radius_lg,
            radius_control: theme.radius,
        }
    }
}
