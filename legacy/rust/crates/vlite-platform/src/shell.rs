//! 资源管理器与回收站：定位文件、用默认程序打开、删除到回收站。
//!
//! 三个动作都**不碰 UI**，只做系统调用并返回成败，由工具层决定提示文案。
//!
//! ## 为什么全部走 shell32 原生调用
//!
//! 这里的每个动作都有对应的 shell32 原生 API，调用耗时微秒级。
//! 起子进程（`powershell.exe`、`explorer.exe`、`cmd /C start`）要几百毫秒到
//! 十几秒，还会闪控制台窗口，用户会以为程序卡死——这是实测踩过的坑，
//! 不是理论担忧。所以**本模块不出现任何 `Command::new`**——只有"打开方式"
//! 在两条原生路径都失败后才降级起 `OpenWith.exe`，因为那选择器本身就是独立进程。
//!
//! | 动作 | 原生调用 |
//! |---|---|
//! | 在文件夹中显示 | `SHParseDisplayName` + `SHOpenFolderAndSelectItems` |
//! | 打开文件 / 文件夹 / URI | `ShellExecuteW` |
//! | 属性 / 打印 | `ShellExecuteExW` + `SEE_MASK_INVOKEIDLIST` |
//! | 打开方式 | `SHOpenWithDialog` |
//! | 删除到回收站 | `SHFileOperationW` |
//! | 设置壁纸 | `SystemParametersInfoW` |
//!
//! ## 动词为什么要带 item id list
//!
//! `properties` / `print` / `openas` 在 Windows 10/11 上都由 shell 扩展实现。
//! 不带 `SEE_MASK_INVOKEIDLIST` 时 `ShellExecuteW` 返回"成功"（>32），
//! 界面却毫无反应——用户点了没反应，还以为功能没做。
//!
//! ## 删除为什么只走回收站
//!
//! 直接 `fs::remove_file` 是不可逆的——图片查看器里误点一下右键菜单
//! 就永久少一张照片，这个代价没有任何撤销路径能补救。
//! `SHFileOperationW` + `FOF_ALLOWUNDO` 把文件放进回收站，用户还能还原。

use std::ffi::c_void;
use std::os::windows::ffi::OsStrExt as _;
use std::path::Path;

use crate::com::{free_pidl, pidl_from_path, with_ole};

/// 删除操作（`SHFILEOPSTRUCTW.wFunc`）。
const FO_DELETE: u32 = 3;
/// 放进回收站而不是永久删除。
const FOF_ALLOWUNDO: u16 = 0x0040;
/// 不弹确认框：确认由调用方（右键菜单的二次确认）负责。
const FOF_NOCONFIRMATION: u16 = 0x0010;
/// 不显示进度对话框。
const FOF_SILENT: u16 = 0x0004;
/// 出错不弹系统错误框，交给调用方提示。
const FOF_NOERRORUI: u16 = 0x0400;

/// `ShellExecuteW` 的显示方式：常规窗口。
const SW_SHOWNORMAL: i32 = 1;

/// 设置桌面壁纸（`SystemParametersInfoW` 的 `uiAction`）。
const SPI_SETDESKWALLPAPER: u32 = 0x0014;
/// 把设置写进用户配置（重启后仍是这张壁纸）。
const SPIF_UPDATEINIFILE: u32 = 0x0001;
/// 广播 `WM_SETTINGCHANGE`，让桌面立刻刷新。
const SPIF_SENDCHANGE: u32 = 0x0002;

/// `SHFILEOPSTRUCTW` 的布局。
///
/// 字段名照抄官方文档（`wFunc` / `pFrom` …）是为了对照时不用来回查，
/// 因此允许非 snake_case。
#[allow(non_snake_case, clippy::upper_case_acronyms)]
#[repr(C)]
struct SHFILEOPSTRUCTW {
    hwnd: *mut c_void,
    wFunc: u32,
    pFrom: *const u16,
    pTo: *const u16,
    fFlags: u16,
    fAnyOperationsAborted: i32,
    hNameMappings: *mut c_void,
    lpszProgressTitle: *const u16,
}

/// `ShellExecuteExW` 的 `fMask`：让 shell 按 item id list 调用扩展。
///
/// 这是 `properties` / `openas` / `print` 在 Windows 10/11 上**能不能生效**
/// 的关键：不带这个标志时 `ShellExecuteW` 会返回"成功"（>32），
/// 但属性对话框与"打开方式"根本不会出现——用户点了没反应，还以为功能没做。
const SEE_MASK_INVOKEIDLIST: u32 = 0x0000_000C;

/// `SHELLEXECUTEINFOW` 的布局。
#[allow(non_snake_case, clippy::upper_case_acronyms)]
#[repr(C)]
struct SHELLEXECUTEINFOW {
    cbSize: u32,
    fMask: u32,
    hwnd: *mut c_void,
    lpVerb: *const u16,
    lpFile: *const u16,
    lpParameters: *const u16,
    lpDirectory: *const u16,
    nShow: i32,
    hInstApp: *mut c_void,
    lpIDList: *mut c_void,
    lpClass: *const u16,
    hkeyClass: *mut c_void,
    dwHotKey: u32,
    hIcon: *mut c_void,
    hProcess: *mut c_void,
}

#[link(name = "shell32")]
unsafe extern "system" {
    fn ShellExecuteW(
        hwnd: *mut c_void,
        operation: *const u16,
        file: *const u16,
        parameters: *const u16,
        directory: *const u16,
        show: i32,
    ) -> isize;
    fn ShellExecuteExW(info: *mut SHELLEXECUTEINFOW) -> i32;
    fn SHFileOperationW(op: *mut SHFILEOPSTRUCTW) -> i32;
    fn SHOpenFolderAndSelectItems(
        folder: *const c_void,
        count: u32,
        items: *const *const c_void,
        flags: u32,
    ) -> i32;
}

#[link(name = "user32")]
unsafe extern "system" {
    fn SystemParametersInfoW(action: u32, param: u32, data: *mut c_void, win_ini: u32) -> i32;
}

#[link(name = "kernel32")]
unsafe extern "system" {
    fn GetLastError() -> u32;
}

/// 记一条"交给系统"的调用结果。
///
/// 打印、属性、壁纸这三个动作**失败时没有任何视觉反馈**：属性对话框不弹、
/// 打印窗口不出现、桌面纹丝不动，用户看到的就是"点了没反应"。
/// 日志是唯一能事后复盘"到底是没调到系统、还是系统拒绝了"的地方。
fn trace(action: &str, path: &Path, detail: &str) {
    vlite_core::log::info(format!(
        "shell::{action} 路径={} 存在={} {detail}",
        path.display(),
        path.exists()
    ));
}

/// 在资源管理器里定位到这个文件（打开所在文件夹并选中它）。
///
/// 走 `SHParseDisplayName` + `SHOpenFolderAndSelectItems`：这是系统自己的
/// "在文件夹中显示"，不会有 `explorer.exe` 那种"进错目录、参数被拆开"的问题。
/// 老式做法 `explorer.exe /select,"路径"` 有两个硬伤——路径里的空格与逗号
/// 会被当成开关分隔符；进程无论成败都返回 1，失败也无从判断。
pub fn reveal(path: &Path) -> bool {
    if reveal_select(path) {
        return true;
    }
    // 兜底：至少把所在文件夹打开，让用户自己找。
    // 少选中一步也比"点了没反应"好。
    path.parent().is_some_and(open_folder)
}

/// 选中文件本身的那一步。
///
/// 失败返回 `false` 交给 [`reveal`] 兜底——比如文件刚被删掉，
/// `SHParseDisplayName` 就找不到它。
fn reveal_select(path: &Path) -> bool {
    let name = wide_z(&path.to_string_lossy());
    with_ole(|| {
        let pidl = pidl_from_path(&name);
        if pidl.is_null() {
            return false;
        }
        // SAFETY: pidl 有效。count=0 表示"选中 pidl 指向的这一项本身"。
        let opened = unsafe { SHOpenFolderAndSelectItems(pidl, 0, std::ptr::null(), 0) } >= 0;
        free_pidl(pidl);
        opened
    })
}

/// 用系统默认程序打开这个文件。
///
/// 返回值小于等于 32 表示失败（`ShellExecuteW` 的历史约定：
/// 32 以上才是成功码，错误码挤在 0–32 里）。
pub fn open_with_default(path: &Path) -> bool {
    shell_execute("open", path)
}

/// 打开"打开方式"对话框，让用户挑一个程序。
///
/// 两条路：
/// 1. `SHOpenWithDialog`——官方 API，Windows 10/11 的选择器就是它弹的；
/// 2. `OpenWith.exe`——选择器所在的独立进程，`SHOpenWithDialog` 不可用时兜底。
///
/// **不把"进程起来了"当成成功**：`rundll32 shell32.dll,OpenAs_RunDLL` 也能被
/// 拉起，但参数一错就静默退出，界面什么都没发生、底栏却写着"已打开"——
/// 这种谎报比功能缺失更糟。所以只认返回值明确的两条路。
pub fn open_with_dialog(path: &Path) -> bool {
    if let Some(ok) = open_with_api(path) {
        if ok {
            return true;
        }
    }
    if let Some(exe) = open_with_exe() {
        return std::process::Command::new(exe).arg(path).spawn().is_ok();
    }
    false
}

/// `OPENASINFO`（`shlobj.h`）。
#[repr(C)]
#[allow(non_snake_case, clippy::upper_case_acronyms)]
struct OPENASINFO {
    pcszFile: *const u16,
    pcszClass: *const u16,
    oaifInFlags: u32,
}

/// `OAIF_ALLOW_REGISTRATION`：允许用户在对话框里勾"始终使用"。
const OAIF_ALLOW_REGISTRATION: u32 = 0x0000_0001;
/// `OAIF_EXEC`：选完立刻执行，而不是只登记。
const OAIF_EXEC: u32 = 0x0000_0004;

#[link(name = "shell32")]
unsafe extern "system" {
    fn SHOpenWithDialog(hwnd: *mut c_void, info: *const OPENASINFO) -> i32;
}

/// 试 `SHOpenWithDialog`。返回 `None` 表示本机没有这个导出（老系统），
/// 由调用方降级；`Some(false)` 表示系统明确拒绝。
fn open_with_api(path: &Path) -> Option<bool> {
    let file = wide_z(&path.to_string_lossy());
    let info = OPENASINFO {
        pcszFile: file.as_ptr(),
        pcszClass: std::ptr::null(),
        oaifInFlags: OAIF_ALLOW_REGISTRATION | OAIF_EXEC,
    };
    // 选择器是 COM 组件：没初始化过会直接 E_FAIL，
    // 表现成"调用返回失败、什么都不弹"。
    Some(with_ole(|| {
        // SAFETY: info 指向本栈帧的 UTF-16 缓冲，hwnd 传空表示无父窗口。
        let hr = unsafe { SHOpenWithDialog(std::ptr::null_mut(), &info) };
        // S_OK == 0；E_ABORT(-2147467260) 表示用户取消，也算"没打开"。
        hr == 0
    }))
}

/// `%SystemRoot%\System32\OpenWith.exe`，不存在时返回 `None`。
fn open_with_exe() -> Option<std::path::PathBuf> {
    let root = std::env::var_os("SystemRoot")?;
    let exe = Path::new(&root).join("System32").join("OpenWith.exe");
    exe.exists().then_some(exe)
}

/// 走系统的打印流程（`print` 动词）。
pub fn print(path: &Path) -> bool {
    shell_invoke("print", path)
}

/// 弹出文件属性对话框（`properties` 动词）。
pub fn show_properties(path: &Path) -> bool {
    shell_invoke("properties", path)
}

/// 在资源管理器里打开这个**目录**（不选中任何文件）。
///
/// 与 [`reveal`] 的区别：那个是"定位到文件"，这个是"打开这个文件夹"。
/// 用户复制/移动文件之后，常常想直接看看目录里还有什么。
/// 用 `open` 动词交给 shell，自己起 `explorer.exe` 反而要处理参数转义。
pub fn open_folder(dir: &Path) -> bool {
    shell_execute("open", dir)
}

/// 用系统默认处理程序打开一个 URI（`ms-settings:` / `http:` 之类）。
///
/// 注册表模块要跳"设置 → 默认应用"页，但**不起子进程**：
/// `cmd /C start` 会闪一个控制台窗口，而且依赖 `cmd.exe` 存在——
/// 精简版系统里 `cmd` 被裁掉也不奇怪。`ShellExecuteW` 解析协议是系统本职，
/// 返回 >32 才是成功（与打开文件同一套历史约定）。
pub fn open_uri(uri: &str) -> bool {
    let target = wide_z(uri);
    // SAFETY: target 是本栈帧以 0 结尾的 UTF-16 缓冲，调用期间存活；
    // 动词留空，由 shell 按协议自行选择处理程序。
    let result = unsafe {
        ShellExecuteW(
            std::ptr::null_mut(),
            std::ptr::null(),
            target.as_ptr(),
            std::ptr::null(),
            std::ptr::null(),
            SW_SHOWNORMAL,
        )
    };
    result > 32
}

/// 交给 Win32 的路径文本：**绝对化 + 统一成反斜杠**。
///
/// 两个都踩过：
/// - `SystemParametersInfoW(SPI_SETDESKWALLPAPER)` 只吃绝对路径，相对路径
///   直接返回 FALSE，桌面纹丝不动，没有任何提示；
/// - 同一个 API 也不认 `/` 分隔符——从命令行 `--view E:/a/b.png` 进来的路径
///   原样传进去照样失败。shell 动词宽容一些，但统一过一遍不会有副作用。
fn win_path_text(path: &Path) -> String {
    let absolute = std::path::absolute(path).unwrap_or_else(|_| path.to_path_buf());
    absolute.to_string_lossy().replace('/', "\\")
}

/// 把这张图设为桌面壁纸。
///
/// 走 `SystemParametersInfoW(SPI_SETDESKWALLPAPER)`：Windows 会自己把图片
/// 按当前"填充/适应/平铺"设置处理，不需要我们缩放。
/// 图片格式受系统支持限制（Win10 起 PNG/JPEG 都可以）。
pub fn set_wallpaper(path: &Path) -> bool {
    let text = win_path_text(path);
    let file = wide_z(&text);
    // SAFETY: pvParam 指向本栈帧里以 0 结尾的 UTF-16 路径，
    // 调用返回后即可释放；参数值与 SPI_SETDESKWALLPAPER 的约定一致。
    let ok = unsafe {
        SystemParametersInfoW(
            SPI_SETDESKWALLPAPER,
            0,
            file.as_ptr() as *mut c_void,
            SPIF_UPDATEINIFILE | SPIF_SENDCHANGE,
        )
    };
    // SAFETY: 读取本线程最近一次错误的副本，无前置条件。
    let err = unsafe { GetLastError() };
    trace(
        "set_wallpaper",
        path,
        &format!("实际传入={text} 结果={ok} 错误={err}"),
    );
    ok != 0
}

/// 用某个 shell 动词执行一次操作。
///
/// 所有动词共用一条路径：错误码约定一样（≤32 为失败），
/// 分头写五遍只会让"哪个动词忘了判 32"成为隐患。
fn shell_execute(operation: &str, path: &Path) -> bool {
    let operation = wide_z(operation);
    let file = wide_z(&path.to_string_lossy());
    // SAFETY: 两个字符串都是本栈帧里以 0 结尾的 UTF-16 缓冲，
    // 参数与目录传空，调用期间指针有效。
    let result = unsafe {
        ShellExecuteW(
            std::ptr::null_mut(),
            operation.as_ptr(),
            file.as_ptr(),
            std::ptr::null(),
            std::ptr::null(),
            SW_SHOWNORMAL,
        )
    };
    result > 32
}

/// 带 item id list 的 shell 动词调用。
///
/// `properties` / `openas` / `print` 在 Windows 10/11 上都属于"shell 扩展"，
/// 必须 `SEE_MASK_INVOKEIDLIST` 才会真的去调扩展；不带的时候
/// `ShellExecuteW` 报成功，界面却没有任何反应。
///
/// 失败时也用返回值判断（`ShellExecuteExW` 返回 BOOL，不是 32 阈值）。
fn shell_invoke(verb: &str, path: &Path) -> bool {
    let operation = wide_z(verb);
    let text = win_path_text(path);
    let file = wide_z(&text);
    let mut info = SHELLEXECUTEINFOW {
        cbSize: std::mem::size_of::<SHELLEXECUTEINFOW>() as u32,
        fMask: SEE_MASK_INVOKEIDLIST,
        hwnd: std::ptr::null_mut(),
        lpVerb: operation.as_ptr(),
        lpFile: file.as_ptr(),
        lpParameters: std::ptr::null(),
        lpDirectory: std::ptr::null(),
        nShow: SW_SHOWNORMAL,
        hInstApp: std::ptr::null_mut(),
        lpIDList: std::ptr::null_mut(),
        lpClass: std::ptr::null(),
        hkeyClass: std::ptr::null_mut(),
        dwHotKey: 0,
        hIcon: std::ptr::null_mut(),
        hProcess: std::ptr::null_mut(),
    };
    // 属性页、打印、打开方式都是**在进程内跑的 shell 扩展**，
    // 线程没初始化 COM 时它们连激活都做不到——`ShellExecuteExW` 可能返回真，
    // 界面却一片安静。这里和 `open_with_api` 保持同一套 STA 前置。
    let (ok, err) = with_ole(|| {
        // SAFETY: info 是本栈帧的本地结构，内部指针指向同栈帧的 UTF-16 缓冲。
        let code = unsafe { ShellExecuteExW(&mut info) };
        // SAFETY: 读取本线程最近一次错误，无前置条件。
        (code != 0, unsafe { GetLastError() })
    });
    trace(verb, path, &format!("实际传入={text} 结果={ok} 错误={err}"));
    ok
}

/// 删除到回收站。成功返回 `true`。
///
/// 文件不存在、被占用、权限不足都会返回 `false`——由调用方给出提示，
/// 不要静默当成成功（用户会以为删掉了，其实还在）。
pub fn delete_to_recycle_bin(path: &Path) -> bool {
    // pFrom 要求"以两个 0 结尾"的宽字符列表：一个结束路径，一个结束列表
    let mut from: Vec<u16> = path.as_os_str().encode_wide().collect();
    from.push(0);
    from.push(0);

    let mut op = SHFILEOPSTRUCTW {
        hwnd: std::ptr::null_mut(),
        wFunc: FO_DELETE,
        pFrom: from.as_ptr(),
        pTo: std::ptr::null(),
        fFlags: FOF_ALLOWUNDO | FOF_NOCONFIRMATION | FOF_SILENT | FOF_NOERRORUI,
        fAnyOperationsAborted: 0,
        hNameMappings: std::ptr::null_mut(),
        lpszProgressTitle: std::ptr::null(),
    };

    // SAFETY: op 是栈上的本地变量，pFrom 指向的缓冲在调用期间存活；
    // 结构布局与官方定义逐字段对应（见上面的 size_of 断言）。
    let code = unsafe { SHFileOperationW(&mut op) };
    code == 0 && op.fAnyOperationsAborted == 0
}

/// `str` → 以 0 结尾的 UTF-16。
fn wide_z(text: &str) -> Vec<u16> {
    text.encode_utf16().chain(std::iter::once(0)).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 结构体布局必须与 C 定义一致。
    ///
    /// 这是仅靠"编译通过"发现不了的一类错误：字段顺序或对齐差 4 字节，
    /// 调用不会报错，而是把 `fFlags` 当成了 `pFrom` 的一部分——
    /// 表现为"删到回收站无效"甚至"删错东西"。所以直接钉死大小。
    #[test]
    fn struct_layout_matches_win32() {
        let expected = if cfg!(target_pointer_width = "64") {
            56
        } else {
            44
        };
        assert_eq!(std::mem::size_of::<SHFILEOPSTRUCTW>(), expected);
    }

    /// `SHELLEXECUTEINFOW` 的 cbSize 必须等于系统期望的大小（x64 为 112）。
    ///
    /// 传错时 `ShellExecuteExW` 会直接失败并返回错误码 87（参数无效），
    /// 属性/打开方式/打印会全部静默失效——正是我们要修的那个 bug。
    #[test]
    fn shell_execute_info_has_expected_size() {
        let expected = if cfg!(target_pointer_width = "64") {
            112
        } else {
            60
        };
        assert_eq!(std::mem::size_of::<SHELLEXECUTEINFOW>(), expected);
    }

    /// 路径必须以双 0 结尾：少一个 0，shell 会继续往后读栈上的垃圾当第二个路径。
    #[test]
    fn delete_path_is_double_null_terminated() {
        let path = Path::new("C:\\a.png");
        let mut from: Vec<u16> = path.as_os_str().encode_wide().collect();
        from.push(0);
        from.push(0);
        assert_eq!(
            from.iter().rev().take(2).copied().collect::<Vec<_>>(),
            vec![0, 0]
        );
        assert_eq!(from.len(), path.as_os_str().encode_wide().count() + 2);
    }

    /// 不存在的文件删除必须返回 false，不能谎报成功。
    #[test]
    fn deleting_missing_file_fails() {
        let missing = std::env::temp_dir().join("vlite-shell-does-not-exist.png");
        let _ = std::fs::remove_file(&missing);
        assert!(!delete_to_recycle_bin(&missing));
    }

    /// 真的删一次：验证"文件从目录里消失"这条端到端行为。
    ///
    /// 默认忽略——它会在用户的回收站里留下一个临时文件。
    /// 手动验证：`cargo test -p vlite-platform -- --ignored`
    #[test]
    #[ignore = "会往回收站里丢一个临时文件，只在手动验证时跑"]
    fn recycle_bin_removes_file_from_directory() {
        let path = std::env::temp_dir().join("vlite-shell-recycle.png");
        std::fs::write(&path, b"x").expect("应能写入临时文件");
        assert!(path.exists());

        assert!(delete_to_recycle_bin(&path), "删除应成功");
        assert!(!path.exists(), "文件应已离开原目录");
    }
}
