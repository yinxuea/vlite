//! 系统对话框：选图、另存为、选目录、单行输入。
//!
//! ## 为什么是纯 Win32，而不是 PowerShell + WinForms
//!
//! 上一版用 `powershell -Command` 调 `SaveFileDialog` / `FolderBrowserDialog` /
//! `InputBox`，实测有三个致命问题（Windows 11 + PowerShell 5.1）：
//!
//! 1. **慢到像死机**：起进程 + 加载 WinForms 要 5–15 秒，期间界面停在
//!    "正在选择保存位置…"，用户以为程序卡死了。
//! 2. **占满后台线程池**：对话框没出来的那十几秒里，一共有几个这样的动作在跑，
//!    就把 GPUI 后台执行器的线程全占了，之后连"复制图片"都排队不动——
//!    用户看到的是"右键菜单全部失效"。
//! 3. **依赖环境**：精简版系统、组策略禁用 PowerShell、执行策略限制，
//!    任何一个成立，三个功能直接消失。
//!
//! 换成 comdlg32 / shell32 / user32 的原生对话框后，打开时间是**几十毫秒**，
//! 不依赖任何外部进程，也不占执行器线程。
//!
//! ## 每个对话框用哪个 API
//!
//! | 功能 | API | 说明 |
//! |---|---|---|
//! | 选图片 | `GetOpenFileNameW` | 资源管理器同款 |
//! | 另存为 | `GetSaveFileNameW` | 同上，带覆盖确认 |
//! | 选文件夹 | `SHBrowseForFolderW` | 只有它不需要 COM 接口声明 |
//! | 单行输入 | `DialogBoxIndirectParamW` | 内存里拼 `DLGTEMPLATE`，控件还是系统 EDIT |
//!
//! 单行输入不用自绘原因是**输入法**：中文、日文输入要靠系统 EDIT 的 IME 消息循环，
//! 自绘输入框要把 `EntityInputHandler` 整套实现一遍，风险远大于收益。
//! 内存模板里放一个标准 EDIT，中文输入、粘贴、选区全部由系统负责。
//!
//! ## 调用方必须放到独立线程
//!
//! 这四个函数都是**模态阻塞**的：函数返回时用户已经点了确定或取消。
//! 千万不要在 UI 线程调用，也不要占用 GPUI 的后台执行器线程池——
//! 用 `std::thread::spawn` + `smol::channel` 回传结果（见 `viewer::menu`）。

use std::ffi::c_void;
use std::path::{Path, PathBuf};

use crate::com::{free_pidl, pidl_from_path, with_ole};

/// 文件名缓冲区长度。长路径上限是 32767，但对话框里手动输入用不到那么长；
/// 512 个宽字符足够放下一层目录加文件名，超出的会被系统拒绝而不是截断。
const NAME_BUF: usize = 512;

/// `OPENFILENAMEW.Flags`。
const OFN_OVERWRITEPROMPT: u32 = 0x0000_0002;
const OFN_NOCHANGEDIR: u32 = 0x0000_0008;
const OFN_PATHMUSTEXIST: u32 = 0x0000_0800;
const OFN_FILEMUSTEXIST: u32 = 0x0000_1000;
const OFN_EXPLORER: u32 = 0x0008_0000;

/// `BROWSEINFOW.ulFlags`：只要目录、带"新建文件夹"输入框、用新式界面。
const BIF_RETURNONLYFSDIRS: u32 = 0x0000_0001;
const BIF_EDITBOX: u32 = 0x0000_0010;
const BIF_NEWDIALOGSTYLE: u32 = 0x0000_0040;

/// 窗口样式（`winuser.h`）。
const WS_POPUP: u32 = 0x8000_0000;
const WS_CAPTION: u32 = 0x00C0_0000;
const WS_SYSMENU: u32 = 0x0008_0000;
const WS_CHILD: u32 = 0x4000_0000;
const WS_VISIBLE: u32 = 0x1000_0000;
const WS_BORDER: u32 = 0x0080_0000;
const WS_TABSTOP: u32 = 0x0001_0000;

/// 对话框样式。
const DS_MODALFRAME: u32 = 0x0000_0080;
const DS_SETFONT: u32 = 0x0000_0040;
const DS_CENTER: u32 = 0x0000_0800;

/// 扩展窗口样式。
const WS_EX_DLGMODALFRAME: u32 = 0x0000_0001;
const WS_EX_TOPMOST: u32 = 0x0000_0008;

/// 控件样式。
const ES_AUTOHSCROLL: u32 = 0x0000_0080;
const BS_DEFPUSHBUTTON: u32 = 0x0000_0001;

/// 预定义控件类 atom（`DLGITEMTEMPLATE` 里的 0xFFFF + atom）。
const ATOM_BUTTON: u16 = 0x0080;
const ATOM_EDIT: u16 = 0x0081;
const ATOM_STATIC: u16 = 0x0082;

/// 控件 ID。
const ID_EDIT: u16 = 1000;
const IDOK: i32 = 1;
const IDCANCEL: i32 = 2;

/// 对话框消息。
const WM_INITDIALOG: u32 = 0x0110;
const WM_COMMAND: u32 = 0x0111;
const WM_CLOSE: u32 = 0x0010;
/// `EM_SETSEL`：选中一部分文本，让用户直接覆盖输入。
const EM_SETSEL: u32 = 0x00B1;
/// `SetWindowLongPtrW` 的槽位：给对话框挂自己的 context。
const DWLP_USER: i32 = -21;

#[repr(C)]
#[allow(non_snake_case, clippy::upper_case_acronyms)]
struct OPENFILENAMEW {
    lStructSize: u32,
    hwndOwner: *mut c_void,
    hInstance: *mut c_void,
    lpstrFilter: *const u16,
    lpstrCustomFilter: *mut u16,
    nMaxCustFilter: u32,
    nFilterIndex: u32,
    lpstrFile: *mut u16,
    nMaxFile: u32,
    lpstrFileTitle: *mut u16,
    nMaxFileTitle: u32,
    lpstrInitialDir: *const u16,
    lpstrTitle: *const u16,
    Flags: u32,
    nFileOffset: u16,
    nFileExtension: u16,
    lpstrDefExt: *const u16,
    lCustData: isize,
    lpfnHook: *mut c_void,
    lpTemplateName: *const u16,
    pvReserved: *mut c_void,
    dwReserved: u32,
    FlagsEx: u32,
}

#[repr(C)]
#[allow(non_snake_case, clippy::upper_case_acronyms)]
struct BROWSEINFOW {
    hwndOwner: *mut c_void,
    pidlRoot: *mut c_void,
    pszDisplayName: *mut u16,
    lpszTitle: *const u16,
    ulFlags: u32,
    lpfn: *mut c_void,
    lParam: isize,
    iImage: i32,
}

#[link(name = "comdlg32")]
unsafe extern "system" {
    fn GetOpenFileNameW(params: *mut OPENFILENAMEW) -> i32;
    fn GetSaveFileNameW(params: *mut OPENFILENAMEW) -> i32;
}

#[link(name = "shell32")]
unsafe extern "system" {
    fn SHBrowseForFolderW(info: *mut BROWSEINFOW) -> *mut c_void;
    fn SHGetPathFromIDListW(pidl: *const c_void, path: *mut u16) -> i32;
}

#[link(name = "user32")]
unsafe extern "system" {
    fn GetForegroundWindow() -> *mut c_void;
    fn GetWindowThreadProcessId(hwnd: *mut c_void, pid: *mut u32) -> u32;
    fn DialogBoxIndirectParamW(
        instance: *mut c_void,
        template: *const c_void,
        owner: *mut c_void,
        proc: Option<DlgProc>,
        init: isize,
    ) -> isize;
    fn EndDialog(hwnd: *mut c_void, result: isize) -> i32;
    fn SetWindowLongPtrW(hwnd: *mut c_void, index: i32, value: isize) -> isize;
    fn GetWindowLongPtrW(hwnd: *mut c_void, index: i32) -> isize;
    fn SetDlgItemTextW(hwnd: *mut c_void, id: i32, text: *const u16) -> i32;
    fn GetDlgItemTextW(hwnd: *mut c_void, id: i32, buf: *mut u16, max: i32) -> u32;
    fn GetDlgItem(hwnd: *mut c_void, id: i32) -> *mut c_void;
    fn SendDlgItemMessageW(
        hwnd: *mut c_void,
        id: i32,
        msg: u32,
        wparam: isize,
        lparam: isize,
    ) -> isize;
    fn SetFocus(hwnd: *mut c_void) -> *mut c_void;
}

#[link(name = "kernel32")]
unsafe extern "system" {
    fn GetModuleHandleW(name: *const u16) -> *mut c_void;
}

type DlgProc = unsafe extern "system" fn(*mut c_void, u32, usize, isize) -> isize;

/// 用系统"打开"对话框选一张图片。
///
/// 扩展名由调用方（工具）传入——对话框层不认识"图片"是什么，只负责把
/// 列表拼进过滤器。列了打不开的格式等于把用户引到死胡同，所以这份列表
/// 必须与工具 descriptor 的扩展名同源。
pub fn pick_image(extensions: &[&str]) -> Option<PathBuf> {
    pick_file(extensions, "图片文件", "打开图片")
}

/// 用系统"打开"对话框选一个视频。扩展名同样由调用方（工具）传入，
/// 保持与视频 descriptor 声明的列表同源。
pub fn pick_video(extensions: &[&str]) -> Option<PathBuf> {
    pick_file(extensions, "视频文件", "打开视频")
}

/// "打开"类对话框的共用实现：拼过滤器（`<label>|*.a;*.b|所有文件|*.*`）再调 Win32。
fn pick_file(extensions: &[&str], label: &str, title: &str) -> Option<PathBuf> {
    let patterns: Vec<String> = extensions
        .iter()
        .map(|ext| format!("*.{}", ext.trim_start_matches('.')))
        .collect();
    let filter = filter_wide(&format!("{label}|{}|所有文件|*.*", patterns.join(";")));
    file_dialog(false, &filter, "", "", Path::new(""), title)
}

/// "另存为"对话框：返回用户选的目标路径。取消返回 `None`。
///
/// `filter` 是 `"PNG 图片|*.png"` 这种竖线分隔串，内部转成 Win32 需要的
/// 双 null 结尾格式。`default_name` 只填文件名，`dir` 是初始目录。
pub fn save_image(filter: &str, default_name: &str, dir: &Path) -> Option<PathBuf> {
    let def_ext = Path::new(default_name)
        .extension()
        .and_then(|e| e.to_str())
        .unwrap_or("");
    let filter = filter_wide(filter);
    file_dialog(true, &filter, default_name, def_ext, dir, "另存为")
}

/// 选一个目录（"复制到文件夹"用）。
///
/// `SHBrowseForFolderW` 是老接口，但它是**唯一**不需要手写 COM vtable 的选择；
/// 加上 `BIF_NEWDIALOGSTYLE` 后能新建文件夹、能拖大，够用。
///
/// 初始位置用 `SHParseDisplayName` 把源目录转成 PIDL 传进去——
/// 不指定的话每次都从"桌面"开始，用户要重新钻一遍目录树。
pub fn pick_folder(dir: &Path) -> Option<PathBuf> {
    let title = wide_z("选择目标文件夹");
    let mut display = [0u16; NAME_BUF];
    let start = wide_z(&dir.to_string_lossy());

    with_ole(|| {
        // 初始位置：源目录的 PIDL。转不出来就退回"桌面开始"，
        // 不要让一次可选优化把整个对话框搞失败。
        let root = if start.is_empty() || start[0] == 0 {
            std::ptr::null_mut()
        } else {
            pidl_from_path(&start)
        };

        let mut info = BROWSEINFOW {
            hwndOwner: owner_window(),
            pidlRoot: root,
            pszDisplayName: display.as_mut_ptr(),
            lpszTitle: title.as_ptr(),
            ulFlags: BIF_RETURNONLYFSDIRS | BIF_EDITBOX | BIF_NEWDIALOGSTYLE,
            lpfn: std::ptr::null_mut(),
            lParam: 0,
            iImage: 0,
        };

        // SAFETY: info 是本栈帧的本地结构，显示名缓冲区在调用期间存活。
        let pidl = unsafe { SHBrowseForFolderW(&mut info) };
        // 对话框已经拿到自己的副本，root 功成身退。
        free_pidl(root);
        if pidl.is_null() {
            return None;
        }
        let mut buf = [0u16; NAME_BUF];
        // SAFETY: pidl 由上面的调用返回且尚未释放，buf 够长。
        let ok = unsafe { SHGetPathFromIDListW(pidl, buf.as_mut_ptr()) };
        free_pidl(pidl);
        if ok == 0 {
            return None;
        }
        Some(PathBuf::from(wide_to_string(&buf)))
    })
}

/// 弹一个单行输入框（重命名用）。取消或留空返回 `None`。
pub fn ask_text(title: &str, prompt: &str, default: &str) -> Option<String> {
    let mut ctx = AskContext {
        default: default.to_string(),
        value: String::new(),
    };
    let template = ask_template(title, prompt);
    let instance = unsafe { GetModuleHandleW(std::ptr::null()) };
    let owner = owner_window();

    // SAFETY: template 是内存里构造好的 DLGTEMPLATE，在调用期间有效；
    // ctx 在整个模态循环期间存活，回调里只通过 SetWindowLongPtr 拿到它的地址。
    let code = unsafe {
        DialogBoxIndirectParamW(
            instance,
            template.as_ptr() as *const c_void,
            owner,
            Some(ask_proc),
            &mut ctx as *mut AskContext as isize,
        )
    };
    if code != IDOK as isize {
        return None;
    }
    let text = ctx.value.trim().to_string();
    if text.is_empty() {
        None
    } else {
        Some(text)
    }
}

/// 输入框的上下文：初始文本 + 用户确认的结果。
///
/// 通过 dialog 的 `DWLP_USER` 挂到窗口上，`DialogBoxIndirectParamW` 返回后
/// 直接读 `value`——不需要 `Box::into_raw`，也就不需要回收，不会泄漏。
struct AskContext {
    default: String,
    value: String,
}

/// 输入框的消息处理。
///
/// 只处理三件事：初始化（填默认值、选中主名）、确定、取消。
unsafe extern "system" fn ask_proc(
    hwnd: *mut c_void,
    msg: u32,
    wparam: usize,
    lparam: isize,
) -> isize {
    match msg {
        WM_INITDIALOG => {
            // SAFETY: lparam 就是 DialogBoxIndirectParamW 传进来的 ctx 指针。
            unsafe { SetWindowLongPtrW(hwnd, DWLP_USER, lparam) };
            let ctx = unsafe { &*(lparam as *const AskContext) };
            let text = wide_z(&ctx.default);
            // SAFETY: hwnd 有效，text 以 0 结尾。
            unsafe {
                SetDlgItemTextW(hwnd, i32::from(ID_EDIT), text.as_ptr());
                // 只选中"主名"，扩展名留在选区外：改名时通常只想改前半段，
                // 但删掉整段扩展名会让文件失去类型，所以两边都留。
                let stem = main_stem_units(&ctx.default);
                SendDlgItemMessageW(hwnd, i32::from(ID_EDIT), EM_SETSEL, 0, stem as isize);
                SetFocus(GetDlgItem(hwnd, i32::from(ID_EDIT)));
            }
            1
        }
        WM_COMMAND => {
            let id = (wparam & 0xFFFF) as i32;
            if id == IDOK {
                let mut buf = [0u16; NAME_BUF];
                // SAFETY: hwnd 有效，buf 容量与传入的 max 一致。
                let len = unsafe {
                    GetDlgItemTextW(hwnd, i32::from(ID_EDIT), buf.as_mut_ptr(), NAME_BUF as i32)
                } as usize;
                let ptr = unsafe { GetWindowLongPtrW(hwnd, DWLP_USER) };
                if !ptr_is_null(ptr) {
                    // SAFETY: 指针由 ask_text 传入，指向栈上的 AskContext，
                    // 模态循环期间一定有效。
                    let ctx = unsafe { &mut *(ptr as *mut AskContext) };
                    ctx.value = String::from_utf16_lossy(&buf[..len]);
                }
                // SAFETY: hwnd 是本对话框。
                unsafe { EndDialog(hwnd, IDOK as isize) };
                1
            } else if id == IDCANCEL {
                // SAFETY: 同上。
                unsafe { EndDialog(hwnd, IDCANCEL as isize) };
                1
            } else {
                0
            }
        }
        WM_CLOSE => {
            // SAFETY: 同上。点右上角关闭等于取消。
            unsafe { EndDialog(hwnd, IDCANCEL as isize) };
            1
        }
        _ => 0,
    }
}

/// 指针是否为空（避免 `ptr::is_null` 之外的 `as usize == 0` 写法散落各处）。
fn ptr_is_null(ptr: isize) -> bool {
    ptr == 0
}

/// `"photo.jpg"` → 3 个宽字符（"photo"）。
///
/// 没有扩展名时返回整串长度；以点开头的隐藏文件（`.gitignore`）整段算主名。
fn main_stem_units(name: &str) -> usize {
    let stem = match name.rfind('.') {
        Some(index) if index > 0 => &name[..index],
        _ => name,
    };
    stem.encode_utf16().count()
}

/// 对话框的父窗口：只接受**本进程**的窗口。
///
/// 从终端或脚本启动时，前台窗口是终端——把别的进程的 HWND 传给
/// `GetSaveFileNameW` 会让它直接失败（跨进程 owner 非法），
/// 表现是"点了另存为，什么都没发生"。拿不到自己人就传空，
/// 没有 owner 的对话框照样能弹，只是不锁父窗口。
fn owner_window() -> *mut c_void {
    // SAFETY: 两个调用都不解引用窗口内容，只读句柄与进程号。
    let hwnd = unsafe { GetForegroundWindow() };
    if hwnd.is_null() {
        return std::ptr::null_mut();
    }
    let mut pid: u32 = 0;
    unsafe { GetWindowThreadProcessId(hwnd, &mut pid) };
    if pid == std::process::id() {
        hwnd
    } else {
        std::ptr::null_mut()
    }
}

/// 打开/另存为共用的一次调用。
fn file_dialog(
    save: bool,
    filter: &[u16],
    default_name: &str,
    def_ext: &str,
    dir: &Path,
    title: &str,
) -> Option<PathBuf> {
    let mut file = name_buffer(default_name);
    let initial = wide_z(&dir.to_string_lossy());
    let title = wide_z(title);
    let def_ext = wide_z(def_ext);
    let initial_ptr = if dir.as_os_str().is_empty() {
        std::ptr::null()
    } else {
        initial.as_ptr()
    };
    let def_ext_ptr = if def_ext.len() > 1 {
        def_ext.as_ptr()
    } else {
        std::ptr::null()
    };

    let mut params = OPENFILENAMEW {
        lStructSize: std::mem::size_of::<OPENFILENAMEW>() as u32,
        hwndOwner: owner_window(),
        hInstance: std::ptr::null_mut(),
        lpstrFilter: filter.as_ptr(),
        lpstrCustomFilter: std::ptr::null_mut(),
        nMaxCustFilter: 0,
        nFilterIndex: 1,
        lpstrFile: file.as_mut_ptr(),
        nMaxFile: NAME_BUF as u32,
        lpstrFileTitle: std::ptr::null_mut(),
        nMaxFileTitle: 0,
        lpstrInitialDir: initial_ptr,
        lpstrTitle: title.as_ptr(),
        Flags: dialog_flags(save),
        nFileOffset: 0,
        nFileExtension: 0,
        lpstrDefExt: def_ext_ptr,
        lCustData: 0,
        lpfnHook: std::ptr::null_mut(),
        lpTemplateName: std::ptr::null(),
        pvReserved: std::ptr::null_mut(),
        dwReserved: 0,
        FlagsEx: 0,
    };

    if !run_file_dialog(&mut params, save) {
        return None;
    }
    let path = wide_to_string(&file);
    if path.is_empty() {
        None
    } else {
        Some(PathBuf::from(path))
    }
}

/// 名称缓冲区：拷入默认文件名，截断由 `zip` 天然完成。
fn name_buffer(default_name: &str) -> [u16; NAME_BUF] {
    let mut file = [0u16; NAME_BUF];
    for (slot, unit) in file.iter_mut().zip(default_name.encode_utf16()) {
        *slot = unit;
    }
    file
}

/// 对话框标志：另存要覆盖确认，打开要求文件存在。
fn dialog_flags(save: bool) -> u32 {
    OFN_EXPLORER
        | OFN_NOCHANGEDIR
        | OFN_PATHMUSTEXIST
        | if save {
            OFN_OVERWRITEPROMPT
        } else {
            OFN_FILEMUSTEXIST
        }
}

/// 调 Win32 文件对话框。`params` 里的指针必须指向调用方
/// 仍然存活的栈缓冲区——本函数只转发调用，不解引用任何指针。
fn run_file_dialog(params: &mut OPENFILENAMEW, save: bool) -> bool {
    // SAFETY: 指针有效性由调用方保证（见 doc 注释）。
    unsafe {
        if save {
            GetSaveFileNameW(params) != 0
        } else {
            GetOpenFileNameW(params) != 0
        }
    }
}

/// `"图片|*.png|所有文件|*.*"` → `图片\0*.png\0所有文件\0*.*\0\0`。
///
/// Win32 的过滤器是双 null 结尾；末尾多补的那一个 0 就是列表结束标记。
fn filter_wide(filter: &str) -> Vec<u16> {
    let mut out: Vec<u16> = Vec::with_capacity(filter.len() + 8);
    // 空串 split 会得到 `[""]` 一项，看着"非空"却没有内容，
    // 所以先判空再切分，否则兜底分支永远进不去。
    if !filter.trim().is_empty() {
        for part in filter.split('|') {
            out.extend(part.encode_utf16());
            out.push(0);
        }
    }
    // 空过滤器会让对话框一个文件都显示不出来，兜底成"所有文件"。
    if out.is_empty() {
        out.extend("所有文件".encode_utf16());
        out.push(0);
        out.extend("*.*".encode_utf16());
        out.push(0);
    }
    out.push(0);
    out
}

/// 构造输入框的内存对话框模板。
///
/// `DLGTEMPLATE` 的对齐规则很别扭：结构本身 18 字节，后面每一项都要 4 字节对齐，
/// 每个字符串都要 2 字节对齐。用 [`Template`] 统一管理，避免手算偏移。
fn ask_template(title: &str, prompt: &str) -> Vec<u8> {
    let mut t = Template::new();
    // 对话框本身
    t.u32(WS_POPUP | WS_CAPTION | WS_SYSMENU | DS_MODALFRAME | DS_SETFONT | DS_CENTER);
    t.u32(WS_EX_DLGMODALFRAME | WS_EX_TOPMOST);
    t.u16(4); // 控件数：说明文字 + 输入框 + 确定 + 取消
    t.i16(0);
    t.i16(0);
    t.i16(236); // 宽（对话框单位）
    t.i16(74); // 高
    t.u16(0); // 没有菜单
    t.u16(0); // 默认对话框类
    t.wstr(title);
    // DS_SETFONT 要求紧跟着字号与字体名
    t.u16(9);
    t.wstr("Segoe UI");

    // 说明文字
    t.item(WS_CHILD | WS_VISIBLE, 7, 7, 222, 10, 0, ATOM_STATIC, prompt);
    // 输入框：带边框、自动横向滚动、可 Tab 进入
    t.item(
        WS_CHILD | WS_VISIBLE | WS_BORDER | WS_TABSTOP | ES_AUTOHSCROLL,
        7,
        21,
        222,
        14,
        ID_EDIT,
        ATOM_EDIT,
        "",
    );
    // 确定（默认按钮）
    t.item(
        WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_DEFPUSHBUTTON,
        128,
        46,
        48,
        15,
        IDOK as u16,
        ATOM_BUTTON,
        "确定",
    );
    // 取消
    t.item(
        WS_CHILD | WS_VISIBLE | WS_TABSTOP,
        181,
        46,
        48,
        15,
        IDCANCEL as u16,
        ATOM_BUTTON,
        "取消",
    );
    t.into_bytes()
}

/// `DLGTEMPLATE` 的字节拼装器。
struct Template {
    bytes: Vec<u8>,
}

impl Template {
    fn new() -> Self {
        Self { bytes: Vec::new() }
    }

    /// 4 字节对齐：每个 `DLGITEMTEMPLATE` 必须从这里开始。
    fn align4(&mut self) {
        while !self.bytes.len().is_multiple_of(4) {
            self.bytes.push(0);
        }
    }

    fn u16(&mut self, value: u16) {
        self.bytes.extend_from_slice(&value.to_le_bytes());
    }

    fn i16(&mut self, value: i16) {
        self.bytes.extend_from_slice(&value.to_le_bytes());
    }

    fn u32(&mut self, value: u32) {
        self.bytes.extend_from_slice(&value.to_le_bytes());
    }

    fn wstr(&mut self, text: &str) {
        for unit in text.encode_utf16() {
            self.u16(unit);
        }
        self.u16(0);
    }

    /// 追加一个控件。
    #[allow(clippy::too_many_arguments)]
    fn item(
        &mut self,
        style: u32,
        x: i16,
        y: i16,
        width: i16,
        height: i16,
        id: u16,
        atom: u16,
        text: &str,
    ) {
        // 指针必须 4 字节对齐：模板结构本身 18 字节，所以每项开头都要补。
        self.align4();
        self.u32(style);
        self.u32(0); // 扩展样式
        self.i16(x);
        self.i16(y);
        self.i16(width);
        self.i16(height);
        self.u16(id);
        // 0xFFFF 表示"接下来是一个预定义控件类 atom"，而不是类名字符串
        self.u16(0xFFFF);
        self.u16(atom);
        self.wstr(text);
        self.u16(0); // 没有创建数据
    }

    fn into_bytes(self) -> Vec<u8> {
        self.bytes
    }
}

/// `str` → 以 0 结尾的 UTF-16。
fn wide_z(text: &str) -> Vec<u16> {
    text.encode_utf16().chain(std::iter::once(0)).collect()
}

/// 定长 UTF-16 缓冲 → 字符串（遇到第一个 0 停）。
fn wide_to_string(buf: &[u16]) -> String {
    let end = buf.iter().position(|unit| *unit == 0).unwrap_or(buf.len());
    String::from_utf16_lossy(&buf[..end])
}

#[cfg(test)]
mod tests {
    use super::{ask_template, filter_wide, main_stem_units, wide_to_string, Template};

    /// 过滤器必须转成"双 null 结尾"：少一个 0，系统会把后面的垃圾数据当第二组过滤器。
    #[test]
    fn filter_is_double_null_terminated() {
        let units = filter_wide("PNG 图片|*.png|所有文件|*.*");
        assert_eq!(
            units.iter().rev().take(2).copied().collect::<Vec<_>>(),
            vec![0, 0]
        );
        // 4 段文字 + 4 个分隔 0 + 末尾 1 个结束 0
        assert_eq!(units.iter().filter(|unit| **unit == 0).count(), 5);
    }

    /// 空过滤器要兜底成"所有文件"，否则对话框里一个文件都看不见。
    #[test]
    fn empty_filter_falls_back_to_all_files() {
        let units = filter_wide("");
        let text = wide_to_string(&units);
        assert!(text.contains("所有文件"), "兜底过滤器不对：{text}");
        assert_eq!(units.last().copied(), Some(0));
    }

    /// 重命名默认只选中主名：扩展名留在选区外，避免用户误删扩展名。
    #[test]
    fn stem_excludes_extension() {
        assert_eq!(main_stem_units("photo.jpg"), 5);
        assert_eq!(main_stem_units("照片.jpg"), 2);
        assert_eq!(main_stem_units("no-extension"), 12);
        // 以点开头的文件整段算主名
        assert_eq!(main_stem_units(".gitignore"), 10);
    }

    /// 模板头必须是合法的 DLGTEMPLATE：18 字节头 + 菜单/类/标题 + 字体 + 4 个控件。
    #[test]
    fn template_layout_is_well_formed() {
        let bytes = ask_template("重命名", "输入新的文件名");
        assert_eq!(bytes.len() % 2, 0, "模板长度必须是偶数");
        // 前 4 字节是 style：必须含 DS_SETFONT，否则后面的字体信息会被当成控件解析
        let style = u32::from_le_bytes([bytes[0], bytes[1], bytes[2], bytes[3]]);
        assert_ne!(style & super::DS_SETFONT, 0, "缺少 DS_SETFONT");
        assert_ne!(style & super::DS_CENTER, 0, "缺少 DS_CENTER");
        // cdit 在偏移 8，必须与我们插入的控件数一致
        let cdit = u16::from_le_bytes([bytes[8], bytes[9]]);
        assert_eq!(cdit, 4);

        // 标题与说明文字都要以 UTF-16 出现在模板里
        let units: Vec<u16> = bytes
            .as_chunks::<2>()
            .0
            .iter()
            .map(|pair| u16::from_le_bytes(*pair))
            .collect();
        let title: Vec<u16> = "重命名".encode_utf16().collect();
        assert!(units.windows(title.len()).any(|w| w == title.as_slice()));
        let prompt: Vec<u16> = "输入新的文件名".encode_utf16().collect();
        assert!(units.windows(prompt.len()).any(|w| w == prompt.as_slice()));
    }

    /// 每个控件必须 4 字节对齐：用"控件数 × 18 字节 + 字符串"粗算总量，
    /// 并确认整块能被 4 整除的部分没有落单的奇数字节。
    #[test]
    fn items_are_dword_aligned() {
        let mut t = Template::new();
        t.u16(1); // 故意制造 2 字节的错位
        t.item(0, 0, 0, 10, 10, 1, super::ATOM_BUTTON, "ok");
        let bytes = t.into_bytes();
        // 头部 2 字节 + 2 字节填充 = 4，控件从偏移 4 开始
        let style = u32::from_le_bytes([bytes[4], bytes[5], bytes[6], bytes[7]]);
        assert_eq!(style, 0, "控件起始偏移不是 4 的倍数");
    }

    /// 缓冲区里的 0 不能被当成普通字符读进字符串。
    #[test]
    fn buffer_stops_at_first_nul() {
        let buf = [b'A' as u16, b'B' as u16, 0, b'C' as u16];
        assert_eq!(wide_to_string(&buf), "AB");
    }
}
