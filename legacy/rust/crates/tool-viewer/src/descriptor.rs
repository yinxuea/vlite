//! 图片查看器的编译期注册表入口。
//!
//! 窗口组装（几何、级联、标题栏、最近文件）都归工具自己，宿主只负责按 id 分发。
//! 这样宿主不再认识 `Viewer`，删掉本 crate 后仍能编译。

use std::path::{Path, PathBuf};

use gpui_kit::*;

use vlite_core::config::Config;
use vlite_tool_api::{
    ToolDescriptor, ToolIcon, ToolPage, ToolReset, ToolSetting, ToolSettingControl,
};

use crate::prefs;

/// 连图片尺寸都读不到时的兜底窗口尺寸（TIFF / 数据损坏）。
const VIEWER_SIZE_FALLBACK: (f32, f32) = (900., 650.);
/// 多开时每个窗口的错位，刚好露出标题栏即可。
const CASCADE: f32 = 24.;

/// 查看器默认窗口尺寸的展示文案。
fn viewer_size_text(config: &Config) -> String {
    match prefs::get(config).size {
        Some((w, h)) => format!("{w:.0} × {h:.0}"),
        None => "按图片比例自动".to_string(),
    }
}

/// 清掉记住的窗口尺寸，下次开窗重新按图片比例算。
fn reset_viewer_size(config: &mut Config) {
    prefs::update(config, |p| p.size = None);
}

/// 查看器自己声明的设置项：宿主按这张表渲染设置页并写回 `Config`。
const SETTINGS: &[ToolSetting] = &[
    ToolSetting {
        key: "default-fit-toggle",
        label: "默认适应窗口大小",
        note: "新打开的图先按窗口显示，而不是 1:1。",
        control: ToolSettingControl::Toggle {
            get: |c| prefs::get(c).fit,
            set: |c, v| prefs::update(c, |p| p.fit = v),
        },
    },
    ToolSetting {
        key: "viewer-strip-toggle",
        label: "显示缩略图条",
        note: "关掉后画布立刻变高；已开窗口重新获得焦点后同步。",
        control: ToolSettingControl::Toggle {
            get: |c| prefs::get(c).strip,
            set: |c, v| prefs::update(c, |p| p.strip = v),
        },
    },
    ToolSetting {
        key: "viewer-strip-height",
        label: "缩略图条高度",
        note: "拖动缩略图条上边缘也会写回同一项。",
        control: ToolSettingControl::Number {
            min: crate::viewer::STRIP_HEIGHT_MIN,
            max: crate::viewer::STRIP_HEIGHT_MAX,
            step: 8.0,
            unit: "px",
            get: |c| prefs::get(c).strip_height,
            set: |c, v| prefs::update(c, |p| p.strip_height = v),
        },
    },
    ToolSetting {
        key: "viewer-pathbar-toggle",
        label: "显示完整地址",
        note: "在底栏左侧，点击可复制路径。",
        control: ToolSettingControl::Toggle {
            get: |c| prefs::get(c).pathbar,
            set: |c, v| prefs::update(c, |p| p.pathbar = v),
        },
    },
    ToolSetting {
        key: "viewer-wrap-toggle",
        label: "翻页循环",
        note: "关掉后翻到最后一张停住；幻灯片始终循环。",
        control: ToolSettingControl::Toggle {
            get: |c| prefs::get(c).wrap_nav,
            set: |c, v| prefs::update(c, |p| p.wrap_nav = v),
        },
    },
    ToolSetting {
        key: "viewer-wheel-toggle",
        label: "Ctrl + 滚轮缩放",
        note: "关掉后滚轮直接缩放、Ctrl + 滚轮翻页；已开窗口重新获得焦点后生效。",
        control: ToolSettingControl::Toggle {
            get: |c| prefs::get(c).ctrl_wheel_zoom,
            set: |c, v| prefs::update(c, |p| p.ctrl_wheel_zoom = v),
        },
    },
];

/// 查看器可重置的持久化状态。
const RESETS: &[ToolReset] = &[ToolReset {
    key: "viewer-size-reset",
    label: "默认窗口尺寸",
    value: viewer_size_text,
    reset: reset_viewer_size,
}];

/// 注册到宿主的元数据。扩展名不带前导点（由宿主统一加 `.`）。
///
/// `scope` / `shortcuts` 是**本工具自己声明的键盘契约**：宿主只按它渲染
/// 设置页，不参与解释。所以设置里列出的键就是 `keys.rs` 里真正匹配的键，
/// 不会出现"设置里写了、按了没反应"。
///
/// `icon` / `page` / `settings` / `resets` / `cli_aliases` 同样是自描述：
/// 宿主导航、入口页、设置分区与命令行路由全部从这里生成，宿主不认识
/// "图片查看器"这个具体工具。
pub fn descriptor() -> ToolDescriptor {
    ToolDescriptor {
        id: "images",
        name: "图片查看器",
        integration_name: "图片集成",
        description: "翻页 · 拖放 · 适应窗口",
        icon: ToolIcon::Image,
        page: ToolPage {
            subtitle: "在独立窗口中查看本地图片",
            intro: "在独立窗口中查看本地图片，支持翻页、缩放和拖放。",
            action_label: "打开图片…",
        },
        extensions: &crate::image::IMAGE_EXTS,
        prog_id: "VLite.Image",
        claimable: true,
        scope: crate::viewer::SCOPE,
        shortcut_note: "这一套只在查看器窗口里生效。改动会在查看器窗口重新获得焦点时应用；\
                        窗口的界面带与循环翻页开关也会随之同步。",
        shortcuts: crate::viewer::SHORTCUTS,
        settings: SETTINGS,
        resets: RESETS,
        cli_aliases: &["--view", "view"],
        migrate: prefs::migrate,
        open: open_image,
    }
}

/// `None` 时弹系统对话框选图；`Some(path)` 时直接打开。
///
/// 最近文件也在这里写：无论从命令行、工具卡片还是最近列表进来，
/// 只有一条路径，不会出现某处漏记导致 UI 与配置不同步。
pub fn open_image(path: Option<&Path>, app: &mut App) {
    let Some(path) = path
        .map(Path::to_path_buf)
        .or_else(|| vlite_platform::dialog::pick_image(&crate::image::IMAGE_EXTS))
    else {
        return;
    };

    let mut config = vlite_core::config::Config::load();
    config.add_recent(path.clone());
    vlite_core::config::save_detached(config.clone());

    let title = path
        .file_name()
        .map(|n| n.to_string_lossy().to_string())
        .unwrap_or_else(|| "图片查看器".to_string());
    let monitor = vlite_platform::window::monitor_under_cursor();
    let (x, y, vw, vh) = window_geometry(&config, &path, &monitor);

    // 查看器保持可缩放——看大图需要拖大。自绘标题栏与显示模式走共用构造，
    // 不再在这里重复一遍 `appears_transparent` / `focus` / `show`。
    let opts = vlite_ui::window::options(
        title,
        WindowBounds::Windowed(Bounds {
            origin: point(px(x), px(y)),
            size: size(px(vw), px(vh)),
        }),
        true,
        // 告诉 gpui 是哪块屏。不给的话它一律按主屏建窗，坐标算得再对也会被丢弃
        // （见 `vlite_ui::display` 的模块说明）。
        vlite_ui::display::display_for(app, monitor.bounds_logical()),
        // 查看器没有最小尺寸时能被拖到只剩标题栏，缩略图条与底栏会挤死画布
        Some(vlite_platform::window::MIN_WINDOW_SIZE),
    );

    let fit = prefs::get(&config).fit;
    let viewer_path: PathBuf = path;
    // gpui-kit 1.0 的 open_window 返回 Task：丢掉它就会取消开窗请求。
    open_window(opts, app, move |_, cx| {
        cx.new(|_| crate::Viewer::new(viewer_path.clone(), fit))
    })
    .detach_and_log_err(app);
}

/// 新窗口的位置与尺寸：记忆值优先（夹进工作区），其次按图片比例。
///
/// 位置按已开窗口数级联——全都写死成一个坐标会让第 2 个窗口完全盖住
/// 第 1 个，用户以为没打开。
///
/// 工作区取**这块屏**的，不是主屏：用户在副屏的资源管理器里双击图片，
/// 窗口就该开在副屏。老实现用 `SPI_GETWORKAREA`，它只返回主屏工作区，
/// 于是副屏上的图永远开回主屏；而且夹取会把记住的副屏坐标硬拉回主屏。
///
/// 哪块屏：**跟光标**。查看器是"打开一张图"这个动作的产物，用户在哪块屏上
/// 双击，就该在哪块屏上看到它。
///
/// 记住的位置只在**同一块屏**上才沿用。这一条是必须的：记忆里的坐标是
/// "上次在哪关的"，如果无条件优先，就会出现——上次在右屏关掉，之后一直在
/// 左屏双击图片，窗口还是往右屏开，看起来就像"多显示器根本没修"。
fn window_geometry(
    config: &vlite_core::config::Config,
    path: &Path,
    monitor: &vlite_platform::window::Monitor,
) -> (f32, f32, f32, f32) {
    let area = monitor.work_logical();
    let (vw, vh) = initial_size(config, path, area);
    let base = prefs::get(config)
        .pos
        .filter(|pos| monitor.contains(*pos))
        .unwrap_or_else(|| vlite_platform::window::center_in_work_area(area, vw, vh));
    let step = vlite_platform::window::viewer_opened();
    let offset = vlite_platform::window::cascade_offset(step, CASCADE);
    let (x, y) = vlite_platform::window::clamp_into_work_area(
        base.0 + offset,
        base.1 + offset,
        vw,
        vh,
        area,
    );
    (x, y, vw, vh)
}

/// 首次打开的窗口尺寸。
///
/// `area` 是**逻辑像素**的工作区（[`vlite_platform::window::Monitor::work_logical`]）。
///
/// 两条路径，顺序不能反：
/// - **有记忆** → 用户拖过就以用户为准，只做工作区夹取。每次按图片比例重算，
///   等于把用户调好的窗口又改回去。
/// - **没记忆** → 按图片宽高比算。不这么做的话，开一张 300×600 的竖图会得到
///   900×650 的横窗口，左右两大片空白。
fn initial_size(
    config: &vlite_core::config::Config,
    path: &Path,
    area: (f32, f32, f32, f32),
) -> (f32, f32) {
    use vlite_platform::window;
    match prefs::get(config).size {
        Some((w, h)) => window::clamp_size_into_work_area(w, h, area),
        None => match crate::image::display_size(path) {
            Some(source) => {
                window::fit_window_to_image(source, area, crate::viewer::chrome_height())
            }
            // 读不到尺寸（TIFF 等）：退回常规尺寸，仍然要夹进工作区
            None => window::clamp_size_into_work_area(
                VIEWER_SIZE_FALLBACK.0,
                VIEWER_SIZE_FALLBACK.1,
                area,
            ),
        },
    }
}

#[cfg(test)]
mod tests {
    use super::{descriptor, initial_size, VIEWER_SIZE_FALLBACK};
    use crate::prefs;
    use vlite_core::config::Config;
    use vlite_platform::window::{fit_window_to_image, MIN_WINDOW_SIZE};

    /// 无记忆时按图片比例算：竖图不会得到一条横着的窗口。
    #[test]
    fn fresh_open_uses_image_ratio() {
        let area = (0., 0., 1920., 1040.);
        let dir = std::env::temp_dir().join("vlite-viewer-ratio");
        let _ = std::fs::create_dir_all(&dir);
        // 合法 PNG 头：IHDR 宽 300、高 600，1 像素都不可解码也无所谓，
        // display_size 只读文件头。
        let mut png = vec![0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A];
        png.extend_from_slice(&[0, 0, 0, 13]);
        png.extend_from_slice(b"IHDR");
        png.extend_from_slice(&300u32.to_be_bytes());
        png.extend_from_slice(&600u32.to_be_bytes());
        let path = dir.join("tall.png");
        let _ = std::fs::write(&path, &png);

        let size = initial_size(&Config::default(), &path, area);
        let expected = fit_window_to_image((300, 600), area, crate::viewer::chrome_height());
        assert_eq!(size, expected);

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 有记忆时以用户拖出来的尺寸为准，只做工作区夹取——
    /// 每次打开都按图片比例重算会把用户调好的窗口改回去。
    #[test]
    fn remembered_size_wins() {
        let area = (0., 0., 1920., 1040.);
        let mut config = Config::default();
        prefs::update(&mut config, |p| p.size = Some((1100., 750.)));
        // 路径不存在也没关系：有记忆时不该去读图片尺寸
        let path = std::path::Path::new("C:/not-exist.png");
        assert_eq!(initial_size(&config, path, area), (1100., 750.));
    }

    /// 尺寸读不到（TIFF / 损坏）时退回兜底尺寸，并且仍夹进工作区。
    #[test]
    fn unreadable_size_falls_back() {
        let area = (0., 0., 1920., 1040.);
        let path = std::path::Path::new("C:/not-exist.tif");
        assert_eq!(
            initial_size(&Config::default(), path, area),
            VIEWER_SIZE_FALLBACK
        );

        // 工作区比兜底尺寸还小：收窄到工作区
        let small = (0., 0., 800., 600.);
        let (w, h) = initial_size(&Config::default(), path, small);
        assert!(w <= small.2 && h <= small.3, "未夹进工作区：{w}×{h}");
        assert!(w >= MIN_WINDOW_SIZE.0.min(small.2));
    }

    #[test]
    fn descriptor_has_stable_identity() {
        let d = descriptor();
        assert_eq!(d.id, "images");
        assert_eq!(d.prog_id, "VLite.Image");
        assert!(d.claimable);
        assert!(d.extensions.contains(&"png"));
        assert!(!d.extensions.iter().any(|e| e.starts_with('.')));
    }

    /// 键位契约要跟着 descriptor 一起交出去：设置页读的就是这两项。
    /// 少了任何一项，宿主那边的"查看器快捷键"就会变成一张空表。
    #[test]
    fn descriptor_declares_its_own_shortcut_scope() {
        let d = descriptor();
        assert_eq!(d.scope, crate::viewer::SCOPE);
        assert!(!d.scope.is_empty());
        assert!(d.shortcuts.iter().any(|s| s.action == "next"));
        assert!(d.shortcuts.iter().any(|s| s.action == "close"));
        // 声明了就必须有默认键位，否则设置页会显示一个空按键框
        assert!(d.shortcuts.iter().all(|s| !s.keys.is_empty()));
    }

    /// 自描述字段必须齐全：入口页文案、图标、设置项与重置项都由宿主直接使用。
    #[test]
    fn descriptor_self_describes_page_and_settings() {
        let d = descriptor();
        assert_eq!(d.icon, vlite_tool_api::ToolIcon::Image);
        assert!(!d.page.subtitle.is_empty());
        assert!(!d.page.intro.is_empty());
        assert!(d.page.action_label.ends_with('…'));
        assert_eq!(d.settings.len(), 6);
        assert!(!d.shortcut_note.is_empty());
        assert!(d.resets.iter().any(|r| r.key == "viewer-size-reset"));
    }

    /// 每个设置项都能从 Config 读出、写回，且读写的是同一项；
    /// 开关、数值两种类型都要走同一套契约。
    #[test]
    fn settings_read_and_write_the_same_config_field() {
        use vlite_tool_api::{ToolSettingControl, ToolSettingValue};

        let d = descriptor();
        let mut keys: Vec<&str> = d.settings.iter().map(|s| s.key).collect();
        keys.sort_unstable();
        keys.dedup();
        assert_eq!(keys.len(), d.settings.len(), "设置项 key 不能重复");
        for setting in d.settings {
            let mut config = Config::default();
            let before = setting.value(&config);
            let next = match setting.control {
                ToolSettingControl::Toggle { .. } => match before {
                    ToolSettingValue::Toggle(v) => ToolSettingValue::Toggle(!v),
                    other => panic!("{} 值类型不符：{other:?}", setting.key),
                },
                ToolSettingControl::Number { min, max, .. } => {
                    let current = match before {
                        ToolSettingValue::Number(v) => v,
                        other => panic!("{} 值类型不符：{other:?}", setting.key),
                    };
                    ToolSettingValue::Number(if current > (min + max) / 2.0 {
                        min
                    } else {
                        max
                    })
                }
                ToolSettingControl::Choice { choices, .. } => {
                    let current = match before {
                        ToolSettingValue::Choice(v) => v,
                        other => panic!("{} 值类型不符：{other:?}", setting.key),
                    };
                    let other = choices
                        .iter()
                        .find(|choice| choice.id != current)
                        .expect("互斥选项至少两个");
                    ToolSettingValue::Choice(other.id)
                }
            };
            setting.set_value(&mut config, next);
            assert_eq!(
                setting.value(&config),
                next,
                "{} 写回后读不出来",
                setting.key
            );
        }
    }

    /// 重置项要把记住的窗口尺寸清掉，展示文案随之变化。
    #[test]
    fn reset_restores_default_window_size() {
        let d = descriptor();
        let reset = d
            .resets
            .iter()
            .find(|r| r.key == "viewer-size-reset")
            .expect("尺寸重置项");
        let mut config = Config::default();
        prefs::update(&mut config, |p| p.size = Some((1100., 750.)));
        assert!((reset.value)(&config).contains('×'));
        (reset.reset)(&mut config);
        assert_eq!(prefs::get(&config).size, None);
        assert_eq!((reset.value)(&config), "按图片比例自动");
    }
}
