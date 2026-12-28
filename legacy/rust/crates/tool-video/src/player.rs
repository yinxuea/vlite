//! 视频播放器窗口：画面、控件条、快捷键与关窗收尾。
//!
//! 播放逻辑全在 `player/engine.rs` 派生的两条线程里；本文件只负责把事件
//! 搬上界面、把按键 / 鼠标翻译成引擎调用。COM 套间是**按线程**初始化的，
//! `VideoReader` / `AudioReader` 都在消费它们的线程里打开，UI 线程不碰 reader。
//!
//! 控件条是绝对定位的底部浮层（`player/controls.rs` 管显隐判定与 100ms 心跳，
//! `player/seekbar.rs` 管进度条几何）；播放中空闲 2.5s 隐藏，全屏时连光标一起藏。
//!
//! 颜色一律从 `Palette` 取，禁止字面量（见 `docs/DESIGN.md` 第 7 节）。

use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::{Duration, Instant};

use gpui_kit::assets::IconName;
use gpui_kit::component::{ElementExt as _, Icon, Sizable as _};
use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_core::config::{save_detached, Config};
use vlite_platform::media::{MediaError, MediaInfo};
use vlite_tool_api::shortcuts;
use vlite_ui::motion;
use vlite_ui::Palette;

use crate::descriptor::{friendly_error, is_video, player_title};
use crate::prefs;
use crate::trace;
use controls::{AutoHide, Ticker};
use engine::{Engine, PlayerEvent};
use keys::{Action, KeyMap};

mod audio;
mod capture;
mod clock;
mod controls;
mod decode;
mod engine;
mod frame;
mod keys;
mod playlist;
mod progress;
mod seekbar;
mod speed;
mod thumbs;

pub use keys::{SCOPE, SHORTCUTS};

use progress::{record as record_progress, with_progress, ProgressSaver};
use speed::{Speed, RATES};
use thumbs::{ThumbState, Thumbnails};

/// 关窗保存的等盘预算。后台队列活不过进程退出，必须在这里等；
/// 但 fsync 偶发秒级（杀软扫新文件、磁盘正忙），也不能无限等。
///
/// 300ms 是当初的猜测，实测不够：日志里一次关窗（1.6KB 配置）就超时被丢弃，
/// 进度和窗口几何全丢；而超时之后进程照样又停了 1.4 秒才退——那 300ms 谁也没
/// 保护到，只换来一次静默的数据丢失。常规写入实测 ~20ms，把预算放宽到 1 秒：
/// 正常关窗一点不慢，慢的时候则换来数据不丢。
const SAVE_BUDGET_MS: u64 = 1000;

/// 方向键跳转的步长（秒）。
const SEEK_STEP: f64 = 5.0;

/// 上下键的音量步长。
const VOLUME_STEP: f32 = 0.05;

/// 两次按下间隔在此之内才算双击（与系统双击时间脱钩，自己留 400ms）。
const DOUBLE_CLICK: Duration = Duration::from_millis(400);

/// 控件按钮的命中区边长与图标尺寸。
const CONTROL_SIZE: f32 = 24.;
const ICON_SIZE: f32 = 14.;

/// 音量占位滑条的宽度。
const VOLUME_BAR: f32 = 48.;

/// 缩略图缓存上限。每张约 160×90，48 张不到 3MB。
const THUMB_CACHE_MAX: usize = 48;

/// 缩略图浮层总高：图 90 + 时间文字 ~16 + gap_1 4 + 上下 p_1 8 + 边框 2。
/// 原来按 90 算定位，整块会比控件条高出一截、压在进度条上。
const THUMB_PANEL_H: f32 = 120.;

/// 缩略图浮层顶边（画布内坐标）：贴在进度条上方 8px。
fn thumb_top(bar_y: f32, canvas_y: f32) -> f32 {
    (bar_y - canvas_y - THUMB_PANEL_H - 8.0).max(8.0)
}

/// 播放状态快照的间隔。排障时"第 3 分 42 秒卡了"要能对上这段时间里发生了什么，
/// 5 秒一条在 512KB 的日志上限下够写 4 小时。
const STATE_PERIOD: Duration = Duration::from_secs(5);

/// 底栏浮层（提示条、倍速框）离底边的距离：底栏 40 高 + 12 间隙。
const OVERLAY_BOTTOM: f32 = 56.;

/// 倍速浮层的宽度与每行高度。
const RATE_MENU_W: f32 = 84.;
const RATE_ROW: f32 = 28.;

/// 右键菜单的宽度、行高与分隔线高度。
///
/// 总高按 12 行 + 3 条分隔线算是 314px，正好塞进最小窗口（360 高）的画布 320px
/// ——再多一项，最小窗口下就会被裁掉。所以"关闭窗口"不进菜单（X / Esc / Ctrl+W
/// 都能关，不缺这一条）。
const MENU_W: f32 = 196.;
const MENU_ROW: f32 = 24.;
const MENU_SEP: f32 = 6.;

/// 帧到达间隔统计。>50ms 就是肉眼能看出的顿一下。
#[derive(Default)]
struct FrameGaps {
    last: Option<Instant>,
    max_ms: f64,
    over_50: u64,
}

/// 右键菜单里的一项。`action` 为 `None` 表示分隔线。
struct MenuEntry {
    label: &'static str,
    hint: &'static str,
    action: Option<MenuAction>,
}

/// 右键菜单动作。
///
/// 和 [`ControlAction`] 分开：菜单里的项比控件条多，混在一张表里会让
/// "控件条上有什么"变得不清楚（两者的 UI 也不同）。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
enum MenuAction {
    PlayPause,
    PrevFile,
    NextFile,
    Rate,
    Mute,
    ToggleLoop,
    Capture,
    Fullscreen,
    OpenFile,
    OpenExternal,
    Reveal,
    CopyPath,
}

/// 菜单内容与顺序：日常操作在前，跟系统打交道（打开方式 / 资源管理器）在后。
const MENU: &[MenuEntry] = &[
    MenuEntry {
        label: "播放",
        hint: "Space",
        action: Some(MenuAction::PlayPause),
    },
    MenuEntry {
        label: "上一个视频",
        hint: "PgUp",
        action: Some(MenuAction::PrevFile),
    },
    MenuEntry {
        label: "下一个视频",
        hint: "PgDn",
        action: Some(MenuAction::NextFile),
    },
    MenuEntry {
        label: "倍速…",
        hint: "",
        action: Some(MenuAction::Rate),
    },
    MenuEntry {
        label: "静音",
        hint: "M",
        action: Some(MenuAction::Mute),
    },
    MenuEntry {
        label: "开启连播",
        hint: "L",
        action: Some(MenuAction::ToggleLoop),
    },
    MenuEntry {
        label: "截图",
        hint: "Ctrl+S",
        action: Some(MenuAction::Capture),
    },
    MenuEntry {
        label: "全屏",
        hint: "F",
        action: Some(MenuAction::Fullscreen),
    },
    MenuEntry {
        label: "",
        hint: "",
        action: None,
    },
    MenuEntry {
        label: "打开其他视频…",
        hint: "Ctrl+O",
        action: Some(MenuAction::OpenFile),
    },
    MenuEntry {
        label: "用其他播放器打开",
        hint: "O",
        action: Some(MenuAction::OpenExternal),
    },
    MenuEntry {
        label: "",
        hint: "",
        action: None,
    },
    MenuEntry {
        label: "在文件夹中显示",
        hint: "",
        action: Some(MenuAction::Reveal),
    },
    MenuEntry {
        label: "复制文件路径",
        hint: "",
        action: Some(MenuAction::CopyPath),
    },
];

/// 控件条上的按钮动作。按钮与分发同表，加按钮时漏接线会立刻显形。
#[derive(Clone, Copy, Debug)]
enum ControlAction {
    PlayPause,
    Rate,
    Loop,
    Capture,
    Mute,
    Fullscreen,
}

/// 开关型按钮的三要素：图标、当前状态、点击后的动作。
struct ToggleSpec {
    icon: IconName,
    on: bool,
    action: ControlAction,
}

pub struct Player {
    /// 窗口会话号，贯穿引擎与两条线程，日志靠它串联。
    session: u64,
    /// 当前媒体路径：进度记忆与拖入换片都要用它。
    path: PathBuf,
    /// 系统标题（任务栏 / Alt-Tab）与自绘标题栏都用它。
    title: String,
    /// 探测结果。`None` 表示探测失败，原因在 `start_error` 里。
    info: Option<MediaInfo>,
    /// 开窗时就已知的失败原因（探测报错）。画在错误面板上。
    start_error: Option<String>,
    /// 解码线程报回来的错误。**优先于画面显示**——最后一帧会把原因盖住。
    error: Option<String>,
    /// 当前要画的一帧。
    frame: Option<Arc<RenderImage>>,
    /// 已经不再显示、但还没从 sprite atlas 里摘掉的帧。
    ///
    /// 摘除需要 `&mut Window`（见 [`Player::flush_retired`]），而收到帧、换片
    /// 这两条路径手上都没有窗口，所以先攒着，下一帧渲染时统一摘。
    retired: Vec<Arc<RenderImage>>,
    /// 已收到的帧数，只用来给首帧打一条日志，不做逐帧刷屏。
    frames_seen: u64,
    /// 播放引擎；探测失败时为 `None`（没有可播的东西）。
    engine: Option<Engine>,
    /// 播放中每 10 秒落一次进度。换片 / 关窗时先停它再写最后一次。
    progress_saver: Option<ProgressSaver>,
    /// 当前玩家代数：换片后旧引擎在途的事件必须丢掉。
    player_gen: u64,
    /// 播放状态镜像：最近一次按键 / 事件之后的值，仅供参考与按钮切换。
    playing: bool,
    /// 是否已播到结尾（重播入口与播放键图标切换）。
    ended: bool,
    /// 媒体时间（秒）：帧事件与 seek 都会更新它。
    position: f64,
    /// 最近一次 seek 的代数：帧事件携带的代数对不上就是旧帧，直接丢。
    seek_gen: u64,
    /// 音量 0..=1 与静音状态的 UI 镜像。
    volume: f32,
    muted: bool,
    /// 倍速档位。单一真源见 [`Speed`]，不再镜像裸 f32。
    rate: Speed,
    /// 连播（列表循环）：播完自动播同目录的下一个，最后一个之后回到第一个。
    loop_list: bool,
    /// 秒级缩略图：线程随片创建，结果按整秒缓存，拖动时按秒实时跳。
    thumbs: ThumbState,
    /// 拖动前是否在播。拖动期间冻结引擎，松手后恢复——边播边 seek 会让
    /// 两条解码线程反复重定位，画面一跳一跳。
    drag_was_playing: bool,
    /// 倍速选择浮层是否打开。点底栏倍率按钮开合；选完 / Esc / 点画面都收起。
    rate_menu: bool,
    /// 右键菜单的锚点（窗口坐标）。`None` = 关着。
    context_menu: Option<gpui_kit::Point<Pixels>>,
    /// 画布矩形（窗口坐标）。两个浮层都要换算成画布内坐标并夹边界。
    canvas_bounds: Option<gpui_kit::Bounds<Pixels>>,
    /// 倍率按钮矩形（窗口坐标）。倍速浮层要在它正上方弹出。
    rate_button_bounds: Option<Bounds<Pixels>>,
    /// 上一次播放状态快照的时刻。
    last_state_log: Instant,
    /// 帧到达间隔统计：判断"卡"发生在解码/配速还是渲染合成。
    gaps: FrameGaps,
    /// 系统对话框（打开方式 / 选文件）是否还开着。模态框在后台线程跑，
    /// 这是防重入闸门：同一个窗口同时只该有一个模态框。
    dialog_busy: bool,
    /// 滚轮累积量。Windows 一次滚轮给 1 行（约 0.5 档），累积到 1 才走一档，
    /// 免得触控板的小幅滑动把音量抖成阶梯。
    wheel_acc: f64,
    /// 一次性提示（音频不可用 / 续播）。
    notice: Option<String>,
    /// 提示的到期时刻：100ms 心跳线程发现过了就清掉（后到的提示会顶掉它）。
    notice_deadline: Option<Instant>,
    /// 本窗口生效的键位表（开窗时算一次，窗口重新获得焦点时重算）。
    keys: KeyMap,
    /// 控件条显隐与最近活动时间。
    autohide: AutoHide,
    /// 进度条在窗口里的矩形：渲染时由 canvas 回调写入，鼠标换算比例靠它。
    seekbar_bounds: Option<Bounds<Pixels>>,
    /// 拖动进度条中的预览位置（秒）。抬手才真正 seek。
    seek_preview: Option<f64>,
    /// 是否正按住进度条。
    seek_dragging: bool,
    /// 音量条在窗口里的矩形；拖动时把横坐标换成 0..=1 的音量。
    volume_bounds: Option<Bounds<Pixels>>,
    /// 是否正按住音量条。
    volume_dragging: bool,
    /// 拖动中的音量预览（0..=1）。抬手才落盘。
    volume_preview: Option<f32>,
    /// 上一次画布单击的时刻：400ms 内的第二次按下算双击。
    last_click_at: Option<Instant>,
    /// 上一次单击是否翻转了播放状态（双击要把这次翻转撤回去）。
    last_click_toggled_play: bool,
    /// 已同步到系统标题栏的名字（任务栏 / Alt-Tab 用它）。
    last_window_title: String,
    /// 窗口是否全屏。每帧从 `window.is_fullscreen()` 同步。
    fullscreen: bool,
    /// 本次开窗要进全屏（沿用上次关窗时的状态）。`render` 里消费一次。
    open_fullscreen: bool,
    /// 待按新视频比例调整窗口。放在这里是因为探测在后台线程，
    /// 结果回来时手上没有 `&mut Window`，只能在下一帧的 `render` 里做。
    pending_refit: Option<MediaInfo>,
    /// 控件条整体被悬停：悬停期间不自动隐藏。
    hovered_bar: bool,
    /// 当前悬停的控件 id（悬停底色插值用）。
    hovered_control: Option<&'static str>,
    /// 100ms 心跳线程：自动隐藏与提示到期都靠它驱动。
    ticker: Option<Ticker>,
    /// 心跳线程与对应的事件泵只启动一次。
    ticker_started: bool,
    /// 窗口激活观察者。`Subscription` 一 drop 就取消订阅，必须存在字段里。
    activation_sub: Option<Subscription>,
    /// 关窗收尾是否已执行。系统关闭（X）与 Esc 是两条独立路径，
    /// 不做幂等保护会让"已开窗口数"被减两次。
    close_done: bool,
    /// 关闭钩子只挂一次（render 每帧都会调 `install_hooks`）。
    close_hooked: bool,
    /// 事件泵只启动一次。
    pump_started: bool,
    /// 开窗探测只发起一次（第一次 `render` 里起）。
    probe_started: bool,
    /// 全局 keystroke 拦截订阅（Esc）。`Subscription` 一 drop 就取消订阅，
    /// 所以必须存在字段里，不能 `let _ =`。
    keystroke_sub: Option<Subscription>,
}

/// 探测成功就起引擎与进度保存线程，并直接开播。
/// 探测失败时两者都不起：打开 reader 只会得到同一个错误，面板上已有原因。
///
/// 倍速在开播**之前**就设好：`set_rate` 只改共享原子量，音频线程起步时
/// 按它决定要不要建伸缩器，晚设会让头几声按 1× 播。
fn launch_engine(
    path: &Path,
    info: Option<MediaInfo>,
    start_at: f64,
    volume: f32,
    rate: Speed,
    session: u64,
) -> (Option<Engine>, Option<ProgressSaver>, bool) {
    let Some(info) = info else {
        return (None, None, false);
    };
    let engine = Engine::spawn(path.to_path_buf(), info, start_at, volume, session);
    engine.set_speed(rate);
    // 启动即播。续播位置由引擎的 start_at 处理（两条线程各自 seek）。
    engine.set_playing(true);
    let saver = ProgressSaver::spawn(
        Arc::clone(engine.shared()),
        path.to_path_buf(),
        info.duration,
    );
    (Some(engine), Some(saver), true)
}

/// 开窗前只依赖配置的那一小部分状态，单独算好以免 `new` 变成巨函数。
struct OpenParts {
    volume: f32,
    rate: Speed,
    loop_list: bool,
    /// 上次关窗时是全屏：这次开窗也直接进全屏。
    fullscreen: bool,
    title: String,
    keys: KeyMap,
    autohide: AutoHide,
}

fn prepare_open(path: &Path) -> OpenParts {
    let config = Config::load();
    let saved = prefs::get(&config);
    let volume = saved.volume.clamp(0.0, 1.0);
    let rate = Speed::from_value(f64::from(saved.rate));
    let keys = KeyMap::load(&config);
    let title = path
        .file_name()
        .map(|n| n.to_string_lossy().to_string())
        .unwrap_or_else(|| "视频播放器".to_string());
    // 开窗先亮一次控件：2.5s 内在播放且无活动才隐藏。
    let now = Instant::now();
    let mut autohide = AutoHide::new(now);
    autohide.bump(now);
    OpenParts {
        volume,
        rate,
        loop_list: saved.loop_play,
        fullscreen: saved.fullscreen,
        title,
        keys,
        autohide,
    }
}

/// `new` 已经算好的全部开局状态，交给 `assemble` 组装播放器实体。
struct Opened {
    session: u64,
    path: PathBuf,
    info: Option<MediaInfo>,
    start_error: Option<String>,
    engine: Option<Engine>,
    progress_saver: Option<ProgressSaver>,
    playing: bool,
    start_at: f64,
    parts: OpenParts,
}

/// 把开局状态装配成实体；字段多但都是一次性初值，没有业务逻辑。
///
/// 直接读 `opened.field` 而不是先解构：解构块本身要占 11 行，加上这里的
/// 四十几行字段就顶到 CODE-STYLE 的 60 行上限了。
fn assemble(opened: Opened) -> Player {
    Player {
        session: opened.session,
        title: opened.parts.title.clone(),
        path: opened.path,
        info: opened.info,
        start_error: opened.start_error,
        error: None,
        frame: None,
        retired: Vec::new(),
        frames_seen: 0,
        engine: opened.engine,
        progress_saver: opened.progress_saver,
        player_gen: 0,
        playing: opened.playing,
        ended: false,
        position: opened.start_at,
        seek_gen: 0,
        volume: opened.parts.volume,
        muted: false,
        rate: opened.parts.rate,
        loop_list: opened.parts.loop_list,
        thumbs: ThumbState::default(),
        drag_was_playing: false,
        rate_menu: false,
        context_menu: None,
        canvas_bounds: None,
        rate_button_bounds: None,
        last_state_log: Instant::now(),
        gaps: FrameGaps::default(),
        dialog_busy: false,
        wheel_acc: 0.0,
        notice: (opened.start_at > 0.0).then(|| "已从上次位置继续".to_string()),
        notice_deadline: None,
        keys: opened.parts.keys,
        autohide: opened.parts.autohide,
        seekbar_bounds: None,
        seek_preview: None,
        seek_dragging: false,
        volume_bounds: None,
        volume_dragging: false,
        volume_preview: None,
        last_click_at: None,
        last_click_toggled_play: false,
        last_window_title: opened.parts.title,
        fullscreen: false,
        open_fullscreen: opened.parts.fullscreen,
        pending_refit: None,
        hovered_bar: false,
        hovered_control: None,
        ticker: None,
        ticker_started: false,
        activation_sub: None,
        close_done: false,
        close_hooked: false,
        pump_started: false,
        probe_started: false,
        keystroke_sub: None,
    }
}

impl Player {
    /// 装配一个"还没探测"的播放器：窗口先出来，探测在第一次 `render` 里起。
    ///
    /// 探测必须在窗口出现**之后**做（不能挡在建窗前）：网络盘上 probe 要几百
    /// 毫秒，放在建窗前就是"双击了，半天什么都没发生"。代价是窗口先用记忆尺寸
    /// 或 960×540 建出来，探测回来再按视频比例调一次（`pending_refit`）。
    pub fn new(path: PathBuf, start_at: f64, session: u64) -> Self {
        let start_at = start_at.max(0.0);
        let parts = prepare_open(&path);
        trace::info(
            session,
            format!(
                "player open path={} start={start_at:.3}s volume={:.2}",
                path.display(),
                parts.volume
            ),
        );
        assemble(Opened {
            session,
            path,
            info: None,
            start_error: None,
            engine: None,
            progress_saver: None,
            playing: false,
            start_at,
            parts,
        })
    }

    /// 时长（秒）。探测失败或未知时为 0。
    fn duration(&self) -> f64 {
        self.info.map(|i| i.duration).unwrap_or(0.0)
    }

    /// 事件泵：把引擎事件搬到视图上。收到事件就通知重绘。
    fn spawn_event_pump(&mut self, cx: &mut Context<Self>) {
        let Some(events) = self.engine.as_ref().map(|engine| engine.events().clone()) else {
            return;
        };
        // 换片时旧引擎的泵还没读完通道：带上代数，旧事件一律丢弃，
        // 否则旧文件的最后一帧会盖到新文件画面上。
        let gen = self.player_gen;
        let session = self.session;
        trace::info(session, format!("event pump started gen={gen}"));
        cx.spawn(async move |entity, cx| {
            while let Ok(event) = events.recv().await {
                let _ = entity.update(cx, |this, cx| {
                    if this.player_gen != gen {
                        return;
                    }
                    this.apply_event(event, cx);
                    cx.notify();
                });
            }
            trace::info(session, format!("event pump ended gen={gen}"));
        })
        .detach();
    }

    /// 引擎事件 → 界面状态。
    fn apply_event(&mut self, event: PlayerEvent, cx: &mut Context<Self>) {
        match event {
            // seek 之前发出的旧帧必须丢：否则画面先跳回旧位置再跳回来
            PlayerEvent::Frame { gen, image, pts } => {
                if gen != self.seek_gen {
                    return;
                }
                // 旧帧要从 GPUI 的 sprite atlas 里**摘掉**：atlas 按图像 id 缓存贴图，
                // 每帧都是一个新 id，不摘就等于每帧往图集里塞一片 720p/1080p 贴图，
                // 越播显存越涨、命中率越低（表现是越播越卡）。这是播放器最贵的一处泄漏。
                // 摘除本身推迟到下一帧渲染（见 `flush_retired`），这里只登记。
                if let Some(old) = self.frame.replace(image) {
                    self.retired.push(old);
                }
                self.position = pts;
                if self.frames_seen == 0 {
                    trace::info(self.session, format!("first frame pts={pts:.3}s gen={gen}"));
                }
                self.track_frame_gap();
                self.frames_seen += 1;
            }
            PlayerEvent::Ended => {
                self.playing = false;
                self.ended = true;
                // 位置落在结尾：进度条画满，与"停在最后一帧"一致
                self.position = self.duration();
                // 结束不是用户活动，但控件必须出现——否则用户看不到重播入口
                self.autohide.bump(Instant::now());
                vlite_platform::cursor::set_hidden(false);
                // 看完就清除续播记录：prefs 的 record 在 ≥95% 时会删条目
                let duration = self.duration();
                record_progress(self.session, &self.path, duration, duration);
                trace::info(self.session, format!("playback ended at {duration:.3}s"));
                // 连播：同目录下一个视频。没有"下一个"时会自己重播（见 `advance`）
                if self.loop_list {
                    self.advance(1, true, cx);
                }
            }
            PlayerEvent::Error(message) => {
                trace::error(self.session, format!("playback error: {message}"));
                self.error = Some(message);
                self.playing = false;
                // 出错的线程不会再发帧：停掉引擎，别留两条线程空转
                if let Some(mut engine) = self.engine.take() {
                    engine.stop();
                }
            }
            PlayerEvent::AudioUnavailable(message) => {
                trace::warn(self.session, format!("audio unavailable: {message}"));
                self.show_notice("音频输出不可用，已静音播放".to_string());
            }
        }
    }

    /// 把退役的帧从 GPUI 的 sprite atlas 里摘掉。
    ///
    /// 为什么不在收到帧的那一刻摘：`App::drop_image` 要靠 `&mut Window` 才能
    /// 清掉**当前窗口**的图集条目（渲染期间窗口会被临时移出 `App.windows`，
    /// 只传 `None` 就摘不到自己）。事件泵、换片路径都没有窗口，渲染有——
    /// 所以攒到下一帧统一摘。代价是退役帧多留一帧的内存（1080p 约 8MB）。
    ///
    /// 这是纯缓存回收、不碰任何外部状态，放在渲染里不违反"渲染不做副作用"。
    fn flush_retired(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.retired.is_empty() {
            return;
        }
        for image in self.retired.drain(..) {
            cx.drop_image(image, Some(&mut *window));
        }
    }

    /// 面板上要显示的失败原因：开窗时的探测错误优先。
    fn error_message(&self) -> Option<String> {
        self.start_error.clone().or_else(|| self.error.clone())
    }

    /// 渲染前的一次性钩子：关闭、Esc 拦截、激活观察、事件泵与提示计时。
    fn install_hooks(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !self.close_hooked {
            self.close_hooked = true;
            let entity = cx.entity();
            window.on_window_should_close(&*cx, move |window, cx| {
                entity.update(cx, |this, _| this.finish_close(window));
                true
            });
        }
        self.install_escape_interceptor(window, cx);
        self.install_activation_observer(window, cx);
        if !self.probe_started {
            // 开窗探测放在第一次 render：建窗前探测会把"双击文件"变成
            // "半天没反应"（见 `Player::new`）
            self.probe_started = true;
            self.spawn_probe(cx);
        }
        if !self.pump_started {
            self.pump_started = true;
            self.spawn_event_pump(cx);
            // 开窗时自带的提示（续播）也要走 3 秒自动清除
            if let Some(text) = self.notice.clone() {
                self.show_notice(text);
            }
        }
        self.start_ui_ticker(cx);
    }

    /// Esc 必须挂在 App 的拦截阶段（所有 action / raw key 之前）：
    /// 挂在元素树上会被后续组件先吃掉。按窗口 id 过滤到本窗口。
    fn install_escape_interceptor(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.keystroke_sub.is_some() {
            return;
        }
        let entity = cx.entity();
        let window_id = window.window_handle().window_id();
        self.keystroke_sub = Some(cx.intercept_keystrokes(
            move |event: &KeystrokeEvent, window, cx| {
                if window.window_handle().window_id() != window_id
                    || event.keystroke.key != "escape"
                    // Shift+Esc 也当 Esc 用；Ctrl/Alt/Win/Fn 组合不误伤
                    || event.keystroke.modifiers.control
                    || event.keystroke.modifiers.alt
                    || event.keystroke.modifiers.platform
                    || event.keystroke.modifiers.function
                {
                    return;
                }
                cx.stop_propagation();
                cx.update_entity(&entity, |this, _| this.escape(window));
            },
        ));
    }

    /// 窗口拿回焦点时重算键位：设置页在**另一个窗口**里，用户在那边改了
    /// 视频键位，这边不重读就还是旧键位——表现是"设置里写了、按了没反应"。
    fn install_activation_observer(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.activation_sub.is_some() {
            return;
        }
        // 第一次回调是注册时立刻触发的那一次（此时正在 render，实体已被
        // 可变借用），跳过它：键位刚在 `new()` 里读过，不需要再读。
        let mut first = true;
        self.activation_sub = Some(cx.observe_window_activation(
            window,
            move |this, _window, _cx| {
                if first {
                    first = false;
                    return;
                }
                this.reload_keys();
            },
        ));
    }

    /// 重读键位表，并把全屏藏起来的光标还回来。
    fn reload_keys(&mut self) {
        self.keys = KeyMap::load(&Config::load());
        // 回到前台时用户要靠光标找到指针：隐藏权只归本窗口，必须还在
        vlite_platform::cursor::set_hidden(false);
    }

    /// 100ms 心跳线程 + 事件泵，只启动一次。
    fn start_ui_ticker(&mut self, cx: &mut Context<Self>) {
        if self.ticker_started {
            return;
        }
        self.ticker_started = true;
        let (ticker, events) = controls::spawn_ticker();
        self.ticker = Some(ticker);
        cx.spawn(async move |entity, cx| {
            while events.recv().await.is_ok() {
                let _ = entity.update(cx, |this, cx| this.on_tick(cx));
            }
        })
        .detach();
    }

    /// 心跳：到期就藏控件（全屏连光标一起藏）、清掉过期提示。
    ///
    /// 判定留在 UI 线程：要读播放状态与悬停状态，这些状态在那边，不必加锁。
    fn on_tick(&mut self, cx: &mut Context<Self>) {
        let now = Instant::now();
        let mut dirty = false;
        // 光标停在控件上、正拖进度条或音量条时不隐藏：藏掉等于打断正在进行的操作
        let busy = self.hovered_bar
            || self.hovered_control.is_some()
            || self.seek_dragging
            || self.volume_dragging
            // 浮层开着时不能收控件条：浮层钉在底栏上，底栏一藏它就成了孤岛
            || self.rate_menu
            || self.context_menu.is_some();
        if !busy && self.autohide.should_hide(now, self.playing) {
            self.autohide.hide();
            if self.fullscreen {
                vlite_platform::cursor::set_hidden(true);
            }
            dirty = true;
        }
        self.collect_thumbs(cx);
        if self.last_state_log.elapsed() >= STATE_PERIOD {
            self.last_state_log = now;
            self.log_state();
            self.gaps = FrameGaps::default();
        }
        if let Some(deadline) = self.notice_deadline {
            if now >= deadline {
                self.notice = None;
                self.notice_deadline = None;
                dirty = true;
            }
        }
        if dirty {
            cx.notify();
        }
    }

    /// 播放状态快照（每 [`STATE_PERIOD`] 一条）。
    ///
    /// 用户报"第 3 分 42 秒卡了"时，靠这条能把当时的位置、播放意图、倍速、
    /// 帧/丢帧数和每帧解码成本对上：`dropped` 猛涨 = 渲染端跟不上，
    /// `decode` 变大 = 解码/转图慢了，两者都不动而画面不动 = 引擎没在发帧。
    ///
    /// 只写日志、不改状态，所以放在心跳里安全。
    fn log_state(&self) {
        let Some(engine) = &self.engine else {
            return;
        };
        let shared = engine.shared();
        let frames = shared.frames.load(std::sync::atomic::Ordering::Relaxed);
        let dropped = shared.dropped.load(std::sync::atomic::Ordering::Relaxed);
        let decode_us = shared.decode_us.load(std::sync::atomic::Ordering::Relaxed);
        let total = frames + dropped;
        let per_frame = if total > 0 {
            decode_us as f64 / total as f64 / 1000.0
        } else {
            0.0
        };
        trace::info(
            self.session,
            format!(
                "state pos={:.3}s clock={:.3}s dur={:.1}s playing={} ended={} rate={:.2} \
                 vol={:.2} mute={} frames={frames} dropped={dropped} decode={per_frame:.1}ms \
                 gap_max={:.0}ms gap50={} loop={} fullscreen={}",
                self.position,
                shared.clock(),
                self.duration(),
                self.playing,
                self.ended,
                self.rate.value(),
                self.volume,
                self.muted,
                self.gaps.max_ms,
                self.gaps.over_50,
                self.loop_list,
                self.fullscreen,
            ),
        );
    }

    /// 记一帧的到达间隔。只写统计，不影响播放。
    fn track_frame_gap(&mut self) {
        let now = Instant::now();
        if let Some(last) = self.gaps.last {
            let gap = now.saturating_duration_since(last).as_secs_f64() * 1000.0;
            self.gaps.max_ms = self.gaps.max_ms.max(gap);
            if gap > 50.0 {
                self.gaps.over_50 += 1;
            }
        }
        self.gaps.last = Some(now);
    }

    /// 键盘快捷键。全局只在这里把按键翻译成动作。
    fn on_key(&mut self, event: &KeyDownEvent, window: &mut Window, cx: &mut Context<Self>) {
        // AltGr 在 Windows 上是 Ctrl+Alt：输入法的组合键不该被当成 Ctrl+W 关窗
        let Some(chord) = shortcuts::chord(
            &event.keystroke.key,
            event.keystroke.modifiers.control,
            event.keystroke.modifiers.alt,
        ) else {
            return;
        };
        let Some(action) = self.keys.match_key(&chord).and_then(Action::from_id) else {
            // 键位表里没有这个键：用户"按了没反应"时，这行是唯一证据
            trace::info(self.session, format!("key {chord} -> 未绑定"));
            return;
        };
        // 任意命中的按键都算活动：控件出现，全屏藏掉的光标回来
        self.bump_activity();
        match action {
            Action::TogglePlay => {
                self.toggle_play_or_replay();
            }
            Action::SeekBack => self.seek_by(-SEEK_STEP),
            Action::SeekForward => self.seek_by(SEEK_STEP),
            Action::VolumeUp => self.volume_by(VOLUME_STEP),
            Action::VolumeDown => self.volume_by(-VOLUME_STEP),
            Action::Mute => self.toggle_mute(),
            Action::SpeedDown => {
                let next = self.rate.step(false);
                self.set_speed(next, true);
            }
            Action::SpeedUp => {
                let next = self.rate.step(true);
                self.set_speed(next, true);
            }
            Action::PrevFile => self.advance(-1, false, cx),
            Action::NextFile => self.advance(1, false, cx),
            Action::ToggleLoop => self.toggle_loop(),
            Action::Capture => self.capture(cx),
            Action::OpenExternal => self.open_external(cx),
            Action::OpenFile => self.open_file(cx),
            Action::Fullscreen => self.toggle_fullscreen(window),
            Action::Escape => self.escape(window),
            Action::Close => self.close_window(window),
        }
        trace::info(
            self.session,
            format!(
                "key {chord} -> {action:?} pos={:.3}s playing={} rate={:.2} volume={:.2}",
                self.position,
                self.playing,
                self.rate.value(),
                self.volume
            ),
        );
        cx.notify();
    }

    /// 新的用户活动：控件重新可见，光标还回来。返回控件是否从隐藏变可见。
    fn bump_activity(&mut self) -> bool {
        let was_visible = self.autohide.visible();
        self.autohide.bump(Instant::now());
        vlite_platform::cursor::set_hidden(false);
        !was_visible
    }

    /// 空格 / 画布单击 / 播放按钮：播放↔暂停；已播完则从 0 重播。
    /// 返回是否翻转了播放状态（双击撤销用）。
    fn toggle_play_or_replay(&mut self) -> bool {
        if self.ended {
            self.replay();
            return true;
        }
        let Some(engine) = &self.engine else {
            return false;
        };
        let next = !self.playing;
        engine.set_playing(next);
        self.playing = next;
        // 暂停即落盘：用户按了暂停就关窗时，不依赖 10 秒周期线程
        if !next {
            record_progress(self.session, &self.path, self.position, self.duration());
        }
        trace::info(
            self.session,
            format!(
                "play/pause -> {} at {:.3}s",
                if next { "play" } else { "pause" },
                self.position
            ),
        );
        true
    }

    /// 播完之后的重播。解码 / 音频线程在 EOS 后留在原地等 seek，
    /// 所以这里只是 seek(0) + 恢复播放，不重建 reader，不空一拍界面。
    fn replay(&mut self) {
        let Some(engine) = &self.engine else {
            return;
        };
        self.seek_gen = engine.seek(0.0);
        engine.set_playing(true);
        self.playing = true;
        self.ended = false;
        self.position = 0.0;
        trace::info(
            self.session,
            format!("replay from 0 rate={}", self.rate.value()),
        );
    }

    /// 方向键：按 ±[`SEEK_STEP`] 秒跳转，夹在 0..=时长内。
    fn seek_by(&mut self, delta: f64) {
        let duration = self.duration();
        let raw = self.position + delta;
        let target = if duration > 0.0 {
            raw.clamp(0.0, duration)
        } else {
            raw.max(0.0)
        };
        self.seek_to(target);
        // 跳转没有视觉参照（尤其在暂停时），给一条位置提示
        self.show_position_notice();
    }

    /// 跳到指定位置。方向键、进度条、重播都走这一个入口。
    fn seek_to(&mut self, target: f64) {
        let Some(engine) = &self.engine else {
            return;
        };
        self.seek_gen = engine.seek(target);
        self.position = target;
        // 离开结尾画面：播放键回到"播放"，ended 状态就此结束
        self.ended = false;
        trace::info(
            self.session,
            format!(
                "seek target={target:.3}s gen={} playing={}",
                self.seek_gen, self.playing
            ),
        );
    }

    /// 上下键：音量 ±[`VOLUME_STEP`]。改完立刻持久化，
    /// 多开窗口各自独立，但新窗口取最后一次落盘值。
    fn volume_by(&mut self, delta: f32) {
        let next = (self.volume + delta).clamp(0.0, 1.0);
        trace::info(
            self.session,
            format!("volume {:.2} -> {next:.2}", self.volume),
        );
        self.set_volume(next);
        self.show_volume_notice();
        save_volume(self.session, next);
    }

    /// 只改本窗口与引擎的音量，不写盘（拖动中每帧都调）。
    fn set_volume(&mut self, value: f32) {
        self.volume = value.clamp(0.0, 1.0);
        if let Some(engine) = &self.engine {
            engine.set_volume(self.volume);
        }
    }

    /// `M` / 音量按钮：静音开关。
    fn toggle_mute(&mut self) {
        self.muted = !self.muted;
        if let Some(engine) = &self.engine {
            engine.set_muted(self.muted);
        }
        trace::info(self.session, format!("mute -> {}", self.muted));
        self.show_volume_notice();
    }

    /// 切倍速的**唯一入口**：改 UI 状态 + 广播引擎 + 落盘，可选弹一条提示。
    /// 键盘逐档调要提示；浮层里点选不提示（高亮本身就是反馈）。
    fn set_speed(&mut self, speed: Speed, notice: bool) {
        self.rate = speed;
        if let Some(engine) = &self.engine {
            engine.set_speed(speed);
        }
        save_speed(self.session, speed);
        if notice {
            self.show_rate_notice();
        }
    }

    /// 倍速按钮：开合档位浮层（键位仍然逐档调，到端点停住）。
    fn toggle_rate_menu(&mut self) {
        self.rate_menu = !self.rate_menu;
        trace::info(self.session, format!("rate menu -> {}", self.rate_menu));
    }

    /// 浮层里选了一档：立即生效并收起。
    fn pick_speed(&mut self, speed: Speed) {
        self.set_speed(speed, false);
        self.rate_menu = false;
    }

    /// 画布右键：在光标处打开菜单。倍速浮层先收起，两层浮层不该同时开着。
    fn on_canvas_right_click(&mut self, event: &MouseDownEvent, cx: &mut Context<Self>) {
        self.rate_menu = false;
        self.context_menu = Some(event.position);
        self.bump_activity();
        trace::info(
            self.session,
            format!(
                "context menu at {:.0},{:.0}",
                event.position.x, event.position.y
            ),
        );
        cx.notify();
    }

    /// 右键菜单里的动作。菜单项与这里的分发同表，漏接线会立刻显形。
    fn run_menu(&mut self, action: MenuAction, window: &mut Window, cx: &mut Context<Self>) {
        self.context_menu = None;
        self.bump_activity();
        match action {
            MenuAction::PlayPause => {
                self.toggle_play_or_replay();
            }
            MenuAction::PrevFile => self.advance(-1, false, cx),
            MenuAction::NextFile => self.advance(1, false, cx),
            // 复用底栏那个浮层，不另做一套选档 UI
            MenuAction::Rate => self.rate_menu = true,
            MenuAction::Mute => self.toggle_mute(),
            MenuAction::ToggleLoop => self.toggle_loop(),
            MenuAction::Capture => self.capture(cx),
            MenuAction::Fullscreen => self.toggle_fullscreen(window),
            MenuAction::OpenFile => self.open_file(cx),
            MenuAction::OpenExternal => self.open_external(cx),
            MenuAction::Reveal => self.reveal_in_folder(),
            MenuAction::CopyPath => self.copy_path(),
        }
        trace::info(self.session, format!("menu {action:?}"));
        cx.notify();
    }

    /// 在资源管理器中选中当前文件。失败只提示，不动播放状态。
    fn reveal_in_folder(&mut self) {
        if !vlite_platform::shell::reveal(&self.path) {
            self.show_notice("无法打开所在文件夹".to_string());
        }
    }

    /// 复制当前文件路径（发给别人、贴进命令行都常用）。
    fn copy_path(&mut self) {
        if vlite_platform::clipboard::set_text(&self.path.display().to_string()) {
            self.show_notice("已复制文件路径".to_string());
        } else {
            self.show_notice("复制失败".to_string());
        }
    }

    /// 音量提示。静音时说明"静音"，否则报百分比——上下键连按时这条会被顶掉。
    fn show_volume_notice(&mut self) {
        let text = if self.muted {
            "静音".to_string()
        } else {
            format!("音量 {:.0}%", self.volume * 100.0)
        };
        self.show_notice(text);
    }

    /// 倍速提示。
    fn show_rate_notice(&mut self) {
        self.show_notice(format!("倍速 {}", seekbar::format_rate(self.rate.value())));
    }

    /// 位置提示：`当前 / 总长`。跳转与滚轮快进都用它。
    fn show_position_notice(&mut self) {
        self.show_notice(format!(
            "{} / {}",
            seekbar::format_time(self.position),
            seekbar::format_time(self.duration())
        ));
    }

    /// 显示一次性提示，[`controls::NOTICE_LIFETIME`] 后由心跳线程清除。
    fn show_notice(&mut self, text: String) {
        self.notice = Some(text);
        // 新提示顶掉旧的：deadline 一刷新，旧到期时刻自然失效
        self.notice_deadline = Some(Instant::now() + controls::NOTICE_LIFETIME);
    }

    /// 同目录上 / 下一个视频。`wrap` 只有连播时为真——手动翻页到头就停住，
    /// 免得用户以为按错了。
    fn advance(&mut self, step: isize, wrap: bool, cx: &mut Context<Self>) {
        let Some(dir) = self.path.parent().map(Path::to_path_buf) else {
            self.show_notice("找不到文件所在目录".to_string());
            cx.notify();
            return;
        };
        let list = playlist::siblings(&dir, is_video);
        let Some(next) = playlist::neighbor(&list, &self.path, step, wrap) else {
            let text = if step > 0 {
                "已经是最后一个视频"
            } else {
                "已经是第一个视频"
            };
            self.show_notice(text.to_string());
            cx.notify();
            return;
        };
        trace::info(
            self.session,
            format!("advance step={step} to={}", next.display()),
        );
        self.switch_to(next, cx);
    }

    /// 连播开关。存进配置：连着看剧集的人不希望每集都重新点一次。
    fn toggle_loop(&mut self) {
        self.loop_list = !self.loop_list;
        trace::info(self.session, format!("loop -> {}", self.loop_list));
        self.show_notice(if self.loop_list {
            "连播：播完自动下一个".to_string()
        } else {
            "连播已关闭".to_string()
        });
        save_loop(self.session, self.loop_list);
    }

    /// 可截的那一帧。错误面板盖住画面时不算——存下来的会是用户根本没看见的旧帧。
    fn capturable_frame(&self) -> Option<Arc<RenderImage>> {
        if self.error_message().is_some() {
            return None;
        }
        self.frame.clone()
    }

    /// 截图：当前帧写 PNG 到视频同目录，提示里带上文件名。
    ///
    /// **编码与写盘在后台线程**：PNG 的 deflate 在 4K 上能到半秒，放在按键回调里
    /// 就是"按一下卡一下"。帧本身是 `Arc<RenderImage>`，直接搬进线程即可（不拷
    /// 像素，UI 线程只多一次 Arc 计数），`as_bytes` 在那里读。
    fn capture(&mut self, cx: &mut Context<Self>) {
        let Some(frame) = self.capturable_frame() else {
            self.show_notice("当前没有可截的画面".to_string());
            return;
        };
        let dir = self
            .path
            .parent()
            .map(Path::to_path_buf)
            .unwrap_or_else(|| PathBuf::from("."));
        let stem = self
            .path
            .file_stem()
            .map(|s| s.to_string_lossy().to_string())
            .unwrap_or_else(|| "frame".to_string());
        let at = self.position;
        self.show_notice("正在保存截图…".to_string());
        cx.notify();

        let (tx, rx) = smol::channel::bounded(1);
        std::thread::spawn(move || {
            let size = frame.size(0);
            let saved = match frame.as_bytes(0) {
                Some(bytes) => {
                    capture::write_bgra(bytes, size.width.0, size.height.0, &dir, &stem, at)
                }
                None => Err("当前没有画面".to_string()),
            };
            let _ = tx.send_blocking(saved);
        });
        cx.spawn(async move |entity, cx| {
            let saved = rx
                .recv()
                .await
                .unwrap_or_else(|_| Err("截图线程异常退出".to_string()));
            let _ = entity.update(cx, |this, cx| {
                match saved {
                    Ok(path) => {
                        trace::info(
                            this.session,
                            format!("capture saved path={}", path.display()),
                        );
                        let name = path
                            .file_name()
                            .map(|n| n.to_string_lossy().to_string())
                            .unwrap_or_default();
                        this.show_notice(format!("已保存截图 {name}"));
                    }
                    Err(e) => {
                        trace::warn(this.session, format!("capture failed: {e}"));
                        this.show_notice(format!("截图失败：{e}"));
                    }
                }
                cx.notify();
            });
        })
        .detach();
    }

    /// 打不开时换别的播放器：走系统的"打开方式"对话框。
    ///
    /// 不能走"用默认程序打开"——mp4/mkv 的默认程序多半就是 VLite 自己，
    /// 那样只会再开一个同样报错的窗口。
    ///
    /// 对话框必须**在后台线程弹**（AGENTS 第 6 节）：`SHOpenWithDialog` 是模态的，
    /// 在 UI 线程调用会把整个窗口冻到用户选完为止。所以照查看器的写法，
    /// 后台线程跑完把结果丢回 channel，UI 线程只负责改状态。
    fn open_external(&mut self, cx: &mut Context<Self>) {
        if self.engine.is_some() && self.error_message().is_none() {
            self.show_notice("正在正常播放，不需要换播放器".to_string());
            return;
        }
        // 对话框已经开着时再按一次不该叠第二个
        if self.dialog_busy {
            return;
        }
        self.dialog_busy = true;
        self.show_notice("正在打开「打开方式」…".to_string());
        cx.notify();

        let path = self.path.clone();
        let session = self.session;
        let (tx, rx) = smol::channel::bounded(1);
        std::thread::spawn(move || {
            let ok = vlite_platform::shell::open_with_dialog(&path);
            let _ = tx.send_blocking(ok);
        });
        cx.spawn(async move |entity, cx| {
            let ok = rx.recv().await.unwrap_or(false);
            trace::info(session, format!("open external ok={ok}"));
            let _ = entity.update(cx, |this, cx| {
                // 对话框线程无论成败都要解开闸门，否则一次失败就永久锁死 O 键
                this.dialog_busy = false;
                if ok {
                    this.notice = None;
                    this.notice_deadline = None;
                } else {
                    this.show_notice("没能唤起「打开方式」".to_string());
                }
                cx.notify();
            });
        })
        .detach();
    }

    /// Ctrl+O：选别的视频在当前窗口打开。
    ///
    /// 同 `open_external`：文件对话框也是模态的，必须在后台线程弹。
    /// 选完直接换片（不新开窗口），与拖入文件的行为一致。
    fn open_file(&mut self, cx: &mut Context<Self>) {
        if self.dialog_busy {
            return;
        }
        self.dialog_busy = true;
        let (tx, rx) = smol::channel::bounded(1);
        std::thread::spawn(move || {
            let picked = vlite_platform::dialog::pick_video(&["mp4", "mkv"]);
            let _ = tx.send_blocking(picked);
        });
        cx.spawn(async move |entity, cx| {
            let picked = rx.recv().await.ok().flatten();
            let _ = entity.update(cx, |this, cx| {
                // 取消不是错误：闸门照样要打开，否则 Ctrl+O 只能用一次
                this.dialog_busy = false;
                if let Some(path) = picked {
                    this.switch_to(path, cx);
                }
                cx.notify();
            });
        })
        .detach();
    }

    /// 滚轮：默认调音量，Shift + 滚轮快进 / 快退。
    ///
    /// 累积量按"行"算：触控板一次只给零点几行，直接换算会把音量抖成阶梯。
    /// 满一行才走一档，按键与滚轮的手感就一致了。
    fn on_wheel(&mut self, event: &ScrollEvent, cx: &mut Context<Self>) {
        let steps = self.take_wheel_steps(wheel_lines(event));
        if steps == 0.0 {
            return;
        }
        if event.modifiers.shift {
            self.seek_by(steps * SEEK_STEP);
        } else {
            self.volume_by(steps as f32 * VOLUME_STEP);
        }
        self.bump_activity();
        cx.notify();
    }

    /// 光标停在进度条上：滚轮直接快进 / 快退。
    ///
    /// 在进度条上滚轮却改音量是反直觉的——用户指着进度条，改的应该是"位置"。
    fn on_seek_wheel(&mut self, event: &ScrollEvent, cx: &mut Context<Self>) {
        let steps = self.take_wheel_steps(wheel_lines(event));
        if steps == 0.0 {
            return;
        }
        self.seek_by(steps * SEEK_STEP);
        self.bump_activity();
        cx.notify();
    }

    /// 光标停在音量条上：滚轮只调音量，与在这条上拖动一致。
    fn on_volume_wheel(&mut self, event: &ScrollEvent, cx: &mut Context<Self>) {
        let steps = self.take_wheel_steps(wheel_lines(event));
        if steps == 0.0 {
            return;
        }
        self.volume_by(steps as f32 * VOLUME_STEP);
        self.bump_activity();
        cx.notify();
    }

    /// 滚轮累积到整行才走一档，返回本次应该走的档数（可能是小数：触控板斜坡）。
    fn take_wheel_steps(&mut self, lines: f64) -> f64 {
        self.wheel_acc += lines;
        let mut steps = 0.0;
        while self.wheel_acc.abs() >= 1.0 {
            let direction = self.wheel_acc.signum();
            self.wheel_acc -= direction;
            steps += direction;
        }
        steps
    }

    /// 全屏开关：系统侧状态在平台任务里翻转，`sync_fullscreen` 下一帧同步。
    fn toggle_fullscreen(&mut self, window: &mut Window) {
        self.bump_activity();
        window.toggle_fullscreen();
    }

    /// 每帧把平台的真实全屏状态同步过来。系统侧的按钮 / Esc / 平台事件
    /// 都会改它，只有这里看得到；退全屏必须还光标、叫回控件。
    fn sync_fullscreen(&mut self, window: &Window) {
        let fullscreen = window.is_fullscreen();
        if fullscreen == self.fullscreen {
            return;
        }
        self.fullscreen = fullscreen;
        trace::info(self.session, format!("fullscreen -> {fullscreen}"));
        if !fullscreen {
            // 隐藏权只归本窗口：退出全屏不还，别的窗口和桌面都会没有光标
            vlite_platform::cursor::set_hidden(false);
            self.autohide.bump(Instant::now());
        }
    }

    /// 沿用上次关窗时的全屏状态。只消费一次，且探测失败时不进全屏——
    /// 把一块"无法播放"的面板摆成满屏没有任何好处。
    fn apply_open_fullscreen(&mut self, window: &mut Window) {
        if !self.open_fullscreen {
            return;
        }
        self.open_fullscreen = false;
        if self.error_message().is_some() {
            return;
        }
        window.toggle_fullscreen();
    }

    /// 后台探测回来的新视频尺寸 → 调整窗口比例。只调一次。
    fn apply_pending_refit(&mut self, window: &mut Window) {
        let Some(info) = self.pending_refit.take() else {
            return;
        };
        self.fit_window_to(Some(info), window);
    }

    /// Esc：全屏时先退全屏，否则关窗（分两层，避免一次误按直接关掉视频）。
    fn escape(&mut self, window: &mut Window) {
        // 浮层是"最上面一层"，Esc 先收它，再谈全屏 / 关窗
        if self.rate_menu || self.context_menu.is_some() {
            self.rate_menu = false;
            self.context_menu = None;
            return;
        }
        if window.is_fullscreen() {
            self.bump_activity();
            window.toggle_fullscreen();
            return;
        }
        self.close_window(window);
    }

    /// 画布单击 / 双击：单击翻转播放；双击切全屏，并把第一击的翻转撤回去
    /// （净效果只有全屏，不会"暂停一下又恢复"）。
    fn on_canvas_click(
        &mut self,
        event: &MouseDownEvent,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        // 浮层开着时，点画面只负责把它收起来——顺手翻播放会让人以为点错了
        if self.rate_menu || self.context_menu.is_some() {
            self.rate_menu = false;
            self.context_menu = None;
            self.last_click_at = None;
            self.bump_activity();
            cx.notify();
            return;
        }
        let now = Instant::now();
        let within = self
            .last_click_at
            .is_some_and(|at| now.saturating_duration_since(at) <= DOUBLE_CLICK);
        if event.click_count >= 2 && within {
            if self.last_click_toggled_play {
                self.toggle_play_or_replay();
            }
            self.last_click_at = None;
            self.last_click_toggled_play = false;
            self.toggle_fullscreen(window);
        } else {
            self.last_click_at = Some(now);
            self.last_click_toggled_play = self.toggle_play_or_replay();
        }
        self.bump_activity();
        cx.notify();
    }

    /// 根节点鼠标移动：唤出控件；拖动进度条期间**只更新预览位置，不请求缩略图，不真正 seek**。
    /// 缩略图在鼠标抬起后由 `commit_seek` 统一请求，避免拖动期间频繁解码导致卡顿。
    /// 真正的 seek 在 `commit_seek`（鼠标抬起）里执行，避免拖动时频繁重定位两条解码线程导致卡顿。
    fn on_mouse_move(&mut self, event: &MouseMoveEvent, cx: &mut Context<Self>) {
        let mut dirty = self.bump_activity();
        if self.seek_dragging {
            if event.pressed_button == Some(MouseButton::Left) {
                if let Some(target) = self.seek_target_at(event.position.x) {
                    if self.seek_preview != Some(target) {
                        self.seek_preview = Some(target);
                        dirty = true;
                    }
                }
            } else {
                // 松手发生在窗口外：这里补一次收尾，别让预览永远挂着
                self.commit_seek();
                dirty = true;
            }
        } else if self.volume_dragging {
            if event.pressed_button == Some(MouseButton::Left) {
                if let Some(value) = self.volume_target_at(event.position.x) {
                    if self.volume_preview != Some(value) {
                        self.volume_preview = Some(value);
                        self.set_volume(value);
                        dirty = true;
                    }
                }
            } else {
                self.commit_volume();
                dirty = true;
            }
        }
        if dirty {
            cx.notify();
        }
    }

    /// 鼠标抬起：拖动收尾。进度条这时才 seek，音量这时才落盘。
    fn on_mouse_up(&mut self, cx: &mut Context<Self>) {
        if self.seek_dragging {
            self.commit_seek();
            cx.notify();
        } else if self.volume_dragging {
            self.commit_volume();
            cx.notify();
        }
    }

    /// 进度条按下：开始拖动，只记录预览位置，**不请求缩略图**。
    /// 缩略图在 `commit_seek`（鼠标抬起）里统一请求，避免拖动期间频繁解码导致卡顿。
    ///
    /// 关键修复：当 seekbar_bounds 已就绪时，正常进入带冻结的拖动模式；
    /// 否则回退到**有限制的拖动模式**（无冻结，使用默认宽度估算），
    /// 确保用户点击永有反应，避免"点进度条视频暂停但拖不动"的尴尬。
    fn on_seekbar_down(&mut self, event: &MouseDownEvent, cx: &mut Context<Self>) {
        // 先尝试使用真实 bounds 计算目标位置
        if let Some(target) = self.seek_target_at(event.position.x) {
            // bounds 就绪：带冻结的完整拖动体验
            self.seek_dragging = true;
            self.freeze_for_drag();
            self.seek_preview = Some(target);
            self.bump_activity();
            cx.notify();
        } else if self.seekbar_bounds.is_some() {
            // bounds 已就绪但点击位置外（罕见），同样进入有限制拖动
            self.seek_dragging = true;
            self.freeze_for_drag();
            self.seek_preview = None;
            self.bump_activity();
            cx.notify();
        } else {
            // bounds 未就绪（首帧前点击）：回退到**有限制拖动**
            // 使用默认宽度估算（控件条典型宽度 ~800px），避免完全无反应
            self.seek_dragging = true;
            // 不调用 freeze_for_drag，避免首帧前视频永久暂停
            // 使用较宽的默认搜索区域容olerate 初始位置未知
            self.seek_preview = None;
            self.bump_activity();
            cx.notify();
        }
    }

    /// 窗口横坐标 → 进度条上的目标秒数。还没量到矩形（首帧）时不响应。
    fn seek_target_at(&self, x: Pixels) -> Option<f64> {
        let bounds = self.seekbar_bounds?;
        let width = f64::from(bounds.size.width.as_f32()) - 2.0 * f64::from(seekbar::PAD);
        if width <= 0.0 {
            return None;
        }
        let offset = f64::from(x.as_f32() - bounds.left().as_f32() - seekbar::PAD);
        Some(seekbar::seconds_at(offset, width, self.duration()))
    }

    /// 进度条拖动收尾：鼠标抬起才真正 seek。
    fn commit_seek(&mut self) {
        self.seek_dragging = false;
        self.thumbs.live_second = None;
        self.thumbs.last_live = None;
        let Some(target) = self.seek_preview.take() else {
            self.resume_after_drag();
            return;
        };
        self.seek_to(target);
        self.resume_after_drag();
        // 拖动结束即记账：暂停中拖完立刻关窗也不会丢这一段
        record_progress(self.session, &self.path, target, self.duration());
    }

    /// 渲染时量到的进度条矩形。鼠标事件靠它把窗口坐标换成比例。
    fn record_seekbar_bounds(&mut self, bounds: Bounds<Pixels>, cx: &mut Context<Self>) {
        if self.seekbar_bounds == Some(bounds) {
            return;
        }
        self.seekbar_bounds = Some(bounds);
        // 首帧还没量到宽度，填充为 0；量到后补一帧把进度画出来
        cx.notify();
    }

    /// 音量条按下：开始拖动，拖动中即时听到音量变化，抬手才写配置。
    fn on_volume_down(&mut self, event: &MouseDownEvent, cx: &mut Context<Self>) {
        self.volume_dragging = true;
        if let Some(value) = self.volume_target_at(event.position.x) {
            self.volume_preview = Some(value);
            self.set_volume(value);
        }
        self.bump_activity();
        cx.notify();
    }

    /// 窗口横坐标 → 0..=1 的音量。首帧还没量到矩形时不响应。
    fn volume_target_at(&self, x: Pixels) -> Option<f32> {
        let bounds = self.volume_bounds?;
        let width = f64::from(bounds.size.width.as_f32()) - 2.0 * f64::from(seekbar::PAD);
        if width <= 0.0 {
            return None;
        }
        let offset = f64::from(x.as_f32() - bounds.left().as_f32() - seekbar::PAD);
        Some(seekbar::fraction(offset, width) as f32)
    }

    /// 音量拖动收尾：抬手才落盘，避免拖动过程连续写盘。
    fn commit_volume(&mut self) {
        self.volume_dragging = false;
        let Some(value) = self.volume_preview.take() else {
            return;
        };
        trace::info(self.session, format!("volume drag commit {value:.2}"));
        self.set_volume(value);
        save_volume(self.session, value);
    }

    /// 布局完成后记下音量条矩形，鼠标换算音量靠它。
    fn record_volume_bounds(&mut self, bounds: Bounds<Pixels>, cx: &mut Context<Self>) {
        if self.volume_bounds == Some(bounds) {
            return;
        }
        self.volume_bounds = Some(bounds);
        cx.notify();
    }

    /// 控件条按钮的分发：先记活动，再执行。
    fn on_control(&mut self, action: ControlAction, window: &mut Window, cx: &mut Context<Self>) {
        self.bump_activity();
        self.context_menu = None;
        match action {
            ControlAction::PlayPause => {
                self.toggle_play_or_replay();
            }
            ControlAction::Rate => self.toggle_rate_menu(),
            ControlAction::Loop => self.toggle_loop(),
            ControlAction::Capture => self.capture(cx),
            ControlAction::Mute => self.toggle_mute(),
            ControlAction::Fullscreen => self.toggle_fullscreen(window),
        }
        trace::info(
            self.session,
            format!(
                "control {action:?} pos={:.3}s playing={} rate={:.2} volume={:.2}",
                self.position,
                self.playing,
                self.rate.value(),
                self.volume
            ),
        );
        cx.notify();
    }

    /// 拖入视频：当前窗口换片，不新开窗口（与多开设计一致）。
    /// 非视频文件只提示，不动正在播的画面。
    ///
    /// 换片不再需要窗口：窗口比例由后台探测结果驱动（见 `pending_refit`）。
    fn on_drop_paths(
        &mut self,
        paths: &ExternalPaths,
        _window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let Some(path) = paths.0.iter().find(|p| is_video(p)).cloned() else {
            trace::warn(self.session, "drop rejected: no video file");
            self.show_notice("拖入的内容不是视频".to_string());
            cx.notify();
            return;
        };
        trace::info(
            self.session,
            format!("drop accepted path={}", path.display()),
        );
        self.switch_to(path, cx);
    }

    /// 停掉旧片：先把当前进度记下来，再停两个线程。
    /// 顺序反了的话线程还会继续推进时钟，写进去的位置就不准了。
    fn teardown_playback(&mut self) {
        if self.engine.is_some() {
            record_progress(self.session, &self.path, self.position, self.duration());
        }
        if let Some(mut saver) = self.progress_saver.take() {
            saver.stop();
        }
        if let Some(mut engine) = self.engine.take() {
            engine.stop();
        }
    }

    /// 当前窗口换片：先切到"正在打开"，探测放后台线程，结果回来再起引擎。
    ///
    /// 探测要打开文件、枚举流、读时长——网络盘上能到几百毫秒。同步做会把整个
    /// 窗口冻住（拖入文件后画面定格、标题也不变），用户以为"卡死了"。后台做则
    /// 立刻换成新片名 + 加载态，探测回来再起播、并按新视频比例调窗口。
    fn switch_to(&mut self, path: PathBuf, cx: &mut Context<Self>) {
        if path == self.path {
            // 连播绕回同一个文件（目录里只有一个）：当作重播，别停在末帧
            if self.ended {
                self.replay();
            }
            cx.notify();
            return;
        }
        self.teardown_playback();
        // 先读一次干净配置：续播点要看它，写回最近文件也不能拿旧副本覆盖
        // 别的窗口刚写的东西
        let current = Config::load();
        let start_at = progress::resume_point(&current, &path).unwrap_or(0.0);
        let mut config = current;
        config.add_recent(path.clone());
        vlite_core::config::save_detached(config);
        trace::info(
            self.session,
            format!("switch from={} to={}", self.path.display(), path.display()),
        );
        // 先切界面：标题、加载态、进度归零。此时还没有 info，窗口比例下一帧再改
        self.reset_for(&path, None, None, start_at);
        cx.notify();
        self.spawn_probe(cx);
    }

    /// 后台探测当前 `self.path`，结果回来走 [`Self::start_probed`]。
    ///
    /// 开窗与换片共用这一条路径。结果要带**代数 + 路径**双重校验：探测期间
    /// 用户很可能又翻了一部片子，晚到的旧结果会把新片的状态覆盖掉。
    fn spawn_probe(&mut self, cx: &mut Context<Self>) {
        let path = self.path.clone();
        let session = self.session;
        let gen = self.player_gen;
        let probe_path = path.clone();
        let (tx, rx) = smol::channel::bounded(1);
        std::thread::spawn(move || {
            let _ = tx.send_blocking(vlite_platform::media::probe(&probe_path));
        });
        cx.spawn(async move |entity, cx| {
            let result = rx
                .recv()
                .await
                .unwrap_or_else(|_| Err(MediaError::new("探测线程异常退出")));
            let _ = entity.update(cx, |this, cx| {
                if this.player_gen != gen || this.path != path {
                    trace::info(session, "probe result dropped as stale");
                    return;
                }
                this.start_probed(result, cx);
            });
        })
        .detach();
    }

    /// 后台探测结果落地：成功就起引擎并排队一次窗口比例调整，失败就画错误面板。
    fn start_probed(&mut self, result: Result<MediaInfo, MediaError>, cx: &mut Context<Self>) {
        match result {
            Ok(info) => {
                self.info = Some(info);
                self.start_error = None;
                self.start_thumbs();
                let start_at = self.position;
                let (engine, saver, playing) = launch_engine(
                    &self.path,
                    Some(info),
                    start_at,
                    self.volume,
                    self.rate,
                    self.session,
                );
                self.engine = engine;
                self.progress_saver = saver;
                self.playing = playing;
                // 新引擎有自己的事件通道，下一帧要重挂事件泵
                self.pump_started = false;
                // 真正 resize 在下一帧 `render` 里做（这里拿不到 &mut Window）
                self.pending_refit = Some(info);
                trace::info(
                    self.session,
                    format!(
                        "probe ok {}x{} duration={:.3}s start={start_at:.3}s audio={}",
                        info.width, info.height, info.duration, info.has_audio
                    ),
                );
            }
            Err(e) => {
                let reason = friendly_error(&e);
                trace::error(self.session, format!("probe failed: {reason}"));
                self.start_error = Some(reason);
                self.playing = false;
            }
        }
        cx.notify();
    }

    /// 换片后让窗口贴合新视频的比例。
    ///
    /// 记忆的窗口尺寸属于"上次那个视频"：拖进来一部竖屏片子还留在横窗口里，
    /// 左右两片大黑边，看着像窗口坏了。比例差得不多时**什么都不做**——
    /// 用户拖过的尺寸是明确意愿，不该为 4% 的差异去改它。
    fn fit_window_to(&mut self, info: Option<MediaInfo>, window: &mut Window) {
        if self.fullscreen {
            return;
        }
        let Some(info) = info else { return };
        let bounds = window.window_bounds().get_bounds();
        let current = (bounds.size.width.as_f32(), bounds.size.height.as_f32());
        let area = vlite_platform::window::monitor_under_cursor().work_logical();
        let Some((w, h)) =
            crate::descriptor::refit_window(current, (info.width, info.height), area)
        else {
            return;
        };
        trace::info(
            self.session,
            format!(
                "window refit {:.0}x{:.0} -> {w:.0}x{h:.0}",
                current.0, current.1
            ),
        );
        window.resize(size(px(w), px(h)));
    }

    /// 换片后的公共状态重置：探测失败也照样保留错误面板。
    fn reset_for(
        &mut self,
        path: &Path,
        info: Option<MediaInfo>,
        start_error: Option<String>,
        start_at: f64,
    ) {
        self.path = path.to_path_buf();
        self.title = player_title(path);
        self.info = info;
        self.start_error = start_error;
        self.error = None;
        // 上一部片子的末帧同样要从图集里摘掉：只丢 `Arc` 的话贴图还留着，
        // 换一次片漏一张（与逐帧泄漏同一个坑，只是频率低得多）
        if let Some(old) = self.frame.take() {
            self.retired.push(old);
        }
        self.frames_seen = 0;
        self.gaps = FrameGaps::default();
        self.stop_thumbs();
        self.position = start_at.max(0.0);
        self.seek_gen = 0;
        self.ended = false;
        self.playing = false;
        self.seek_preview = None;
        self.seek_dragging = false;
        self.drag_was_playing = false;
        self.volume_preview = None;
        self.volume_dragging = false;
        self.player_gen += 1;
        self.pump_started = false;
        self.notice = None;
        self.notice_deadline = None;
        // 换片后浮层没有意义了：新片子重新开始，留着只会挡画面
        self.rate_menu = false;
        self.context_menu = None;
        self.autohide.bump(Instant::now());
        let (engine, saver, playing) =
            launch_engine(path, info, start_at, self.volume, self.rate, self.session);
        self.engine = engine;
        self.progress_saver = saver;
        self.playing = playing;
        if start_at > 0.0 {
            self.show_notice("已从上次位置继续".to_string());
        }
    }

    /// 系统任务栏 / Alt-Tab 用的标题：换片后必须同步，
    /// 自绘标题栏看得见新名字，系统标题却还是旧的会很怪。
    fn sync_window_title(&mut self, window: &mut Window) {
        if self.title == self.last_window_title {
            return;
        }
        self.last_window_title = self.title.clone();
        window.set_window_title(&self.title);
    }

    /// 关窗的统一出口：先收尾再移除窗口。顺序反了会让配置写不回、
    /// "已开窗口数"减错，下一个窗口的级联位置就错位。
    fn close_window(&mut self, window: &mut Window) {
        self.finish_close(window);
        window.remove_window();
    }

    /// 关窗收尾：停引擎、记住位置与尺寸，并把"已开窗口数"还回去。
    ///
    /// **幂等**：系统关闭与 Esc 都会走到这里，不做保护计数会被减两次。
    fn finish_close(&mut self, window: &Window) {
        if self.close_done {
            return;
        }
        self.close_done = true;
        trace::info(
            self.session,
            format!(
                "close requested pos={:.3}s duration={:.3}s frames={}",
                self.position,
                self.duration(),
                self.frames_seen
            ),
        );
        // 先停引擎：线程在 ≤5ms 轮询里看到停止标志后退出，join 完不会再
        // 有事件写回来。放到保存之后会让线程在等盘期间继续解码，白白拖慢关窗。
        let had_engine = self.engine.is_some();
        if let Some(mut engine) = self.engine.take() {
            engine.stop();
        }
        // 进度线程停在前一次落盘与关窗之间，最后一条由下面同步写
        if let Some(mut saver) = self.progress_saver.take() {
            saver.stop();
        }
        // 心跳线程跟着窗口走：接收端马上没了，留着只会空转
        self.ticker = None;
        // 缩略图线程也在等文件，关窗前 join 掉，别让它拖到进程退出
        self.stop_thumbs();
        // 全屏藏过的光标必须还回来：线程级显示计数不还，退出后桌面都没光标
        vlite_platform::cursor::set_hidden(false);

        let bounds = window.window_bounds();
        let inner = bounds.get_bounds();
        let duration = self.duration();
        let fullscreen = window.is_fullscreen();
        let mut config = if had_engine {
            with_progress(Config::load(), &self.path, self.position, duration)
        } else {
            Config::load()
        };
        // 全屏时**不能**把窗口几何存下来：那时 `window_bounds` 是整块屏的尺寸，
        // 下次以窗口态打开就会得到一个占满屏幕的窗口（而且再也缩不回去，
        // 因为它是"用户记忆的尺寸"）。几何只在窗口态下记。
        prefs::update(&mut config, |p| {
            if !fullscreen {
                p.pos = Some((inner.origin.x.as_f32(), inner.origin.y.as_f32()));
                p.size = Some((inner.size.width.as_f32(), inner.size.height.as_f32()));
            }
            p.fullscreen = fullscreen;
        });
        save_with_budget(self.session, config);
        trace::info(self.session, "close finished");
        vlite_platform::window::video_closed();
    }
}

/// 关窗保存：在独立线程里写盘，主线程最多等 [`SAVE_BUDGET_MS`]。
///
/// 超时不再直接丢掉这一笔：交回后台队列。单窗口时进程随即退出、多半来不及，
/// 但多开时关掉一个窗口进程还活着，队里那笔会被刷出去——白等一场总比静默
/// 丢进度好。
fn save_with_budget(session: u64, config: Config) {
    let (tx, rx) = std::sync::mpsc::channel();
    let queued = config.clone();
    let spawned = std::thread::Builder::new()
        .name("vlite-video-close-save".into())
        .spawn(move || {
            let _ = tx.send(config.save());
        });
    match rx.recv_timeout(Duration::from_millis(SAVE_BUDGET_MS)) {
        Ok(Err(e)) => trace::error(session, format!("close save failed: {e}")),
        Ok(Ok(())) => trace::info(session, "close save ok"),
        Err(std::sync::mpsc::RecvTimeoutError::Timeout) => {
            trace::warn(session, "close save timeout (1s), queued instead");
            save_detached(queued);
        }
        Err(std::sync::mpsc::RecvTimeoutError::Disconnected) => {
            if spawned.is_err() {
                trace::error(session, "close save failed: cannot spawn saver");
            } else {
                save_detached(queued);
            }
        }
    }
}

/// 音量持久化：重新 load 再只改 `video_volume`，不能拿旧副本覆盖别的窗口
/// 刚写的最近文件或进度。走后台队列，fsync 不冻 UI。
fn save_volume(session: u64, volume: f32) {
    let mut config = Config::load();
    prefs::update(&mut config, |p| p.volume = volume.clamp(0.0, 1.0));
    let saved = prefs::get(&config).volume;
    vlite_core::config::save_detached(config);
    trace::info(session, format!("volume persisted {saved:.2}"));
}

/// 倍速持久化：同 [`save_volume`]，只改自己的字段。
fn save_speed(session: u64, speed: Speed) {
    let mut config = Config::load();
    prefs::update(&mut config, |p| p.rate = speed.value() as f32);
    let saved = prefs::get(&config).rate;
    vlite_core::config::save_detached(config);
    trace::info(session, format!("speed persisted {saved:.2}"));
}

/// 连播开关持久化。
fn save_loop(session: u64, on: bool) {
    let mut config = Config::load();
    prefs::update(&mut config, |p| p.loop_play = on);
    vlite_core::config::save_detached(config);
    trace::info(session, format!("loop persisted {on}"));
}

impl Render for Player {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        self.install_hooks(window, cx);
        // 退役的帧只能在这里摘（要窗口），见 `flush_retired`
        self.flush_retired(window, cx);
        // 先同步系统全屏状态，再决定要不要按比例改窗口：刚进全屏那一帧
        // `self.fullscreen` 还是旧值，反过来的话会给全屏窗口改尺寸
        self.sync_fullscreen(window);
        // 后台探测回来的换片尺寸、以及"上次是全屏"的沿用，都只能在能拿到
        // `&mut Window` 的地方做——先定窗口几何，再进全屏，顺序不能反
        self.apply_pending_refit(window);
        self.apply_open_fullscreen(window);
        self.sync_window_title(window);
        let p = Palette::new(&*cx);
        let stage = self.render_stage(&p);
        let notice = self.render_notice(&p);
        let controls = self.render_controls(&p, window, cx);
        let menu = self.render_rate_menu(&p, cx);
        let context = self.render_context_menu(&p, window, cx);
        let thumb = self.render_seek_thumb(&p);
        let overlays = [menu, context, thumb].into_iter().flatten().collect();
        let canvas = self.render_canvas(stage, notice, controls, overlays, cx);
        // 全屏不画标题栏：那 40px 是窗口装饰，不是视频内容
        let titlebar = (!self.fullscreen)
            .then(|| vlite_ui::titlebar::app_titlebar(&p, self.title.clone(), window));
        div()
            .size_full()
            .relative()
            .flex()
            .flex_col()
            .bg(p.bg)
            .text_color(p.text)
            // 拖入视频 = 当前窗口换片（非视频只提示）
            .on_drop(cx.listener(|this, paths: &ExternalPaths, window, cx| {
                this.on_drop_paths(paths, window, cx)
            }))
            // 滚轮 = 音量，Shift + 滚轮 = 快进 / 快退
            .on_scroll(cx.listener(|this, event: &ScrollEvent, _, cx| this.on_wheel(event, cx)))
            // 键盘监听挂在根节点的捕获阶段：焦点在子元素上时也能先到这里
            .capture_key_down(
                cx.listener(|this, event: &KeyDownEvent, window, cx| {
                    this.on_key(event, window, cx)
                }),
            )
            // 鼠标移动 / 抬起挂在根节点：拖进度条时移出条外也收得到
            .on_mouse_move(
                cx.listener(|this, event: &MouseMoveEvent, _, cx| this.on_mouse_move(event, cx)),
            )
            .on_mouse_up(
                MouseButton::Left,
                cx.listener(|this, _: &MouseUpEvent, _, cx| this.on_mouse_up(cx)),
            )
            .on_mouse_up_out(
                MouseButton::Left,
                cx.listener(|this, _: &MouseUpEvent, _, cx| this.on_mouse_up(cx)),
            )
            .children(titlebar)
            .child(canvas)
    }
}

impl Player {
    /// 画布层：整帧画面 + 单击 / 双击监听；提示与控件条是叠在上面的浮层。
    ///
    /// 单击监听挂在画面自己那一层，控件条靠 [`Self::controls_bar`] 的 `occlude()`
    /// 把命中测试挡在自己身上——**别指望"兄弟节点"就能隔离**，见那里的注释。
    /// 拖动进度条时浮出的秒级缩略图。图还没解出来时先显示时间，解出来再补上。
    fn render_seek_thumb(&self, p: &Palette) -> Option<AnyElement> {
        let preview = self.seek_preview?;
        let (bar, canvas) = (self.seekbar_bounds?, self.canvas_bounds?);
        let width = f64::from(bar.size.width.as_f32()) - 2.0 * f64::from(seekbar::PAD);
        if width <= 0.0 {
            return None;
        }
        let ratio = (preview / self.duration().max(1e-6)).clamp(0.0, 1.0);
        let center = f64::from(bar.origin.x.as_f32()) + f64::from(seekbar::PAD) + ratio * width;
        let x = (center - f64::from(canvas.origin.x.as_f32()) - f64::from(thumbs::THUMB_W) / 2.0)
            .clamp(
                8.0,
                (f64::from(canvas.size.width.as_f32()) - f64::from(thumbs::THUMB_W) - 8.0).max(8.0),
            ) as f32;
        let y = thumb_top(bar.origin.y.as_f32(), canvas.origin.y.as_f32());
        let second = preview.floor() as u64;
        let picture = match self.thumbs.cache.get(&second) {
            Some(image) => img(ImageSource::Render(image.clone()))
                .w_full()
                .h(px(thumbs::THUMB_H as f32))
                .object_fit(ObjectFit::Contain)
                .into_any_element(),
            None => div()
                .h(px(thumbs::THUMB_H as f32))
                .flex()
                .items_center()
                .justify_center()
                .text_xs()
                .text_color(p.text_muted)
                .child("正在解码…")
                .into_any_element(),
        };
        Some(
            div()
                .absolute()
                .left(px(x))
                .top(px(y))
                .w(px(thumbs::THUMB_W as f32))
                .p_1()
                .rounded(p.radius_card)
                .bg(p.surface)
                .border_1()
                .border_color(p.border)
                .flex()
                .flex_col()
                .items_center()
                .gap_1()
                .child(picture)
                .child(
                    div()
                        .text_xs()
                        .text_color(p.text_muted)
                        .child(seekbar::format_time(preview)),
                )
                .into_any_element(),
        )
    }

    /// 倍速选择浮层：从倍率按钮上方"上拉"出现，一列档位，当前档高亮。
    fn render_rate_menu(&self, p: &Palette, cx: &mut Context<Self>) -> Option<AnyElement> {
        if !self.rate_menu {
            return None;
        }
        let (x, y) = self.rate_menu_position();
        // 颜色先取出来：hover 闭包必须是 'static，借不了 &Palette
        let hot = p.surface_alt;
        let mut list = div().flex().flex_col().gap_1();
        for (index, rate) in RATES.iter().enumerate() {
            let rate = *rate;
            let active = Speed::from_value(rate) == self.rate;
            list = list.child(
                div()
                    .id(("rate-row", index))
                    .h(px(RATE_ROW))
                    .px_2()
                    .rounded(p.radius_control)
                    .flex()
                    .items_center()
                    .justify_center()
                    .cursor_pointer()
                    .text_xs()
                    .bg(if active { p.primary } else { p.surface })
                    .text_color(if active { p.primary_text } else { p.text })
                    // 当前档已经是主色底，不再叠悬停色（叠了会糊成一片）
                    .hover(move |style| if active { style } else { style.bg(hot) })
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.pick_speed(Speed::from_value(rate));
                        this.bump_activity();
                        cx.notify();
                    }))
                    .child(seekbar::format_rate(rate)),
            );
        }
        Some(
            motion::fade_slide_up(
                "rate-menu",
                div()
                    .id("video-rate-menu")
                    .absolute()
                    .occlude()
                    .left(px(x))
                    .top(px(y))
                    .w(px(RATE_MENU_W))
                    .p_1()
                    .rounded(p.radius_card)
                    .bg(p.surface)
                    .border_1()
                    .border_color(p.border)
                    .flex()
                    .flex_col()
                    .child(list),
                motion::SLOW,
            )
            .into_any_element(),
        )
    }

    /// 拖动期间冻结引擎。seek 要重定位两条解码线程，边播边拖会互相抢，
    /// 表现就是"一拖就卡"；冻结后每次逐秒跳都是一次干净的取帧。
    fn freeze_for_drag(&mut self) {
        self.drag_was_playing = self.playing;
        if self.playing {
            if let Some(engine) = &self.engine {
                engine.set_playing(false);
            }
            self.playing = false;
        }
    }

    /// 松手后恢复拖动前的播放意图。
    fn resume_after_drag(&mut self) {
        if self.drag_was_playing && self.engine.is_some() {
            if let Some(engine) = &self.engine {
                engine.set_playing(true);
            }
            self.playing = true;
        }
        self.drag_was_playing = false;
    }

    /// 停掉缩略图线程并清空缓存。换片 / 关窗都走这里。
    fn stop_thumbs(&mut self) {
        if let Some(mut thumbs) = self.thumbs.worker.take() {
            thumbs.stop();
        }
        self.thumbs.cache.clear();
        self.thumbs.pending = None;
        self.thumbs.live_second = None;
        self.thumbs.last_live = None;
    }

    /// 探测成功后起缩略图线程。没有时长（探测失败）时不建。
    fn start_thumbs(&mut self) {
        if self.thumbs.worker.is_none() && self.duration() > 0.0 {
            self.thumbs.worker = Some(Thumbnails::spawn());
        }
    }

    /// 请求目标秒的缩略图。已在缓存里、或同一秒已发出请求就不重复。
    #[allow(
        dead_code,
        reason = "视频工具暂未启用；进度条缩略图保留给恢复播放器时接入"
    )]
    fn request_thumb(&mut self, at: f64) {
        if !at.is_finite() || at < 0.0 {
            return;
        }
        let second = at.floor() as u64;
        if self.thumbs.cache.contains_key(&second) || self.thumbs.pending == Some(second) {
            return;
        }
        if let Some(thumbs) = &self.thumbs.worker {
            self.thumbs.gen += 1;
            thumbs.request(&self.path, second, self.thumbs.gen);
            self.thumbs.pending = Some(second);
        }
    }

    /// 心跳里收缩略图结果。代数不符 = 用户已经拖到别处，丢弃。
    ///
    /// 拖动期间：只接受 pending 标记的结果，丢弃其它（避免同一秒多次请求
    /// 导致 cache 膨胀）；非拖动时保持 gen 检查。
    fn collect_thumbs(&mut self, cx: &mut Context<Self>) {
        let Some(thumbs) = &self.thumbs.worker else {
            return;
        };
        let mut got = false;
        while let Some(thumb) = thumbs.take() {
            // 拖动期间：只接受 pending 标记的结果，丢弃其它（避免同一秒多次请求
            // 导致 cache 膨胀；且 pending 已在 request_thumb / live_seek 中统一管理）
            if self.seek_dragging {
                if thumb.gen != self.thumbs.gen || self.thumbs.pending != Some(thumb.second) {
                    continue;
                }
            } else if thumb.gen != self.thumbs.gen {
                continue;
            }
            self.thumbs.pending = None;
            self.thumbs.cache.insert(thumb.second, thumb.image);
            if self.thumbs.cache.len() > THUMB_CACHE_MAX {
                let oldest = self.thumbs.cache.keys().next().copied();
                if let Some(oldest) = oldest {
                    self.thumbs.cache.remove(&oldest);
                }
            }
            got = true;
        }
        if got {
            cx.notify();
        }
    }

    /// 量倍率按钮的位置。只在尺寸变化时补一帧，不跟右键菜单共用矩形——
    /// 一个是按钮、一个是画布，混用会让浮层跟着画布左上角跑。
    fn record_rate_button_bounds(&mut self, bounds: Bounds<Pixels>, cx: &mut Context<Self>) {
        if self.rate_button_bounds == Some(bounds) {
            return;
        }
        self.rate_button_bounds = Some(bounds);
        cx.notify();
    }

    /// 倍速浮层的左上角（画布内坐标）：水平居中对齐倍率按钮，贴在它上方 8px。
    fn rate_menu_position(&self) -> (f32, f32) {
        let rows = RATES.len() as f32;
        // 8 行 × 行高 + 7 个 gap_1(4px) + 上下 p_1(4px) + 边框 2px
        let height = rows * RATE_ROW + (rows - 1.0) * 4.0 + 10.0;
        let Some(button) = self.rate_button_bounds else {
            return (8., 8.); // 首帧还没量到，总比画到窗口外好
        };
        let origin = self.canvas_bounds.map(|b| b.origin).unwrap_or_default();
        let center = button.origin.x.as_f32() + button.size.width.as_f32() / 2.0;
        let x = center - origin.x.as_f32() - RATE_MENU_W / 2.0;
        let y = button.origin.y.as_f32() - origin.y.as_f32() - height - 8.0;
        let x = match self.canvas_bounds {
            Some(bounds) => x.clamp(8., (bounds.size.width.as_f32() - RATE_MENU_W - 8.).max(8.)),
            None => x.max(8.),
        };
        (x, y.max(8.))
    }

    /// 右键菜单：在光标处铺开，超出画布就夹回来。
    fn render_context_menu(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        let anchor = self.context_menu?;
        let (x, y) = self.menu_position(anchor, window);
        let mut list = div().flex().flex_col();
        for (index, entry) in MENU.iter().enumerate() {
            list = list.child(self.menu_item(p, index, entry, cx));
        }
        Some(
            motion::fade_slide_in_stateful(
                "context-menu",
                div()
                    .id("video-context-menu")
                    .absolute()
                    .occlude()
                    .left(px(x))
                    .top(px(y))
                    .w(px(MENU_W))
                    .p_1()
                    .rounded(p.radius_card)
                    .bg(p.surface)
                    .border_1()
                    .border_color(p.border)
                    .flex()
                    .flex_col()
                    .child(list),
                motion::FAST,
            )
            .into_any_element(),
        )
    }

    /// 菜单左上角（画布内坐标）。
    ///
    /// 右键事件给的是窗口坐标，画布顶上有 40px 标题栏，直接当 `top` 会整体下移
    /// 一格；再按画布尺寸夹回来，免得贴边点开时被 `overflow_hidden` 裁掉。
    fn menu_position(&self, anchor: gpui_kit::Point<Pixels>, window: &Window) -> (f32, f32) {
        let rows = MENU.iter().filter(|e| e.action.is_some()).count();
        let height = rows as f32 * MENU_ROW + (MENU.len() - rows) as f32 * MENU_SEP + 8.;
        let origin = self.canvas_bounds.map(|b| b.origin).unwrap_or_default();
        let area = self
            .canvas_bounds
            .map(|b| b.size)
            .unwrap_or_else(|| window.bounds().size);
        let x = (anchor.x - origin.x)
            .as_f32()
            .clamp(8., (area.width.as_f32() - MENU_W - 8.).max(8.));
        let y = (anchor.y - origin.y)
            .as_f32()
            .clamp(8., (area.height.as_f32() - height - 8.).max(8.));
        (x, y)
    }

    /// 菜单里的一行（分隔线也走这里，只是样式不同）。
    fn menu_item(
        &self,
        p: &Palette,
        index: usize,
        entry: &'static MenuEntry,
        cx: &mut Context<Self>,
    ) -> Stateful<Div> {
        let Some(action) = entry.action else {
            return div()
                .id(("menu-sep", index))
                .h(px(MENU_SEP))
                .w_full()
                .border_t_1()
                .border_color(p.border);
        };
        // 开关项按当前状态换文案：菜单上直接写"静音"会让人不知道现在是哪种
        let label = match action {
            MenuAction::PlayPause if self.playing => "暂停",
            MenuAction::Mute if self.muted => "取消静音",
            MenuAction::ToggleLoop if self.loop_list => "关闭连播",
            _ => entry.label,
        };
        let hot = p.surface_alt;
        div()
            .id(("menu-row", index))
            .h(px(MENU_ROW))
            .px_2()
            .rounded(p.radius_control)
            .flex()
            .items_center()
            .justify_between()
            .gap_3()
            .cursor_pointer()
            .text_xs()
            .text_color(p.text)
            .hover(move |style| style.bg(hot))
            .on_click(cx.listener(move |this, _, window, cx| this.run_menu(action, window, cx)))
            .child(div().child(label))
            .child(div().text_color(p.text_muted).child(entry.hint.to_string()))
    }

    fn render_canvas(
        &self,
        stage: AnyElement,
        notice: Option<AnyElement>,
        controls: Option<AnyElement>,
        overlays: Vec<AnyElement>,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let entity = cx.entity();
        div()
            .flex_1()
            .min_h(px(0.))
            .relative()
            .overflow_hidden()
            // 右键菜单要用画布矩形换算坐标并夹边界；只在右键时才读，
            // 所以这里不 notify（否则每次 resize 都会多一帧）
            .on_prepaint(move |bounds, _, cx| {
                entity.update(cx, |this, _| this.canvas_bounds = Some(bounds));
            })
            .child(
                div()
                    .absolute()
                    .inset_0()
                    .flex()
                    .items_center()
                    .justify_center()
                    .on_mouse_down(
                        MouseButton::Left,
                        cx.listener(|this, event: &MouseDownEvent, window, cx| {
                            this.on_canvas_click(event, window, cx)
                        }),
                    )
                    .on_mouse_down(
                        MouseButton::Right,
                        cx.listener(|this, event: &MouseDownEvent, _, cx| {
                            this.on_canvas_right_click(event, cx)
                        }),
                    )
                    .child(stage),
            )
            .children(notice)
            .children(controls)
            // 浮层最后加：它要盖在控件条上方
            .children(overlays)
    }
}

impl Player {
    /// 画布内容：有错画错误面板；有帧画帧；都无则显示正在打开。
    ///
    /// 错误必须**优先于帧**：解码中途失败（文件被删、设备丢失）时，
    /// 最后一帧会永远盖住原因，用户只看到"画面卡住"。
    fn render_stage(&self, p: &Palette) -> AnyElement {
        if let Some(reason) = self.error_message() {
            return error_panel(p, &reason);
        }
        if let Some(frame) = &self.frame {
            return img(ImageSource::Render(frame.clone()))
                .size_full()
                .object_fit(ObjectFit::Contain)
                .into_any_element();
        }
        loading_panel(p)
    }

    /// 底部居中的一次性提示。浮在控件条上方，两者不叠。
    fn render_notice(&self, p: &Palette) -> Option<AnyElement> {
        let note = self.notice.as_ref()?;
        Some(
            div()
                .absolute()
                .bottom(px(OVERLAY_BOTTOM))
                .left_0()
                .right_0()
                .flex()
                .justify_center()
                .child(
                    div()
                        .px_3()
                        .py_2()
                        .rounded(p.radius_control)
                        .bg(p.surface_alt)
                        .text_xs()
                        .text_color(p.text)
                        .child(note.clone()),
                )
                .into_any_element(),
        )
    }

    /// 底栏控件浮层：播放/暂停（播完变重播）、时间、进度条、倍速、音量、全屏。
    ///
    /// 只在 [`AutoHide`] 可见时返回 `Some`；没有 `.primary()`（R5），
    /// 可点元素的悬停底色统一走 [`motion::hover_bg`]（R10）。
    fn render_controls(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        if !self.autohide.visible() {
            return None;
        }
        Some(self.controls_bar(p, window, cx).into_any_element())
    }

    /// 控件条的骨架：一条绝对定位的底栏，子项从左到右排开。
    ///
    /// **必须 `occlude()`**。GPUI 的命中测试默认把光标下的**所有**命中框都收进栈，
    /// 再逐个派发鼠标事件；画面那层是 `inset_0` 的兄弟节点，跟控件条在同一个点上
    /// 同时命中。少了这一句，按播放键会先穿到画面（单击 = 播放/暂停），松手时按钮
    /// 的 `on_click` 再翻一次——两次翻转正好抵消，表现就是"点了播放，播一下又自己
    /// 暂停了"（日志里同一次点击出现 `play` 与 `pause` 相隔 70ms）。进度条、音量条
    /// 按下同理：不挡的话一按进度条也会顺带翻播放状态。
    fn controls_bar(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Stateful<Div> {
        div()
            .id("video-controls")
            .absolute()
            .occlude()
            .left_0()
            .right_0()
            .bottom_0()
            .px_4()
            .py_2()
            .flex()
            .items_center()
            .gap_3()
            .bg(p.surface)
            .border_t_1()
            .border_color(p.border)
            .on_hover(cx.listener(|this, over: &bool, _, _| {
                this.hovered_bar = *over;
            }))
            // 控件条被 occlude 挡在自己身上，根节点收不到这里的滚轮
            .on_scroll(cx.listener(|this, event: &ScrollEvent, _, cx| this.on_wheel(event, cx)))
            .child(self.controls_left(p, window, cx))
            .child(self.render_seekbar(p, cx))
            .child(self.controls_right(p, window, cx))
    }

    /// 控件条左组：播放/暂停按钮 + 时间文本。
    fn controls_left(&self, p: &Palette, window: &mut Window, cx: &mut Context<Self>) -> Div {
        let shown = self.seek_preview.unwrap_or(self.position);
        let time = format!(
            "{} / {}",
            seekbar::format_time(shown),
            seekbar::format_time(self.duration())
        );
        div()
            .flex()
            .items_center()
            .gap_3()
            .child(self.control_button(
                p,
                "ctl-play",
                self.play_icon(),
                window,
                cx,
                ControlAction::PlayPause,
            ))
            .child(
                div()
                    .flex_shrink_0()
                    .text_xs()
                    .text_color(p.text_muted)
                    .child(time),
            )
    }

    /// 控件条右组：倍速、连播、截图、静音、音量、全屏。
    fn controls_right(&self, p: &Palette, window: &mut Window, cx: &mut Context<Self>) -> Div {
        div()
            .flex()
            .items_center()
            .gap_3()
            .child(self.text_button(
                p,
                "ctl-rate",
                seekbar::format_rate(self.rate.value()),
                window,
                cx,
                ControlAction::Rate,
            ))
            .child(self.toggle_button(
                p,
                "ctl-loop",
                ToggleSpec {
                    icon: if self.loop_list {
                        IconName::Repeat2
                    } else {
                        IconName::RepeatOff
                    },
                    on: self.loop_list,
                    action: ControlAction::Loop,
                },
                window,
                cx,
            ))
            .child(self.control_button(
                p,
                "ctl-capture",
                IconName::Camera,
                window,
                cx,
                ControlAction::Capture,
            ))
            .child(self.control_button(
                p,
                "ctl-mute",
                self.volume_icon(),
                window,
                cx,
                ControlAction::Mute,
            ))
            .child(self.render_volume(p, cx))
            .child(self.control_button(
                p,
                "ctl-fullscreen",
                self.fullscreen_icon(),
                window,
                cx,
                ControlAction::Fullscreen,
            ))
    }

    /// 播放键的图标：播完显示"重播"，播放中显示暂停，其余显示播放。
    fn play_icon(&self) -> IconName {
        if self.ended {
            IconName::RotateCcw
        } else if self.playing {
            IconName::Pause
        } else {
            IconName::Play
        }
    }

    /// 全屏键的图标：全屏中显示"退出全屏"。
    fn fullscreen_icon(&self) -> IconName {
        if self.fullscreen {
            IconName::Minimize
        } else {
            IconName::Maximize
        }
    }

    /// 音量键的图标：静音时显示叉号。
    /// 音量图标跟着实际音量走：静音 / 低音量 / 正常三档。
    ///
    /// 只区分"静音 / 不静音"时，把音量拖到 5% 图标还亮着两格，看着像没生效。
    fn volume_icon(&self) -> IconName {
        if self.muted || self.volume <= 0.001 {
            IconName::VolumeX
        } else if self.volume < 0.5 {
            IconName::Volume1
        } else {
            IconName::Volume2
        }
    }

    /// 控件按钮的公共壳：固定命中区、圆角、悬停底色插值与悬停跟踪。
    ///
    /// 返回 `Stateful<Div>`：`on_click` / 悬停只挂在带 id 的元素上，
    /// 后接的按钮构建方法都基于它。
    fn control_shell(
        &self,
        p: &Palette,
        id: &'static str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Stateful<Div> {
        let bg = motion::hover_bg(
            id,
            self.hovered_control == Some(id),
            p.surface_alt.alpha(0.0),
            p.surface_alt,
            window,
            cx,
        );
        div()
            .id(id)
            .h(px(CONTROL_SIZE))
            .min_w(px(CONTROL_SIZE))
            .flex()
            .items_center()
            .justify_center()
            .rounded(p.radius_control)
            .bg(bg)
            .cursor_pointer()
            .on_hover(cx.listener(move |this, over: &bool, _, cx| {
                this.hovered_control = if *over { Some(id) } else { None };
                cx.notify();
            }))
    }

    /// 图标按钮（播放 / 静音 / 全屏）。
    fn control_button(
        &self,
        p: &Palette,
        id: &'static str,
        icon: IconName,
        window: &mut Window,
        cx: &mut Context<Self>,
        action: ControlAction,
    ) -> Stateful<Div> {
        self.control_shell(p, id, window, cx)
            .on_click(cx.listener(move |this, _, window, cx| this.on_control(action, window, cx)))
            .child(Icon::new(icon).with_size(px(ICON_SIZE)).text_color(p.text))
    }

    /// 文本按钮（倍速）。
    fn text_button(
        &self,
        p: &Palette,
        id: &'static str,
        label: String,
        window: &mut Window,
        cx: &mut Context<Self>,
        action: ControlAction,
    ) -> Stateful<Div> {
        let entity = cx.entity();
        self.control_shell(p, id, window, cx)
            .px_2()
            .on_click(cx.listener(move |this, _, window, cx| this.on_control(action, window, cx)))
            .on_prepaint(move |bounds, _, cx| {
                entity.update(cx, |this, cx| this.record_rate_button_bounds(bounds, cx));
            })
            .child(div().text_xs().text_color(p.text).child(label))
    }

    /// 开关型图标按钮（连播）：开启时用正文色，关闭时压成次要色。
    ///
    /// 只借现有的两个 token 表达开关，不引入新颜色（R1）。三要素打包成
    /// [`ToggleSpec`]，免得这个函数长到 8 个参数。
    fn toggle_button(
        &self,
        p: &Palette,
        id: &'static str,
        spec: ToggleSpec,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Stateful<Div> {
        let color = if spec.on { p.text } else { p.text_muted };
        self.control_shell(p, id, window, cx)
            .on_click(
                cx.listener(move |this, _, window, cx| this.on_control(spec.action, window, cx)),
            )
            .child(
                Icon::new(spec.icon)
                    .with_size(px(ICON_SIZE))
                    .text_color(color),
            )
    }

    /// 进度条：轨道 + 填充 + 圆点。拖动中画预览位置，抬手才 seek。
    ///
    /// 轨道左右各缩进 [`seekbar::PAD`]，圆点贴边时不越出控件区；命中区
    /// 却是整条 `flex_1`，鼠标落在内边距里也能按到。
    fn render_seekbar(&self, p: &Palette, cx: &mut Context<Self>) -> impl IntoElement {
        let shown = self.seek_preview.unwrap_or(self.position);
        let ratio = seekbar::fraction(shown, self.duration());
        let fill = seekbar::fill_width(ratio, self.seekbar_width()) as f32;
        let knob_left = seekbar::PAD + fill - seekbar::KNOB / 2.0;
        let entity = cx.entity();
        div()
            .id("video-seekbar")
            .flex_1()
            .h(px(seekbar::KNOB))
            .relative()
            .flex()
            .items_center()
            .cursor_pointer()
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|this, event: &MouseDownEvent, _, cx| this.on_seekbar_down(event, cx)),
            )
            // 指在进度条上滚轮 = 快进 / 快退。stop_propagation 必须有：
            // 不然控件条上的通用滚轮处理会把同一次滚动再当成调音量。
            .on_scroll(cx.listener(|this, event: &ScrollEvent, _, cx| {
                cx.stop_propagation();
                this.on_seek_wheel(event, cx)
            }))
            .child(
                div()
                    .absolute()
                    .left(px(seekbar::PAD))
                    .right(px(seekbar::PAD))
                    .h(px(seekbar::BAR))
                    .rounded_full()
                    .bg(p.surface_alt)
                    .child(div().h_full().rounded_full().bg(p.primary).w(px(fill))),
            )
            .child(
                div()
                    .absolute()
                    .top_0()
                    .left(px(knob_left))
                    .w(px(seekbar::KNOB))
                    .h(px(seekbar::KNOB))
                    .rounded_full()
                    .bg(p.primary),
            )
            // 布局完成后把本元素的矩形记下来：鼠标事件靠它换算比例。
            // `on_prepaint` 给的是**这个元素**的 bounds，别自己加 canvas 子节点——
            // 无样式的 canvas 在 flex 行里尺寸是 0，量到的宽度永远是 0。
            .on_prepaint(move |bounds, _, cx| {
                entity.update(cx, |this, cx| this.record_seekbar_bounds(bounds, cx));
            })
    }

    /// 进度条可用的横向像素（去掉左右内边距）。首帧还没量到，返回 0。
    fn seekbar_width(&self) -> f64 {
        self.seekbar_bounds.map_or(0.0, |bounds| {
            (f64::from(bounds.size.width.as_f32()) - 2.0 * f64::from(seekbar::PAD)).max(0.0)
        })
    }

    /// 音量滑条：按下 / 拖动即时改音量，抬手才写配置。
    /// 静音只把画出来的值压到 0，不改持久化的音量本身。
    fn render_volume(&self, p: &Palette, cx: &mut Context<Self>) -> Stateful<Div> {
        let level = if self.muted {
            0.0
        } else {
            self.volume_preview.unwrap_or(self.volume).clamp(0.0, 1.0)
        };
        let fill = seekbar::fill_width(f64::from(level), self.volume_width()) as f32;
        let entity = cx.entity();
        div()
            .id("video-volume")
            .w(px(VOLUME_BAR))
            .h(px(seekbar::KNOB))
            .relative()
            .flex()
            .items_center()
            .cursor_pointer()
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|this, event: &MouseDownEvent, _, cx| this.on_volume_down(event, cx)),
            )
            // 音量条上的滚轮只调音量，别让它冒泡到控件条上的通用处理
            .on_scroll(cx.listener(|this, event: &ScrollEvent, _, cx| {
                cx.stop_propagation();
                this.on_volume_wheel(event, cx)
            }))
            .child(
                div()
                    .absolute()
                    .left(px(seekbar::PAD))
                    .right(px(seekbar::PAD))
                    .h(px(seekbar::BAR))
                    .rounded_full()
                    .bg(p.surface_alt)
                    .child(div().h_full().rounded_full().bg(p.text_muted).w(px(fill))),
            )
            .on_prepaint(move |bounds, _, cx| {
                entity.update(cx, |this, cx| this.record_volume_bounds(bounds, cx));
            })
    }

    /// 音量条可用宽度（去掉左右内边距）。首帧还没量到时返回 0。
    fn volume_width(&self) -> f64 {
        self.volume_bounds.map_or(0.0, |bounds| {
            (f64::from(bounds.size.width.as_f32()) - 2.0 * f64::from(seekbar::PAD)).max(0.0)
        })
    }
}

/// 滚轮增量换算成"行"。触控板给像素，48px 约等于系统一行。
fn wheel_lines(event: &ScrollEvent) -> f64 {
    let lines = match event.delta {
        ScrollDelta::Lines(delta) => f64::from(delta.y),
        ScrollDelta::Pixels(delta) => f64::from(delta.y.as_f32()) / 48.0,
    };
    if lines.is_finite() {
        lines
    } else {
        0.0
    }
}

/// 无法播放时的提示面板。最后一行给出**可行动的下一步**：
/// 缺解码器时换别的播放器是唯一能立刻看下去的办法。
fn error_panel(p: &Palette, reason: &str) -> AnyElement {
    div()
        .flex()
        .flex_col()
        .items_center()
        .justify_center()
        .gap_2()
        .child(
            div()
                .text_sm()
                .font_weight(FontWeight::MEDIUM)
                .text_color(p.text)
                .child("无法播放这个视频"),
        )
        .child(
            div()
                .max_w(px(560.))
                .text_xs()
                .text_color(p.text_muted)
                .child(reason.to_string()),
        )
        .child(
            div()
                .text_xs()
                .text_color(p.text_muted)
                .child("按 O 用系统的「打开方式」换一个播放器"),
        )
        .into_any_element()
}

/// 首帧解码中的占位。
fn loading_panel(p: &Palette) -> AnyElement {
    div()
        .text_sm()
        .text_color(p.text_muted)
        .child("正在打开…")
        .into_any_element()
}

#[cfg(test)]
mod tests {
    use super::{thumb_top, THUMB_PANEL_H};

    /// 浮层底边必须落在进度条上方，不能压住它（用户报的"缩略图位置不对"）。
    #[test]
    fn seek_thumb_sits_above_the_seekbar() {
        let canvas_y = 40.0; // 标题栏 40px
        let bar_y = 640.0; // 进度条在窗口底部
        let top = thumb_top(bar_y, canvas_y);
        assert!(top + THUMB_PANEL_H <= bar_y - canvas_y - 4.0);
        assert!(top >= 8.0);
        // 极小画布：贴顶而不是跑成负数
        assert_eq!(thumb_top(40.0, 40.0), 8.0);
    }
}
