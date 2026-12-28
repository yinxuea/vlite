//! 直接写入 `UserChoice`，实现"注册完就是默认程序"（非官方路线）
//!
//! # 为什么需要这个
//!
//! Windows 8 起，用户选择的默认程序锁在
//! `HKCU\...\FileExts\<ext>\UserChoice`，并附一个 `Hash` 值。系统解析关联时
//! 会重算这个 Hash，对不上就判定篡改、丢弃该关联。所以仅写 `ProgId` 无效。
//!
//! 本模块复刻了 shell32 的算法（社区逆向所得，非微软文档）：
//!
//! ```text
//! data    = (ext + sid + progid + regdate + 固定盐 + "\0").ToLower()  → UTF-16LE
//! md5     = MD5(data)
//! hash    = Base64( sub1(data, md5) XOR sub2(data, md5) )   // 各 8 字节
//! ```
//!
//! 关键点：`regdate` **不是当前时间**，而是 `UserChoice` 这个注册表键自己的
//! 「最后写入时间」，向下取整到分钟（16 位小写十六进制 FILETIME）。
//! 取整到分钟让"先算 hash 再写值"成为可能——写值会刷新时间，但通常仍在同一分钟内。
//!
//! # 风险（用它的人必须知道）
//!
//! - 算法未公开，Windows 更新可能改变，届时写入会被系统忽略
//! - Win11 22H2+ 有 `ucpd` 驱动监视受保护关联（主要是浏览器/PDF），可能回滚
//! - 安全软件可能把"改写 UserChoice"识别为劫持行为
//!
//! 因此入口一律是显式开关，失败必须回退到系统设置页，不能静默失败。
//!
//! # 自测
//!
//! `selftest()` 用一个临时扩展名 `.vlitetest` 完整走一遍：写 ProgId → 写 UserChoice
//! → 用 `AssocQueryString` 问系统"这个扩展名现在由谁打开"。只有系统回答是我们，
//! 才算算法在当前 Windows 版本上有效。全程不碰用户的真实扩展名。

use std::fmt;

use md5::{Digest, Md5};
use winreg::enums::*;
use winreg::RegKey;

/// 微软写死在 shell32 里的盐值。到 Win11 为止未变。
const EXPERIENCE: &str =
    "user choice set via windows user experience {d18b6dd5-6124-4341-9318-804003bafa0b}";

/// 1 分钟，单位 100ns。
const MINUTE_TICKS: u64 = 600_000_000;

/// `ASSOCSTR_EXECUTABLE`：查该关联最终执行的程序。
const ASSOCSTR_EXECUTABLE: u32 = 2;

#[link(name = "advapi32")]
unsafe extern "system" {
    fn RegQueryInfoKeyW(
        hkey: isize,
        lpclass: *mut u16,
        lpcbclass: *mut u32,
        lpreserved: *mut u32,
        lpcsubkeys: *mut u32,
        lpcbmaxsubkeylen: *mut u32,
        lpcbmaxclasslen: *mut u32,
        lpcvalues: *mut u32,
        lpcbmaxvaluenamelen: *mut u32,
        lpcbmaxvaluelen: *mut u32,
        lpcbsecuritydescriptor: *mut u32,
        lpftlastwritetime: *mut u64,
    ) -> i32;
}

#[link(name = "shlwapi")]
unsafe extern "system" {
    fn AssocQueryStringW(
        flags: u32,
        str_type: u32,
        assoc: *const u16,
        extra: *const u16,
        out: *mut u16,
        out_len: *mut u32,
    ) -> i32;
}

#[derive(Debug)]
pub enum FtaError {
    Registry(std::io::Error),
    /// 拿不到当前用户 SID
    NoSid,
    /// 系统没有采纳我们写的 UserChoice（算法不匹配或策略拦截）
    Rejected(String),
    /// 短时间内反复跨分钟，无法稳定出 hash
    Unstable,
}

impl fmt::Display for FtaError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            FtaError::Registry(e) => write!(f, "注册表读写失败: {e}"),
            FtaError::NoSid => write!(f, "无法获取当前用户 SID"),
            FtaError::Rejected(got) => {
                write!(f, "系统未采纳写入的关联（当前解析为 {got}）")
            }
            FtaError::Unstable => write!(f, "键时间在分钟边界反复跳动，请重试"),
        }
    }
}

impl From<std::io::Error> for FtaError {
    fn from(e: std::io::Error) -> Self {
        FtaError::Registry(e)
    }
}

/// `current_prog_id` 读到的值对应的关联状态。
#[derive(Debug, PartialEq, Eq)]
pub(crate) enum AssociationState {
    /// 没有 UserChoice 或 ProgId 值无效
    Unset,
    /// 已经由我们自己的 ProgID 接管
    Ours,
    /// 仍由别的程序持有；内层就是要备份的原 ProgID
    Other(String),
}

/// 关联状态判定：`take_over` 与设置页共用同一份语义。
fn association_state(current: Option<String>, prog_id: &str) -> AssociationState {
    match current {
        None => AssociationState::Unset,
        Some(id) if id == prog_id => AssociationState::Ours,
        Some(id) => AssociationState::Other(id),
    }
}

fn user_choice_path(ext: &str) -> String {
    format!("Software\\Microsoft\\Windows\\CurrentVersion\\Explorer\\FileExts\\{ext}\\UserChoice")
}

fn wide(s: &str) -> Vec<u16> {
    s.encode_utf16().chain(std::iter::once(0)).collect()
}

/// 当前用户 SID。
///
/// 走 `ProfileList` 反查，避免为拿 SID 引入整包 Token API：
/// 该键下每个子键名就是一个 SID，其 `ProfileImagePath` 指向用户目录。
fn current_sid() -> Option<String> {
    let profile = std::env::var("USERPROFILE").ok()?;
    let hklm = RegKey::predef(HKEY_LOCAL_MACHINE);
    let list = hklm
        .open_subkey("SOFTWARE\\Microsoft\\Windows NT\\CurrentVersion\\ProfileList")
        .ok()?;
    for name in list.enum_keys().flatten() {
        let Ok(key) = list.open_subkey(&name) else {
            continue;
        };
        let path: String = key.get_value("ProfileImagePath").unwrap_or_default();
        if path.eq_ignore_ascii_case(&profile) {
            return Some(name);
        }
    }
    None
}

/// 取键的最后写入时间（FILETIME，单位 100ns）。
fn key_last_write(key: &RegKey) -> Result<u64, FtaError> {
    let mut ft: u64 = 0;
    // SAFETY: `key` 活着的期间句柄有效；除最后一个参数外全部传空指针，
    // Win32 允许对可选出参传 NULL。FILETIME 是 8 字节结构（两个 DWORD），
    // 与 `u64` 同尺寸，调用方写入范围内存，故用 `&mut ft` 是合法的。
    let status = unsafe {
        RegQueryInfoKeyW(
            key.raw_handle() as isize,
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            &mut ft,
        )
    };
    if status != 0 {
        return Err(FtaError::Registry(std::io::Error::from_raw_os_error(
            status,
        )));
    }
    Ok(ft)
}

fn regdate(ft: u64) -> String {
    format!("{:016x}", ft - ft % MINUTE_TICKS)
}

/// 把扩展名写成由 `prog_id` 打开，返回写入的 Hash（便于排查）。
///
/// `UserChoice` 键的 ACL 拒绝直接改值，所以先删后建——删除受父键权限管辖，可行。
/// 这是所有同类工具的做法，不是我们绕开了什么额外限制。
pub fn set_default(ext: &str, prog_id: &str) -> Result<String, FtaError> {
    let sid = current_sid().ok_or(FtaError::NoSid)?;
    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let path = user_choice_path(ext);

    let _ = hkcu.delete_subkey_all(&path);
    let (key, _) = hkcu.create_subkey(&path)?;

    // 写值会刷新键时间，所以写成"写完再校验一次分钟"的循环。
    for _ in 0..4 {
        let used = regdate(key_last_write(&key)?);
        let hash = compute_hash(ext, &sid, prog_id, &used);
        key.set_value("ProgId", &prog_id.to_string())?;
        key.set_value("Hash", &hash)?;
        if regdate(key_last_write(&key)?) == used {
            return Ok(hash);
        }
    }
    Err(FtaError::Unstable)
}

/// 读当前 UserChoice 里的 ProgId（没有关联时返回 `None`）。
pub fn current_prog_id(ext: &str) -> Option<String> {
    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    hkcu.open_subkey(user_choice_path(ext))
        .ok()
        .and_then(|k| k.get_value::<String, _>("ProgId").ok())
}

/// 接管关联，并返回**被顶掉的原 ProgID**（若原来就有）。
///
/// 返回值是"还原"的唯一依据：拿它重新算一个合法 Hash 就能写回去。
/// 注意不能保存旧 Hash——键被删之后旧 Hash 必然失效，存了也没用。
pub fn take_over(ext: &str, prog_id: &str) -> Result<Option<String>, FtaError> {
    let previous = match association_state(current_prog_id(ext), prog_id) {
        AssociationState::Other(prev) => Some(prev),
        AssociationState::Unset | AssociationState::Ours => None,
    };
    set_default(ext, prog_id)?;
    Ok(previous)
}

/// 删除本模块写入的 UserChoice（用于还原，不修改其他键）。
pub fn clear(ext: &str) -> Result<(), FtaError> {
    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let _ = hkcu.delete_subkey_all(user_choice_path(ext));
    Ok(())
}

/// 问系统：这个扩展名现在实际由哪个可执行文件打开。空串表示没有关联。
pub fn resolved_exe(ext: &str) -> Option<String> {
    let assoc = wide(ext);
    let mut len: u32 = 0;
    // SAFETY: `assoc` 是以 NUL 结尾的 UTF-16 缓冲区，在整个调用期间存活；
    // 首轮只查长度，按 API 约定 out 与 extra 传 NULL，写回所需宽字符数到 len。
    unsafe {
        AssocQueryStringW(
            0,
            ASSOCSTR_EXECUTABLE,
            assoc.as_ptr(),
            std::ptr::null(),
            std::ptr::null_mut(),
            &mut len,
        );
    }
    if len == 0 {
        return None;
    }
    let mut buf = vec![0u16; len as usize];
    // SAFETY: buf 长度取自上一次调用返回的 len（含结尾 NUL），指针有效且可写；
    // `assoc` 仍存活。len 会被更新为实际写入的字符数（含 NUL）。
    let hr = unsafe {
        AssocQueryStringW(
            0,
            ASSOCSTR_EXECUTABLE,
            assoc.as_ptr(),
            std::ptr::null(),
            buf.as_mut_ptr(),
            &mut len,
        )
    };
    if hr < 0 {
        return None;
    }
    let end = buf.iter().position(|&c| c == 0).unwrap_or(buf.len());
    Some(String::from_utf16_lossy(&buf[..end]))
}

/// 用临时扩展名验证算法在当前系统上是否有效。
///
/// 只在系统回答"`.vlitetest` 由本程序打开"时返回 Ok。
pub fn selftest() -> Result<String, FtaError> {
    const EXT: &str = ".vlitetest";
    const PROG_ID: &str = "VLite.SelfTest";

    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let exe = vlite_core::exe_path();

    // 临时 ProgID：只注册 open 命令，够 shell 解析到可执行文件
    let cmd_path = format!("Software\\Classes\\{PROG_ID}\\shell\\open\\command");
    {
        let (cmd, _) = hkcu.create_subkey(&cmd_path)?;
        cmd.set_value("", &format!("\"{}\" \"%1\"", exe.display()))?;
    }

    let result = set_default(EXT, PROG_ID).and_then(|_| {
        let got = resolved_exe(EXT).unwrap_or_default();
        let ours = got.to_lowercase().contains("vlite");
        if ours {
            Ok(got)
        } else {
            Err(FtaError::Rejected(if got.is_empty() {
                "无关联".to_string()
            } else {
                got
            }))
        }
    });

    // 无论成败都清理：临时 ProgID + 临时扩展名的 UserChoice
    let _ = hkcu.delete_subkey_all(format!("Software\\Classes\\{PROG_ID}"));
    let _ = hkcu.delete_subkey_all(format!(
        "Software\\Microsoft\\Windows\\CurrentVersion\\Explorer\\FileExts\\{EXT}"
    ));

    result
}

// ---------------------------------------------------------------- 哈希算法

fn compute_hash(ext: &str, sid: &str, prog_id: &str, regdate: &str) -> String {
    // 注意结尾的 \0：UTF-16 下会变成两个 0 字节，参与 MD5
    let raw = format!("{ext}{sid}{prog_id}{regdate}{EXPERIENCE}\0").to_lowercase();
    let bytes: Vec<u8> = raw.encode_utf16().flat_map(|u| u.to_le_bytes()).collect();

    let md5: [u8; 16] = Md5::digest(&bytes).into();
    let a = sub1(&bytes, &md5);
    let b = sub2(&bytes, &md5);

    let mut mixed = [0u8; 8];
    for i in 0..8 {
        mixed[i] = a[i] ^ b[i];
    }
    base64(&mixed)
}

/// 按 4 字节一组取出参与运算的 dword。
///
/// C# 里那个 `length` 表达式等价于"最大偶数个 dword"，所以这里直接取偶数。
/// 因此 C# 中 `length - 2 - 2*v18 == 1` 的收尾分支永远不成立，未移植。
fn dwords(bytes: &[u8]) -> Vec<u32> {
    let count = (bytes.len() >> 2) & !1;
    (0..count)
        .map(|i| {
            u32::from_le_bytes([
                bytes[i * 4],
                bytes[i * 4 + 1],
                bytes[i * 4 + 2],
                bytes[i * 4 + 3],
            ])
        })
        .collect()
}

fn dword_at(md5: &[u8; 16], i: usize) -> u32 {
    u32::from_le_bytes([md5[i * 4], md5[i * 4 + 1], md5[i * 4 + 2], md5[i * 4 + 3]])
}

fn sub1(bytes: &[u8], md5: &[u8; 16]) -> [u8; 8] {
    let d = dwords(bytes);
    let length = d.len() as u32;
    let mut out = [0u8; 8];
    if length <= 1 {
        return out;
    }

    let v9 = (dword_at(md5, 1) | 1).wrapping_add(0x13DB_0000);
    let v10 = (dword_at(md5, 0) | 1).wrapping_add(0x69FB_0000);

    let mut v5 = 0u32;
    let mut result = 0u32;
    let mut cursor = 0usize;
    let rounds = ((length - 2) >> 1) + 1;

    for _ in 0..rounds {
        let x = d[cursor].wrapping_add(result);
        cursor += 2;

        let mixed = v10
            .wrapping_mul(x)
            .wrapping_sub(0x10FA_9605u32.wrapping_mul(x >> 16));
        let v12 = 0x79F8_A395u32
            .wrapping_mul(mixed)
            .wrapping_add(0x689B_6B9Fu32.wrapping_mul(mixed >> 16));
        let v13 = 0xEA97_0001u32
            .wrapping_mul(v12)
            .wrapping_sub(0x3C10_1569u32.wrapping_mul(v12 >> 16));
        let v14 = v13.wrapping_add(v5);

        let y = d[cursor - 1].wrapping_add(v13);
        let v15 = v9
            .wrapping_mul(y)
            .wrapping_sub(0x3CE8_EC25u32.wrapping_mul(y >> 16));
        let inner = 0x59C3_AF2Du32
            .wrapping_mul(v15)
            .wrapping_sub(0x2232_E0F1u32.wrapping_mul(v15 >> 16));
        result = 0x1EC9_0001u32
            .wrapping_mul(inner)
            .wrapping_add(0x35BD_1EC9u32.wrapping_mul(inner >> 16));
        v5 = result.wrapping_add(v14);
    }

    out[0..4].copy_from_slice(&result.to_le_bytes());
    out[4..8].copy_from_slice(&v5.to_le_bytes());
    out
}

fn sub2(bytes: &[u8], md5: &[u8; 16]) -> [u8; 8] {
    let d = dwords(bytes);
    let length = d.len() as u32;
    if length <= 1 {
        return [0u8; 8];
    }

    let (v5, v7) = sub2_fold(&d, length, md5);
    let mut out = [0u8; 8];
    out[0..4].copy_from_slice(&v5.to_le_bytes());
    out[4..8].copy_from_slice(&v7.to_le_bytes());
    out
}

/// sub2 的折叠循环：每轮混入 2 个 dword，乘子来自 md5 派生的 v23/v24。
fn sub2_fold(d: &[u32], length: u32, md5: &[u8; 16]) -> (u32, u32) {
    let v21 = dword_at(md5, 0) | 1;
    let v22 = dword_at(md5, 1) | 1;
    let v23 = 0xB111_0000u32.wrapping_mul(v21);
    let v24 = 0x16F5_0000u32.wrapping_mul(v22);

    let mut v5 = 0u32;
    let mut v7 = 0u32;
    let mut cursor = 0usize;
    let rounds = ((length - 2) >> 1) + 1;

    for _ in 0..rounds {
        cursor += 2;
        let a = d[cursor - 2].wrapping_add(v5);
        let v9 = a
            .wrapping_mul(v23)
            .wrapping_sub(0x3067_4EEFu32.wrapping_mul(v21.wrapping_mul(a) >> 16));
        let v10 = v9 >> 16;
        let v11 = 0xE9B3_0000u32.wrapping_mul(v10).wrapping_add(
            0x12CE_B96Du32.wrapping_mul(
                0x5B9F_0000u32
                    .wrapping_mul(v9)
                    .wrapping_sub(0x78F7_A461u32.wrapping_mul(v10))
                    >> 16,
            ),
        );
        let v12 = 0x1D83_0000u32
            .wrapping_mul(v11)
            .wrapping_add(0x257E_1D83u32.wrapping_mul(v11 >> 16));

        let c = v12.wrapping_add(d[cursor - 1]);
        let inner = c
            .wrapping_mul(v24)
            .wrapping_sub(0x5D8B_E90Bu32.wrapping_mul(v22.wrapping_mul(c) >> 16));
        let v13 = inner >> 16;
        // C# 原式：0x96FF0000 * inner - 0x2C7C6901 * v13 >> 16
        // 移位优先级低于加减，所以是整个减法之后再右移
        let v14 = 0x96FF_0000u32
            .wrapping_mul(inner)
            .wrapping_sub(0x2C7C_6901u32.wrapping_mul(v13))
            >> 16;
        let tail = 0x7C93_2B89u32
            .wrapping_mul(v14)
            .wrapping_sub(0x5C89_0000u32.wrapping_mul(v13));
        v5 = 0xF231_0000u32
            .wrapping_mul(v14)
            .wrapping_sub(0x405B_6097u32.wrapping_mul(tail >> 16));
        v7 = v7.wrapping_add(v5.wrapping_add(v12));
    }

    (v5, v7)
}

fn base64(data: &[u8]) -> String {
    const TABLE: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::with_capacity(data.len().div_ceil(3) * 4);
    for chunk in data.chunks(3) {
        let b0 = chunk[0] as u32;
        let b1 = *chunk.get(1).unwrap_or(&0) as u32;
        let b2 = *chunk.get(2).unwrap_or(&0) as u32;
        let triple = (b0 << 16) | (b1 << 8) | b2;
        out.push(TABLE[(triple >> 18) as usize & 63] as char);
        out.push(TABLE[(triple >> 12) as usize & 63] as char);
        out.push(if chunk.len() > 1 {
            TABLE[(triple >> 6) as usize & 63] as char
        } else {
            '='
        });
        out.push(if chunk.len() > 2 {
            TABLE[triple as usize & 63] as char
        } else {
            '='
        });
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Base64 必须与 .NET 的 Convert.ToBase64String 一致，否则 Hash 长度和内容都不对。
    #[test]
    fn base64_matches_standard_padding() {
        assert_eq!(base64(&[0, 0, 0, 0, 0, 0, 0, 0]), "AAAAAAAAAAA=");
        assert_eq!(base64(b"ab"), "YWI=");
        assert_eq!(base64(b"abc"), "YWJj");
    }

    /// 数据串的组装规则：全小写、UTF-16LE、以 \0 收尾。
    #[test]
    fn hash_input_is_lowercase_utf16_with_nul() {
        let raw = format!(
            "{}{}{}{}{}\0",
            ".PNG", "S-1", "VLite.Image", "01D3", EXPERIENCE
        )
        .to_lowercase();
        assert!(raw.starts_with(".pngs-1vlite.image"));
        let bytes: Vec<u8> = raw.encode_utf16().flat_map(|u| u.to_le_bytes()).collect();
        assert_eq!(&bytes[0..2], b".\0");
        assert_eq!(&bytes[bytes.len() - 2..], &[0, 0]);
    }

    /// 同样的输入必须给出同样的 hash（不含时间，可重复）。
    #[test]
    fn hash_is_deterministic_and_base64_shaped() {
        let a = compute_hash(".png", "S-1-5-21-1", "VLite.Image", "01d3442a29887400");
        let b = compute_hash(".png", "S-1-5-21-1", "VLite.Image", "01d3442a29887400");
        assert_eq!(a, b);
        // 8 字节 → 12 个字符，一个 '=' 收尾
        assert_eq!(a.len(), 12);
        assert!(a.ends_with('='));
    }

    /// `current_prog_id` 对不存在的关联必须返回 None（只读，不改注册表）；
    /// 读到的 ProgId 要能区分"未设置 / 已接管 / 别人的"，否则备份会还原错程序。
    #[test]
    fn current_prog_id_and_association_state() {
        let probe = ".vlite-absent-probe-9f2c";
        assert_eq!(current_prog_id(probe), None);

        let ours = "VLite.Image";
        assert_eq!(association_state(None, ours), AssociationState::Unset);
        assert_eq!(
            association_state(Some(ours.to_string()), ours),
            AssociationState::Ours
        );
        assert_eq!(
            association_state(Some("PhotoViewer".to_string()), ours),
            AssociationState::Other("PhotoViewer".to_string())
        );
    }
}
