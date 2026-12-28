//! VLite — 图形化工具底座
//!
//! 启动方式：
//!   vlite.exe                  打开主窗口（仪表盘）
//!   vlite.exe <文件>           按扩展名用对应工具打开
//!   vlite.exe <ProgID> <文件>  用对应工具打开（文件关联入口，ProgID 由 descriptor 声明）
//!   vlite.exe --open <工具id> <文件>  指定工具打开

// 关键：设为 Windows 图形子系统。默认是 Console 子系统，双击或通过文件关联打开时
// 会先弹一个黑色控制台窗口——这是不可接受的产品缺陷，不是外观问题。
#![windows_subsystem = "windows"]
// 宿主只做编排：窗口、页面、工具分发。系统级调用一律走 vlite-platform，
// 所以这里不允许出现 unsafe——它一旦出现，说明抽象层漏了东西。
#![forbid(unsafe_code)]

mod app;
mod assets;
mod shortcuts;
mod tool_registry;
mod tools;

use std::path::PathBuf;

use gpui_kit::*;

use app::MainWindow;
use vlite_platform::window::{center_in_work_area, clamp_into_work_area, monitor_under_cursor};

/// 启动早期的一次性清理。拆出来只是为了 `main` 别越过 R13 的 60 行。
fn boot_cleanup() {
    // 配置、日志跟着 exe 走（见 vlite_core::data_dir）。位置变了就把旧位置的
    // 设置补一份过来。必须赶在任何读配置的分支之前：`--uninstall` 要靠
    // config 里的 assoc_backup 才能还原用户原来的看图软件，读不到就再也还原不回去。
    vlite_core::migrate_legacy_data();
    // 上次关窗时保存被进程退出打断，会留下写了一半的 `config.json.*.tmp`。
    // 它们不会被任何读取路径用到，攒着只是垃圾，启动时顺手清掉。
    vlite_core::config::clean_stale_temp_files();
}

fn main() {
    // GUI 没有控制台：panic 必须留下痕迹，否则崩溃现场只剩"窗口没了"。
    std::panic::set_hook(Box::new(|info| {
        vlite_core::log::error(format!(
            "PANIC 线程={:?} {info}",
            std::thread::current().name()
        ));
    }));

    // 图形子系统程序没有自己的控制台。从终端（cmd/开发循环）启动时挂到父控制台，
    // `--status` 之类的命令行输出才有地方去；从资源管理器双击启动时这一步静默失败，
    // 也就不会弹出黑窗。
    vlite_platform::console::attach_parent_console();

    let args: Vec<String> = std::env::args().skip(1).collect();

    boot_cleanup();

    // 命令行模式：仅保留少量内部/排障命令，主流程全部走 UI
    if let Some(cmd) = args.first().map(|s| s.as_str()) {
        match cmd {
            "--help" | "-h" => {
                print_help();
                return;
            }
            "--version" | "-V" => {
                println!("{} {}", vlite_core::APP_NAME, vlite_core::APP_VERSION);
                return;
            }
            "--install" | "--uninstall" | "--status" | "--selftest-fta" => {
                cli_mode(cmd);
                return;
            }
            // 右键菜单那三个"交给了系统"的动作，失败时界面上只有"没反应"。
            // 单独跑一遍才能分清是路径问题、COM 套间问题还是系统拒绝。
            "--selftest-shell" => {
                selftest_shell(args.get(1).map(String::as_str));
                return;
            }
            _ => {}
        }
    }

    let request = parse_open_arg(&args);
    // 单实例只约束主窗口：带路径启动（任意工具）是多开设计的一部分，
    // 每个工具窗口一个进程，不拦。禁用工具的提示必须开窗才看得见，也不走单实例。
    if request.is_plain_launch() && !vlite_platform::single_instance::acquire_main() {
        vlite_core::log::info("已有主窗口在运行，本次启动只做前台激活");
        vlite_platform::single_instance::activate_main();
        return;
    }
    log_startup(&args);
    run_app(request);
}

/// 一次命令行启动解析出的打开请求。
#[derive(Debug, Default, PartialEq)]
struct OpenRequest {
    /// 要打开的文件（`None` = 只是启动 / 点名了未启用工具但没带文件）。
    path: Option<PathBuf>,
    /// 显式点名的已启用工具 id。
    tool: Option<&'static str>,
    /// 点名了一个当前构建未启用的已知工具：显示名，用于给出可见提示。
    disabled: Option<&'static str>,
}

impl OpenRequest {
    /// 裸启动（不打开文件、不点名工具、也不是禁用工具提示）：只有它受主窗口单实例约束。
    fn is_plain_launch(&self) -> bool {
        self.path.is_none() && self.tool.is_none() && self.disabled.is_none()
    }
}

/// 命令是否点名了某个已启用工具：按 descriptor 声明的 `prog_id` 与
/// `cli_aliases` 匹配（大小写不敏感），宿主不认识任何具体工具名。
fn named_tool_for(cmd: &str) -> Option<&'static str> {
    tool_registry::all_descriptors()
        .into_iter()
        .find(|d| {
            d.prog_id.eq_ignore_ascii_case(cmd)
                || d.cli_aliases
                    .iter()
                    .any(|alias| alias.eq_ignore_ascii_case(cmd))
        })
        .map(|d| d.id)
}

/// 解析文件关联调用。
///
/// - `ProgID` 与工具声明的 `cli_aliases`（如 `--play` / `--view`）**点名**了工具，
///   直接返回对应 id，不再看扩展名路由。
/// - 点名了一个已知但当前构建未启用的工具（旧文件关联）：记进 `disabled`，
///   由界面给出可见提示，而不是按扩展名乱路由或悄悄只开主窗口。
/// - 通用点名入口 `--open <工具id> <文件>` 同样走注册表。
/// - 裸路径只说"打开这个文件"，开哪个工具由扩展名路由（见 `tools::tool_for`）。
fn parse_open_arg(args: &[String]) -> OpenRequest {
    let mut request = OpenRequest::default();
    if args.len() >= 2 {
        let cmd = args[0].as_str();
        if let Some(id) = named_tool_for(cmd) {
            request.path = Some(PathBuf::from(&args[1]));
            request.tool = Some(id);
            return request;
        }
        if let Some(name) = tool_registry::known_tool_name(cmd) {
            request.path = Some(PathBuf::from(&args[1]));
            request.disabled = Some(name);
            return request;
        }
        if cmd == "--open" && args.len() >= 3 {
            if let Some(tool) = tool_registry::find(&args[1]) {
                request.path = Some(PathBuf::from(&args[2]));
                request.tool = Some(tool.id);
                return request;
            }
            if let Some(name) = tool_registry::known_tool_name(&args[1]) {
                request.path = Some(PathBuf::from(&args[2]));
                request.disabled = Some(name);
            }
            return request;
        }
    }
    if args.len() == 1 && looks_like_tool_path(&args[0]) {
        // 直接把文件拖到 exe / 快捷方式上也能打开
        request.path = Some(PathBuf::from(&args[0]));
    }
    request
}

/// 启动先落一行日志。
///
/// 没有这一行时，"日志还是旧的"有两种完全不同的解释：进程根本没起来 /
/// 起来的还是旧 exe。写清楚版本、构建类型、exe 路径和日志路径，
/// 一眼就能判断当前窗口到底由哪份产物开着。
/// 括号里那个"exe 同级 / 系统目录回退"也要写：数据目录可写性取决于 exe 放哪儿，
/// 用户报"配置怎么跑系统目录去了"时，看这一行就知道当时 exe 在哪。
fn log_startup(args: &[String]) {
    vlite_core::log::info(format!(
        "启动 {}（{}）exe={} 日志={}（{}）参数={:?}",
        vlite_core::APP_VERSION,
        if cfg!(debug_assertions) {
            "debug"
        } else {
            "release"
        },
        vlite_core::exe_path().display(),
        vlite_core::log::log_path().display(),
        if vlite_core::data_dir_is_portable() {
            "exe 同级"
        } else {
            "系统目录回退"
        },
        args
    ));
}

/// 起 GPUI 应用：注册资源、初始化主题，按请求决定开哪个窗口。
fn run_app(request: OpenRequest) {
    gpui_kit::application()
        // 图标是 SVG 资源，必须注册资源源，否则所有图标静默渲染为空白。
        // 只嵌入项目用到的图标 + 组件库默认图标，不再打进完整 Lucide 目录。
        .with_assets(assets::VLiteAssets)
        .run(move |cx| {
            gpui_kit::init(cx);

            // UI 线程的 COM 套间模型：`properties` / `print` 走的是**进程内**
            // shell 扩展，线程若是 MTA（hr=0x80010106），`ShellExecuteExW`
            // 会返回成功、对话框一个都不弹。这一行是排障的第一落点。
            vlite_core::log::info(format!(
                "UI 线程 COM 套间 hr={:#010x}",
                vlite_platform::apartment()
            ));

            // 配置只读一次：主题和主窗口都用它。
            // 读两次不只慢，还可能读到不一致的内容（中间配置被改过）。
            let mut config = vlite_core::config::Config::load();
            // 旧版工具字段（viewer_* / video_*）一次性迁进 tool_data 并写回：
            // 打开工具后各 crate 会各自重新 load，必须先让磁盘上的数据就位。
            if tools::migrate_legacy(&mut config)
                && let Err(e) = config.save()
            {
                vlite_core::log::error(format!("迁移旧版工具配置失败：{e}"));
            }
            vlite_ui::theme::apply(config.theme, cx);

            // 开发期：themes/override.json 存在时启用配色热重载（见 docs/DEV.md）
            vlite_ui::dev_theme::watch(cx);

            // 点名了未启用的工具（旧文件关联 / 旧快捷方式）：没有控制台可看，
            // 必须落到主窗口提示条里给一句人话，不能让用户只看到一个空白主界面。
            let disabled_note = request.disabled.map(|name| match &request.path {
                Some(path) => format!("「{name}」在当前版本未启用，无法打开 {}。", path.display()),
                None => format!("「{name}」在当前版本未启用。"),
            });
            if let Some(note) = disabled_note {
                open_main_window(cx, config, Some(note));
                return;
            }
            // 启动路径按扩展名路由：宿主只问"哪个工具能开"，不认识具体格式。
            // 显式点名的工具优先；找不到能开的工具时退回主窗口，不静默退出。
            match request.path {
                Some(path) => {
                    let route = request.tool.or_else(|| tools::tool_for(&path));
                    match route {
                        Some(id) if tool_registry::find(id).is_some() => {
                            tool_registry::open(id, Some(&path), cx);
                        }
                        _ => open_main_window(cx, config, None),
                    }
                }
                None => open_main_window(cx, config, None),
            }
        });
}

/// 主窗口固定尺寸。不可缩放——改这个值要同时确认页面在对应宽度下不溢出。
const MAIN_WINDOW: (f32, f32) = (1300., 700.);

/// **不要自己拼 `Bounds` 再塞进 `Windowed` 去恢复**：`window.bounds()` 的
/// origin.y 与外框顶部对齐、origin.x 与客户区左边对齐，两者坐标系不一致，
/// 直接往返会让窗口每次启动上移几像素。统一用 `WindowBounds` 原样保存/恢复。
///
/// 窗口参数不在宿主里拼：标题栏开关、焦点、显示模式由 `vlite_ui::window::options`
/// 统一给出，宿主只算几何。
///
/// 下面这个函数给出主窗口的初始 bounds + 该开在哪块显示器上。
///
/// 三件事，缺一不可：
/// 1. 没保存过位置 → 在**光标所在显示器**上居中（不能默认 (0,0)，那会贴在屏幕左上角，
///    看起来像拉满）
/// 2. 保存过 → 先用它，但必须经过第 3 步
/// 3. **夹进那块显示器的工作区**：换分辨率、拔掉副屏、DPI 变化都会让旧坐标落到屏幕外，
///    窗口开在看不见的地方，用户会以为程序没起来
///
/// 位置与工作区都按**这块屏**算，不再一律用主屏：窗口在副屏上关掉，
/// 下次启动该回到副屏，而不是被夹回主屏。
fn main_window_bounds(
    config: &vlite_core::config::Config,
    app: &App,
) -> (WindowBounds, Option<DisplayId>) {
    let (w, h) = MAIN_WINDOW;
    // 位置优先跟"上次停在哪块屏"，没有记忆才跟光标。两块屏都问不到时退回主屏。
    let monitor = config
        .window_pos
        .and_then(vlite_platform::window::monitor_at_point)
        .unwrap_or_else(monitor_under_cursor);
    let area = monitor.work_logical();

    let (x, y) = match config.window_pos {
        Some(pos) => pos,
        None => center_in_work_area(area, w, h),
    };

    // 夹进工作区。窗口比工作区还大时贴左上角（尺寸是设计定死的，不缩）
    let (x, y) = clamp_into_work_area(x, y, w, h, area);

    (
        WindowBounds::Windowed(Bounds {
            origin: point(px(x), px(y)),
            size: size(px(w), px(h)),
        }),
        // 告诉 gpui 是哪块屏。不给的话它一律按主屏建窗，坐标算得再对也会被丢弃
        // （见 `vlite_ui::display` 的模块说明）。
        vlite_ui::display::display_for(app, monitor.bounds_logical()),
    )
}

/// 首次启动就把"注册 + 接管图片关联"做完，用户不该为此再点任何东西。
///
/// 只做一次（`associations_claimed`）：用户事后把默认程序改回别的软件是明确意愿，
/// 每次启动都抢回来就成了流氓软件。
///
/// 返回给用户看的一句话结论。
fn first_run_setup(config: &mut vlite_core::config::Config) -> Option<String> {
    // 用"是否已注册过"而不是只看配置标志：config.json 一旦损坏会被重置成默认值，
    // 只信标志就会再抢一次默认程序，把用户明确改回的设置覆盖掉。
    // 注册清单（installed.json）是独立文件，能作为第二道判据。
    let already_registered = !vlite_platform::registry::installed_tools().is_empty();
    if config.associations_claimed || already_registered {
        if !config.associations_claimed {
            // 修回标志，避免每次启动都走这条分支
            config.associations_claimed = true;
            vlite_core::config::save_detached(config.clone());
        }
        return None;
    }

    if let Err(e) = vlite_platform::registry::install(&tools::builtin_registrations()) {
        // 注册失败不写标记，下次启动再试
        vlite_core::log::error(format!("文件关联注册失败：{e}"));
        return Some(format!("注册文件关联失败：{e}"));
    }
    config.associations_claimed = true;
    if let Err(e) = config.save() {
        vlite_core::log::error(format!("保存配置失败：{e}"));
    }

    if !config.aggressive_default {
        return Some("已注册文件关联。默认程序需要在系统设置里确认一次。".to_string());
    }

    let (taken, total) = claim_all_claimable(config);
    vlite_core::log::info(format!("首次启动自动接管 {taken}/{total} 个文件类型"));

    Some(if taken == total {
        format!("已接管 {total} 个文件类型，双击图片或视频即可用 VLite 打开。")
    } else {
        format!("已接管 {taken}/{total} 个文件类型，其余可在集成页手动确认。")
    })
}

/// 首次启动接管全部可接管扩展名，并把原默认程序记进备份表。
///
/// 返回 `(已接管数, 总数)`。备份表是"还原"的唯一依据，这里同步落盘。
fn claim_all_claimable(config: &mut vlite_core::config::Config) -> (usize, usize) {
    let claimable = tools::claimable();
    let total = claimable.len();
    let mut taken = 0;
    for (ext, prog_id) in claimable {
        // 用 take_over 而不是 set_default：要拿到被顶掉的原 ProgID 记进备份表，
        // 否则用户以后在集成页点「还原」时没有依据，只能自己去系统设置里改回来。
        match vlite_platform::fta::take_over(&ext, &prog_id) {
            Ok(previous) => {
                if let Some(prev) = previous {
                    config.assoc_backup.insert(ext.clone(), prev);
                }
                let ok = vlite_platform::fta::resolved_exe(&ext)
                    .map(|exe| exe.to_lowercase().contains("vlite"))
                    .unwrap_or(false);
                if ok {
                    taken += 1;
                } else {
                    vlite_core::log::warn(format!("未能接管 {ext}"));
                }
            }
            Err(e) => vlite_core::log::warn(format!("未能接管 {ext}：{e}")),
        }
    }
    // 备份表是"还原"的唯一依据，必须落盘（启动阶段还没开窗，直接同步写）
    if let Err(e) = config.save() {
        vlite_core::log::error(format!("保存配置失败：{e}"));
    }
    (taken, total)
}

fn open_main_window(
    cx: &mut App,
    mut config: vlite_core::config::Config,
    extra_notice: Option<String>,
) {
    // 恢复上次的位置，重启后视觉上无缝
    let notice = match (first_run_setup(&mut config), extra_notice) {
        (Some(first), Some(extra)) => Some(format!("{first} {extra}")),
        (first, extra) => first.or(extra),
    };
    let (bounds, display) = main_window_bounds(&config, cx);
    // 主窗口固定尺寸、不可缩放，因此没有最小尺寸一说
    let opts = vlite_ui::window::options("VLite", bounds, false, display, None);
    // gpui-kit 1.0 的 open_window 返回 Task：丢掉它就会取消开窗请求。
    // 主窗口建不起来时必须退出，否则会静默留一个没有任何窗口的进程。
    let opened = gpui_kit::open_window(opts, cx, move |_, cx| {
        cx.new(move |_| MainWindow::new(notice.clone(), config))
    });
    cx.spawn(async move |cx| {
        if let Err(e) = opened.await {
            vlite_core::log::error(format!("无法创建主窗口：{e}"));
            eprintln!("无法创建主窗口: {e}");
            cx.update(|cx| cx.quit());
        }
    })
    .detach();
}

/// 单参数是否是某个已实现工具能直接打开的文件（存在且扩展名受支持）。
fn looks_like_tool_path(arg: &str) -> bool {
    let path = std::path::Path::new(arg);
    path.exists() && tools::openable(path)
}

/// 命令行用法。GUI 程序也要能解释自己怎么用。
///
/// 工具相关的命令行入口从 descriptor 生成（ProgID 与 `cli_aliases`），
/// 新增工具不用再改这里。
fn print_help() {
    let mut tool_lines = String::new();
    for d in tool_registry::all_descriptors() {
        tool_lines.push_str(&format!(
            "  vlite.exe {:<16} <文件>  用{}打开（文件关联入口）\n",
            d.prog_id, d.name
        ));
        for alias in d.cli_aliases {
            tool_lines.push_str(&format!(
                "  vlite.exe {:<16} <文件>  用{}打开\n",
                alias, d.name
            ));
        }
    }
    println!(
        "{name} {ver} — 轻量、可扩展的 Windows 工具底座\n\
\n\
用法:\n\
  vlite.exe                        打开主窗口\n\
  vlite.exe <文件路径>             按扩展名用对应工具打开\n\
  vlite.exe --open <工具id> <文件>  指定工具打开\n\
{tool_lines}\
\n\
内部/排障命令:\n\
  --status        列出每个扩展名的当前默认 ProgID\n\
  --install       注册文件关联（写 HKCU，无需管理员）\n\
  --uninstall     移除注册（含还原被接管的默认程序）\n\
  --selftest-fta  用临时扩展名验证 UserChoice 写入算法\n\
  --selftest-shell <图片>  单独跑一遍打印 / 属性 / 壁纸，打印真实返回值\n\
  --version, -V   显示版本\n\
  --help, -h      显示本帮助",
        name = vlite_core::APP_NAME,
        ver = vlite_core::APP_VERSION
    );
}

/// 排障命令：把"打印 / 文件属性 / 设为壁纸"三个系统动作单独跑一遍。
///
/// 这三个动作在右键菜单里失败时只表现为"点了没反应"：属性对话框不弹、
/// 打印窗口不出现、桌面不变。分不清是路径、COM 套间还是系统拒绝。
/// 这条命令不建窗口，直接把 `vlite-platform` 的真实返回值打到控制台，
/// 同时（`shell.rs` 里）写进 `<数据目录>\vlite.log`。
fn selftest_shell(target: Option<&str>) {
    let Some(target) = target else {
        eprintln!("用法：vlite.exe --selftest-shell <图片路径>");
        return;
    };
    let path = PathBuf::from(target);
    println!("目标：{}（存在={}）", path.display(), path.exists());
    println!("绝对路径：{}", std::path::absolute(&path).is_ok());
    println!(
        "文件属性 -> {}",
        vlite_platform::shell::show_properties(&path)
    );
    println!("打印     -> {}", vlite_platform::shell::print(&path));
    println!(
        "设为壁纸 -> {}",
        vlite_platform::shell::set_wallpaper(&path)
    );
}

fn cli_mode(cmd: &str) {
    use vlite_platform::registry;
    match cmd {
        "--install" => match registry::install(&tools::builtin_registrations()) {
            Ok(()) => println!("已注册文件关联"),
            Err(e) => eprintln!("注册失败: {e}"),
        },
        "--uninstall" => match registry::uninstall() {
            Ok(()) => println!("已移除注册"),
            Err(e) => eprintln!("移除失败: {e}"),
        },
        "--status" => {
            for (ext, prog) in registry::status() {
                println!("{ext:<10} {prog}");
            }
        }
        // 用临时扩展名验证 UserChoice 写入算法在当前系统上是否有效。
        // 不碰用户真实的扩展名，见 vlite_platform::fta 模块文档。
        "--selftest-fta" => match vlite_platform::fta::selftest() {
            Ok(exe) => println!("UserChoice 自测通过：.vlitetest 由 {exe} 打开"),
            Err(e) => eprintln!("UserChoice 自测未通过：{e}"),
        },
        _ => {}
    }
}

#[cfg(test)]
mod tests {
    use super::{OpenRequest, parse_open_arg};
    use std::path::Path;

    fn args(items: &[&str]) -> Vec<String> {
        items.iter().map(|s| s.to_string()).collect()
    }

    /// 每个已启用工具的 ProgID 与别名都能点名打开它（宿主不认识具体工具）。
    #[test]
    fn progid_and_alias_name_enabled_tool() {
        for d in crate::tool_registry::all_descriptors() {
            let request = parse_open_arg(&args(&[d.prog_id, "C:/x.bin"]));
            assert_eq!(
                request.path.as_deref(),
                Some(Path::new("C:/x.bin")),
                "{}",
                d.prog_id
            );
            assert_eq!(request.tool, Some(d.id), "{}", d.prog_id);
            assert!(request.disabled.is_none());
            for alias in d.cli_aliases {
                let request = parse_open_arg(&args(&[alias, "C:/x.bin"]));
                assert_eq!(
                    request.path.as_deref(),
                    Some(Path::new("C:/x.bin")),
                    "{alias}"
                );
                assert_eq!(request.tool, Some(d.id), "{alias}");
            }
        }
    }

    /// 通用点名入口 `--open <工具id> <文件>` 同样走注册表。
    #[test]
    fn open_flag_names_tool_by_id() {
        for d in crate::tool_registry::all_descriptors() {
            let request = parse_open_arg(&args(&["--open", d.id, "C:/x.bin"]));
            assert_eq!(request.path.as_deref(), Some(Path::new("C:/x.bin")));
            assert_eq!(request.tool, Some(d.id));
        }
        // 未注册的工具 id 不吞参数，也不打开
        let request = parse_open_arg(&args(&["--open", "nope", "C:/x.bin"]));
        assert!(request.path.is_none() && request.tool.is_none());
        assert!(request.disabled.is_none());
    }

    /// 视频子命令**点名**工具：即使扩展名不在路由表里也能直接打开播放器。
    #[cfg(feature = "tool-video")]
    #[test]
    fn video_subcommands_name_the_tool_explicitly() {
        for cmd in ["--play", "play", "VLite.Video"] {
            let request = parse_open_arg(&args(&[cmd, "C:/clip.mp4"]));
            assert_eq!(
                request.path.as_deref(),
                Some(Path::new("C:/clip.mp4")),
                "{cmd}"
            );
            assert_eq!(request.tool, Some("video"), "{cmd}");
        }
    }

    /// 图片子命令同样点名查看器（ProgID 与 `--view` / `view` 别名）。
    #[cfg(feature = "tool-viewer")]
    #[test]
    fn image_subcommands_name_the_viewer() {
        for cmd in ["--view", "view", "VLite.Image"] {
            let request = parse_open_arg(&args(&[cmd, "C:/a.png"]));
            assert_eq!(
                request.path.as_deref(),
                Some(Path::new("C:/a.png")),
                "{cmd}"
            );
            assert_eq!(request.tool, Some("images"), "{cmd}");
        }
    }

    /// 点名了当前构建未启用的已知工具：解析成 `disabled` 提示，而不是裸启动。
    #[test]
    fn disabled_known_tool_is_reported() {
        #[cfg(not(feature = "tool-video"))]
        {
            let request = parse_open_arg(&args(&["VLite.Video", "C:/clip.mp4"]));
            assert_eq!(request.disabled, Some("视频播放器"));
            assert_eq!(request.path.as_deref(), Some(Path::new("C:/clip.mp4")));
            assert!(request.tool.is_none());
            assert!(!request.is_plain_launch());
            // `--open video` 同样识别为禁用工具
            let request = parse_open_arg(&args(&["--open", "video", "C:/clip.mp4"]));
            assert_eq!(request.disabled, Some("视频播放器"));
        }
        #[cfg(feature = "tool-video")]
        {
            let request = parse_open_arg(&args(&["VLite.Video", "C:/clip.mp4"]));
            assert_eq!(request.tool, Some("video"));
            assert!(request.disabled.is_none());
        }
        #[cfg(not(feature = "tool-viewer"))]
        {
            let request = parse_open_arg(&args(&["VLite.Image", "C:/a.png"]));
            assert_eq!(request.disabled, Some("图片查看器"));
        }
    }

    /// 认不出的第一个参数不是打开请求；多余参数不影响取第二项。
    #[test]
    fn unknown_first_arg_is_not_an_open_request() {
        let request = parse_open_arg(&args(&["--status"]));
        assert!(request.is_plain_launch());
        assert_eq!(request, OpenRequest::default());

        let request = parse_open_arg(&args(&["--view", "x.png", "extra"]));
        #[cfg(feature = "tool-viewer")]
        {
            assert_eq!(request.path.as_deref(), Some(Path::new("x.png")));
            assert_eq!(request.tool, Some("images"));
        }
        #[cfg(not(feature = "tool-viewer"))]
        assert_eq!(request.disabled, Some("图片查看器"));

        assert_eq!(parse_open_arg(&[]), OpenRequest::default());
    }
}
