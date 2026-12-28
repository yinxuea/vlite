//! 视频窗口的快捷键：作用域、默认键位表与按键匹配。
//!
//! 和图片查看器一样，键位归**本工具自己的作用域**（[`SCOPE`]）所有：
//! 用户改过的键位存在配置的 `"video.<action>"` 下，与 `host` / `images`
//! 互不影响。同一个键在两个窗口里可以绑到不同的事，这正是作用域的意义。
//!
//! [`SHORTCUTS`] 是唯一权威：按键匹配、设置页、帮助面板都读它。
//! 各写一份的话，迟早出现"设置里写了、按了没反应"。

use vlite_core::config::Config;
use vlite_tool_api::shortcuts::{self, ShortcutDef};

/// 本工具的作用域 id。既是配置里的前缀，也是宿主设置页的分组依据。
pub const SCOPE: &str = "video";

/// 全部快捷键（默认键位）。**必须是唯一的一份表**。
pub const SHORTCUTS: &[ShortcutDef] = &[
    ShortcutDef {
        action: "toggle-play",
        keys: "space",
        label: "播放 / 暂停",
    },
    ShortcutDef {
        action: "seek-back",
        keys: "left",
        label: "后退 5 秒",
    },
    ShortcutDef {
        action: "seek-forward",
        keys: "right",
        label: "前进 5 秒",
    },
    ShortcutDef {
        action: "volume-up",
        keys: "up",
        label: "音量增大",
    },
    ShortcutDef {
        action: "volume-down",
        keys: "down",
        label: "音量减小",
    },
    ShortcutDef {
        action: "mute",
        keys: "m",
        label: "静音开关",
    },
    ShortcutDef {
        action: "speed-down",
        keys: "[",
        label: "减速",
    },
    ShortcutDef {
        action: "speed-up",
        keys: "]",
        label: "加速",
    },
    ShortcutDef {
        action: "prev-file",
        keys: "pageup",
        label: "同目录上一个",
    },
    ShortcutDef {
        action: "next-file",
        keys: "pagedown",
        label: "同目录下一个",
    },
    ShortcutDef {
        action: "toggle-loop",
        keys: "l",
        label: "连播开关",
    },
    ShortcutDef {
        action: "capture",
        keys: "ctrl+s",
        label: "截图（存到视频目录）",
    },
    ShortcutDef {
        action: "open-external",
        keys: "o",
        label: "用其他播放器打开",
    },
    ShortcutDef {
        action: "open-file",
        keys: "ctrl+o",
        label: "打开其他视频",
    },
    ShortcutDef {
        action: "fullscreen",
        keys: "f",
        label: "全屏",
    },
    ShortcutDef {
        action: "escape",
        keys: "escape",
        label: "退出全屏 / 关闭窗口",
    },
    ShortcutDef {
        action: "close",
        keys: "ctrl+w",
        label: "关闭窗口",
    },
];

/// 按键要触发的动作。
///
/// 单独抽出来是为了能单测：快捷键表是最容易写错又最难发现的东西——
/// 键名大小写写错不会报错，只是那个键**静默失灵**。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum Action {
    /// 播放 / 暂停
    TogglePlay,
    /// 后退 5 秒
    SeekBack,
    /// 前进 5 秒
    SeekForward,
    /// 音量 +5%
    VolumeUp,
    /// 音量 -5%
    VolumeDown,
    /// 静音开关
    Mute,
    /// 减速
    SpeedDown,
    /// 加速
    SpeedUp,
    /// 同目录上一个视频
    PrevFile,
    /// 同目录下一个视频
    NextFile,
    /// 连播开关
    ToggleLoop,
    /// 截图到视频同目录
    Capture,
    /// 用系统的"打开方式"换别的播放器（只在打不开时有用）
    OpenExternal,
    /// 选一个别的视频在当前窗口打开
    OpenFile,
    /// 全屏开关
    Fullscreen,
    /// 逐层退出（当前作用域只有"退全屏 → 关窗"）
    Escape,
    /// 关闭窗口
    Close,
}

impl Action {
    /// 动作 id → 动作。id 来自 [`SHORTCUTS`]，两边必须对得上。
    ///
    /// 认不出时返回 `None` 而不是 panic：表里多写一个还没接线的动作，
    /// 结果是"这个键暂时没用"，不该让整个窗口挂掉。
    pub(crate) fn from_id(id: &str) -> Option<Self> {
        Some(match id {
            "toggle-play" => Self::TogglePlay,
            "seek-back" => Self::SeekBack,
            "seek-forward" => Self::SeekForward,
            "volume-up" => Self::VolumeUp,
            "volume-down" => Self::VolumeDown,
            "mute" => Self::Mute,
            "speed-down" => Self::SpeedDown,
            "speed-up" => Self::SpeedUp,
            "prev-file" => Self::PrevFile,
            "next-file" => Self::NextFile,
            "toggle-loop" => Self::ToggleLoop,
            "capture" => Self::Capture,
            "open-external" => Self::OpenExternal,
            "open-file" => Self::OpenFile,
            "fullscreen" => Self::Fullscreen,
            "escape" => Self::Escape,
            "close" => Self::Close,
            _ => return None,
        })
    }
}

/// 一个窗口里**生效**的键位表：动作 id → 键位串。
///
/// 开窗时算一次：按键在每次 KeyDown 都要查表，读配置（磁盘）或遍历
/// 默认表再合并覆盖都太慢；"用户改了键位"是低频事件，开窗时取一次就够。
pub(crate) struct KeyMap {
    entries: Vec<(&'static str, String)>,
}

impl KeyMap {
    /// 按配置里的覆盖值算出生效键位。缺项就是默认键位。
    pub(crate) fn load(config: &Config) -> Self {
        let entries = SHORTCUTS
            .iter()
            .map(|def| {
                (
                    def.action,
                    def.keys_with(config.override_for(SCOPE, def.action))
                        .to_string(),
                )
            })
            .collect();
        Self { entries }
    }

    /// 规范串 → 动作 id。查不到就是没绑定。
    pub(crate) fn match_key(&self, chord: &str) -> Option<&'static str> {
        self.entries
            .iter()
            .find(|(_, keys)| shortcuts::contains(keys, chord))
            .map(|(action, _)| *action)
    }
}

#[cfg(test)]
mod tests {
    use super::{Action, KeyMap, SCOPE, SHORTCUTS};
    use vlite_core::config::Config;
    use vlite_tool_api::shortcuts;

    fn defaults() -> KeyMap {
        KeyMap::load(&Config::default())
    }

    /// 按键 → 动作，走生产路径（规范串 + 查表 + id 翻译）。
    fn action_for(map: &KeyMap, key: &str, ctrl: bool) -> Option<Action> {
        let chord = shortcuts::chord(key, ctrl, false)?;
        map.match_key(&chord).and_then(Action::from_id)
    }

    /// 表里的每一条都必须真的接上：`SHORTCUTS` 与 [`Action::from_id`]
    /// 是两份代码，改了一处忘了另一处，用户看到的就是"写了按了没反应"。
    #[test]
    fn every_table_entry_is_wired() {
        let map = defaults();
        for def in SHORTCUTS {
            let Some(expected) = Action::from_id(def.action) else {
                panic!("{} 没有对应的动作", def.action);
            };
            for key in def.keys.split('|').map(str::trim) {
                let ctrl = key.starts_with("ctrl+");
                let base = key.strip_prefix("ctrl+").unwrap_or(key);
                assert_eq!(
                    action_for(&map, base, ctrl),
                    Some(expected),
                    "{} 的 {key} 没接上",
                    def.action
                );
            }
        }
    }

    /// 表里写的键位必须已经是规范串（小写、`ctrl+` 前缀）。
    /// 写 `Space` 或 `Ctrl+W` 不会报错，只是那个键静默失灵。
    #[test]
    fn table_chords_are_canonical() {
        for def in SHORTCUTS {
            for key in def.keys.split('|').map(str::trim) {
                let ctrl = key.starts_with("ctrl+");
                let base = key.strip_prefix("ctrl+").unwrap_or(key);
                assert_eq!(
                    shortcuts::chord(base, ctrl, false).as_deref(),
                    Some(key),
                    "{} 的 {key} 不是规范串",
                    def.action
                );
            }
        }
    }

    /// 动作 id 必须唯一：配置按 id 存，重名会让两条覆盖互相覆盖。
    #[test]
    fn action_ids_are_unique() {
        let mut ids: Vec<&str> = SHORTCUTS.iter().map(|d| d.action).collect();
        let count = ids.len();
        ids.sort_unstable();
        ids.dedup();
        assert_eq!(ids.len(), count);
    }

    /// 作用域内不许撞键：两个动作绑同一个键，后一个永远按不出来，
    /// 而且界面上看不出来。
    #[test]
    fn no_duplicate_chords_inside_scope() {
        let mut seen: Vec<&str> = Vec::new();
        for def in SHORTCUTS {
            for key in def.keys.split('|').map(str::trim) {
                assert!(!seen.contains(&key), "键位 {key} 被绑了两次");
                seen.push(key);
            }
        }
    }

    /// 播放核心键：空格、方向键、M、方括号、F、Esc、Ctrl+W 各归其位。
    #[test]
    fn core_playback_keys_map_to_actions() {
        let map = defaults();
        assert_eq!(action_for(&map, "space", false), Some(Action::TogglePlay));
        assert_eq!(action_for(&map, "left", false), Some(Action::SeekBack));
        assert_eq!(action_for(&map, "right", false), Some(Action::SeekForward));
        assert_eq!(action_for(&map, "up", false), Some(Action::VolumeUp));
        assert_eq!(action_for(&map, "down", false), Some(Action::VolumeDown));
        assert_eq!(action_for(&map, "m", false), Some(Action::Mute));
        assert_eq!(action_for(&map, "[", false), Some(Action::SpeedDown));
        assert_eq!(action_for(&map, "]", false), Some(Action::SpeedUp));
        assert_eq!(action_for(&map, "f", false), Some(Action::Fullscreen));
        assert_eq!(action_for(&map, "escape", false), Some(Action::Escape));
        assert_eq!(action_for(&map, "w", true), Some(Action::Close));
        // Ctrl 组合只认表里写明的：Ctrl+空格不是播放，裸 W 不是关窗
        assert_eq!(action_for(&map, "space", true), None);
        assert_eq!(action_for(&map, "w", false), None);
    }

    /// 改过键位之后：新键生效，旧键**立刻失效**，别的动作不受影响。
    #[test]
    fn override_rebinds_and_releases_the_old_key() {
        let mut config = Config::default();
        config.set_override(SCOPE, "toggle-play", "k");
        let map = KeyMap::load(&config);

        assert_eq!(action_for(&map, "k", false), Some(Action::TogglePlay));
        assert_eq!(action_for(&map, "space", false), None);
        assert_eq!(action_for(&map, "m", false), Some(Action::Mute));
    }
}
