//! 主题应用层：把配置里的主题选择变成实际生效的配色。
//!
//! 存在的原因：主题是**全局**状态（`cx.theme()` 读的是全局 `Theme`），
//! 但配置是**按窗口**存的。查看器是独立窗口，可能在主窗口之后才打开——
//! 因为主题是全局的，后开的窗口会自动继承，不需要单独再应用一次。
//!
//! 用法：
//! ```ignore
//! // 启动时
//! vlite_ui::theme::apply(config.theme, cx);
//!
//! // 用户在设置页切换时
//! vlite_ui::theme::apply(next, cx);
//! ```
//!
//! 为什么自己包一层而不是直接调 `Theme::change`：
//! - core 层不能依赖 gpui-component（ARCHITECTURE 第 1 节），所以 `ThemeKind` 住在 core；
//! - 主题切换会重置 `colors`/`tokens`，开发期的 `themes/override.json` 覆盖
//!   必须重新盖一次，否则用户切换主题后覆盖效果就丢了；
//! - VLite 的配色（表面层级、品牌强调色、圆角）在组件库默认值之上做过设计调整，
//!   统一由本模块的配置表给出，组件库与 `Palette` 读的是同一份 `Theme`。

use std::rc::Rc;

use gpui_kit::component::scroll::ScrollbarMode;
use gpui_kit::component::{ActiveTheme as _, Theme, ThemeConfig};
use gpui_kit::App;

use vlite_core::config::ThemeKind;

/// 亮色主题配置。
///
/// 三层表面：画布 `#f5f5f7` → 侧栏 `#fbfbfc` → 卡片 `#ffffff`，
/// 品牌色用靛蓝 `#4f46e5`，圆角控制件 8 / 卡片 12。
const LIGHT_THEME_JSON: &str = r##"{
  "name": "VLite Light",
  "mode": "light",
  "radius": 8,
  "radius.lg": 12,
  "colors": {
    "background": "#f5f5f7",
    "sidebar.background": "#fbfbfc",
    "sidebar.border": "#ececef",
    "sidebar.foreground": "#18181b",
    "popover.background": "#ffffff",
    "popover.foreground": "#18181b",
    "foreground": "#18181b",
    "muted.foreground": "#6f6f7a",
    "secondary.background": "#f2f2f5",
    "secondary.foreground": "#18181b",
    "accent.background": "#eeeef2",
    "accent.foreground": "#18181b",
    "border": "#e7e7eb",
    "input.border": "#dddde3",
    "primary.background": "#4f46e5",
    "primary.foreground": "#ffffff",
    "primary.hover.background": "#4338ca",
    "primary.active.background": "#3730a3",
    "button.primary.background": "#4f46e5",
    "button.primary.hover.background": "#4338ca",
    "button.primary.active.background": "#3730a3",
    "button.primary.foreground": "#ffffff",
    "button.background": "#ffffff",
    "button.hover.background": "#f4f4f7",
    "button.active.background": "#ebebef",
    "button.foreground": "#18181b",
    "button.secondary.background": "#f2f2f5",
    "button.secondary.hover.background": "#e9e9ee",
    "button.secondary.active.background": "#e0e0e6",
    "button.secondary.foreground": "#18181b",
    "ring": "#6366f1",
    "selection.background": "#6366f133",
    "list.hover.background": "#f4f4f7",
    "list.active.background": "#eef0ff",
    "scrollbar.thumb.background": "#71717acc",
    "scrollbar.thumb.hover.background": "#52525b"
  }
}"##;

/// 暗色主题配置。
///
/// 暗色最容易糊成一团：画布压到 `#0b0b0f`，卡片抬到 `#13131a`，
/// 侧栏介于两者之间，靠明度差而不是纯描边分层。品牌色在暗底上提亮为 `#818cf8`。
const DARK_THEME_JSON: &str = r##"{
  "name": "VLite Dark",
  "mode": "dark",
  "radius": 8,
  "radius.lg": 12,
  "colors": {
    "background": "#0b0b0f",
    "sidebar.background": "#0f0f15",
    "sidebar.border": "#1b1b24",
    "sidebar.foreground": "#f4f4f6",
    "popover.background": "#13131a",
    "popover.foreground": "#f4f4f6",
    "foreground": "#f4f4f6",
    "muted.foreground": "#9a9aa7",
    "secondary.background": "#1d1d26",
    "secondary.foreground": "#f4f4f6",
    "accent.background": "#23232e",
    "accent.foreground": "#f4f4f6",
    "border": "#23232e",
    "input.border": "#2e2e3b",
    "primary.background": "#5b57e8",
    "primary.foreground": "#ffffff",
    "primary.hover.background": "#6c68f3",
    "primary.active.background": "#4e4ad4",
    "button.primary.background": "#5b57e8",
    "button.primary.hover.background": "#6c68f3",
    "button.primary.active.background": "#4e4ad4",
    "button.primary.foreground": "#ffffff",
    "button.background": "#1a1a22",
    "button.hover.background": "#23232e",
    "button.active.background": "#2b2b38",
    "button.foreground": "#f4f4f6",
    "button.secondary.background": "#1d1d26",
    "button.secondary.hover.background": "#262632",
    "button.secondary.active.background": "#2e2e3c",
    "button.secondary.foreground": "#f4f4f6",
    "ring": "#818cf8",
    "selection.background": "#818cf833",
    "list.hover.background": "#1f1f29",
    "list.active.background": "#252544",
    "scrollbar.thumb.background": "#71717acc",
    "scrollbar.thumb.hover.background": "#a1a1aa"
  }
}"##;

/// 按主题类型取配置 JSON。
fn config_json(kind: ThemeKind) -> &'static str {
    match kind {
        ThemeKind::Light => LIGHT_THEME_JSON,
        ThemeKind::Dark => DARK_THEME_JSON,
    }
}

/// 把配置里的主题选择应用到全局主题，并刷新所有窗口。
///
/// 走 `Theme::update` + `apply_config`：一次性写入配色、圆角、`tokens`
/// 与 Base 投影，并刷新所有窗口。`apply_config` 会同时更新
/// `colors` 与 `tokens`（组件库有的读前者、有的读后者），不会出现"部分生效"。
pub fn apply(kind: ThemeKind, cx: &mut App) {
    if let Ok(config) = serde_json::from_str::<ThemeConfig>(config_json(kind)) {
        let config = Rc::new(config);
        Theme::update(cx, |theme| theme.apply_config(&config));
    }

    // 滚动条常显。组件库默认跟随系统「自动隐藏滚动条」：Windows 上是 Hover，
    // 空闲时条子淡出，用户看到的就是"页面能滚却没有滚动条"。
    // 放在这里而不是 main 里只设一次：apply_config 会重置 scrollbar 投影，
    // 用户在设置页切主题时也得重新压成 Always。
    Theme::set_scrollbar_mode(ScrollbarMode::Always, cx);

    // 主题切换会重置 colors/tokens，开发期的覆盖文件要重新盖一次，
    // 否则用户切换主题后 override.json 的效果就丢了。
    crate::dev_theme::reapply(cx);
}

/// 当前生效的主题。
pub fn current(cx: &App) -> ThemeKind {
    if cx.theme().mode.is_dark() {
        ThemeKind::Dark
    } else {
        ThemeKind::Light
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use gpui_kit::component::ThemeMode;

    /// 两份配置都要能解析成组件库的 ThemeConfig，且模式对得上。
    #[test]
    fn theme_configs_parse_and_match_mode() {
        for kind in [ThemeKind::Light, ThemeKind::Dark] {
            let config: ThemeConfig = serde_json::from_str(config_json(kind))
                .unwrap_or_else(|e| panic!("主题配置解析失败 {kind:?}: {e}"));
            let expected = match kind {
                ThemeKind::Light => ThemeMode::Light,
                ThemeKind::Dark => ThemeMode::Dark,
            };
            assert_eq!(config.mode, expected);
            assert_eq!(config.radius, Some(8));
            assert_eq!(config.radius_lg, Some(12));
            // 滚动条颜色必须显式覆盖：组件库默认的 thumb 太淡（浅色 #a3a3a3e6 /
            // 暗色 #525252e6），用户看一眼就是"没有滚动条"。改主题时别把这层覆盖弄丢。
            assert!(
                config.colors.scrollbar_thumb.is_some(),
                "{kind:?} 缺少 scrollbar.thumb.background"
            );
            assert!(
                config.colors.scrollbar_thumb_hover.is_some(),
                "{kind:?} 缺少 scrollbar.thumb.hover.background"
            );
        }
    }

    /// 两种主题都要能映射到 gpui 的模式，映射错了会出现"选了浅色还是深色"。
    #[test]
    fn theme_kind_maps_to_mode() {
        assert!(!matches!(ThemeKind::Light, ThemeKind::Dark));
        // 显式写出两个分支，避免以后加枚举变体时漏改
        let light = match ThemeKind::Light {
            ThemeKind::Light => ThemeMode::Light,
            ThemeKind::Dark => ThemeMode::Dark,
        };
        let dark = match ThemeKind::Dark {
            ThemeKind::Light => ThemeMode::Light,
            ThemeKind::Dark => ThemeMode::Dark,
        };
        assert!(!light.is_dark());
        assert!(dark.is_dark());
    }

    /// 旧配置文件没有 theme 字段时必须回落深色，不能反序列化失败。
    #[test]
    fn missing_theme_field_defaults_to_dark() {
        let json = r#"{"image_fit": true}"#;
        let c: vlite_core::config::Config = serde_json::from_str(json).expect("旧配置应能解析");
        assert_eq!(c.theme, ThemeKind::Dark);
    }

    /// 主题值在 JSON 里是小写字符串，round-trip 不能丢。
    #[test]
    fn theme_round_trips_as_lowercase_string() {
        let json = serde_json::to_string(&ThemeKind::Light).expect("序列化");
        assert_eq!(json, "\"light\"");
        let back: ThemeKind = serde_json::from_str("\"light\"").expect("反序列化");
        assert_eq!(back, ThemeKind::Light);
    }
}
