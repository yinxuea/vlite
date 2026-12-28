//! Windows 文件关联注册中心
//!
//! 注册路径（HKCU，无需管理员）:
//!   Software\Classes\VLite.Capabilities\FileAssociations -> 文件类型
//!   Software\Classes\VLite.Image.* -> ProgID + shell\open\command
//!   Software\RegisteredApplications -> 让设置页能找到本应用
//!   Software\Classes\<ext> -> 该扩展名的默认 ProgID（无人占用时直接生效）
//!   Software\Classes\<ext>\OpenWithProgids -> 出现在"打开方式"列表
//!
//! 每个工具可注册自己的一组扩展名，共用同一套 Capabilities。
//!
//! # 关于"注册完就成为默认程序"
//!
//! 分两种情况，别混：
//!
//! - **没有任何程序占用**的扩展名：写完 `Software\Classes\<ext>` 默认值就是默认程序，
//!   双击直接开我们，不需要用户做任何事。
//! - **已被别的程序占用**（`.png` 通常属于"照片"这类）：Windows 把选择权锁在
//!   `FileExts\<ext>\UserChoice` 里，还带一个与用户 SID + 时间戳相关的校验哈希。
//!   直接改它会被系统判定为劫持并重置。这不是我们没实现，是系统有意禁止。
//!
//! 所以本模块只做合法的事：注册能力、写默认 ProgID、暴露设置页深链
//! （`open_defaults`）。剩下那"一次确认"必须由用户在系统界面点。
//! **不要**去伪造 UserChoice 哈希——那是绕过系统安全机制。

use std::fmt;

use winreg::enums::*;
use winreg::RegKey;

use vlite_core::{CAPABILITIES_KEY, REGISTERED_APP_NAME};

#[derive(Debug)]
pub enum RegistryError {
    Win32(std::io::Error),
    Json(serde_json::Error),
    /// shell 拒绝执行：系统设置页不可用、协议没有默认处理程序。
    ///
    /// 这不是注册表写失败，单列一个变体是为了让提示文案说得准，
    /// 而不是把"没打开设置页"报成"注册表操作失败"。
    Shell,
}

impl fmt::Display for RegistryError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            RegistryError::Win32(e) => write!(f, "注册表操作失败: {e}"),
            RegistryError::Json(e) => write!(f, "配置读写失败: {e}"),
            RegistryError::Shell => write!(f, "系统没能打开设置页"),
        }
    }
}
impl std::error::Error for RegistryError {}
impl From<std::io::Error> for RegistryError {
    fn from(e: std::io::Error) -> Self {
        RegistryError::Win32(e)
    }
}
impl From<serde_json::Error> for RegistryError {
    fn from(e: serde_json::Error) -> Self {
        RegistryError::Json(e)
    }
}

/// 一个可注册的工具：prog_id + 它负责的文件扩展名
#[derive(Debug, Clone, serde::Serialize, serde::Deserialize)]
pub struct ToolRegistration {
    pub prog_id: String,
    pub extensions: Vec<String>,
    pub display_name: String,
}

/// 已注册状态记录，写在 `<数据目录>\installed.json`（默认 exe 同级）
#[derive(Debug, Default, serde::Serialize, serde::Deserialize)]
struct InstallManifest {
    tools: Vec<ToolRegistration>,
}

fn manifest_path() -> std::path::PathBuf {
    vlite_core::manifest_path()
}

fn load_manifest() -> InstallManifest {
    std::fs::read_to_string(manifest_path())
        .ok()
        .and_then(|s| serde_json::from_str(&s).ok())
        .unwrap_or_default()
}

fn save_manifest(m: &InstallManifest) -> Result<(), RegistryError> {
    let path = manifest_path();
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent)?;
    }
    std::fs::write(path, serde_json::to_string_pretty(m)?)?;
    Ok(())
}

/// 把 exe 路径转成命令行："C:\path\vlite.exe" view "%1"
fn command_line(exe: &std::path::Path, subcommand: &str) -> String {
    format!("\"{}\" {} \"%1\"", exe.display(), subcommand)
}

/// 注册一批工具（只写 HKCU，不需要管理员）
pub fn install(tools: &[ToolRegistration]) -> Result<(), RegistryError> {
    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let exe = vlite_core::exe_path();

    let file_assocs = install_capabilities(&hkcu, &exe)?;
    for tool in tools {
        install_tool(&hkcu, &file_assocs, tool, &exe)?;
    }

    let (reg_apps, _) = hkcu.create_subkey("Software\\RegisteredApplications")?;
    reg_apps.set_value(REGISTERED_APP_NAME, &CAPABILITIES_KEY.to_string())?;
    record_manifest(tools)
}

/// 能力登记（系统设置/默认应用页读这里）。返回 FileAssociations 子键。
fn install_capabilities(hkcu: &RegKey, exe: &std::path::Path) -> Result<RegKey, RegistryError> {
    let (caps, _) = hkcu.create_subkey(CAPABILITIES_KEY)?;
    caps.set_value("ApplicationName", &"VLite".to_string())?;
    caps.set_value(
        "ApplicationDescription",
        &"轻量、可扩展的 Windows 工具底座".to_string(),
    )?;
    caps.set_value("ApplicationIcon", &format!("{},0", exe.display()))?;
    let (file_assocs, _) = caps.create_subkey("FileAssociations")?;
    Ok(file_assocs)
}

/// 单个工具的类注册：command / DefaultIcon / ProgID 描述 + 扩展名。
fn install_tool(
    hkcu: &RegKey,
    file_assocs: &RegKey,
    tool: &ToolRegistration,
    exe: &std::path::Path,
) -> Result<(), RegistryError> {
    let cmd_key = format!("Software\\Classes\\{}\\shell\\open\\command", tool.prog_id);
    let (cmd, _) = hkcu.create_subkey(&cmd_key)?;
    cmd.set_value("", &command_line(exe, &tool.prog_id))?;

    let icon_key = format!("Software\\Classes\\{}\\DefaultIcon", tool.prog_id);
    let (icon, _) = hkcu.create_subkey(&icon_key)?;
    icon.set_value("", &format!("{},0", exe.display()))?;

    let desc_key = format!("Software\\Classes\\{}", tool.prog_id);
    let (desc, _) = hkcu.create_subkey(&desc_key)?;
    desc.set_value("", &tool.display_name)?;

    for ext in &tool.extensions {
        register_extension(hkcu, file_assocs, tool, ext)?;
    }
    Ok(())
}

/// 单个扩展名：FileAssociations 映射 + 无人占用时写默认 ProgID + OpenWithProgids。
fn register_extension(
    hkcu: &RegKey,
    file_assocs: &RegKey,
    tool: &ToolRegistration,
    ext: &str,
) -> Result<(), RegistryError> {
    let ext = ext.trim_start_matches('.');
    let dot_ext = format!(".{ext}");

    file_assocs.set_value(&dot_ext, &tool.prog_id)?;

    // 写扩展名的默认 ProgID，但**只在没人占用时**写。
    //
    // 这是"注册完就能直接双击打开"的关键：某个扩展名没有任何程序占用
    // （无 UserChoice、Classes 下也无默认值）时，Windows 就按这里的值解析。
    //
    // 已经有人占用的（`.png` 常被照片/WPS 占着）不能覆盖——那等于改写
    // 别人的登记值，而且 Windows 仍会用 UserChoice，白改还留下脏数据。
    let (ext_key, _) = hkcu.create_subkey(format!("Software\\Classes\\{dot_ext}"))?;
    let existing: String = ext_key.get_value("").unwrap_or_default();
    if existing.is_empty() || existing == tool.prog_id {
        ext_key.set_value("", &tool.prog_id)?;
    }

    let open_with = format!("Software\\Classes\\{dot_ext}\\OpenWithProgids");
    let (ow, _) = hkcu.create_subkey(&open_with)?;
    ow.set_value(&tool.prog_id, &"".to_string())?;
    Ok(())
}

/// 把本次注册的工具并入安装清单，卸载/重启后才有据可查。
fn record_manifest(tools: &[ToolRegistration]) -> Result<(), RegistryError> {
    let mut manifest = load_manifest();
    for tool in tools {
        if !manifest.tools.iter().any(|t| t.prog_id == tool.prog_id) {
            manifest.tools.push(tool.clone());
        }
    }
    save_manifest(&manifest)
}

/// 一个工具的登记与默认程序还原。`uninstall` / `uninstall_tool` 共用。
///
/// 接管前的原 ProgID 存在配置里：卸载时必须先还回去，否则用户会失去
/// 原来那个默认程序，只能自己去设置里重新挑。
fn uninstall_one(
    hkcu: &RegKey,
    tool: &ToolRegistration,
    backups: &std::collections::BTreeMap<String, String>,
) {
    let _ = hkcu.delete_subkey_all(format!("Software\\Classes\\{}", tool.prog_id));
    for ext in &tool.extensions {
        let ext = ext.trim_start_matches('.');
        // ProgID 马上要被删。这时 UserChoice 必须处理掉：
        // 指向已删除 ProgID 会让双击直接报错。有备份就还原成原程序。
        let dot_ext = format!(".{ext}");
        match backups.get(&dot_ext) {
            Some(previous) => {
                let _ = crate::fta::set_default(&dot_ext, previous);
            }
            None => {
                let _ = crate::fta::clear(&dot_ext);
            }
        }

        if let Ok(ow) = hkcu.open_subkey_with_flags(
            format!("Software\\Classes\\.{ext}\\OpenWithProgids"),
            KEY_WRITE,
        ) {
            let _ = ow.delete_value(&tool.prog_id);
        }
        // 扩展名默认值只在它确实是我们的时才删，避免连带清掉别人的登记
        if let Ok(ext_key) =
            hkcu.open_subkey_with_flags(format!("Software\\Classes\\.{ext}"), KEY_READ | KEY_WRITE)
        {
            let current: String = ext_key.get_value("").unwrap_or_default();
            if current == tool.prog_id {
                let _ = ext_key.delete_value("");
            }
        }
    }
}

/// 清掉能力登记里属于这些工具的扩展名映射。
fn clear_capabilities(hkcu: &RegKey, tools: &[ToolRegistration]) {
    if let Ok(caps) = hkcu.open_subkey_with_flags(CAPABILITIES_KEY, KEY_WRITE) {
        if let Ok(fa) = caps.open_subkey_with_flags("FileAssociations", KEY_WRITE) {
            for tool in tools {
                for ext in &tool.extensions {
                    let _ = fa.delete_value(format!(".{}", ext.trim_start_matches('.')));
                }
            }
        }
    }
}

/// 清掉全局的应用登记（仅在没有工具剩下时调用）。
fn clear_global(hkcu: &RegKey) {
    let _ = hkcu.delete_subkey_all(CAPABILITIES_KEY);
    if let Ok(reg_apps) = hkcu.open_subkey_with_flags("Software\\RegisteredApplications", KEY_WRITE)
    {
        let _ = reg_apps.delete_value(REGISTERED_APP_NAME);
    }
}

/// 卸载：删除本应用写入的所有键
pub fn uninstall() -> Result<(), RegistryError> {
    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let manifest = load_manifest();
    let backups = vlite_core::config::Config::load().assoc_backup;

    for tool in &manifest.tools {
        uninstall_one(&hkcu, tool, &backups);
    }
    clear_capabilities(&hkcu, &manifest.tools);
    clear_global(&hkcu);

    let _ = std::fs::remove_file(manifest_path());
    Ok(())
}

/// 只移除一个工具的注册，其他工具保持不变。
///
/// 集成页已按工具拆开，移除按钮也必须只作用于当前工具——否则在图片集成页
/// 点一下就把视频的关联一起删掉，与页面语义不符。最后一个工具移除后才清
/// 全局能力登记，避免留下指向空应用的「默认程序」条目。
pub fn uninstall_tool(prog_id: &str) -> Result<(), RegistryError> {
    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let mut manifest = load_manifest();
    let Some(index) = manifest.tools.iter().position(|t| t.prog_id == prog_id) else {
        return Ok(());
    };
    let tool = manifest.tools.remove(index);
    let backups = vlite_core::config::Config::load().assoc_backup;

    uninstall_one(&hkcu, &tool, &backups);
    clear_capabilities(&hkcu, std::slice::from_ref(&tool));
    if manifest.tools.is_empty() {
        clear_global(&hkcu);
        let _ = std::fs::remove_file(manifest_path());
    } else {
        save_manifest(&manifest)?;
    }
    Ok(())
}

/// 重新登记单个扩展名（"还原"撤掉登记后再次"接管"时用）。
///
/// 只补回扩展名级登记（能力映射 / 默认值 / OpenWithProgids），ProgID 本身
/// 的命令与图标仍在；不会连带把未注册的工具写进来。
pub fn reregister_extension(ext: &str) -> Result<(), RegistryError> {
    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let manifest = load_manifest();
    let dot_ext = format!(".{}", ext.trim_start_matches('.'));
    let Some(tool) = manifest.tools.iter().find(|t| {
        t.extensions
            .iter()
            .any(|e| format!(".{}", e.trim_start_matches('.')).eq_ignore_ascii_case(&dot_ext))
    }) else {
        return Ok(());
    };
    let exe = vlite_core::exe_path();
    let file_assocs = install_capabilities(&hkcu, &exe)?;
    register_extension(&hkcu, &file_assocs, tool, &dot_ext)
}

/// 解除单个扩展名的接管（没有接管前记录时的"还原"）。
///
/// 没有备份表就不知道原来是谁，但至少要把"VLite 占着这个扩展名"的登记
/// 全部撤掉：UserChoice、`Classes\<ext>` 默认值（仅当指向本应用）、
/// `OpenWithProgids` 里的本应用项，以及能力登记里的映射。撤掉后 Windows
/// 会回落到系统默认程序（例如照片应用）。
///
/// 安装清单保留该工具条目：集成页仍要按清单列出这个扩展名，用户才能看到
/// 它已经变回"其他程序"并再次接管。
pub fn release_extension(ext: &str) -> Result<(), RegistryError> {
    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let manifest = load_manifest();
    let dot_ext = format!(".{}", ext.trim_start_matches('.'));

    let Some(prog_id) = manifest.tools.iter().find_map(|tool| {
        tool.extensions
            .iter()
            .any(|e| format!(".{}", e.trim_start_matches('.')).eq_ignore_ascii_case(&dot_ext))
            .then(|| tool.prog_id.clone())
    }) else {
        return Ok(());
    };

    let _ = crate::fta::clear(&dot_ext);

    // 扩展名默认值只在它确实是我们的时才删，避免连带清掉别人的登记
    if let Ok(ext_key) = hkcu.open_subkey_with_flags(
        format!("Software\\Classes\\{dot_ext}"),
        KEY_READ | KEY_WRITE,
    ) {
        let current: String = ext_key.get_value("").unwrap_or_default();
        if current == prog_id {
            let _ = ext_key.delete_value("");
        }
    }
    if let Ok(ow) = hkcu.open_subkey_with_flags(
        format!("Software\\Classes\\{dot_ext}\\OpenWithProgids"),
        KEY_WRITE,
    ) {
        let _ = ow.delete_value(&prog_id);
    }
    if let Ok(caps) = hkcu.open_subkey_with_flags(CAPABILITIES_KEY, KEY_WRITE) {
        if let Ok(fa) = caps.open_subkey_with_flags("FileAssociations", KEY_WRITE) {
            let _ = fa.delete_value(&dot_ext);
        }
    }
    Ok(())
}

/// 查询每个扩展名的当前默认 ProgId（UserChoice，只读）
pub fn status() -> Vec<(String, String)> {
    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let manifest = load_manifest();
    let mut result = Vec::new();

    for tool in &manifest.tools {
        for ext in &tool.extensions {
            let dot_ext = format!(".{}", ext.trim_start_matches('.'));
            let key = format!(
                "Software\\Microsoft\\Windows\\CurrentVersion\\Explorer\\FileExts\\{dot_ext}\\UserChoice"
            );
            let current: String = hkcu
                .open_subkey(&key)
                .ok()
                .and_then(|k| k.get_value("ProgId").ok())
                .unwrap_or_else(|| "(未设置)".to_string());
            result.push((dot_ext, current));
        }
    }
    result
}

/// 打开 Windows 设置 → 默认应用，定位到 VLite
///
/// 走 `ShellExecuteW` 解析 `ms-settings:` 协议，不起 `cmd` 子进程。
pub fn open_defaults() -> Result<(), RegistryError> {
    let uri = format!("ms-settings:defaultapps?registeredAppUser={REGISTERED_APP_NAME}");
    if crate::shell::open_uri(&uri) {
        Ok(())
    } else {
        Err(RegistryError::Shell)
    }
}

/// 当前已注册的工具 id 集合（供 UI 显示状态）
///
/// 用 prog_id 前缀判断：VLite.Image -> images，VLite.Video -> video。
pub fn installed_tools() -> std::collections::HashSet<String> {
    load_manifest()
        .tools
        .iter()
        .map(|t| match t.prog_id.as_str() {
            "VLite.Image" => "images".to_string(),
            "VLite.Video" => "video".to_string(),
            other => other.to_string(),
        })
        .collect()
}
