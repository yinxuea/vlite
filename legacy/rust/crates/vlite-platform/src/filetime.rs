//! 文件修改时间的本地化文本。
//!
//! 为什么要走 Win32 而不是 `std::time`：`SystemTime` 只有 UTC，
//! 标准库没有时区换算。自己算时区要读注册表、处理夏令时，不如直接让
//! `FileTimeToLocalFileTime` 做完——它用的就是系统当前时区。
//!
//! 结果形如 `2026-12-07 10:42`，用于"图片信息"面板。

use std::ffi::c_void;
use std::path::Path;

/// 本地时间（`SYSTEMTIME`）。字段名照抄官方文档，方便对照。
#[allow(non_snake_case, clippy::upper_case_acronyms)]
#[repr(C)]
#[derive(Default)]
struct SYSTEMTIME {
    wYear: u16,
    wMonth: u16,
    wDayOfWeek: u16,
    wDay: u16,
    wHour: u16,
    wMinute: u16,
    wSecond: u16,
    wMilliseconds: u16,
}

/// 文件时间（`FILETIME`）：从 1601-01-01 起的 100ns 计数。
#[allow(non_snake_case, clippy::upper_case_acronyms)]
#[repr(C)]
#[derive(Default)]
struct FILETIME {
    dwLowDateTime: u32,
    dwHighDateTime: u32,
}

#[link(name = "kernel32")]
unsafe extern "system" {
    fn FileTimeToLocalFileTime(time: *const FILETIME, local: *mut FILETIME) -> i32;
    fn FileTimeToSystemTime(time: *const FILETIME, system: *mut SYSTEMTIME) -> i32;
    fn GetFileAttributesExW(path: *const u16, level: u32, info: *mut c_void) -> i32;
}

/// `GetFileAttributesExW` 的 `fInfoLevelId`：取基本属性（含修改时间）。
const GET_FILE_EX_INFO_STANDARD: u32 = 0;

/// `WIN32_FILE_ATTRIBUTE_DATA` 的布局。
///
/// 只用到最后一个 `ftLastWriteTime`，前面的字段必须按官方定义留出位置：
/// 少一个或宽窄不对，读到的就是垃圾时间。
#[allow(non_snake_case)]
#[repr(C)]
#[derive(Default)]
struct WIN32_FILE_ATTRIBUTE_DATA {
    dwFileAttributes: u32,
    ftCreationTime: FILETIME,
    ftLastAccessTime: FILETIME,
    ftLastWriteTime: FILETIME,
    nFileSizeHigh: u32,
    nFileSizeLow: u32,
}

/// 修改时间的本地文本（`2026-12-07 10:42`）。读不到返回 `None`。
pub fn modified_text(path: &Path) -> Option<String> {
    let wide: Vec<u16> = {
        use std::os::windows::ffi::OsStrExt as _;
        path.as_os_str()
            .encode_wide()
            .chain(std::iter::once(0))
            .collect()
    };
    let mut data = WIN32_FILE_ATTRIBUTE_DATA::default();
    // SAFETY: wide 以 0 结尾；data 是本栈帧里布局正确的结构体，
    // 调用期间两个指针都有效。
    let ok = unsafe {
        GetFileAttributesExW(
            wide.as_ptr(),
            GET_FILE_EX_INFO_STANDARD,
            &mut data as *mut _ as *mut c_void,
        )
    };
    if ok == 0 {
        return None;
    }

    let mut local = FILETIME::default();
    let mut system = SYSTEMTIME::default();
    // SAFETY: 输入是刚读到的 FILETIME，输出是本栈帧里的两个结构体。
    let ok = unsafe {
        FileTimeToLocalFileTime(&data.ftLastWriteTime, &mut local) != 0
            && FileTimeToSystemTime(&local, &mut system) != 0
    };
    if !ok {
        return None;
    }
    // 系统时间戳异常（0 年）时给 None，不要显示 1601 年吓人
    if system.wYear < 1900 {
        return None;
    }
    Some(format!(
        "{:04}-{:02}-{:02} {:02}:{:02}",
        system.wYear, system.wMonth, system.wDay, system.wHour, system.wMinute
    ))
}

#[cfg(test)]
mod tests {
    use super::SYSTEMTIME;

    /// 结构体大小必须与 C 定义一致：SYSTEMTIME 是 8 个 u16 = 16 字节。
    #[test]
    fn system_time_layout_matches_win32() {
        assert_eq!(std::mem::size_of::<SYSTEMTIME>(), 16);
    }

    /// 真实文件要能读出合理格式；不存在的文件必须返回 None。
    #[test]
    fn modified_text_formats_real_file() {
        let file = std::env::temp_dir().join("vlite-filetime.txt");
        std::fs::write(&file, b"x").expect("应能写入临时文件");
        let text = super::modified_text(&file).expect("应能读到修改时间");
        // 形如 2026-12-07 10:42
        let bytes = text.as_bytes();
        assert_eq!(bytes.len(), 16, "格式不对：{text}");
        assert_eq!(bytes[4], b'-');
        assert_eq!(bytes[10], b' ');
        let _ = std::fs::remove_file(&file);
    }

    /// 不存在的路径不能编一个时间出来。
    #[test]
    fn missing_file_has_no_time() {
        let missing = std::env::temp_dir().join("vlite-filetime-does-not-exist");
        let _ = std::fs::remove_file(&missing);
        assert!(super::modified_text(&missing).is_none());
    }
}
