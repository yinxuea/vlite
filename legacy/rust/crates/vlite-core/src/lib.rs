//! vlite-core：纯领域层（配置 / 自然排序 / 日志 / 数据目录）。
//!
//! 零 UI、零 Win32 依赖，`audit.py` 的 R11 会拦住任何反向引用。
//!
//! **边界（audit R14 钉死）**：只装跨工具的纯领域代码，模块白名单见 R14。
//! 某一类工具才有的领域知识（图片格式嗅探、EXIF、尺寸解析……）必须留在
//! 该工具的 crate 里——工具越来越多时，core 不允许跟着长胖。

// core 不依赖 Win32 crate，也不该自己动手碰裸内存：这里整体 deny，
// 唯一例外是 log.rs 里取本地时间的单点 FFI，那处带 reason 显式 allow（audit R16 守着）。
#![deny(unsafe_code)]

pub mod config;
pub mod log;
pub mod natural;

use std::path::{Path, PathBuf};
use std::sync::OnceLock;

/// 应用元数据，所有工具共用一份
pub const APP_NAME: &str = "VLite";
pub const APP_VERSION: &str = env!("CARGO_PKG_VERSION");
pub const CAPABILITIES_KEY: &str = "Software\\Classes\\VLite.Capabilities";
pub const REGISTERED_APP_NAME: &str = "VLite";

/// 强制指定数据目录的环境变量（绝对路径）。排障和自动化测试用：
/// 把配置写到临时目录，就不会碰到用户真实的那一份。
const DATA_DIR_ENV: &str = "VLITE_DATA_DIR";

/// 探测文件，写完立刻删；名字带前导点，万一残留也不扎眼。
const WRITE_PROBE: &str = ".vlite-write-probe";

static DATA_DIR: OnceLock<PathBuf> = OnceLock::new();

/// 数据目录：配置、日志、安装记录都放这里。
///
/// 优先 **exe 同级目录**——绿色版该有的样子：整个文件夹拷到 U 盘就带走了设置，
/// 不想要了连文件夹一起删，不用去系统目录里翻。只有该目录不可写时才回退
/// `%LOCALAPPDATA%\VLite`（装到 Program Files 之类只读位置的情况）。
///
/// 注意安装包 `DefaultDirName={localappdata}\VLite`，正式版 exe 就在
/// `%LOCALAPPDATA%\VLite` 里，所以正式版解析出来的位置和 0.1.0 完全一致，
/// 换的只是"凭什么决定"——从"系统目录"变成"exe 在哪"。
///
/// 解析要做一次可写性探测，结果缓存：每次读写配置都探一次既慢，
/// 又会在目录里反复留探测文件。
pub fn data_dir() -> &'static Path {
    DATA_DIR.get_or_init(resolve_data_dir).as_path()
}

/// 数据目录是否就在 exe 同级（绿色版）。`false` 表示已回退到系统目录。
pub fn data_dir_is_portable() -> bool {
    exe_path().parent().is_some_and(|dir| dir == data_dir())
}

fn resolve_data_dir() -> PathBuf {
    if let Some(dir) = std::env::var_os(DATA_DIR_ENV) {
        let dir = PathBuf::from(dir);
        // 相对路径会让"数据目录"跟着工作目录漂，宁可不认。
        if dir.is_absolute() {
            return dir;
        }
    }
    if let Some(dir) = portable_dir() {
        return dir;
    }
    system_dir()
}

/// exe 所在目录，且必须可写。
fn portable_dir() -> Option<PathBuf> {
    let dir = exe_path().parent()?.to_path_buf();
    is_writable(&dir).then_some(dir)
}

/// 系统目录兜底。
fn system_dir() -> PathBuf {
    // 不引入 dirs crate：它在 Windows 上会经 dirs-sys 拖入 windows-sys（Win32 绑定），
    // 破坏 core「零 Win32 crate」的边界。dirs::data_local_dir() 在此解析的正是
    // %LOCALAPPDATA%；缺失时沿用原来的 "." 兜底。
    std::env::var_os("LOCALAPPDATA")
        .map(PathBuf::from)
        .unwrap_or_else(|| PathBuf::from("."))
        .join(APP_NAME)
}

/// 写一个空文件再删掉。目录存在但只读（Program Files）时 `write` 会失败，
/// 这正是要区分的情况；光看目录是否存在判断不出来。
fn is_writable(dir: &Path) -> bool {
    let probe = dir.join(WRITE_PROBE);
    let written = std::fs::write(&probe, b"").is_ok();
    if written {
        let _ = std::fs::remove_file(&probe);
    }
    written
}

/// 配置文件路径：`<数据目录>\config.json`
pub fn config_path() -> PathBuf {
    data_dir().join("config.json")
}

/// 安装记录路径：`<数据目录>\installed.json`
pub fn manifest_path() -> PathBuf {
    data_dir().join("installed.json")
}

/// 获取当前可执行文件绝对路径
pub fn exe_path() -> PathBuf {
    std::env::current_exe().unwrap_or_else(|_| PathBuf::from("vlite.exe"))
}

/// 把旧位置（`%LOCALAPPDATA%\VLite`）的状态补一份到当前数据目录。
///
/// 0.1.0 及以前配置固定写在 `%LOCALAPPDATA%\VLite`。改成"跟 exe 走"之后，
/// 正式版路径不变，但开发版和绿色版会换位置；不补这一份，那些人的最近文件、
/// 快捷键覆盖会凭空消失，更要紧的是两样东西：
///
/// - `config.json` 里的 `assoc_backup`——接管文件关联前存下的原始值，
///   丢了就再也还原不回用户原来的看图软件；
/// - `installed.json`——`--uninstall` 靠它知道要撤销哪些 prog_id。
///
/// **只补不改**：旧文件原样留着，不替用户删。想清理自己删，日志里写明了位置。
pub fn migrate_legacy_data() {
    let legacy = system_dir();
    if legacy == data_dir() {
        return;
    }
    let mut migrated = Vec::new();
    // 目录可能还不存在（`VLITE_DATA_DIR` 指到新目录时就是这样），先建出来，
    // 否则 copy 会失败、日志也没地方落。
    let _ = std::fs::create_dir_all(data_dir());
    for name in ["config.json", "installed.json"] {
        let source = legacy.join(name);
        let target = data_dir().join(name);
        if target.exists() || !source.exists() {
            continue;
        }
        if std::fs::copy(&source, &target).is_ok() {
            migrated.push(source.display().to_string());
        }
    }
    if !migrated.is_empty() {
        log::info(format!(
            "已从旧位置迁移 {} 到 {}（旧文件保留，可自行删除）",
            migrated.join("、"),
            data_dir().display()
        ));
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 目录存在且可写 → true；目录不存在 → false。
    /// 探测文件必须自己收尾，否则每启动一次就在用户目录里留一个空文件。
    #[test]
    fn write_probe_cleans_up_after_itself() {
        let dir = std::env::temp_dir().join("vlite-write-probe-test");
        let _ = std::fs::create_dir_all(&dir);
        assert!(is_writable(&dir));
        assert!(!dir.join(WRITE_PROBE).exists(), "探测文件用完必须删掉");
        assert!(!is_writable(&dir.join("missing")), "目录不存在不算可写");
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 三个产物必须落在同一个目录：设置页的"打开"按钮、`--uninstall` 的回滚
    /// 都按这个目录找文件，散开就会指向不同的地方。
    #[test]
    fn artifacts_share_one_dir() {
        let dir = data_dir();
        assert_eq!(config_path().parent(), Some(dir));
        assert_eq!(manifest_path().parent(), Some(dir));
        assert_eq!(log::log_path().parent(), Some(dir));
    }
}
