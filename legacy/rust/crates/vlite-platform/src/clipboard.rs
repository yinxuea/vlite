//! 剪贴板写入：把路径文本、文件列表、位图放进 Windows 剪贴板。
//!
//! ## 为什么手写 Win32 而不引第三方 crate
//!
//! 本层其余模块（`console` / `window` / `fta`）都是手写 `unsafe extern`，
//! 只声明用到的那几个函数。剪贴板要用到的同样是四个老 API
//! （`OpenClipboard` / `EmptyClipboard` / `SetClipboardData` / `CloseClipboard`），
//! 引一个跨平台剪贴板 crate 只会把 Linux/macOS 的实现也编进来。
//!
//! 也**不走 PowerShell**：剪贴板是交互里的高频动作（Ctrl+C），
//! 起一个进程要几百毫秒，用户会以为复制没反应。
//!
//! ## 三种格式各自解决什么
//!
//! | 格式 | 剪贴板格式 | 粘到哪儿有用 |
//! |---|---|---|
//! | 纯文本 | `CF_UNICODETEXT` | 对话框、终端、聊天框（贴路径） |
//! | 文件 | `CF_HDROP` | 资源管理器、聊天工具、邮件（贴文件本身） |
//! | 位图 | `CF_DIB` + 注册格式 `PNG` | Word / 画图 / 浏览器（贴图像像素） |
//!
//! 位图同时给 `CF_DIB` 与 `PNG`：前者兼容性最好（画图、Word 都认），
//! 后者带 alpha（浏览器、聊天工具会优先取它）。只给 `CF_DIB` 的话，
//! 透明 PNG 粘到支持透明的软件里也会变成黑底或白底。

use std::ffi::c_void;
use std::path::PathBuf;

/// 剪贴板格式号（Win32 的固定值，与 `winuser.h` 一致）。
const CF_DIB: u32 = 8;
const CF_UNICODETEXT: u32 = 13;
const CF_HDROP: u32 = 15;

/// `GlobalAlloc` 的移动标志。剪贴板只接受可移动的内存块。
const GMEM_MOVEABLE: u32 = 0x0002;

/// 打开剪贴板的重试次数与间隔。
///
/// 剪贴板是**独占**资源：另一个程序正打开着时 `OpenClipboard` 直接失败。
/// 一次就放弃会让"复制"偶发无效，而这正是用户最难理解的一类失败。
const OPEN_RETRY: usize = 10;
const OPEN_RETRY_WAIT: std::time::Duration = std::time::Duration::from_millis(10);

#[link(name = "user32")]
unsafe extern "system" {
    fn OpenClipboard(owner: *mut c_void) -> i32;
    fn EmptyClipboard() -> i32;
    fn CloseClipboard() -> i32;
    fn SetClipboardData(format: u32, mem: *mut c_void) -> *mut c_void;
    fn RegisterClipboardFormatW(name: *const u16) -> u32;
}

#[link(name = "kernel32")]
unsafe extern "system" {
    fn GlobalAlloc(flags: u32, bytes: usize) -> *mut c_void;
    fn GlobalLock(mem: *mut c_void) -> *mut c_void;
    fn GlobalUnlock(mem: *mut c_void) -> i32;
    fn GlobalFree(mem: *mut c_void) -> *mut c_void;
}

/// 写一段 UTF-16 文本（复制路径用）。
pub fn set_text(text: &str) -> bool {
    let data = wide_z(text);
    let bytes: Vec<u8> = data.iter().flat_map(|u| u.to_le_bytes()).collect();
    with_clipboard(|put| put(CF_UNICODETEXT, &bytes))
}

/// 写一份文件列表（复制文件用，粘到资源管理器就是粘贴文件）。
///
/// 列表为空时返回 `false`：写一个空 `CF_HDROP` 会让"粘贴"变成静默无操作，
/// 用户分不清是复制失败还是粘贴失败。
pub fn set_files(paths: &[PathBuf]) -> bool {
    if paths.is_empty() {
        return false;
    }
    let data = hdrop_bytes(paths);
    with_clipboard(|put| put(CF_HDROP, &data))
}

/// 写一张位图。
///
/// - `rgb` 是 `width × height` 的 RGB8 像素（每像素 3 字节，行优先、从上到下）。
/// - `png` 是同一张图的 PNG 编码，带 alpha 时给，没编出来就给 `None`。
///
/// 返回 `false` 表示像素数据的长度与尺寸对不上，或者剪贴板打不开。
pub fn set_image(width: u32, height: u32, rgb: &[u8], png: Option<&[u8]>) -> bool {
    let dib = dib_bytes(width, height, rgb);
    if dib.is_empty() {
        return false;
    }
    with_clipboard(|put| {
        put(CF_DIB, &dib);
        if let Some(png) = png {
            // "PNG" 是注册格式：名字不区分大小写，各软件约定俗成都用这个
            let format = register_format("PNG");
            if format != 0 {
                put(format, png);
            }
        }
    })
}

/// 打开剪贴板 → 清空 → 逐项写入 → 关闭。
///
/// 关闭必须执行，哪怕写入失败：不关会让下一个想用剪贴板的程序一直打不开。
fn with_clipboard(write: impl FnOnce(&mut dyn FnMut(u32, &[u8]))) -> bool {
    if !open_clipboard() {
        return false;
    }
    // SAFETY: 剪贴板已被本线程打开，此时清空是独占操作；无指针参数。
    unsafe { EmptyClipboard() };

    let mut ok = true;
    {
        let mut put = |format: u32, bytes: &[u8]| {
            let Some(handle) = alloc_copy(bytes) else {
                ok = false;
                return;
            };
            // SAFETY: handle 是刚分配的可移动内存块，所有权在 SetClipboardData
            // 成功后转交给系统；失败时由我们释放，不会泄漏也不会重复释放。
            let stored = unsafe { SetClipboardData(format, handle) };
            if stored.is_null() {
                unsafe { GlobalFree(handle) };
                ok = false;
            }
        };
        write(&mut put);
    }

    // SAFETY: 与上面的 OpenClipboard 配对，只调用一次。
    unsafe { CloseClipboard() };
    ok
}

/// 打开剪贴板，失败时短暂重试。
fn open_clipboard() -> bool {
    for attempt in 0..OPEN_RETRY {
        // SAFETY: owner 传空表示"关联到当前任务"，不持有任何 Rust 引用。
        if unsafe { OpenClipboard(std::ptr::null_mut()) } != 0 {
            return true;
        }
        if attempt + 1 < OPEN_RETRY {
            std::thread::sleep(OPEN_RETRY_WAIT);
        }
    }
    false
}

/// 分配一块可移动内存并拷入字节。返回的句柄由调用方决定交给系统还是释放。
fn alloc_copy(bytes: &[u8]) -> Option<*mut c_void> {
    // SAFETY: 只做内存分配，长度来自切片本身。
    let handle = unsafe { GlobalAlloc(GMEM_MOVEABLE, bytes.len()) };
    if handle.is_null() {
        return None;
    }
    // SAFETY: handle 有效且刚分配，锁定后得到可写指针。
    let target = unsafe { GlobalLock(handle) } as *mut u8;
    if target.is_null() {
        unsafe { GlobalFree(handle) };
        return None;
    }
    // SAFETY: 目标块长度 >= bytes.len()，源与目标不重叠。
    unsafe {
        std::ptr::copy_nonoverlapping(bytes.as_ptr(), target, bytes.len());
        GlobalUnlock(handle);
    }
    Some(handle)
}

/// 按名字取注册格式号。取不到返回 0（调用方跳过这一项）。
fn register_format(name: &str) -> u32 {
    let data = wide_z(name);
    // SAFETY: 传的是以 0 结尾的 UTF-16 缓冲，生命周期覆盖调用。
    unsafe { RegisterClipboardFormatW(data.as_ptr()) }
}

/// `str` → 以 0 结尾的 UTF-16。
fn wide_z(text: &str) -> Vec<u16> {
    text.encode_utf16().chain(std::iter::once(0)).collect()
}

/// `CF_HDROP` 的数据布局：`DROPFILES` 头 + 以 0 结尾的宽字符路径列表 + 额外一个 0。
///
/// `DROPFILES` 是 20 字节：`pFiles`(4) + `pt`(8) + `fNC`(4) + `fWide`(4)。
/// `fWide = 1` 表示后面是 UTF-16 而不是 ANSI——不设它，中文路径会变成乱码。
fn hdrop_bytes(paths: &[PathBuf]) -> Vec<u8> {
    let mut out = vec![0u8; 20];
    out[0..4].copy_from_slice(&20u32.to_le_bytes());
    out[16..20].copy_from_slice(&1i32.to_le_bytes());
    for path in paths {
        for unit in path.to_string_lossy().encode_utf16() {
            out.extend_from_slice(&unit.to_le_bytes());
        }
        out.extend_from_slice(&0u16.to_le_bytes());
    }
    // 整份列表再补一个 0：双 0 结尾是 shell 判定列表结束的约定
    out.extend_from_slice(&0u16.to_le_bytes());
    out
}

/// 24 位 `CF_DIB` 的数据：`BITMAPINFOHEADER` + 自下而上的 BGR 行（每行 4 字节对齐）。
///
/// 为什么是 24 位而不是 32 位：`BI_RGB` 的 32 位位图**不保证**被解释成带 alpha，
/// 画图会把整张图当不透明，透明区域变黑。24 位是所有软件都认的公共子集；
/// 要 alpha 的软件走同一份剪贴板里的 `PNG` 格式。
///
/// `rgb` 长度与尺寸对不上时返回空 Vec，由调用方判定失败。
fn dib_bytes(width: u32, height: u32, rgb: &[u8]) -> Vec<u8> {
    let (w, h) = (width as usize, height as usize);
    if w == 0 || h == 0 || rgb.len() < w * h * 3 {
        return Vec::new();
    }
    // 每行按 4 字节对齐：3 字节像素宽不是 4 的倍数时补 0
    let stride = (w * 3 + 3) & !3;
    let mut out = vec![0u8; 40 + stride * h];

    out[0..4].copy_from_slice(&40u32.to_le_bytes()); // biSize
    out[4..8].copy_from_slice(&(width as i32).to_le_bytes()); // biWidth
                                                              // 正数高度 = 自下而上存储（BMP 的标准约定）
    out[8..12].copy_from_slice(&(height as i32).to_le_bytes());
    out[12..14].copy_from_slice(&1u16.to_le_bytes()); // biPlanes
    out[14..16].copy_from_slice(&24u16.to_le_bytes()); // biBitCount

    for y in 0..h {
        // 源图第 y 行（从上往下）要放到缓冲区的倒数第 y 行
        let src = y * w * 3;
        let dst = 40 + (h - 1 - y) * stride;
        for x in 0..w {
            let pixel = &rgb[src + x * 3..src + x * 3 + 3];
            // RGB → BGR
            out[dst + x * 3] = pixel[2];
            out[dst + x * 3 + 1] = pixel[1];
            out[dst + x * 3 + 2] = pixel[0];
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::{dib_bytes, hdrop_bytes, wide_z};

    /// 文本格式必须以 0 结尾：剪贴板读取方靠这个 0 判断长度。
    #[test]
    fn text_is_null_terminated_utf16() {
        let data = wide_z("C:\\图.png");
        assert_eq!(data.last(), Some(&0));
        assert_eq!(data.len(), "C:\\图.png".encode_utf16().count() + 1);
    }

    /// 文件列表的 `DROPFILES` 头：`pFiles` 指向路径区（20），`fWide` 必须是 1。
    #[test]
    fn hdrop_header_marks_wide_paths() {
        let data = hdrop_bytes(&[
            std::path::PathBuf::from("C:\\a.png"),
            std::path::PathBuf::from("C:\\中文.png"),
        ]);
        assert!(data.len() > 20);
        assert_eq!(u32::from_le_bytes([data[0], data[1], data[2], data[3]]), 20);
        assert_eq!(
            i32::from_le_bytes([data[16], data[17], data[18], data[19]]),
            1
        );
    }

    /// 路径区是"每条 0 结尾 + 整份再补一个 0"，中文不能被截断。
    #[test]
    fn hdrop_paths_are_double_null_terminated() {
        let data = hdrop_bytes(&[std::path::PathBuf::from("C:\\中文.png")]);
        let units: Vec<u16> = data[20..]
            .chunks(2)
            .filter(|c| c.len() == 2)
            .map(|c| u16::from_le_bytes([c[0], c[1]]))
            .collect();
        let text: Vec<u16> = units.iter().copied().filter(|u| *u != 0).collect();
        assert_eq!(
            String::from_utf16(&text).ok().as_deref(),
            Some("C:\\中文.png")
        );
        // 末尾至少两个 0：一个结束路径，一个结束列表
        assert!(units.len() >= text.len() + 2);
    }

    /// DIB：头部字段正确，总长按 4 字节行对齐。
    #[test]
    fn dib_header_and_stride_are_correct() {
        let (w, h) = (3u32, 2u32);
        let rgb = vec![0u8; (w * h * 3) as usize];
        let dib = dib_bytes(w, h, &rgb);

        assert_eq!(u32::from_le_bytes([dib[0], dib[1], dib[2], dib[3]]), 40);
        assert_eq!(i32::from_le_bytes([dib[4], dib[5], dib[6], dib[7]]), 3);
        assert_eq!(i32::from_le_bytes([dib[8], dib[9], dib[10], dib[11]]), 2);
        assert_eq!(u16::from_le_bytes([dib[12], dib[13]]), 1);
        assert_eq!(u16::from_le_bytes([dib[14], dib[15]]), 24);
        // 3 像素 × 3 字节 = 9 → 对齐到 12；两行共 24
        assert_eq!(dib.len(), 40 + 12 * 2);
    }

    /// 像素是自下而上存的，且 RGB → BGR：BMP 的公共约定，写反了图会上下颠倒或红蓝互换。
    #[test]
    fn dib_rows_are_bottom_up_and_bgr() {
        let (w, h) = (1u32, 2u32);
        // 第一行（上）纯红，第二行（下）纯蓝
        let rgb = vec![255, 0, 0, 0, 0, 255];
        let dib = dib_bytes(w, h, &rgb);
        let stride = 4;

        // 缓冲区里先出现的是"下"那一行，且是 BGR：0,0,255
        let bottom = &dib[40..40 + 3];
        assert_eq!(bottom, &[255, 0, 0], "下行应为蓝色（BGR）");
        let top = &dib[40 + stride..40 + stride + 3];
        assert_eq!(top, &[0, 0, 255], "上行应为红色（BGR）");
    }

    /// 像素数与尺寸对不上时返回空，不产出半截位图。
    #[test]
    fn dib_rejects_mismatched_pixel_buffer() {
        assert!(dib_bytes(4, 4, &[0u8; 10]).is_empty());
        assert!(dib_bytes(0, 4, &[]).is_empty());
    }
}
