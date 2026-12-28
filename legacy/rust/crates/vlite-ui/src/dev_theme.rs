//! 开发期主题覆盖热重载
//!
//! 监听 `themes/override.json`，文件改动后立刻应用到运行中的主题，
//! 不需要重新编译、不需要重启。用于调颜色/圆角这类设计迭代。
//!
//! 设计要点：
//! - 文件不存在就不启动监视线程，对正式运行零影响
//! - 只覆盖颜色与圆角，不改布局；布局问题仍然要改代码
//! - 覆盖结果写回 `Theme` 的 `colors` 与 `tokens` 两处，
//!   因为组件库有读 `colors`（Button/Switch）也有读 `tokens`（Sidebar）的
//! - 监听用独立线程 + 350ms 轮询：GPUI 的执行器没有定时器驱动，
//!   `smol::Timer` 这类依赖 reactor 的写法会挂住，不能用
//!
//! 规则来源：`docs/DEV.md`「主题热重载」一节。

use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime};

use gpui_kit::component::{Theme, ThemeTokens};
use gpui_kit::*;
use serde::Deserialize;

/// 轮询间隔。350ms 是"改完几乎立刻看到"与"CPU 开销可忽略"的折中。
const POLL_INTERVAL: Duration = Duration::from_millis(350);

/// 覆盖文件位置：当前工作目录下的 `themes/override.json`。
pub fn override_path() -> PathBuf {
    let cwd = std::env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
    cwd.join("themes").join("override.json")
}

/// 覆盖文件的字段。全部可选：只写想改的那几个键。
///
/// 未识别的键不会让整份文件失效，而是单独告警——避免一个拼写错误
/// 让所有改动都不生效却找不到原因。以 `_` 开头的键视为注释，直接忽略。
#[derive(Debug, Default, Deserialize)]
#[serde(default)]
struct Overrides {
    // ---- 表面层级 ----
    background: Option<String>,
    sidebar: Option<String>,
    surface: Option<String>,
    surface_alt: Option<String>,
    // ---- 文字 ----
    text: Option<String>,
    text_muted: Option<String>,
    /// 可点击文字（行内"改"/"接管"/"重置"）
    link: Option<String>,
    // ---- 描边 ----
    border: Option<String>,
    // ---- 交互与强调 ----
    accent: Option<String>,
    accent_text: Option<String>,
    primary: Option<String>,
    primary_text: Option<String>,
    // ---- 状态 ----
    success: Option<String>,
    warning: Option<String>,
    danger: Option<String>,
    // ---- 度量 ----
    radius: Option<f32>,
    radius_lg: Option<f32>,
    // ---- 其余键 ----
    #[serde(flatten)]
    rest: std::collections::BTreeMap<String, serde_json::Value>,
}

/// 启动热重载。文件不存在时什么都不做。
pub fn watch(cx: &mut App) {
    let path = override_path();
    if !path.exists() {
        return;
    }

    // 先应用一次，保证启动时看到的就是文件里的配色
    apply(&path, cx);

    // 线程负责轮询文件，协程负责回到 UI 上下文应用
    let (tx, rx) = smol::channel::unbounded::<()>();
    let threaded_path = path.clone();
    std::thread::spawn(move || {
        let mut last = mtime(&threaded_path);
        loop {
            std::thread::sleep(POLL_INTERVAL);
            let now = mtime(&threaded_path);
            if now != last {
                last = now;
                // 接收端已关闭说明应用在退出，线程自行结束
                if tx.try_send(()).is_err() {
                    break;
                }
            }
        }
    });

    cx.spawn(async move |cx| {
        while rx.recv().await.is_ok() {
            let target = path.clone();
            cx.update(move |cx| apply(&target, cx));
        }
    })
    .detach();
}

/// 重新应用一次覆盖文件（如果存在）。
///
/// 主题切换会重置 `colors` 与 `tokens`，把覆盖冲掉。用户切了主题之后
/// 覆盖文件的效果就丢了——所以切换后必须补一次。
///
/// 文件不存在时什么都不做：正式运行没有这个文件，不该产生任何影响。
pub fn reapply(cx: &mut App) {
    let path = override_path();
    if path.exists() {
        apply(&path, cx);
    }
}

/// 读取并应用覆盖文件。解析失败只提示、不中断。
fn apply(path: &Path, cx: &mut App) {
    let Ok(text) = std::fs::read_to_string(path) else {
        return;
    };
    let overrides = match serde_json::from_str::<Overrides>(&text) {
        Ok(o) => o,
        Err(e) => {
            // 用 stdout 而不是日志框架：这是开发者本机调试，直接看到最快
            eprintln!("themes/override.json 解析失败，本次改动已忽略: {e}");
            return;
        }
    };
    warn_unknown_keys(&overrides);

    let theme = Theme::global_mut(cx);
    if !apply_colors(&overrides, theme) {
        return;
    }

    // 组件库有的读 colors、有的读 tokens（例如 Sidebar），两处必须同步
    let colors = theme.colors;
    theme.tokens = ThemeTokens::from(colors);

    cx.refresh_windows();
    // 打一行日志：没有日志却"看起来没生效"时，能立刻分清是没读到文件还是没应用
    eprintln!("[dev] 已应用 themes/override.json 的主题覆盖");
}

/// 拼错的键单独报出来；以 _ 开头的当注释，不打扰。
fn warn_unknown_keys(overrides: &Overrides) {
    let unknown: Vec<&String> = overrides
        .rest
        .keys()
        .filter(|k| !k.starts_with('_'))
        .collect();
    if !unknown.is_empty() {
        eprintln!(
            "themes/override.json 里有不认识的键，已忽略: {}",
            unknown
                .iter()
                .map(|k| k.as_str())
                .collect::<Vec<_>>()
                .join(", ")
        );
    }
}

/// 颜色与圆角覆盖，返回是否改动了任何字段。
fn apply_colors(overrides: &Overrides, theme: &mut Theme) -> bool {
    let mut changed = false;

    macro_rules! set_color {
        ($key:expr, $field:ident) => {
            if let Some(color) = $key.as_deref().and_then(parse_color) {
                theme.colors.$field = color;
                changed = true;
            }
        };
    }

    set_color!(overrides.background, background);
    set_color!(overrides.sidebar, sidebar);
    set_color!(overrides.surface, popover);
    set_color!(overrides.surface_alt, secondary);
    set_color!(overrides.text, foreground);
    set_color!(overrides.text_muted, muted_foreground);
    set_color!(overrides.link, link);
    set_color!(overrides.border, border);
    set_color!(overrides.accent, accent);
    set_color!(overrides.accent_text, accent_foreground);
    set_color!(overrides.primary, primary);
    set_color!(overrides.primary_text, primary_foreground);
    set_color!(overrides.success, success);
    set_color!(overrides.warning, warning);
    set_color!(overrides.danger, danger);

    if let Some(r) = overrides.radius {
        theme.radius = px(r);
        changed = true;
    }
    if let Some(r) = overrides.radius_lg {
        theme.radius_lg = px(r);
        changed = true;
    }
    changed
}

/// `#rrggbb` / `#rrggbbaa` → Hsla。写错格式返回 None，由调用方跳过。
fn parse_color(raw: &str) -> Option<Hsla> {
    let hex = raw.trim().trim_start_matches('#');
    let value = u32::from_str_radix(hex, 16).ok()?;
    let argb = match hex.len() {
        6 => (value << 8) | 0xFF,
        8 => value,
        _ => return None,
    };
    Some(Hsla::from(rgba(argb)))
}

/// 文件修改时间。文件被删掉时返回 None，同样算一次变化。
fn mtime(path: &Path) -> Option<SystemTime> {
    std::fs::metadata(path).ok()?.modified().ok()
}
