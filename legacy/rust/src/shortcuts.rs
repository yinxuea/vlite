//! 主窗口的快捷键：作用域 `host`，与任何工具都**不共用**。
//!
//! 每个窗口自己一套键位是这一层的设计前提：查看器里 `T` 是缩略图条、
//! `Esc` 是逐层退出一路退到关窗；主窗口里 `Ctrl+1…5` 是切页、`Esc` 只清提示。
//! 两边各有一张表、各存一份覆盖（`<scope>.<action>`），所以同一个键
//! 在两处绑不同的事不会打架。
//!
//! 本文件只管"键 → 动作"和录制流程，界面在 `pages/settings.rs`。

use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_core::config::Config;
use vlite_tool_api::shortcuts::{self, ShortcutDef};

use crate::app::{MainWindow, Page, SettingsSection};
use crate::tool_registry;

/// 本作用域的 id。配置里按 `host.<action>` 存覆盖值。
pub(crate) const SCOPE: &str = shortcuts::HOST_SCOPE;

/// 页面切换快捷键槽位：最多 9 页（Ctrl+1..9）。
///
/// 页面列表按启用的工具动态生成，键位表跟着页面走——少一个工具不会留下
/// 指向空页面的 Ctrl+N。超出 9 页的部分不占快捷键，仍可从侧栏点进去。
const PAGE_KEYS: [&str; 9] = [
    "ctrl+1", "ctrl+2", "ctrl+3", "ctrl+4", "ctrl+5", "ctrl+6", "ctrl+7", "ctrl+8", "ctrl+9",
];
const PAGE_ACTIONS: [&str; 9] = [
    "page-1", "page-2", "page-3", "page-4", "page-5", "page-6", "page-7", "page-8", "page-9",
];

/// 主窗口自己的固定动作（页面切换由 [`host_shortcuts`] 按导航动态拼上）。
///
/// 这里刻意不抢单字母键：主窗口是常驻的，把 `T` / `P` 这类键占掉，
/// 以后加搜索框、加输入框时会立刻打架。工具窗口可以抢，宿主不行。
const STATIC_SHORTCUTS: &[ShortcutDef] = &[
    ShortcutDef {
        action: "refresh",
        keys: "f5",
        label: "刷新文件关联状态",
    },
    ShortcutDef {
        action: "help",
        keys: "f1",
        label: "打开快捷键设置",
    },
    ShortcutDef {
        action: "dismiss",
        keys: "escape",
        label: "取消录制 / 清除底部提示",
    },
];

/// 当前生效的主窗口快捷键表：先列页面切换（按导航顺序），再列固定动作。
///
/// 标签直接取页面显示名（仪表盘 / 图片查看器 / 设置…），页面列表随启用工具
/// 变化，键位表也跟着变，不会出现"设置页写着 Ctrl+3 切到视频播放器、
/// 按了却去了集成页"。
pub(crate) fn host_shortcuts() -> Vec<ShortcutDef> {
    let mut defs: Vec<ShortcutDef> = crate::app::pages()
        .into_iter()
        .take(PAGE_KEYS.len())
        .enumerate()
        .map(|(i, page)| ShortcutDef {
            action: PAGE_ACTIONS[i],
            keys: PAGE_KEYS[i],
            label: page.label(),
        })
        .collect();
    defs.extend_from_slice(STATIC_SHORTCUTS);
    defs
}

/// 一次按键要触发的事。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum HostAction {
    /// 切到某一页
    Page(Page),
    /// 重新读注册表与配置
    Refresh,
    /// 打开设置页的"主界面"分区
    Help,
    /// 取消录制 / 清除提示
    Dismiss,
}

/// 正在等待用户按键的那一条快捷键。
///
/// 只记作用域与动作 id：录制过程中配置可能被别处改动，界面上的文案
/// 不该被冻结在点击那一刻的值。
#[derive(Clone, Copy, Debug)]
pub(crate) struct Capture {
    pub scope: &'static str,
    pub action: &'static str,
    pub label: &'static str,
}

/// 某个作用域的快捷键表。宿主自己也有一份（动态页面 + 固定动作），工具按 descriptor 取。
///
/// 找不到就返回空表：多一个还没声明快捷键的工具，不该让设置页崩掉。
pub(crate) fn defs_for(scope: &str) -> Vec<ShortcutDef> {
    if scope == SCOPE {
        return host_shortcuts();
    }
    tool_registry::all_descriptors()
        .into_iter()
        .find(|d| d.scope == scope)
        .map(|d| d.shortcuts.to_vec())
        .unwrap_or_default()
}

/// 页面切换动作（`page-N`）→ 当前导航里的第 N 页。
///
/// 按序号查 `pages()` 而不是写死枚举：启用工具变了，Ctrl+N 自动跟着页面走。
fn page_for_action(action: &str) -> Option<Page> {
    let n: usize = action.strip_prefix("page-")?.parse().ok()?;
    crate::app::pages().get(n.checked_sub(1)?).copied()
}

/// 规范串 → 主窗口动作。
fn action_for(config: &Config, chord: &str) -> Option<HostAction> {
    let def = host_shortcuts().into_iter().find(|def| {
        shortcuts::contains(def.keys_with(config.override_for(SCOPE, def.action)), chord)
    })?;
    match def.action {
        "refresh" => Some(HostAction::Refresh),
        "help" => Some(HostAction::Help),
        "dismiss" => Some(HostAction::Dismiss),
        action => page_for_action(action).map(HostAction::Page),
    }
}

/// 这个键在**同一个作用域**里是否已经被别的动作占用。
///
/// 只在作用域内查：主界面的 `F5` 和查看器的某个键撞上完全没关系——
/// 它们从来不会同时收到按键。跨作用域报"冲突"才是错的设计。
pub(crate) fn conflict(
    config: &Config,
    scope: &str,
    action: &str,
    chord: &str,
) -> Option<&'static str> {
    defs_for(scope)
        .iter()
        .find(|def| {
            def.action != action
                && shortcuts::contains(def.keys_with(config.override_for(scope, def.action)), chord)
        })
        .map(|def| def.label)
}

impl MainWindow {
    /// 主窗口的键盘入口。返回 `true` 表示这个键被消费，调用方应阻断后续派发。
    ///
    /// 录制态优先于功能键：用户点了"改"之后，按 `F1` 是想把它绑成 F1，
    /// 不是想打开快捷键设置。这个优先级反了，录制就永远录不到功能键。
    ///
    /// 从 `App::intercept_keystrokes` 调进来（见 `app.rs`），不在元素树上挂
    /// `on_key_down`：录制时焦点还在刚点过的「改」按钮上，冒泡阶段的按键会
    /// 被按钮 / 组件库先吃掉，表现为"点了改、按新键毫无反应"。
    pub(crate) fn on_key(&mut self, keystroke: &Keystroke, cx: &mut Context<Self>) -> bool {
        let Some(chord) = shortcuts::chord(
            &keystroke.key,
            keystroke.modifiers.control,
            keystroke.modifiers.alt,
        ) else {
            return false;
        };

        // 录制中：任何可识别的键都归录制，包括 F1/F5/Ctrl+1 这些功能键。
        if let Some(capture) = self.capture {
            if chord == "escape" {
                self.cancel_capture(cx);
            } else {
                self.apply_capture(capture, chord, cx);
            }
            return true;
        }

        match action_for(&self.config, &chord) {
            Some(HostAction::Page(page)) => {
                self.set_page(page, cx);
                true
            }
            Some(HostAction::Refresh) => {
                self.refresh();
                self.show_message("已重新读取文件关联状态。", cx);
                true
            }
            Some(HostAction::Help) => {
                self.settings_section = SettingsSection::Host;
                self.set_page(Page::Settings, cx);
                self.show_message("主界面的快捷键在下面这张表里改，只影响主窗口。", cx);
                true
            }
            // 提示条只在自己还显示着的时候才需要重绘：清空本身不必刷新。
            // 拆成两句而不是写成 `if self.message.take().is_some()`——
            // 那样 clippy 会要求把条件合并进 match 的 guard，而 guard 里做
            // `take()` 这种副作用，读起来比现在晦涩。
            Some(HostAction::Dismiss) => {
                let shown = self.message.take().is_some();
                if shown {
                    cx.notify();
                }
                true
            }
            // 未绑定的键不吞：设置页里还有滚动、Tab 导航等原生交互。
            None => false,
        }
    }

    /// 进入录制：下一次按键就是新键位。
    ///
    /// 必须先 `blur()` 掉当前焦点：设置页里的 `Switch` 是可聚焦控件，
    /// 焦点在它身上时 **空格** 会被它当成"切换"吃掉，用户就绑不上空格——
    /// 而空格恰好是查看器里最常用的一个键。焦点清空后按键从根节点分发，
    /// 才落到 [`MainWindow::on_key`]。
    pub(crate) fn begin_capture(
        &mut self,
        scope: &'static str,
        action: &'static str,
        label: &'static str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        window.blur(cx);
        self.capture = Some(Capture {
            scope,
            action,
            label,
        });
        self.show_message(
            format!("正在录制「{label}」：按下新键即生效，Esc 取消。"),
            cx,
        );
    }

    pub(crate) fn cancel_capture(&mut self, cx: &mut Context<Self>) {
        if self.capture.take().is_some() {
            self.show_message("已取消修改。", cx);
        }
    }

    /// 录制到新键：查冲突 → 落盘 → 退出录制。
    ///
    /// 冲突时不退出录制，让用户直接按另一个键——退出再点一次"改"太啰嗦。
    fn apply_capture(&mut self, capture: Capture, chord: String, cx: &mut Context<Self>) {
        let display = shortcuts::pretty(&chord);
        if let Some(other) = conflict(&self.config, capture.scope, capture.action, &chord) {
            self.show_message(
                format!("{display} 已被「{other}」占用（同一个功能里不能重复），换一个键。"),
                cx,
            );
            return;
        }

        self.config
            .set_override(capture.scope, capture.action, &chord);
        self.capture = None;
        // 后台落盘：键位已生效，写失败只进日志（HDD 上 fsync 偶发秒级，不能冻 UI）
        vlite_core::config::save_detached(self.config.clone());
        self.show_message(
            format!(
                "「{}」已改为 {display}（只影响这一个功能）。",
                capture.label
            ),
            cx,
        );
    }

    /// 恢复某一条的默认键位。
    pub(crate) fn reset_shortcut(
        &mut self,
        scope: &'static str,
        action: &'static str,
        cx: &mut Context<Self>,
    ) {
        let cleared = self.config.clear_override(scope, action);
        self.capture = None;
        if cleared {
            self.persist_config();
        }
        let msg = if cleared {
            "已恢复默认键位。"
        } else {
            "这一条用的本来就是默认键位。"
        };
        self.show_message(msg, cx);
    }

    /// 恢复某个功能的全部默认键位。
    pub(crate) fn reset_shortcuts(&mut self, scope: &'static str, cx: &mut Context<Self>) {
        let count = self.config.clear_scope_overrides(scope);
        self.capture = None;
        self.persist_config();
        let msg = if count == 0 {
            "这个功能用的本来就是默认键位。".to_string()
        } else {
            format!("已恢复默认键位（{count} 项）。")
        };
        self.show_message(msg, cx);
    }
}

#[cfg(test)]
mod tests {
    // 顶层 glob 导入把 gpui 的 `test` 宏带进作用域，先把标准库的拿回来。
    use core::prelude::v1::test;

    use super::{
        HostAction, SCOPE, STATIC_SHORTCUTS, action_for, conflict, defs_for, host_shortcuts,
    };
    use vlite_core::config::Config;
    use vlite_tool_api::shortcuts;

    /// 每个动作 id 都要真的有对应行为：表里写了、match 里漏了，
    /// 那个键就是"按了没反应"。
    #[test]
    fn every_table_entry_maps_to_an_action() {
        let config = Config::default();
        for def in host_shortcuts() {
            for key in def.keys.split('|').map(str::trim) {
                let ctrl = key.starts_with("ctrl+");
                let base = key.strip_prefix("ctrl+").unwrap_or(key);
                let chord = shortcuts::chord(base, ctrl, false).unwrap_or_default();
                assert!(
                    action_for(&config, &chord).is_some(),
                    "{}（{key}）没有对应动作",
                    def.action
                );
            }
        }
    }

    /// `Ctrl+1…N` 依次对应导航里的每一页，顺序不能乱：用户记的是"第几页"。
    /// 页面列表随启用工具变化，快捷键表必须跟着走。
    #[test]
    fn page_keys_follow_the_navigation_order() {
        let config = Config::default();
        let pages: Vec<HostAction> = (1..=9)
            .filter_map(|n| action_for(&config, &format!("ctrl+{n}")))
            .collect();
        let expected: Vec<HostAction> = crate::app::pages()
            .into_iter()
            .take(9)
            .map(HostAction::Page)
            .collect();
        assert_eq!(pages, expected);
        assert_eq!(pages.len(), crate::app::pages().len().min(9));
    }

    /// 主窗口不抢单字母键：以后加输入框时不必再改这张表。
    #[test]
    fn host_does_not_claim_bare_letters() {
        let config = Config::default();
        for key in ["t", "p", "i", "j", "space", "h"] {
            assert_eq!(action_for(&config, key), None, "{key} 不该被主窗口占用");
        }
    }

    /// 改过的键位立刻生效，旧键失效；覆盖只影响 `host`。
    #[test]
    fn overrides_rebind_host_keys_only() {
        let mut config = Config::default();
        config.set_override(SCOPE, "refresh", "ctrl+9");
        assert_eq!(action_for(&config, "ctrl+9"), Some(HostAction::Refresh));
        assert_eq!(action_for(&config, "f5"), None);

        // 同一个动作在别的作用域里的覆盖不该影响这里
        let mut other = Config::default();
        other.set_override("images", "refresh", "ctrl+9");
        assert_eq!(action_for(&other, "ctrl+9"), None);
    }

    /// 冲突只在作用域内算：主界面的 F5 与查看器无关。
    #[test]
    fn conflict_is_scoped() {
        let config = Config::default();
        assert_eq!(
            conflict(&config, SCOPE, "help", "f5"),
            Some("刷新文件关联状态")
        );
        // 自己绑自己不算冲突（录制中重复按同一个键）
        assert_eq!(conflict(&config, SCOPE, "refresh", "f5"), None);
        // 查看器里没有 f5
        assert_eq!(conflict(&config, "images", "next", "f5"), None);
    }

    /// 录制必须能识别功能键与组合键：点「改」后按 F1 / Ctrl+1 却没反应，
    /// 用户只会认为设置页坏了，而不会想到是按键没被规范化。
    #[test]
    fn capture_accepts_function_and_combination_keys() {
        for (key, ctrl, expected) in [
            ("f1", false, "f1"),
            ("f5", false, "f5"),
            ("1", true, "ctrl+1"),
            ("space", false, "space"),
        ] {
            assert_eq!(
                shortcuts::chord(key, ctrl, false).as_deref(),
                Some(expected),
                "{key} 没被识别为可录制的键"
            );
        }
    }

    /// 作用域不认识时给空表，不 panic。
    #[test]
    fn unknown_scope_has_empty_table() {
        assert!(defs_for("nobody").is_empty());
        assert!(!defs_for(SCOPE).is_empty());
        // 固定动作仍在表尾；页面切换条数随启用的工具数变化
        // （仪表盘 + 已启用工具入口页 + 设置，按 PAGE_KEYS 上限截断）。
        let pages = crate::app::pages().len().min(super::PAGE_KEYS.len());
        assert_eq!(host_shortcuts().len(), STATIC_SHORTCUTS.len() + pages);
    }
}
