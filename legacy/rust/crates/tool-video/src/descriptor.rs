//! 视频播放器的注册表入口：元数据、开窗几何、最近文件与续播入口。
//!
//! 窗口组装（几何、级联、标题栏、最近文件）都归工具自己，宿主只按 id 分发。
//! 这样宿主不再认识 `Player`，删掉本 crate 后仍能编译。

use std::path::Path;

use gpui_kit::*;
use vlite_core::config::Config;
use vlite_platform::media::{MediaError, MediaInfo};
use vlite_tool_api::{
    ToolDescriptor, ToolIcon, ToolPage, ToolReset, ToolSetting, ToolSettingControl,
};

use crate::player::{Player, SCOPE, SHORTCUTS};
use crate::prefs;
use crate::trace;

/// 连时长/分辨率都探测不到时的兜底窗口尺寸。
const FALLBACK_SIZE: (f32, f32) = (960., 540.);

/// 窗口里非画面的高度：只算标题栏；控件条是浮层，不占布局。
const VIDEO_CHROME: f32 = 40.;

/// 视频窗口的最小尺寸。
///
/// 比查看器（640×480）小一号：播放器没有缩略图条，最小宽度要装得下
/// 「播放 + 时间 + 进度条 + 倍速 + 连播 + 截图 + 静音 + 音量 + 全屏」一行，
/// 再小进度条就会被挤成一条缝。没有这个下限时窗口能被拖到只剩标题栏，
/// 看起来就像播放器坏了。
pub(crate) const VIDEO_MIN_SIZE: (f32, f32) = (560., 360.);

/// 多开时每个窗口的错位，刚好露出标题栏即可。
const CASCADE: f32 = 24.;

/// 本工具负责的扩展名（不带前导点）。descriptor 与拖放校验共用这一份。
pub(crate) const VIDEO_EXTENSIONS: &[&str] = &["mp4", "mkv"];

/// 拖入的文件是不是本工具能播的视频（大小写不敏感）。
pub(crate) fn is_video(path: &Path) -> bool {
    path.extension()
        .and_then(|ext| ext.to_str())
        .is_some_and(|ext| VIDEO_EXTENSIONS.iter().any(|e| e.eq_ignore_ascii_case(ext)))
}

/// 播放器默认窗口尺寸的展示文案。
fn video_size_text(config: &Config) -> String {
    match prefs::get(config).size {
        Some((w, h)) => format!("{w:.0} × {h:.0}"),
        None => "按视频比例自动".to_string(),
    }
}

/// 清掉记住的窗口尺寸，下次开窗重新按视频比例算。
fn reset_video_size(config: &mut Config) {
    prefs::update(config, |p| p.size = None);
}

/// 播放器自己声明的设置项：宿主按表渲染设置页并写回 `Config`。
const SETTINGS: &[ToolSetting] = &[ToolSetting {
    key: "video-loop-toggle",
    label: "自动连播",
    note: "播完自动播同目录下一个视频；新打开的播放器生效，播放器内 L 键 / 菜单会写回同一项。",
    control: ToolSettingControl::Toggle {
        get: |c| prefs::get(c).loop_play,
        set: |c, v| prefs::update(c, |p| p.loop_play = v),
    },
}];

/// 播放器可重置的持久化状态。
const RESETS: &[ToolReset] = &[ToolReset {
    key: "video-size-reset",
    label: "默认窗口尺寸",
    value: video_size_text,
    reset: reset_video_size,
}];

/// 注册到宿主的元数据。扩展名不带前导点（由宿主统一加 `.`）。
pub fn descriptor() -> ToolDescriptor {
    ToolDescriptor {
        id: "video",
        name: "视频播放器",
        integration_name: "视频集成",
        description: "播放 · 进度 · 倍速 · 全屏",
        icon: ToolIcon::Video,
        page: ToolPage {
            subtitle: "在独立窗口中播放本地视频",
            intro: "播放器是独立窗口，支持进度、倍速、全屏与续播。",
            action_label: "打开视频…",
        },
        extensions: VIDEO_EXTENSIONS,
        prog_id: "VLite.Video",
        // 播放核心（解码 / 音画同步 / 控件 / 倍速 / 续播）已可用，可以抢关联。
        claimable: true,
        scope: SCOPE,
        shortcut_note: "这一套只在播放器窗口里生效。音量与倍速在播放器底栏调整；\
                        改动会在窗口重新获得焦点时应用。",
        shortcuts: SHORTCUTS,
        settings: SETTINGS,
        resets: RESETS,
        cli_aliases: &["--play", "play"],
        migrate: prefs::migrate,
        open: open_video,
    }
}

/// `None` 时弹系统对话框选视频；`Some(path)` 时直接打开。
///
/// 最近文件也在这里写：无论从命令行、工具卡片还是最近列表进来，
/// 只有一条路径，不会出现某处漏记导致 UI 与配置不同步。
pub fn open_video(path: Option<&Path>, app: &mut App) {
    let Some(path) = path
        .map(Path::to_path_buf)
        .or_else(|| vlite_platform::dialog::pick_video(&["mp4", "mkv"]))
    else {
        return;
    };

    let session = trace::next_session();
    let stat = std::fs::metadata(&path).map(|m| m.len()).unwrap_or(0);
    trace::info(
        session,
        format!("open requested path={} bytes={stat}", path.display()),
    );
    let mut config = vlite_core::config::Config::load();
    config.add_recent(path.clone());
    vlite_core::config::save_detached(config.clone());

    // **不在开窗前探测**。探测要打开文件、枚举流（网络盘上几百毫秒），放在这里
    // 意味着用户双击之后"什么都没发生"——连窗口都不出现。窗口先用记忆尺寸 /
    // 兜底尺寸建出来，探测交给播放器在后台做，结果回来再按视频比例调一次。
    let start_at = prefs::get(&config)
        .resume(&path, vlite_core::config::now_unix())
        .unwrap_or(0.0);
    let title = player_title(&path);
    let monitor = vlite_platform::window::monitor_under_cursor();
    let (x, y, vw, vh) = window_geometry(&config, None, &monitor);
    trace::info(
        session,
        format!("open request path={} start={start_at:.3}s geometry x={x:.0} y={y:.0} w={vw:.0} h={vh:.0}", path.display()),
    );
    let opts = vlite_ui::window::options(
        title,
        WindowBounds::Windowed(Bounds {
            origin: point(px(x), px(y)),
            size: size(px(vw), px(vh)),
        }),
        true,
        // 告诉 gpui 是哪块屏，否则坐标算得再对也会被按主屏丢弃
        vlite_ui::display::display_for(app, monitor.bounds_logical()),
        Some(VIDEO_MIN_SIZE),
    );

    let player_path = path;
    // gpui-kit 1.0 的 open_window 返回 Task：丢掉它就会取消开窗请求。
    open_window(opts, app, move |_, cx| {
        cx.new(|_| Player::new(player_path.clone(), start_at, session))
    })
    .detach_and_log_err(app);
    trace::info(session, "window create dispatched");
}

/// 把常见 HRESULT 翻成用户能行动的文案；其余保留原始错误。
pub(crate) fn friendly_error(e: &MediaError) -> String {
    match e.code {
        // MF_E_TOPO_CODEC_NOT_FOUND
        Some(0xC00D_5212) => "系统缺少该编码的解码扩展（如 HEVC 视频扩展）".to_string(),
        _ => e.message.clone(),
    }
}

/// 窗口标题：文件名；取不到文件名时用工具名。
pub(crate) fn player_title(path: &Path) -> String {
    path.file_name()
        .map(|n| n.to_string_lossy().to_string())
        .unwrap_or_else(|| "视频播放器".to_string())
}

/// 新窗口的位置与尺寸：记忆值优先（夹进工作区），其次按视频比例。
///
/// 位置按已开窗口数级联——全都写死成一个坐标会让第 2 个窗口完全盖住
/// 第 1 个，用户以为没打开。记住的位置只在**同一块屏**上才沿用：
/// 无条件优先会让"上次在右屏关掉、之后一直在左屏打开"永远开在右屏。
fn window_geometry(
    config: &vlite_core::config::Config,
    info: Option<MediaInfo>,
    monitor: &vlite_platform::window::Monitor,
) -> (f32, f32, f32, f32) {
    let area = monitor.work_logical();
    let saved = prefs::get(config);
    let (vw, vh) = initial_size(saved.size, &info, area);
    let base = saved
        .pos
        .filter(|pos| monitor.contains(*pos))
        .unwrap_or_else(|| vlite_platform::window::center_in_work_area(area, vw, vh));
    let step = vlite_platform::window::video_opened();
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
/// 两条路径，顺序不能反：
/// - **有记忆** → 用户拖过就以用户为准，只做工作区夹取（下限用视频自己的
///   [`VIDEO_MIN_SIZE`]：用户把它拖到 560×360 就该按这个尺寸回来，
///   不能被查看器的 640×480 下限顶大）。
/// - **没记忆** → 按视频宽高比算。写死 960×540 会把竖屏视频塞进一个横窗口，
///   左右两大片黑边。探测不到尺寸时才退回兜底值。
fn initial_size(
    saved: Option<(f32, f32)>,
    info: &Option<MediaInfo>,
    area: (f32, f32, f32, f32),
) -> (f32, f32) {
    use vlite_platform::window::fit_window_to_image;
    match saved {
        Some((w, h)) => clamp_video_size(w, h, area),
        None => match info {
            Some(i) if i.width > 0 && i.height > 0 => {
                fit_window_to_image((i.width, i.height), area, VIDEO_CHROME)
            }
            _ => clamp_video_size(FALLBACK_SIZE.0, FALLBACK_SIZE.1, area),
        },
    }
}

/// 换片时允许多大的比例偏差。超过它才动窗口。
///
/// 不能取 25%：4:3 与 16:9 的比值恰好是 0.75 / 1.333，`< 0.25` 在
/// 「4:3 窗口里放 16:9」这一档正好**不成立**（差值就是 0.25），于是会去改窗口——
/// 而那正是明确不该动的情况。取 1/3 出头（0.34）把 4:3↔16:9、16:9↔2.35:1
/// 都划进"不动"，只留下竖屏 / 方屏这类真需要改的。
const REFIT_TOLERANCE: f32 = 0.34;

/// 换片后要不要按新视频比例调整窗口（逻辑像素）。
///
/// 只在两边比例差得**足够远**时才动：竖屏片子拖进横窗口（2.0 vs 0.56）会留
/// 两大片黑边，值得改；4:3 里放 16:9（比值差 25%–33%）改反而像在跟用户抢窗口。
///
/// 算法是"以当前宽度为上限、按视频比例缩进工作区"：横向视频就是保持宽度
/// （换完高度自然变），竖屏视频则保持高度、宽度收窄——竖屏片子按宽度算会
/// 得到两倍屏高的窗口，任何一块屏都放不下。比例始终不被破坏。
///
/// 返回值与当前尺寸一致时给 `None`，调用方不必白调一次 `resize`。
pub(crate) fn refit_window(
    current: (f32, f32),
    source: (u32, u32),
    area: (f32, f32, f32, f32),
) -> Option<(f32, f32)> {
    let (w, h) = current;
    if !w.is_finite() || !h.is_finite() || source.0 == 0 || source.1 == 0 {
        return None;
    }
    let content_h = h - VIDEO_CHROME;
    if content_h <= 0.0 {
        return None;
    }
    let have = w / content_h;
    let want = source.0 as f32 / source.1 as f32;
    if (have / want - 1.0).abs() < REFIT_TOLERANCE {
        return None;
    }
    // 以当前宽度为上限、按视频比例缩放；高度不够时改由高度定宽度
    let (src_w, src_h) = (source.0 as f32, source.1 as f32);
    let max_h = (area.3 - VIDEO_CHROME).max(1.0);
    let scale = (w / src_w).min(max_h / src_h);
    let (nw, nh) = clamp_video_size(src_w * scale, src_h * scale + VIDEO_CHROME, area);
    if (nw - w).abs() < 1.0 && (nh - h).abs() < 1.0 {
        return None;
    }
    Some((nw, nh))
}

/// 夹进工作区且不低于 [`VIDEO_MIN_SIZE`]。工作区比最小尺寸还小时以工作区为准。
fn clamp_video_size(w: f32, h: f32, area: (f32, f32, f32, f32)) -> (f32, f32) {
    let (_, _, area_w, area_h) = area;
    let min_w = VIDEO_MIN_SIZE.0.min(area_w);
    let min_h = VIDEO_MIN_SIZE.1.min(area_h);
    (
        w.clamp(min_w, area_w.max(min_w)),
        h.clamp(min_h, area_h.max(min_h)),
    )
}

#[cfg(test)]
mod tests {
    use super::{initial_size, is_video, refit_window, VIDEO_CHROME, VIDEO_MIN_SIZE};
    use crate::prefs;
    use vlite_platform::media::MediaInfo;

    #[test]
    fn remembered_size_wins_and_fallback_is_16_by_9() {
        let area = (0., 0., 1920., 1040.);
        let info = Some(MediaInfo {
            duration: 10.0,
            width: 1920,
            height: 1080,
            has_audio: true,
        });
        assert_eq!(
            initial_size(Some((1000., 600.)), &info, area),
            (1000., 600.)
        );
        let (w, h) = initial_size(None, &info, area);
        // 断言按**内容区**算比例：标题栏是额外高度，窗口 w/h 本身就不是 16:9。
        assert!(
            (w / (h - VIDEO_CHROME) - 16.0 / 9.0).abs() < 0.05,
            "内容区比例不是 16:9：{w}×{h}"
        );
        assert_eq!(initial_size(None, &None, area), (960., 540.));
    }

    /// 拖放校验与注册扩展名共用同一份大小写不敏感判定。
    #[test]
    fn video_extensions_are_matched_case_insensitively() {
        assert!(is_video(std::path::Path::new("clip.MP4")));
        assert!(is_video(std::path::Path::new("clip.mkv")));
        assert!(!is_video(std::path::Path::new("clip.avi")));
        assert!(!is_video(std::path::Path::new("clip")));
    }

    /// 竖屏视频拖进横窗口要改比例；横向之间的小差异不许动用户的窗口。
    #[test]
    fn refit_only_when_aspect_is_far_off() {
        let area = (0., 0., 1920., 1040.);
        // 1280×760 的横窗口里放竖屏 1080×1920：保持高度、宽度收窄，比例必须还是竖屏
        let (w, h) = refit_window((1280., 760.), (1080, 1920), area).expect("比例差很大，应调整");
        assert!(
            (w / (h - VIDEO_CHROME) - 1080.0 / 1920.0).abs() < 0.01,
            "调整后内容区比例不是竖屏：{w}×{h}"
        );
        assert!(h <= area.3, "不能高过工作区：{h}");
        // 再把横向视频拖回这个竖窗口：保持宽度、高度按 16:9 收
        let (w2, h2) = refit_window((w, h), (1920, 1080), area).expect("应改回横向");
        assert!((w2 - w).abs() < 1.0, "横向视频应保持宽度：{w2} vs {w}");
        assert!(
            (w2 / (h2 - VIDEO_CHROME) - 16.0 / 9.0).abs() < 0.02,
            "调整后内容区比例不是 16:9：{w2}×{h2}"
        );
        // 只差 9% 的窗口不动
        assert_eq!(refit_window((1280., 700.), (1920, 1080), area), None);
        // 竖屏窗口里放竖屏：不动
        assert_eq!(refit_window((620., 1140.), (1080, 1920), area), None);
    }

    /// 4:3 与 16:9 之间来回换片都不许动窗口：两者比值差 25% / 33%，
    /// 阈值取 25% 时「4:3 窗口放 16:9」正好卡在边界上会被改，那是错的。
    #[test]
    fn refit_ignores_four_by_three_versus_sixteen_by_nine() {
        let area = (0., 0., 1920., 1040.);
        // 1024×808 的窗口：内容区 1024×768 = 4:3，放 16:9
        assert_eq!(refit_window((1024., 808.), (1920, 1080), area), None);
        // 1280×760：内容区 1280×720 = 16:9，放 4:3
        assert_eq!(refit_window((1280., 760.), (1440, 1080), area), None);
        // 2.35:1 的电影放进 16:9 窗口也不动（只多两条窄黑边）
        assert_eq!(refit_window((1280., 760.), (1920, 816), area), None);
        // 方屏差得够远，必须改
        assert!(refit_window((1280., 760.), (1080, 1080), area).is_some());
    }

    /// 调整后再夹一次工作区：小屏上不能把窗口顶得比工作区还高。
    #[test]
    fn refit_clamps_into_small_work_area() {
        let small = (0., 0., 1366., 768.);
        let (w, h) = refit_window((1280., 760.), (1080, 1920), small).expect("应调整");
        assert!(h <= 768., "高度越界：{h}");
        assert!(w <= 1366., "宽度越界：{w}");
        assert!(h >= VIDEO_MIN_SIZE.1);
    }

    /// 自描述字段齐全，且设置项的读写落在同一个配置字段上。
    #[test]
    fn descriptor_self_describes_page_and_settings() {
        let d = super::descriptor();
        assert_eq!(d.icon, vlite_tool_api::ToolIcon::Video);
        assert_eq!(d.page.action_label, "打开视频…");
        assert!(!d.page.subtitle.is_empty());
        assert!(!d.shortcut_note.is_empty());
        assert!(d.cli_aliases.contains(&"--play"));
        assert!(d.resets.iter().any(|r| r.key == "video-size-reset"));

        let setting = d
            .settings
            .iter()
            .find(|s| s.key == "video-loop-toggle")
            .expect("连播设置项");
        let mut config = vlite_core::config::Config::default();
        let before = setting.value(&config);
        let next = match before {
            vlite_tool_api::ToolSettingValue::Toggle(v) => {
                vlite_tool_api::ToolSettingValue::Toggle(!v)
            }
            other => panic!("连播设置应是开关，实际：{other:?}"),
        };
        setting.set_value(&mut config, next);
        assert_eq!(setting.value(&config), next);
        assert!(prefs::get(&config).loop_play);
    }
}
