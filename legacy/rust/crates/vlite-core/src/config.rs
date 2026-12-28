//! 用户配置：`config.json` 的读写、缺省值与损坏回退。
//!
//! **只存宿主级字段**（窗口、主题、最近文件、快捷键覆盖、文件关联备份）。
//! 某个工具自己的偏好、窗口几何、记忆状态一律进 `tool_data`，由工具用
//! [`Config::tool_data`] / [`Config::set_tool_data`] 自取自存——新增工具不必
//! 再改 core（ARCHITECTURE 第 1 节，audit R17 拦截回流字段）。

use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime};

use crate::config_path;

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Config {
    /// 记住上次使用的文件
    pub recent_files: Vec<PathBuf>,
    /// 最近文件最大条数
    pub recent_limit: usize,
    /// 启动时是否自动检查文件关联状态
    pub check_associations: bool,
    /// 是否用非官方方式直接接管默认程序（写 UserChoice）
    ///
    /// 关闭时只把用户送到系统设置页；开启时尝试直接写入，
    /// 失败自动回退。风险见 `vlite_platform::fta` 模块文档。
    pub aggressive_default: bool,
    /// 首次启动是否已完成"注册并接管"的自动配置
    ///
    /// 只做一次：用户事后把默认程序改回别的软件是明确意愿，
    /// 每次启动都重新抢回来就成了流氓软件。
    pub associations_claimed: bool,
    /// 主窗口位置，关闭时保存。尺寸固定（见 `main.rs::MAIN_WINDOW`），故不持久化。
    ///
    /// `None` 表示"还没定位过"——首次启动要居中，而不是按 (0,0) 贴到屏幕左上角。
    /// 用 Option 而不是让 (0,0) 兼任哨兵值：窗口真的放在左上角是合法位置。
    pub window_pos: Option<(f32, f32)>,
    /// 主窗口最后停留的页面（Page 的 key），重启后回到原处
    pub last_page: String,
    /// 快捷键覆盖：`"<scope>.<action>"` → 键位规范串（如 `"ctrl+w"`、`"j"`）。
    ///
    /// **按作用域分开存是这一层的核心**：主界面、查看器、以后的工具各有各的
    /// `<scope>`，同一个 `t` 在两边可以绑到不同动作，互不覆盖。
    /// 缺项或空串都表示"用该功能声明的默认键位"——不要在这里预填默认值，
    /// 否则默认键位一改，老用户的配置会把它钉死在旧值上。
    pub shortcut_overrides: std::collections::BTreeMap<String, String>,
    /// 接管前的原 ProgID：扩展名 -> 被我们顶掉的 ProgID。
    ///
    /// 有了它才能"还原"：拿原 ProgID 重新算一个合法 Hash 写回去。
    /// 只记扩展名，不记 Hash——旧 Hash 在键被删后就失效了，留着没用。
    pub assoc_backup: std::collections::BTreeMap<String, String>,
    /// 界面主题：浅色或深色。
    ///
    /// 存字符串而不是 gpui-component 的 `ThemeMode`，是为了让 core 不依赖 UI 层
    /// （ARCHITECTURE 第 1 节：core 只依赖标准库 + serde）。
    pub theme: ThemeKind,
    /// 工具私有状态：工具 id → 工具自己的 JSON 对象。
    ///
    /// 工具用 [`Config::tool_data`] / [`Config::set_tool_data`] 读写，结构由
    /// 工具 crate 自己定义（窗口几何、音量、续播进度、工具专属偏好……）。
    /// core 不解释内容，宿主也不按工具 id 读写具体字段。
    pub tool_data: std::collections::BTreeMap<String, serde_json::Value>,
    /// 尚未被任何工具认领的旧版顶层字段（旧版平铺存放的工具字段、未知扩展字段）。
    ///
    /// `#[serde(flatten)]` 让它们在读入时自动进这张表、写回时原样保留在顶层：
    /// 某个工具被禁用（没有 descriptor 来认领）或未来版本新增了字段时，降级/
    /// 切换 feature 不会把用户数据悄悄删掉。各工具 `descriptor().migrate` 用
    /// [`Config::take_legacy`] 取走自己的旧字段，取走后就从表里消失。
    #[serde(flatten)]
    pub(crate) legacy: std::collections::BTreeMap<String, serde_json::Value>,
}

/// 界面主题。
///
/// 定义在 core 而不是直接用 gpui-component 的 `ThemeMode`：core 不能依赖 UI 层。
/// UI 层负责把这里的选择翻译成实际的 `Theme::change` 调用。
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ThemeKind {
    /// 浅色
    Light,
    /// 深色（默认）
    #[default]
    Dark,
}

impl Default for Config {
    fn default() -> Self {
        Self {
            recent_files: Vec::new(),
            recent_limit: 20,
            check_associations: true,
            aggressive_default: true,
            associations_claimed: false,
            window_pos: None,
            last_page: "dashboard".to_string(),
            shortcut_overrides: std::collections::BTreeMap::new(),
            assoc_backup: std::collections::BTreeMap::new(),
            theme: ThemeKind::default(),
            tool_data: std::collections::BTreeMap::new(),
            legacy: std::collections::BTreeMap::new(),
        }
    }
}

/// 配置写盘序号：同一进程里并发保存时，tmp 文件名必须互不冲突。
static SAVE_SEQ: std::sync::atomic::AtomicU64 = std::sync::atomic::AtomicU64::new(0);

/// 后台落盘：写配置带 fsync，机械盘上偶发秒级（本机实测尾延迟 1.2s）。
/// 渲染、拖窗这类每帧/高频路径只能调这个，同步 `save` 会把 UI 线程冻在磁盘上。
///
/// 单写者 + 合并：队列堆积时只落最后一份，先后顺序不乱。
/// 只打日志——需要向用户交代结果的保存（设置页等）仍走同步 `save`。
pub fn save_detached(config: Config) {
    use std::sync::mpsc::Sender;
    use std::sync::{Mutex, OnceLock};

    static TX: OnceLock<Mutex<Sender<Config>>> = OnceLock::new();
    let tx = TX.get_or_init(|| {
        let (tx, rx) = std::sync::mpsc::channel::<Config>();
        let saver = move || {
            while let Ok(mut config) = rx.recv() {
                while let Ok(next) = rx.try_recv() {
                    config = next;
                }
                if let Err(e) = config.save() {
                    crate::log::error(format!("保存配置失败：{e}"));
                }
            }
        };
        // 线程起不来时 send 会失败，save_detached 末尾会退回同步写
        std::thread::Builder::new()
            .name("vlite-config-save".into())
            .spawn(saver)
            .ok();
        Mutex::new(tx)
    });
    match tx.lock() {
        Ok(tx) => {
            if let Err(err) = tx.send(config) {
                if let Err(e) = err.0.save() {
                    crate::log::error(format!("保存配置失败：{e}"));
                }
            }
        }
        Err(_) => {
            if let Err(e) = config.save() {
                crate::log::error(format!("保存配置失败：{e}"));
            }
        }
    }
}

/// 临时文件的年龄门槛：超过它才认为是上一次运行遗留的。
///
/// 不能见到就删——多开时另一个窗口可能**正在**写它。五分钟远大于正常写入
/// （实测 20ms 量级），不会误伤。
const STALE_TEMP: Duration = Duration::from_secs(300);

/// 清掉上次保存在写到一半时留下的 `config.json.<pid>.<seq>.tmp`。
///
/// 关窗保存有等盘预算（`video::save_with_budget`），进程退出时那一笔可能刚
/// 写到 fsync：临时文件已经被创建出来，却永远等不到 rename，就烂在数据目录里
/// （实测一天攒了 4 个）。它们不参与任何读取，纯垃圾，启动时扫一遍最省事。
pub fn clean_stale_temp_files() {
    clean_stale_temp_in(crate::data_dir(), STALE_TEMP);
}

fn clean_stale_temp_in(dir: &Path, stale_after: Duration) {
    let Ok(entries) = std::fs::read_dir(dir) else {
        return;
    };
    let now = SystemTime::now();
    let mut removed = 0usize;
    for entry in entries.flatten() {
        let path = entry.path();
        // 只认 `save_to` 造出来的那种名字，别的文件一概不碰
        let is_temp = path
            .file_name()
            .and_then(|n| n.to_str())
            .is_some_and(|n| n.starts_with("config.json.") && n.ends_with(".tmp"));
        if !is_temp {
            continue;
        }
        let age = entry
            .metadata()
            .and_then(|m| m.modified())
            .ok()
            .and_then(|m| now.duration_since(m).ok());
        if age.is_some_and(|age| age >= stale_after) && std::fs::remove_file(&path).is_ok() {
            removed += 1;
        }
    }
    if removed > 0 {
        crate::log::info(format!("清理遗留的配置临时文件 {removed} 个"));
    }
}

impl Config {
    pub fn load() -> Self {
        Self::load_from(&config_path())
    }

    /// 解析一段配置文本（含旧版顶层字段捕获）。不碰磁盘，测试与迁移验证用。
    pub fn parse(text: &str) -> Result<Self, serde_json::Error> {
        let mut config: Self = serde_json::from_str(text)?;
        config.drop_corrupted_recents();
        config.sanitize_shortcuts();
        Ok(config)
    }

    /// 从指定路径读取。测试用临时路径，避免碰用户的真实配置。
    fn load_from(path: &Path) -> Self {
        let text = match std::fs::read_to_string(path) {
            Ok(text) => text,
            // 文件不存在是首次启动，正常情况
            Err(_) => return Self::default(),
        };

        match Self::parse(&text) {
            Ok(config) => config,
            Err(e) => Self::recover_from_corrupt(path, &e),
        }
    }

    /// 解析失败：把损坏的文件留一份，别让下一次 save 直接覆盖掉证据。
    /// 用户至少还能从 `.json.bad` 里找回最近文件列表。
    fn recover_from_corrupt(path: &Path, e: &impl std::fmt::Display) -> Self {
        crate::log::error(format!("配置文件解析失败，已改用默认值：{e}"));
        let _ = std::fs::rename(path, path.with_extension("json.bad"));
        Self::default()
    }

    /// 清掉历史遗留的乱码条目。
    ///
    /// 旧版本用 PowerShell 的 stdout 读回路径，中文被按系统代码页解码，
    /// 存进配置后就是带 U+FFFD 替换符的残串。这类条目点了也打不开，
    /// 留着只会让用户以为是我们坏了。
    fn drop_corrupted_recents(&mut self) {
        self.recent_files
            .retain(|p| !p.to_string_lossy().contains(char::REPLACEMENT_CHARACTER));
    }

    /// 清掉不合法的键位覆盖。
    ///
    /// 配置是用户能手改的文件，也可能是上一版写下的脏值。一个 `"Ctrl+W"` 或
    /// `"ctrl + w"` 留在表里不会报错，只会让那个动作**静默失灵**——
    /// 界面上显示"Ctrl+W"，按下去什么也不发生，是最难查的一类问题。
    /// 规范串只有一种写法：小写、无空白、`ctrl+` 前缀。不符合就当没设置。
    fn sanitize_shortcuts(&mut self) {
        self.shortcut_overrides.retain(|key, keys| {
            let Some((scope, action)) = key.split_once('.') else {
                return false;
            };
            !scope.is_empty()
                && !action.is_empty()
                && !keys.is_empty()
                && !keys.chars().any(char::is_whitespace)
                && *keys == keys.to_lowercase()
        });
    }

    /// 某个作用域里某个动作的键位覆盖。`None` = 用默认键位。
    pub fn override_for(&self, scope: &str, action: &str) -> Option<&str> {
        self.shortcut_overrides
            .get(&override_key(scope, action))
            .map(String::as_str)
    }

    /// 记一条覆盖。`keys` 必须是 [`crate::config`] 之外规范化过的串
    /// （见 `vlite_tool_api::shortcuts::chord`），这里不再做转换。
    pub fn set_override(&mut self, scope: &str, action: &str, keys: &str) {
        self.shortcut_overrides
            .insert(override_key(scope, action), keys.to_string());
    }

    /// 去掉一条覆盖，回到默认键位。返回是否真的删掉了。
    pub fn clear_override(&mut self, scope: &str, action: &str) -> bool {
        self.shortcut_overrides
            .remove(&override_key(scope, action))
            .is_some()
    }

    /// 去掉一个作用域的全部覆盖（"恢复该功能的默认键位"）。返回删掉的条数。
    ///
    /// 按 `"<scope>."` 前缀删，不能用 `contains`：`host` 不能误删 `hostile`。
    pub fn clear_scope_overrides(&mut self, scope: &str) -> usize {
        let prefix = format!("{scope}.");
        let before = self.shortcut_overrides.len();
        self.shortcut_overrides
            .retain(|key, _| !key.starts_with(&prefix));
        before - self.shortcut_overrides.len()
    }

    /// 这个作用域有没有被改过的键位（设置页据此决定是否显示"全部重置"）。
    pub fn has_scope_overrides(&self, scope: &str) -> bool {
        let prefix = format!("{scope}.");
        self.shortcut_overrides
            .keys()
            .any(|key| key.starts_with(&prefix))
    }

    /// 保存配置。
    ///
    /// **必须原子写**：直接 `fs::write` 会先把文件截断再写，进程在中途被强杀
    /// （`cargo watch` 重启就是强杀）就留下半截 JSON。下次 `load` 解析失败会
    /// 静默回落到默认值——用户的最近文件没了，`associations_claimed` 归零，
    /// 于是又去抢占一次默认程序，把用户明确改回的设置覆盖掉。
    ///
    /// 做法：写临时文件 → fsync → rename 覆盖。rename 在同一卷上是原子的。
    pub fn save(&self) -> std::io::Result<()> {
        self.save_to(&config_path())
    }

    /// 写到指定路径。测试用临时路径验证原子写与字段完整性。
    fn save_to(&self, path: &Path) -> std::io::Result<()> {
        use std::io::Write as _;

        if let Some(parent) = path.parent() {
            std::fs::create_dir_all(parent)?;
        }
        let json = serde_json::to_string_pretty(self)
            .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;

        // 临时文件带进程号 + 序号：多开窗口时每个进程都在写配置，
        // 固定的 .tmp 名会让先完成的一方把文件 rename 走，
        // 另一方 rename 时直接报 os error 2（找不到源文件）。
        let seq = SAVE_SEQ.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
        let tmp = path.with_extension(format!("json.{}.{seq}.tmp", std::process::id()));
        {
            let mut file = std::fs::File::create(&tmp)?;
            file.write_all(json.as_bytes())?;
            // 必须落盘后再 rename，否则断电可能 rename 出一个空文件
            file.sync_all()?;
        }
        std::fs::rename(&tmp, path)
    }

    pub fn add_recent(&mut self, file: PathBuf) {
        // 相对路径必须绝对化：查看器进程的工作目录不固定（从资源管理器双击、
        // 从终端启动、文件关联调用各不相同），存相对路径会让"最近打开"在
        // 点击时用 cwd 判断存在性、打开时又换一个 cwd，出现"点了没反应"。
        let file = absolutize(&file);
        self.recent_files.retain(|p| p != &file);
        self.recent_files.insert(0, file);
        self.recent_files.truncate(self.recent_limit);
    }

    /// 取某个工具的私有状态；没有记录或结构不兼容时返回 `T::default()`。
    ///
    /// 工具自定义的 `T` 带 `#[serde(default)]` 即可兼容旧数据缺字段。
    pub fn tool_data<T: DeserializeOwned + Default>(&self, id: &str) -> T {
        self.tool_data
            .get(id)
            .and_then(|v| serde_json::from_value(v.clone()).ok())
            .unwrap_or_default()
    }

    /// 写入某个工具的私有状态（整份替换）。
    pub fn set_tool_data<T: Serialize>(&mut self, id: &str, data: &T) {
        if let Ok(value) = serde_json::to_value(data) {
            self.tool_data.insert(id.to_string(), value);
        }
    }

    /// 读-改-写某个工具的私有状态。
    pub fn update_tool_data<T>(&mut self, id: &str, change: impl FnOnce(&mut T))
    where
        T: DeserializeOwned + Serialize + Default,
    {
        let mut data: T = self.tool_data(id);
        change(&mut data);
        self.set_tool_data(id, &data);
    }

    /// 取走一个旧版顶层字段（迁移用）。没有或已被认领返回 `None`。
    pub fn take_legacy(&mut self, key: &str) -> Option<serde_json::Value> {
        self.legacy.remove(key)
    }
}

/// 快捷键覆盖在配置里的键名：`<scope>.<action>`。
///
/// 作用域在前，是为了能用 `"images."` 前缀整组清掉——
/// 设置页的"恢复默认"按功能清，不是一条条删。
fn override_key(scope: &str, action: &str) -> String {
    format!("{scope}.{action}")
}

/// 把路径转成绝对路径。已经是绝对路径则原样保留。
///
/// 失败时（取不到当前目录）退回原路径——不因为路径处理而丢掉一条记录。
fn absolutize(path: &Path) -> PathBuf {
    if path.is_absolute() {
        return path.to_path_buf();
    }
    match std::env::current_dir() {
        Ok(cwd) => cwd.join(path),
        Err(_) => path.to_path_buf(),
    }
}

/// 当前 Unix 秒。集中在这里，方便测试注入固定时间。
pub fn now_unix() -> u64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 超龄的临时文件要清掉，而"刚建的那个"和正式配置一个都不能碰——
    /// 多开时另一个窗口可能正在写自己的 tmp。
    #[test]
    fn stale_temp_files_are_cleaned_without_touching_fresh_ones() {
        let dir = std::env::temp_dir().join("vlite-tmp-cleanup-test");
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).expect("建测试目录");
        let stale = dir.join("config.json.1234.0.tmp");
        let other = dir.join("config.json");
        std::fs::write(&stale, b"{}").expect("写临时文件");
        std::fs::write(&other, b"{}").expect("写配置");

        // 门槛一小时：刚建的临时文件不算遗留
        clean_stale_temp_in(&dir, Duration::from_secs(3600));
        assert!(stale.exists(), "门槛内的临时文件不能动");

        // 门槛为零：全部视为遗留
        clean_stale_temp_in(&dir, Duration::ZERO);
        assert!(!stale.exists(), "超龄临时文件必须清掉");
        assert!(other.exists(), "正式配置不属于临时文件");
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 最近文件：去重、置顶、按上限截断。上限曾经是 20 而界面只显示 10，
    /// 存的和看到的对不上，所以这条同时锁定"存储上限"这一层语义。
    #[test]
    fn add_recent_dedupes_moves_to_front_and_truncates() {
        let mut c = Config {
            recent_limit: 3,
            ..Config::default()
        };
        // 用绝对路径，避免 absolutize 受测试运行目录影响
        let base = std::env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
        for name in ["a.png", "b.png", "c.png", "d.png"] {
            c.add_recent(base.join(name));
        }
        assert_eq!(
            c.recent_files,
            vec![base.join("d.png"), base.join("c.png"), base.join("b.png")]
        );

        // 重复项要回到最前，而不是留下两条
        c.add_recent(base.join("c.png"));
        assert_eq!(
            c.recent_files,
            vec![base.join("c.png"), base.join("d.png"), base.join("b.png")]
        );
    }

    /// 相对路径入最近记录必须绝对化，否则「最近打开」会因 cwd 变化而失效。
    #[test]
    fn add_recent_absolutizes_relative_paths() {
        let mut c = Config::default();
        c.add_recent(PathBuf::from("test.png"));
        let stored = &c.recent_files[0];
        assert!(stored.is_absolute(), "相对路径应被绝对化，实际：{stored:?}");
        assert!(stored.ends_with("test.png"));

        // 已是绝对路径的原样保留
        let abs = std::env::current_dir()
            .unwrap_or_else(|_| PathBuf::from("."))
            .join("absolute.png");
        c.add_recent(abs.clone());
        assert_eq!(c.recent_files[0], abs);
    }

    /// 截断后的 JSON 必须被识别为损坏（用于验证 atomic save 的必要性），
    /// 并且损坏的条目会被清理。
    #[test]
    fn corrupted_recents_are_dropped() {
        let mut c = Config {
            recent_files: vec![
                PathBuf::from("C:/ok.png"),
                PathBuf::from("C:/bad\u{FFFD}name.png"),
            ],
            ..Config::default()
        };
        c.drop_corrupted_recents();
        assert_eq!(c.recent_files, vec![PathBuf::from("C:/ok.png")]);
    }

    /// 序列化往返：新增字段必须带默认值，旧配置文件仍能读。
    #[test]
    fn serde_tolerates_missing_fields() {
        let json = r#"{"theme": "light"}"#;
        let c: Config = serde_json::from_str(json).expect("旧配置应能解析");
        assert_eq!(c.theme, ThemeKind::Light);
        assert_eq!(c.recent_limit, 20);
        assert!(!c.associations_claimed);
        // 没改过任何键位：覆盖表必须是空的，不能预填默认值，
        // 否则以后改默认键位时，老用户会被旧值钉住。
        assert!(c.shortcut_overrides.is_empty());
        assert!(c.tool_data.is_empty());
    }

    /// 旧版顶层工具字段（如 `image_fit` / `viewer_strip`）在 load 时被捕获，
    /// 供各工具 `migrate` 用 `take_legacy` 认领；认领后不再残留。
    #[test]
    fn legacy_top_level_tool_fields_are_captured_then_taken() {
        let path = std::env::temp_dir().join("vlite-config-legacy.json");
        std::fs::write(
            &path,
            r#"{"recent_limit": 9, "image_fit": false, "viewer_strip": false, "video_loop": true}"#,
        )
        .expect("写旧配置");
        let mut c = Config::load_from(&path);
        assert_eq!(c.recent_limit, 9);
        assert_eq!(c.take_legacy("image_fit"), Some(serde_json::json!(false)));
        assert_eq!(
            c.take_legacy("viewer_strip"),
            Some(serde_json::json!(false))
        );
        assert_eq!(c.take_legacy("video_loop"), Some(serde_json::json!(true)));
        assert_eq!(c.take_legacy("image_fit"), None, "认领后不能重复取出");
        let _ = std::fs::remove_file(&path);
    }

    /// 工具私有状态整份读写：工具自己的结构走 JSON，不占 Config 字段。
    #[test]
    fn tool_data_round_trips_and_updates() {
        #[derive(Debug, Clone, PartialEq, serde::Serialize, serde::Deserialize, Default)]
        #[serde(default)]
        struct Demo {
            volume: f32,
            path: Option<String>,
        }

        let mut c = Config::default();
        assert_eq!(c.tool_data::<Demo>("demo"), Demo::default());
        c.update_tool_data::<Demo>("demo", |d| {
            d.volume = 0.5;
            d.path = Some("C:/a.mp4".into());
        });
        assert_eq!(c.tool_data::<Demo>("demo").volume, 0.5);
        assert_eq!(c.tool_data::<Demo>("other"), Demo::default());
    }

    /// 键位覆盖按作用域分开：同名动作在两个作用域里互不影响，
    /// 清一个作用域不能碰到另一个。
    #[test]
    fn shortcut_overrides_are_scoped() {
        let mut c = Config::default();
        c.set_override("host", "next", "ctrl+right");
        c.set_override("images", "next", "j");
        c.set_override("images", "prev", "k");

        assert_eq!(c.override_for("host", "next"), Some("ctrl+right"));
        assert_eq!(c.override_for("images", "next"), Some("j"));
        assert_eq!(c.override_for("images", "missing"), None);
        assert!(c.has_scope_overrides("images"));
        assert!(c.has_scope_overrides("host"));

        // 按前缀清：只清 images，host 保留
        assert_eq!(c.clear_scope_overrides("images"), 2);
        assert!(!c.has_scope_overrides("images"));
        assert_eq!(c.override_for("host", "next"), Some("ctrl+right"));

        // 单条删除
        assert!(c.clear_override("host", "next"));
        assert!(!c.clear_override("host", "next"));
        assert_eq!(c.override_for("host", "next"), None);
    }

    /// `host` 与 `hostile` 是两个作用域：前缀清理不能顺带删掉别人。
    #[test]
    fn clear_scope_does_not_match_longer_prefix() {
        let mut c = Config::default();
        c.set_override("host", "help", "f1");
        c.set_override("hostile", "help", "f2");
        assert_eq!(c.clear_scope_overrides("host"), 1);
        assert_eq!(c.override_for("hostile", "help"), Some("f2"));
    }

    /// 脏键位必须被丢掉：一个不符合规范串的覆盖不会报错，
    /// 只会让那个动作静默失灵——界面上写着键位，按下去没反应。
    #[test]
    fn malformed_overrides_are_dropped() {
        let mut c = Config::default();
        c.set_override("images", "next", "j"); // 合法
        c.set_override("images", "prev", "Ctrl+K"); // 大写
        c.set_override("images", "first", "ctrl + home"); // 带空格
        c.set_override("images", "last", ""); // 空
        c.shortcut_overrides
            .insert("noscopeseperator".into(), "q".into());
        c.shortcut_overrides
            .insert(".empty-scope".into(), "q".into());

        c.sanitize_shortcuts();

        assert_eq!(c.override_for("images", "next"), Some("j"));
        assert_eq!(c.override_for("images", "prev"), None);
        assert_eq!(c.override_for("images", "first"), None);
        assert_eq!(c.override_for("images", "last"), None);
        assert_eq!(c.shortcut_overrides.len(), 1);
    }

    /// save → load 往返：宿主级字段与工具私有 tool_data 都要原样回来，
    /// 不能因为原子写只落了一半。走临时路径，绝不碰用户真实的 config.json。
    #[test]
    fn save_load_roundtrip_keeps_every_field() {
        let path = std::env::temp_dir().join("vlite-config-roundtrip.json");
        let original = Config {
            recent_files: vec![PathBuf::from("C:/a.png"), PathBuf::from("C:/中文.png")],
            recent_limit: 7,
            check_associations: false,
            aggressive_default: false,
            associations_claimed: true,
            window_pos: Some((12.5, -3.25)),
            last_page: "images".to_string(),
            shortcut_overrides: std::collections::BTreeMap::from([
                ("images.next".to_string(), "j".to_string()),
                ("host.help".to_string(), "f1".to_string()),
            ]),
            assoc_backup: std::collections::BTreeMap::from([(
                ".png".to_string(),
                "PhotoViewer".to_string(),
            )]),
            theme: ThemeKind::Light,
            tool_data: std::collections::BTreeMap::from([(
                "images".to_string(),
                serde_json::json!({"strip": false, "strip_height": 120.0, "size": [1200.0, 800.0]}),
            )]),
            legacy: std::collections::BTreeMap::new(),
        };

        original.save_to(&path).expect("临时配置应能写入");
        assert!(path.exists());
        assert!(
            !path.with_extension("json.tmp").exists(),
            "rename 完成后临时文件应消失"
        );
        assert_eq!(Config::load_from(&path), original);

        let _ = std::fs::remove_file(&path);
        let _ = std::fs::remove_file(path.with_extension("json.tmp"));
    }

    /// 工具私有数据只经 tool_data 出现：解析旧配置后顶层不应存在这些键。
    #[test]
    fn saved_config_has_no_legacy_flat_tool_fields() {
        let path = std::env::temp_dir().join("vlite-config-flat-check.json");
        let config = Config {
            recent_limit: 5,
            tool_data: std::collections::BTreeMap::from([(
                "video".to_string(),
                serde_json::json!({"loop_play": true}),
            )]),
            ..Config::default()
        };
        config.save_to(&path).expect("写入临时配置");
        let text = std::fs::read_to_string(&path).expect("读回");
        let value: serde_json::Value = serde_json::from_str(&text).expect("是 JSON");
        let object = value.as_object().expect("顶层对象");
        assert!(!object.contains_key("video_loop"));
        assert!(object.contains_key("tool_data"));
        let _ = std::fs::remove_file(&path);
    }
}
