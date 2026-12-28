//! 快捷键的作用域模型：一个功能一套键位，互不共用。
//!
//! 为什么要有"作用域"这个第一等概念：主界面和图片查看器是两个独立窗口，
//! 同一个 `Esc` 在两边做的是不同的事，同一个 `T` 在查看器里是缩略图条、
//! 在主界面里可能什么都不是。如果全局共用一张表，要么后者覆盖前者，
//! 要么在按键回调里写 `if 在哪个窗口`——两样都会在加第三个工具时崩掉。
//!
//! 本模块只提供**纯数据与纯函数**：
//!
//! - [`ShortcutDef`]：一个动作的稳定 id、默认键位、显示名
//! - [`chord`]：把一次按键压成规范串（`ctrl+w` / `t` / `space`）
//! - [`pretty`]：把规范串翻成人看的键位（`Ctrl+W` / `←  /  PgUp`）
//!
//! 键位覆盖值存在 `vlite_core::config::Config` 里，按 `<scope>.<action>`
//! 分开存。所以同一个 `t` 在主界面与查看器里可以绑到完全不同的事——
//! 这正是"不共用"的实现方式，而不是靠约定俗成。

/// 宿主（主窗口）的作用域 id。
///
/// 工具的作用域 id 由各自的 descriptor 给出，一律不要写死在这里：
/// 宿主不认识具体工具，认识就又会形成反向依赖。
pub const HOST_SCOPE: &str = "host";

/// 一个动作的快捷键定义。
///
/// `action` 是**稳定 id**，配置里按它存覆盖值；改显示名、改默认键位都不影响
/// 用户已经改过的键位。`keys` 可以用 `|` 写多个等价键位（`left|up|pageup`），
/// 显示时用 [`pretty`] 拼成 `← / ↑ / PgUp`。
#[derive(Clone, Copy, Debug)]
pub struct ShortcutDef {
    /// 稳定动作 id，作用域内唯一
    pub action: &'static str,
    /// 默认键位，规范串，多个用 `|` 分隔
    pub keys: &'static str,
    /// 设置页 / 帮助面板里的动作名
    pub label: &'static str,
}

impl ShortcutDef {
    /// 生效键位：有用户覆盖就用覆盖值，否则用默认。
    ///
    /// 返回借用而不是 `String`：每一次按键都要查一遍，不该为它分配内存。
    pub fn keys_with<'a>(&'a self, over: Option<&'a str>) -> &'a str {
        over.unwrap_or(self.keys)
    }
}

/// 把一次按键压成规范串。`None` 表示这个键不参与快捷键匹配。
///
/// **Alt / AltGr 一律不认**：Windows 上 AltGr 就是 Ctrl+Alt，输入法与
/// 欧洲键盘的符号输入会误伤单键快捷键（`Ctrl+W` 直接把窗口关了）。
/// **键名统一小写**：GPUI 的键名表是 `pageup` / `pagedown`，
/// 写成驼峰永远匹配不上，而且不会报错——那个键只是静默失灵。
///
/// Shift 不进规范串：`Shift+T` 与 `T` 视为同一个键（这些窗口没有文本输入，
/// 不存在"我想输入大写 T"的场景）。
pub fn chord(key: &str, ctrl: bool, alt: bool) -> Option<String> {
    if alt {
        return None;
    }
    let key = key.trim().to_ascii_lowercase();
    if key.is_empty() || matches!(key.as_str(), "ctrl" | "alt" | "shift" | "super" | "control") {
        return None;
    }
    Some(if ctrl { format!("ctrl+{key}") } else { key })
}

/// 某个键位串里是否含有 `chord`（`a|b` 任一段命中即可）。
pub fn contains(keys: &str, chord: &str) -> bool {
    !chord.is_empty() && keys.split('|').any(|k| k.trim() == chord)
}

/// 规范串 → 界面显示。多个等价键位用 ` / ` 连接，重复的只显示一次。
pub fn pretty(keys: &str) -> String {
    let mut labels: Vec<String> = Vec::new();
    for part in keys.split('|').map(str::trim).filter(|s| !s.is_empty()) {
        let label = label_of(part);
        if !labels.contains(&label) {
            labels.push(label);
        }
    }
    labels.join(" / ")
}

/// 单个规范串 → 显示文案。
fn label_of(chord: &str) -> String {
    match chord.strip_prefix("ctrl+") {
        Some(rest) => format!("Ctrl+{}", key_label(rest)),
        None => key_label(chord),
    }
}

/// 键名 → 显示文案。
///
/// 方向键与翻页键用符号 / 缩写：`← / ↑ / PgUp` 比 `left / up / pageup` 短一半，
/// 设置页那一列才放得下。
fn key_label(key: &str) -> String {
    let named = match key {
        "left" => "←",
        "right" => "→",
        "up" => "↑",
        "down" => "↓",
        "pageup" => "PgUp",
        "pagedown" => "PgDn",
        "home" => "Home",
        "end" => "End",
        "space" => "空格",
        "escape" => "Esc",
        "tab" => "Tab",
        "backspace" => "Backspace",
        "delete" => "Del",
        // `=` 与 `+` 是同一个物理键（不按 / 按 Shift），显示时合并成一个 `+`
        "+" | "=" => "+",
        _ => "",
    };
    if !named.is_empty() {
        return named.to_string();
    }
    // 单字符（字母 / 数字 / 符号）与 f1–f12 直接大写
    key.to_uppercase()
}

#[cfg(test)]
mod tests {
    use super::{chord, contains, pretty};

    /// 规范串：小写、Ctrl 加前缀、Alt 一票否决。
    #[test]
    fn chord_normalizes_and_rejects_alt() {
        assert_eq!(chord("W", true, false).as_deref(), Some("ctrl+w"));
        assert_eq!(chord("right", false, false).as_deref(), Some("right"));
        assert_eq!(chord("Space", false, false).as_deref(), Some("space"));
        // AltGr = Ctrl+Alt：不能当成 Ctrl+W 把窗口关掉
        assert_eq!(chord("w", true, true), None);
        // 修饰键自己按下不算一个键
        assert_eq!(chord("control", false, false), None);
        assert_eq!(chord("", false, false), None);
    }

    /// 一个动作绑多个等价键位时，任一段都算命中。
    #[test]
    fn contains_matches_any_alternative() {
        let keys = "left|up|pageup";
        assert!(contains(keys, "left"));
        assert!(contains(keys, "pageup"));
        assert!(!contains(keys, "right"));
        // 空串不能命中：否则没绑定的动作会把所有按键都吃掉
        assert!(!contains(keys, ""));
    }

    /// 显示串：符号化、Ctrl 大写、重复的等价键位只显示一次。
    #[test]
    fn pretty_is_human_readable_and_deduped() {
        assert_eq!(pretty("left|up|pageup"), "← / ↑ / PgUp");
        assert_eq!(pretty("ctrl+w"), "Ctrl+W");
        assert_eq!(pretty("f11"), "F11");
        assert_eq!(pretty("space"), "空格");
        // `=` 与 `+` 是同一个物理键，不该显示两次
        assert_eq!(pretty("=|+"), "+");
        assert_eq!(pretty(""), "");
    }
}
