//! 图片查看器：作为底座的第一个 UI 工具，独立窗口运行。
//!
//! 颜色一律从 `Palette` 取，禁止字面量（见 `docs/DESIGN.md` 第 7 节）。
//!
//! 缩放/平移的算术全在 [`state`] 模块里（纯函数，可单测）；
//! 本文件只负责接线：把事件翻译成状态变化，再把状态画出来。

use std::path::{Path, PathBuf};
use std::sync::Arc;

use gpui_kit::prelude::*;
use gpui_kit::*;

use crate::image::{is_image, Format};
use vlite_core::natural::{compare_names, file_name};
use vlite_platform::image_decode::PixelRect;
use vlite_ui::Palette;

mod animation;
mod canvas;
mod detail;
mod fullscreen;
mod guide;
mod help;
mod info;
mod keys;
mod layout;
mod menu;
mod meta;
mod minimap;
mod nav;
mod orient;
mod pathbar;
mod picker;
mod rotate;
mod scaled;
mod slideshow;
mod state;
mod strip;
mod thumb;

use layout::Layout;
use meta::ImageMeta;
use state::{View, Zoom};

// 作用域与快捷键表要能被 descriptor 取到：设置页由宿主渲染，
// 它读的必须是**工具自己声明的**那一份表，不能靠宿主再抄一遍。
pub(crate) use keys::{SCOPE, SHORTCUTS};

/// 底栏高度。画布可用高度要减掉它。
///
/// 完整地址就在这条带里（`pathbar.rs`），不再单独占一层：
/// 底部两条横线叠着既难看，底下那条还容易被窗口高度裁掉。
const BAR_HEIGHT: f32 = 30.;

/// 缩略图条默认高度。画布可用高度要减掉它。
pub(crate) const STRIP_HEIGHT: f32 = 84.;
/// 条高下限：再矮缩略图就看不清了（缩略图边长最小 40，加上下留白）。
pub(crate) const STRIP_HEIGHT_MIN: f32 = 56.;
/// 条高上限：再高画布就只剩一条缝。
pub(crate) const STRIP_HEIGHT_MAX: f32 = 160.;

/// 缩放去抖窗口：几何停下多久之后才允许重解主图。
///
/// 取 140ms 而不是更长：滚轮一格约 30–60ms 一个事件，140ms 能跨过连续滚动；
/// 再长用户会觉得"停手了画面还是糊的"。
const DECODE_DEBOUNCE: std::time::Duration = std::time::Duration::from_millis(140);

/// "解码中…"提示的出现门槛：比它快的解码不闪提示，等久了才值得让用户知道。
const DECODE_INDICATOR_DELAY: std::time::Duration = std::time::Duration::from_millis(300);

/// 解码诊断流水账开关：默认关闭；`VLITE_DIAG_DECODE=1` 时写进日志。
///
/// 排查"图不显示 / 不清晰"时临时开，平时不把每次渲染都写一行（BACKLOG B-01）。
fn diag_decode(message: String) {
    use std::sync::OnceLock;
    static ENABLED: OnceLock<bool> = OnceLock::new();
    if *ENABLED.get_or_init(|| std::env::var("VLITE_DIAG_DECODE").as_deref() == Ok("1")) {
        vlite_core::log::info(message);
    }
}

/// 非沉浸模式下，**全量布局**的框架占用：标题栏 + 缩略图条 + 底栏。
///
/// 单指"三条带都在"时的高度，用于开窗时估算窗口尺寸；
/// 运行时实际占用随窗口高度与用户偏好变化（窗口矮了会收带子，用户也能手动关），
/// 要用 [`Layout::chrome`]。分散成几处各写一遍，改一处就会漏掉另一处。
pub(crate) fn chrome_height() -> f32 {
    canvas::CANVAS_TOP + STRIP_HEIGHT + BAR_HEIGHT
}

/// 一次缩放的倍数。1.25 / 0.8 是常用的手感值。
pub(crate) const ZOOM_STEP: f32 = 1.25;
pub(crate) const ZOOM_STEP_DOWN: f32 = 0.8;

/// HUD 里最多保留几个锁定色。再多会挡住画面，满了提示先清空。
const MAX_LOCKED_PICKS: usize = 8;

/// GPUI 的行高换算：一行 12 逻辑像素
/// （SCROLL_PIXELS_PER_LAYER 36 / SCROLL_LINES 3）。
pub(crate) const SCROLL_LINE_PX: f32 = 12.;

/// 滚轮翻一页需要的像素量。
///
/// 鼠标滚轮一格正好 3 行 = 36px，跨过阈值翻一张；
/// 触控板是连续的小 delta，得靠累积到阈值才翻，否则一滑就刷穿图集。
pub(crate) const SCROLL_PAGE_PX: f32 = 36.;

pub struct Viewer {
    files: Vec<PathBuf>,
    index: usize,
    /// 当前显示状态：缩放档位、倍率、平移偏移。
    view: View,
    /// 当前图片的**显示**尺寸（源像素，已按 EXIF 方向校正）。
    dims: Option<(u32, u32)>,
    /// 当前图片的元信息（尺寸 / 大小 / 格式）。换图时采集，渲染时直接读。
    meta: Option<ImageMeta>,
    /// 真全屏：窗口铺满整屏、界面带全隐藏。平台状态的镜像，权威在 `window.is_fullscreen()`。
    fullscreen: bool,
    /// 快捷键帮助是否打开。
    help_open: bool,
    /// 帮助面板的滚动位置。内容比画布高时靠它翻页，跨帧保留。
    help_scroll: ScrollHandle,
    /// 图片信息面板是否打开。
    detail_open: bool,
    /// 信息面板的滚动位置。
    detail_scroll: ScrollHandle,
    /// 滚轮翻页的累积量（逻辑像素）。触控板是连续小 delta，要累积到阈值才翻页。
    scroll_accum: f32,
    /// 缩略图条的滚动状态。放在视图上而不是全局表里：
    /// 每个窗口一份，窗口关掉就一起没了，不会留下没人回收的条目。
    strip_scroll: strip::StripScroll,
    /// 一次性提示（例如拖进来的不是图片）。翻页或成功载入后清除。
    notice: Option<String>,
    /// 缩略图条是否显示。用户偏好，存进 `tool_data["images"].strip`。
    strip_on: bool,
    /// 缩略图条高度，拖上边缘调整。并存进 `tool_data["images"].strip_height`。
    strip_height: f32,
    /// 底部路径栏是否显示。用户偏好，存进 `tool_data["images"].pathbar`。
    pathbar_on: bool,
    /// 光标是否停在缩略图条上。
    ///
    /// 滚轮在条上时改为横向滚动条子（见 `keys::on_scroll`）：
    /// 想看看前后几张，结果一滚就翻走当前图，是反直觉的。
    strip_hovered: bool,
    /// 手动翻页到头是否回卷（循环浏览）。关掉后到头停住并提示。
    ///
    /// 幻灯片不受它影响：播放本来就该一直转，停在最后一张等于自动停止。
    wrap_nav: bool,
    /// 滚轮分工：`true` = Ctrl+滚轮缩放、滚轮翻页；`false` = 滚轮缩放、Ctrl+滚轮翻页。
    ///
    /// 两种互斥，因为滚轮同一时刻只能干一件事（见 `keys::on_scroll`）。
    ctrl_wheel_zoom: bool,
    /// 首次打开引导是否还开着。
    ///
    /// 开窗时由配置决定（`!viewer_wheel_prompted`），选完或 Esc 之后置 false 并写盘。
    wheel_guide_open: bool,
    /// 本窗口**生效**的键位表（默认值 + 配置里的覆盖）。
    ///
    /// 开窗时算一次、窗口重新获得焦点时重算：按键每次都要查表，
    /// 不能每次去读配置文件。
    keys: keys::KeyMap,
    /// 关窗钩子只能挂一次，重复挂会叠加回调
    bounds_hooked: bool,
    /// 窗口激活观察者。持有它才有意义——`Subscription` 一 drop 就取消订阅，
    /// 写成 `let _ = cx.observe_window_activation(..)` 等于什么都没挂。
    activation_sub: Option<Subscription>,
    /// 全局 keystroke 拦截订阅。
    ///
    /// Esc 必须在 action binding / raw key event **之前**拿到：浮层与组件库
    /// 的 `Cancel` action 会先吃掉它，挂在元素树上的 `capture_key_down` 太晚。
    /// `Subscription` 一 drop 就取消订阅，所以必须存在这里。
    keystroke_sub: Option<Subscription>,
    /// 当前真正画在画布上的图片路径。
    ///
    /// 翻页只改 `index` 与 `pending_dims`，目标图解码完成后才切到这里——
    /// 否则 `img(path)` 会先清掉旧图、等异步解码完再画，表现为"闪一下"。
    shown: Option<PathBuf>,
    /// 目标图的源尺寸。`validate_current` 先算好放这里，图真的就绪了才交给 `view`。
    pending_dims: Option<(u32, u32)>,
    /// 当前图片无法显示的原因。`None` 表示可显示。
    ///
    /// GPUI 的 `img` 解码失败时只是静默空白，不返回错误，所以这里在渲染前
    /// 自己查：文件在不在、是不是空文件、魔数是否对得上扩展名。
    load_error: Option<String>,
    /// 用户手动旋转的档位（显示层，不写回文件）。换图时归零。
    turn: rotate::Turn,
    /// 旋转后的图像。`None` 表示当前档位无需旋转，或还在后台生成中。
    rotated: Option<Arc<gpui_kit::Image>>,
    /// 旋转生成是否在进行中。防止连点重复起后台任务。
    rotate_inflight: bool,
    /// 上一次同步给系统窗口标题的文本。
    ///
    /// 用来避免每帧都调 `set_window_title`：翻页才需要改标题。
    last_window_title: String,
    /// 关窗收尾是否已执行。
    ///
    /// 系统关闭（标题栏 X）与 Esc 键是两条独立路径，都会调 `finish_close`；
    /// 不做幂等保护会让"已开窗口数"计数被减两次，后续窗口的级联位置全错。
    close_done: bool,
    /// 正在拖动平移：按下时的鼠标位置与图片原点。
    drag: Option<Drag>,
    /// 缩略图缓存：路径 -> 已生成的小图。
    ///
    /// 缩略图自己生成而不是让 GPUI 解原图——原图分辨率下生成一张
    /// 4000×3000 的缩略图要解出 48MB 像素，17 张就是几百 MB 的无用开销。
    /// 详见 `viewer::thumb` 模块。
    thumbs: thumb::ThumbCache,
    /// 主图缓存：路径 -> 按视口分辨率解码好的图片。
    ///
    /// GPUI 直接 `img(path)` 会全分辨率解码（16000² 约 1GB）。
    /// 这里每帧检查视图需要的物理像素，只在不够时后台升档，
    /// 并且每张图只保留一份分辨率。详见 `viewer::scaled`。
    scaled: scaled::ScaledCache,
    /// 右下角导航图用的缩略图：路径 + 图，只存当前这一张。
    ///
    /// 和 `thumbs` 分开是因为尺寸不同：条子里是 64px，导航图要 192px。
    /// 把条子里的图拉到导航图尺寸会糊成色块，而把所有条子缩略图都提到
    /// 192px 又要多占好几倍内存。详见 `viewer::minimap`。
    ///
    /// 内层 `None` = 试过了但解不出来。必须记住这个失败：否则渲染每帧都会
    /// 重新派发一次解码，坏文件会让后台线程空转到用户关窗为止。
    minimap_thumb: Option<(PathBuf, Option<Arc<gpui_kit::Image>>)>,
    /// 正在生成导航图缩略图的路径，防止每帧重复派发。
    minimap_pending: Option<PathBuf>,
    /// 右键菜单。`None` 表示关着。
    menu: Option<menu::Menu>,
    /// 幻灯片播放状态（间隔 + 是否在播）。
    slideshow: slideshow::Slideshow,
    /// 是否有模态对话框正在弹。
    ///
    /// 系统对话框是**阻塞**的，一个没关之前再点一次会叠出第二个对话框，
    /// 用户会以为程序发疯。所有"另存为 / 复制到文件夹 / 重命名"共用这个闸门。
    dialog_busy: bool,
    /// 鼠标是否在画布（图片区域）内。左右翻页箭头据此一起淡入淡出——
    /// 鼠标进画布就显示两个，离开才隐藏，不必精确移到按钮上。
    canvas_hovered: bool,
    /// 取色 HUD 当前显示的光标下像素。`None` = 不显示。
    pick: Option<picker::Picked>,
    /// 已锁定的取色快照：单击画布把当前色钉住存进来，不再随鼠标变。
    /// 每项可单独点复制，整体在退出取色模式时清空。
    locked_picks: Vec<picker::Picked>,
    /// 取色模式是否激活。Alt 点按切换，激活后 HUD 常驻、鼠标在画布上
    /// 移动实时取色，方便逐行点 HUD 复制；再点 Alt 或 Esc 关闭。
    pick_active: bool,
    /// 三路 Alt 信号的去重状态机（Idle / Down / Toggled）。
    /// 上升沿 Idle→Toggled 并 toggle；keystroke 兜底只在 Idle 时 toggle。
    /// 用一个字段编码，省得 blank 因多一个字段超 R13 行数。
    alt_phase: u8,
    /// 鼠标是否停在取色 HUD 上。停在上面时冻结取色值——否则鼠标一移到
    /// HUD 上去点某行，取色值就跳成 HUD 覆盖下的像素，点不到想要的那个。
    picker_hovered: bool,
    /// 当前悬停的底栏工具 id。交给 `motion::hover_bg` 做底色插值过渡。
    hovered_tool: Option<&'static str>,
    /// 当前悬停的菜单条目（`列 * 1024 + 行`）。同上，做底色过渡。
    hovered_menu_item: Option<usize>,
    /// 缩放去抖截止时间。
    ///
    /// 滚轮/连按 `±` 时几何每帧都在变，而 ROI 解码一次要读目标区域的整批扫描线
    /// （500MB BMP 约 80MB IO）。跟着每一级去解，画面永远追不上指针，手感就是"卡"。
    /// 所以图标一变为先记一个截止时间，等手停下来再解一版清晰的。
    decode_due: Option<std::time::Instant>,
    /// 已经安排了一次延迟重解，避免每帧都起线程。
    decode_pending: bool,
    /// 缩放过渡：把"当前 → 目标"的倍率变化摊到一百多毫秒的渲染帧上。
    zoom_anim: Option<ZoomAnim>,
    /// 当前图最近一次解码失败的说明。
    ///
    /// 失败后画布要显示错误面板而不是永远挂着占位文案；同时它也是
    /// `ensure_scaled` 的重试刹车——没有它，坏文件会每帧重解一次。
    /// 换图时由 `validate_current` 清空。
    decode_error: Option<String>,
    /// 主图解码取消代数：每次新解码取号，还在跑的解码发现自己的号过期
    /// 就提前退出，把 IO/CPU 让给新请求（BACKLOG B-02）。
    cancel_seq: Arc<std::sync::atomic::AtomicU64>,
    /// 动图播放驱动（GIF / 带 ANIM 标志的 WebP）。`None` = 未在播。
    ///
    /// 帧由独立线程解码、经 channel 送回；`Drop` 会置停止位。
    /// 放大不中断播放，清晰度由 GPU 拉伸兜底（见 `viewer::animation`）。
    anim: Option<animation::AnimationRun>,
    /// 当前目标文件的嗅探格式。GIF / WebP 据此决定是否起动图驱动。
    current_format: Option<Format>,
    /// 当前文件是否是带 ANIM 标志的 WebP（VP8X 扩展格式的动画位）。
    webp_animated: bool,
    /// 待释放的 GPUI 图集纹理（被替换 / 淘汰的旧图块）。
    ///
    /// GPUI 没有 `Arc<RenderImage>` 的 Drop 钩子，`App::drop_image` 是唯一
    /// 释放入口；拿不到 `cx` 的路径先把图块存这里，下一帧统一释放。
    /// 漏掉就是每解码一次（动图每帧一块）在 GPU 里留一块永不回收的纹理。
    atlas_releases: Vec<Arc<RenderImage>>,
}

/// 缩放过渡的起始快照。`resolve` 给出终态倍率，这里负责把过程铺到帧上。
#[derive(Clone, Copy)]
struct ZoomAnim {
    /// 起跳倍率：取"当前实际呈现"的值，中途再滚不会跳回起点。
    from_scale: f32,
    /// 目标倍率（probe 直接跳过去时的 `view.scale`）。
    to_scale: f32,
    /// 画布坐标锚点：光标位置或视口中心，锚点下的源像素全程不动。
    anchor: (f32, f32),
    /// 起跳时的图片原点。
    origin_from: (f32, f32),
    /// 动画结束时是否夹回视口。
    ///
    /// 切档（F / 双击 / 工具栏）是一次明确的"重新摆好画面"，结束时夹一次；
    /// 滚轮/菜单按比例缩放是画布式操作，**不能夹**——用户把图拖到空白处
    /// 再缩放时，一夹就会把画面弹回视口。
    reframe: bool,
    started: std::time::Instant,
    duration: std::time::Duration,
}

/// 过渡帧的 origin：按倍率比例缩放"锚点到图角"的距离，锚点下的像素保持不动。
fn zoom_frame_origin(
    anchor: (f32, f32),
    origin_from: (f32, f32),
    from_scale: f32,
    scale: f32,
) -> (f32, f32) {
    let ratio = scale / from_scale.max(f32::EPSILON);
    (
        anchor.0 - (anchor.0 - origin_from.0) * ratio,
        anchor.1 - (anchor.1 - origin_from.1) * ratio,
    )
}

/// 一次拖动的起点。
///
/// `Copy` 是为了让 `on_drag_move` 能先按值取出再改 `self`：
/// 借用 `self.drag` 的同时又要写 `self.view`，不拷一份过不了借用检查。
#[derive(Clone, Copy)]
struct Drag {
    /// 这次拖动在拖什么
    what: DragKind,
    /// 按下时的鼠标位置（画布坐标）
    at: (f32, f32),
    /// 按下时的图片原点
    origin: (f32, f32),
}

/// 左键拖动的两种目标。
///
/// 按下时按坐标判断一次，之后整个拖动过程都按这个判断走：
/// 手滑出导航图范围也不该突然变成拖画面。
#[derive(Clone, Copy, PartialEq)]
enum DragKind {
    /// 拖动画面
    Pan,
    /// 在右下角导航图上拖，移动视口
    Minimap,
    /// 拖缩略图条上边缘调整高度。记录按下时的窗口 y 与条高：
    /// 往上拖 y 变小、条子变高，所以新高度 = 起始高度 + (起始 y − 当前 y)。
    StripResize { start_y: f32, start_height: f32 },
}

/// 从配置读入的跨窗口偏好，只在开窗时取一次。
struct ViewerPrefs {
    strip_on: bool,
    strip_height: f32,
    pathbar_on: bool,
    wrap_nav: bool,
    ctrl_wheel_zoom: bool,
    wheel_guide_open: bool,
    keys: keys::KeyMap,
}

impl Viewer {
    pub fn new(path: PathBuf, fit: bool) -> Self {
        let (files, index) = collect_list(&path);
        let mut viewer = Self::blank(files, index);
        // 界面带 / 循环翻页 / 键位都是跨窗口偏好，必须读配置
        let config = vlite_core::config::Config::load();
        let prefs = Self::prefs_from(&config);
        viewer.strip_on = prefs.strip_on;
        viewer.strip_height = prefs.strip_height;
        viewer.pathbar_on = prefs.pathbar_on;
        viewer.wrap_nav = prefs.wrap_nav;
        viewer.ctrl_wheel_zoom = prefs.ctrl_wheel_zoom;
        viewer.wheel_guide_open = prefs.wheel_guide_open;
        viewer.keys = prefs.keys;
        viewer.initial_zoom(fit);
        viewer
    }

    /// 与偏好无关的初始状态。`new` 只覆盖从配置读来的那几项。
    // audit-allow: 纯字段初始化表，加一个状态字段就多一行，拆无可拆
    fn blank(files: Vec<PathBuf>, index: usize) -> Self {
        // audit-allow: 纯字段初始化表，加一个状态字段就多一行，无法再拆
        Self {
            files,
            index,
            view: View::new(),
            dims: None,
            meta: None,
            fullscreen: false,
            help_open: false,
            help_scroll: ScrollHandle::new(),
            detail_open: false,
            detail_scroll: ScrollHandle::new(),
            scroll_accum: 0.,
            strip_scroll: strip::StripScroll::new(),
            notice: None,
            strip_on: true,
            strip_height: STRIP_HEIGHT,
            pathbar_on: true,
            strip_hovered: false,
            wrap_nav: true,
            ctrl_wheel_zoom: true,
            wheel_guide_open: false,
            keys: keys::KeyMap::load(&vlite_core::config::Config::default()),
            bounds_hooked: false,
            activation_sub: None,
            keystroke_sub: None,
            shown: None,
            pending_dims: None,
            load_error: None,
            turn: rotate::Turn::None,
            rotated: None,
            rotate_inflight: false,
            last_window_title: String::new(),
            close_done: false,
            drag: None,
            thumbs: thumb::ThumbCache::new(),
            scaled: scaled::ScaledCache::new(),
            minimap_thumb: None,
            minimap_pending: None,
            menu: None,
            slideshow: slideshow::Slideshow::new(),
            dialog_busy: false,
            canvas_hovered: false,
            pick: None,
            locked_picks: Vec::new(),
            pick_active: false,
            alt_phase: 0,
            picker_hovered: false,
            hovered_tool: None,
            hovered_menu_item: None,
            decode_due: None,
            decode_pending: false,
            zoom_anim: None,
            decode_error: None,
            cancel_seq: Arc::new(std::sync::atomic::AtomicU64::new(0)),
            anim: None,
            current_format: None,
            webp_animated: false,
            atlas_releases: Vec::new(),
        }
    }

    /// 从配置取出跨窗口偏好。单独成函数是为了让 `new` 的字段表不被配置项淹没。
    fn prefs_from(config: &vlite_core::config::Config) -> ViewerPrefs {
        let saved = crate::prefs::get(config);
        ViewerPrefs {
            strip_on: saved.strip,
            strip_height: saved.strip_height.clamp(STRIP_HEIGHT_MIN, STRIP_HEIGHT_MAX),
            pathbar_on: saved.pathbar,
            wrap_nav: saved.wrap_nav,
            ctrl_wheel_zoom: saved.ctrl_wheel_zoom,
            wheel_guide_open: !saved.wheel_prompted,
            keys: keys::KeyMap::load(config),
        }
    }

    /// 起步档位：关掉"默认适应窗口"时按 1:1 打开；随后校验当前文件。
    fn initial_zoom(&mut self, fit: bool) {
        if !fit {
            self.view.zoom = Zoom::Scale(1.0);
        }
        self.validate_current();
    }

    fn current(&self) -> Option<&Path> {
        self.files.get(self.index).map(|p| p.as_path())
    }

    /// 把本窗口的偏好（界面带、循环翻页）写回配置。
    ///
    /// 写盘失败只记日志：偏好没存上不算错误，当前窗口的显示不受影响，
    /// 为此弹一句"保存失败"反而像出了大问题。
    ///
    /// 只覆盖**查看器自己能改的三个字段**，不整体替换配置，也不写
    /// `viewer_ctrl_wheel_zoom`：那个开关只在设置页里拨（或由首次引导的选项写入，
    /// 见 `guide::persist_wheel_choice`），本窗口日常只读。
    /// 顺手把它写回去的话，设置页刚改完、本窗口还没重新获得焦点时按一下 `T`，
    /// 就会拿这份过期副本把用户的设置覆盖掉。
    pub(crate) fn save_prefs(&self) {
        let mut config = vlite_core::config::Config::load();
        crate::prefs::update(&mut config, |p| {
            p.strip = self.strip_on;
            p.strip_height = self.strip_height;
            p.pathbar = self.pathbar_on;
            p.wrap_nav = self.wrap_nav;
        });
        // 后台落盘：失败只进日志（HDD 上 fsync 偶发秒级，不能冻 UI）
        vlite_core::config::save_detached(config);
    }

    /// 重新读一次偏好与键位。窗口重新获得焦点时调用。
    ///
    /// 为什么需要：宿主的设置页与查看器是**两个窗口**，用户在设置里改了
    /// 查看器的键位或关了缩略图条，已经开着的查看器不会自己知道。
    /// 不重读的话，用户会得到"设置里明明写了 J，按了没反应"。
    ///
    /// 不做 `reflow`：调用点在渲染开头，这一帧的 `render` 本来就会按新
    /// 界面带重算画布；在这里再算一遍只是白做，还会多一次通知。
    fn reload_prefs(&mut self) {
        let config = vlite_core::config::Config::load();
        let saved = crate::prefs::get(&config);
        self.strip_on = saved.strip;
        self.strip_height = saved.strip_height.clamp(STRIP_HEIGHT_MIN, STRIP_HEIGHT_MAX);
        self.pathbar_on = saved.pathbar;
        self.wrap_nav = saved.wrap_nav;
        self.ctrl_wheel_zoom = saved.ctrl_wheel_zoom;
        self.keys = keys::KeyMap::load(&config);
    }

    /// 检查当前图片为什么可能显示不出来，结果写进 `load_error`。
    ///
    /// 能给出确定性结论的三类：文件不存在、空文件、内容与图片格式不符。
    /// 真"编码不支持"仍会漏（那要真正解码才知道），但覆盖了绝大多数情况。
    fn validate_current(&mut self) {
        // 尺寸先落到 `pending_dims`，等目标图真的解码完成再交给 `view`：
        // 早一步换尺寸，旧图会被按新图的比例拉伸，闪烁之外还会跳一下。
        self.pending_dims = None;
        self.decode_error = None;
        self.current_format = None;
        self.webp_animated = false;
        // 目标要变了：在途的主图解码立即作废，别让旧图把区域跑完（B-02）
        self.cancel_seq
            .fetch_add(1, std::sync::atomic::Ordering::SeqCst);
        // 先转成 owned 路径：下面要写 self.pending_dims / self.meta，
        // 借用 self.current() 的切片过不了借用检查。
        let current = self.current().map(|p| p.to_path_buf());
        self.load_error = match current {
            None => Some("没有可显示的图片".to_string()),
            Some(path) => {
                let meta = std::fs::metadata(&path);
                match meta {
                    Err(e) => Some(format!("无法读取文件：{e}")),
                    Ok(m) if m.len() == 0 => Some("文件是空的（0 字节）".to_string()),
                    Ok(m) => {
                        // 文件头只读一次：尺寸/格式/方向/EXIF 都从同一份 512KB
                        // 头部解析出来（以前尺寸、元信息、方向各读一遍）。
                        // 尺寸用**显示尺寸**（已按 EXIF 方向校正），与解码器一致。
                        let inspect = crate::image::inspect(&path);
                        self.pending_dims = inspect.as_ref().and_then(|i| i.size);
                        self.meta = inspect
                            .clone()
                            .and_then(|i| ImageMeta::from_inspect(&path, m.len(), i));
                        // 动图分岔：GIF 一律；WebP 只有带 ANIM 标志的扩展格式才算。
                        self.current_format = inspect.as_ref().and_then(|i| i.format);
                        if self.current_format == Some(Format::Webp) {
                            self.webp_animated = crate::image::webp_is_animated(&path);
                        }
                        match inspect {
                            // 文件头都读不出来（打开失败等）
                            None => Some("无法读取文件头".to_string()),
                            // 连魔数都不对：不是图片
                            Some(i) if i.format.is_none() => {
                                Some("内容不是可识别的图片格式（文件可能已损坏）".to_string())
                            }
                            // TIFF 的尺寸解析不出来仍放行：GPUI 能解，自适应交给它
                            Some(i) if i.size.is_none() && i.format != Some(Format::Tiff) => Some(
                                "图片数据已损坏（读不到有效尺寸），请重新获取该文件".to_string(),
                            ),
                            Some(_) => None,
                        }
                    }
                }
            }
        };
    }

    /// 目标图解码完成后，才把画面从旧图切过去。
    ///
    /// 主图走自己的缩放解码缓存：换路径那一帧旧图会被清掉，
    /// 新图还没解码完，于是"闪一下"。这里让 `shown` 一直指着旧图，
    /// 确认目标已进缓存后才切换，并把源尺寸同时换过去——
    /// 尺寸早换一帧的话，旧图会被按新图的比例拉伸，闪烁之外还多一下跳动。
    fn commit_ready_image(&mut self) {
        let Some(target) = self.current().map(|p| p.to_path_buf()) else {
            self.shown = None;
            self.dims = self.pending_dims;
            return;
        };
        // 确定性的加载错误无需等解码，直接显示错误面板。
        // 正常路径看的是自己的缩放解码缓存，不再是 GPUI 的路径资源加载器。
        let ready = self.load_error.is_some() || self.scaled.get(&target).is_some();
        if !ready || self.shown.as_deref() == Some(target.as_path()) {
            return;
        }
        // 首张图不重置档位：`fit=false`（设置里关掉"默认适应窗口"）打开就该是 1:1，
        // 无条件 reset 会把用户设的初始档位直接吃掉。只有真正**换图**才回到适应窗口。
        let first_image = self.shown.is_none();
        self.shown = Some(target);
        self.dims = self.pending_dims;
        // 旋转是"这一张图"的显示状态：换图后归零，不把上一张的朝向带到下一张。
        self.turn = rotate::Turn::None;
        self.rotated = None;
        self.rotate_inflight = false;
        // 换图后回到适应窗口：保留上一张的 300% 缩放会让新图只看到一角
        if !first_image {
            self.view.reset();
        }
        // 换图后几何重置，进行中的缩放过渡作废
        self.cancel_zoom_anim();
        // 新图已经接上，旧图附近的预览可以回收了。
        self.prune_scaled();
    }

    /// 按当前视图真正需要的物理像素发起主图解码。
    ///
    /// 渲染每帧都会问一次，但只有"还没解码"或"放大超过当前分辨率"才真正做事：
    /// `inflight` 与缓存里的 `edge` 挡住其余调用。解码在后台线程，完成后回 UI
    /// 写缓存并 `notify()`；期间画布继续画旧图。
    fn ensure_scaled(&mut self, cx: &mut Context<Self>) {
        let Some(path) = self.current().map(|p| p.to_path_buf()) else {
            return;
        };
        // 拖动中不发起新解码。ROI 解码一次要读目标区域的整批扫描线（500MB BMP
        // 约 80MB），跟着指针每帧重解会让画面一直落后于手；松手后 `on_drag_end`
        // 再补一次。拖动期间画的是已解码的那块，够用。
        if self.drag.is_some() {
            return;
        }
        // 这张图已经解失败过：别再试，等换图后 `validate_current` 清掉。
        if self.decode_error.is_some() {
            return;
        }
        // 动图：帧由独立驱动线程供给，不走 ROI 解码；
        // 放大超过解码清晰度时由 GPU 拉伸兜底（见 `animation.rs`）。
        self.ensure_animation(cx);
        if self.anim_active() {
            return;
        }
        if self.decode_debounced(cx) {
            return;
        }
        // 目标尺寸在 `pending_dims` 里；为空说明是 TIFF 之类读不到尺寸的格式，
        // 继续走 GPUI 的路径回退，不要在这里猜一个尺寸去解码。
        let Some((width, height)) = self.pending_dims else {
            return;
        };
        if !self.contents_visible() || self.preview_covers(&path) {
            return;
        }
        self.start_decode(&path, (width, height), cx);
    }

    /// 决策并发起主图解码：算请求区域，看在途的能不能用，要不要取消重排。
    fn start_decode(&mut self, path: &Path, dims: (u32, u32), cx: &mut Context<Self>) {
        let (width, height) = dims;
        // 目标还没显示（首图 / 换图提交前）：按 commit 之后的视图预算 ROI——
        // 用旧倍率解出来的块必被丢弃，实测每次开图因此白解一次。
        let pending = self.shown.as_deref() != Some(path);
        let (region, out_w, out_h, density) = if pending {
            scaled::needed_region_pending(&self.view, (width, height), self.shown.is_none())
        } else {
            let (region, w, h) = scaled::needed_region(&self.view, (width, height));
            (region, w, h, scaled::needed_density(&self.view))
        };
        // 解码诊断流水账：默认不输出，`VLITE_DIAG_DECODE=1` 时写进日志。
        // 以前的实现在这里每次渲染都打一行，交互时日志暴涨（BACKLOG B-01）。
        diag_decode(format!(
            "[diag] ensure_scaled path={:?} region={region:?} out={out_w}x{out_h} density={density:.3} cached={:?} shown={:?}",
            path.file_name().unwrap_or_default(),
            self.scaled.get(path).map(|i| (i.region, i.density)),
            self.shown.as_deref().and_then(|p| p.file_name()),
        ));
        if self
            .scaled
            .get(path)
            .is_some_and(|image| scaled::covers(&image, region, density))
        {
            return;
        }
        if !self.scaled.begin_main(path, region, density) {
            // 在途解码服务不了当前请求（它跑的时候几何又变了）：立刻取消。
            // 大图一轮解码是秒级，等它整幅跑完再重解是最贵的一种浪费（B-02）。
            if self.scaled.inflight_serves(path, region, density) == Some(false) {
                self.cancel_seq
                    .fetch_add(1, std::sync::atomic::Ordering::SeqCst);
                diag_decode("[diag] cancel inflight decode (stale)".to_string());
            } else {
                diag_decode("[diag] begin=false (inflight)".to_string());
            }
            return;
        }
        let generation = self
            .cancel_seq
            .fetch_add(1, std::sync::atomic::Ordering::SeqCst)
            + 1;
        diag_decode("[diag] decode spawned".to_string());
        self.spawn_decode(path, dims, region, (out_w, out_h), density, generation, cx);
    }

    /// 缩放去抖窗口内不动：滚轮连滚五级就重解五次，等于自己给自己制造卡顿。
    /// 到点由后台线程回调进来重试，不靠渲染帧轮询。返回 true 表示本帧跳过。
    fn decode_debounced(&mut self, cx: &mut Context<Self>) -> bool {
        if let Some(due) = self.decode_due {
            if std::time::Instant::now() < due {
                self.schedule_decode(cx);
                return true;
            }
            self.decode_due = None;
        }
        false
    }

    /// 画布式拖动允许把图整张拖出视口。视口里看不到图时没必要解码，
    /// 否则 origin 反投影出的源坐标落在图外，会白白解一个边角小块。
    fn contents_visible(&self) -> bool {
        let (disp_w, disp_h) = self.view.display_size();
        if disp_w <= 0. || disp_h <= 0. {
            // 源尺寸还没提交（首图 / 换图提交前）：画布此刻确实是空的，
            // 但解码正是让图可见的唯一途径，必须放行——否则首图永远解不出来。
            return true;
        }
        let (ox, oy) = self.view.origin;
        let (vw, vh) = self.view.viewport;
        !(ox >= vw || oy >= vh || ox + disp_w <= 0. || oy + disp_h <= 0.)
    }

    /// 换图期间新目标还没显示出来：先用适应窗口的一版预览顶上，不要按
    /// 上一张的高倍率去解 ROI——翻页马上会重置视图，那是白解。
    fn preview_covers(&self, path: &Path) -> bool {
        if self.shown.as_deref() == Some(path) {
            return false;
        }
        // 预览图覆盖整图即可；已有任意图块也比空白强，不重复解。
        self.scaled.get(path).is_some_and(|image| {
            image.region.contains(PixelRect {
                x: 0,
                y: 0,
                width: 1,
                height: 1,
            })
        })
    }

    /// 后台解码主图，完成后回 UI 写缓存并通知。
    /// 到门槛补一帧，让"解码中…"自己出现（不指望别的重绘恰好路过）。
    fn schedule_indicator_tick(cx: &mut Context<Self>) {
        cx.spawn(async move |entity, cx| {
            cx.background_executor()
                .spawn(async { std::thread::sleep(DECODE_INDICATOR_DELAY) })
                .await;
            let _ = entity.update(cx, |_, cx| cx.notify());
        })
        .detach();
    }

    /// 后台解码主图，完成后回 UI 写缓存并通知。
    #[allow(clippy::too_many_arguments)]
    /// 主图解码成功后的收尾：换入新块、排底图、预取邻居。
    fn on_main_decode_ready(
        &mut self,
        path: &Path,
        image: scaled::ScaledImage,
        cx: &mut Context<Self>,
    ) {
        let old = self.scaled.finish(path, image);
        self.stash_atlas_release(old);
        // 主图就绪后排一张整图底图：缩小/回退时用它兜底，
        // 免去每次都重解大区域的等待（见 ensure_base）。
        self.ensure_base(cx);
        // 当前图就绪后再预取前后各一张：用户按方向键切图时，
        // 邻居已经在缓存里，不用再等一次 WIC 解码。
        self.prefetch_neighbors(cx);
    }

    #[allow(clippy::too_many_arguments)]
    fn spawn_decode(
        &mut self,
        path: &Path,
        dims: (u32, u32),
        region: PixelRect,
        out: (u32, u32),
        density: f32,
        generation: u64,
        cx: &mut Context<Self>,
    ) {
        let path = path.to_path_buf();
        let decode_path = path.clone();
        let cancel = Arc::clone(&self.cancel_seq);
        Self::schedule_indicator_tick(cx);
        cx.spawn(async move |entity, cx| {
            let result = cx
                .background_executor()
                .spawn(async move {
                    scaled::decode_region_to_image(
                        &decode_path,
                        region,
                        dims,
                        out.0,
                        out.1,
                        density,
                        Some((cancel.as_ref(), generation)),
                    )
                })
                .await;
            let _ = entity.update(cx, |this, cx| {
                diag_decode(format!("[diag] decode done ok={}", result.is_ok()));
                match result {
                    Ok(image) => this.on_main_decode_ready(&path, image, cx),
                    Err(reason) if reason == vlite_platform::image_decode::DECODE_CANCELLED => {
                        // 被新请求取代：清在途标记即可，不是错误，也不弹面板
                        diag_decode("[diag] decode cancelled".to_string());
                        this.scaled.fail(&path);
                    }
                    Err(reason) => {
                        vlite_core::log::warn(format!(
                            "主图缩放解码失败 {}: {reason}",
                            path.display()
                        ));
                        // 让画布显示错误面板，并刹住重试循环
                        this.decode_error = Some(format!("解码失败：{reason}"));
                        this.scaled.fail(&path);
                    }
                }
                this.prune_scaled();
                cx.notify();
            });
        })
        .detach();
    }

    /// 为当前图解一张整图低清底图，作为缩放时的兜底块。
    ///
    /// 只解一次：高 ROI 块覆盖不了放大缩小的全过程，底图覆盖整图，缩小到任意
    /// 倍率都能立刻顶上，省掉"每次缩小都重解一大块"的等待。解码很轻——输出
    /// 边长按适应窗口的物理像素算（约视口大小），后台线程完成即缓存。
    fn ensure_base(&mut self, cx: &mut Context<Self>) {
        let Some(path) = self.current().map(|p| p.to_path_buf()) else {
            return;
        };
        let Some(dims) = self.pending_dims else {
            return;
        };
        if !self.scaled.begin_base(&path) {
            return;
        }
        let cap = scaled::preview_edge_for(self.view.viewport, self.view.scale_factor, dims)
            .min(scaled::PREFETCH_EDGE);
        let decode_path = path.clone();
        cx.spawn(async move |entity, cx| {
            let result = cx
                .background_executor()
                .spawn(async move { scaled::decode_preview(&decode_path, dims, cap) })
                .await;
            let _ = entity.update(cx, |this, cx| {
                match result {
                    Ok(image) => {
                        let old = this.scaled.finish_base(&path, image);
                        if let Some(old) = old {
                            this.atlas_releases.push(old.render.clone());
                        }
                    }
                    Err(_) => this.scaled.fail_base(&path),
                }
                cx.notify();
            });
        })
        .detach();
    }

    /// 安排一次去抖后的重解。
    ///
    /// 不能指望 `smol::Timer`：GPUI 的执行器没有 reactor，定时器会永久挂住。
    /// 和项目里其它定时逻辑一样，后台线程睡够时间再回 UI 线程问一遍。
    fn schedule_decode(&mut self, cx: &mut Context<Self>) {
        if self.decode_pending {
            return;
        }
        self.decode_pending = true;
        cx.spawn(async move |entity, cx| {
            cx.background_executor()
                .spawn(async move { std::thread::sleep(DECODE_DEBOUNCE) })
                .await;
            let _ = entity.update(cx, |this, cx| {
                this.decode_pending = false;
                // 手还在滚的话 `decode_due` 已经被推后，这一轮会被再挡一次。
                this.ensure_scaled(cx);
            });
        })
        .detach();
    }

    /// 导航图缩略图：按需为**当前图**解一张 192px 的。
    ///
    /// 只在导航图真要显示时才解——整图看得见的时候它根本不出现，
    /// 没必要为每张翻过的图都付一次解码。换图后旧的那张作废（路径对不上），
    /// 所以这里只存一份，不做 LRU。
    fn ensure_minimap_thumb(&mut self, cx: &mut Context<Self>) {
        if !minimap::needed(&self.view) {
            return;
        }
        let Some(path) = self.current().map(|p| p.to_path_buf()) else {
            return;
        };
        if self.minimap_thumb.as_ref().is_some_and(|(p, _)| *p == path) {
            return;
        }
        if self.minimap_pending.as_deref() == Some(path.as_path()) {
            return;
        }
        self.minimap_pending = Some(path.clone());
        let decode_path = path.clone();
        cx.spawn(async move |entity, cx| {
            let png = cx
                .background_executor()
                .spawn(async move { thumb::thumbnail_png(&decode_path, minimap::THUMB_EDGE) })
                .await;
            let _ = entity.update(cx, |this, cx| {
                this.minimap_pending = None;
                // 解不出来也记一笔（内层 None）：导航图退化成一块底色 + 视口框，
                // 仍然能用，而且不会每帧重试。
                let image = png.map(|png| Arc::new(thumb::to_gpu_image(png)));
                this.minimap_thumb = Some((path, image));
                cx.notify();
            });
        })
        .detach();
    }

    /// 预取前后各一张邻居图的预览分辨率。
    ///
    /// 只预取"适应窗口"所需的一档，且最多两张；解码失败只清 inflight，
    /// 不影响当前图。用户连续翻页时，下一步就能直接命中缓存。
    fn prefetch_neighbors(&mut self, cx: &mut Context<Self>) {
        if self.files.len() < 2 {
            return;
        }
        let mut targets = Vec::new();
        for offset in [1isize, -1isize] {
            let index = self.index as isize + offset;
            if index < 0 || index >= self.files.len() as isize {
                continue;
            }
            let path = self.files[index as usize].clone();
            if self.scaled.get(&path).is_some() {
                continue;
            }
            if !self.scaled.begin(&path) {
                continue;
            }
            targets.push(path);
        }
        if targets.is_empty() {
            return;
        }
        let viewport = self.view.viewport;
        let scale_factor = self.view.scale_factor;
        cx.spawn(async move |entity, cx| {
            let results = cx
                .background_executor()
                .spawn(async move {
                    let mut out = Vec::new();
                    for path in targets {
                        let Some((width, height)) = crate::image::display_size(&path) else {
                            out.push((path, None));
                            continue;
                        };
                        let needed =
                            scaled::preview_edge_for(viewport, scale_factor, (width, height));
                        let cap = needed.min(scaled::PREFETCH_EDGE);
                        let image = scaled::decode_preview(&path, (width, height), cap).ok();
                        out.push((path, image));
                    }
                    out
                })
                .await;
            let _ = entity.update(cx, |this, cx| {
                for (path, image) in results {
                    match image {
                        Some(image) => {
                            let old = this.scaled.finish(&path, image);
                            this.stash_atlas_release(old);
                        }
                        None => this.scaled.fail(&path),
                    }
                }
                this.prune_scaled();
                cx.notify();
            });
        })
        .detach();
    }

    /// 只保留当前图附近几张的预览缓存，避免浏览大目录时每张 4MB 地累积。
    fn prune_scaled(&mut self) {
        let start = self.index.saturating_sub(2);
        let end = (self.index + 3).min(self.files.len());
        let mut keep: std::collections::HashSet<PathBuf> =
            self.files[start..end].iter().cloned().collect();
        if let Some(shown) = &self.shown {
            keep.insert(shown.clone());
        }
        let removed = self.scaled.retain(&keep);
        // 被淘汰的图块可能画过：纹理排进队列，由下一帧统一释放。
        for image in removed {
            self.atlas_releases.push(image.render.clone());
        }
    }

    /// 把被替换的旧图块排进待释放队列（拿不到 `cx` 的路径用它）。
    fn stash_atlas_release(&mut self, old: Option<Arc<scaled::ScaledImage>>) {
        if let Some(old) = old {
            self.atlas_releases.push(old.render.clone());
        }
    }

    /// 释放待回收的图集纹理。每帧开头调一次；空队列时只是一个分支。
    fn flush_atlas_releases(&mut self, cx: &mut Context<Self>) {
        for render in self.atlas_releases.drain(..) {
            cx.drop_image(render, None);
        }
    }

    /// 按倍率缩放，锚点取光标位置，画面按过渡追到新倍率。
    ///
    /// `cursor` 是光标在**画布**里的坐标。锚定到光标是看图软件的标准行为：
    /// 放大时想看的细节不会跑出屏幕。
    fn zoom_by(&mut self, factor: f32, cursor: (f32, f32), cx: &mut Context<Self>) {
        if self.dims.is_none() {
            self.notice = Some("读不到图片尺寸，无法按比例缩放".to_string());
            cx.notify();
            return;
        }
        // 终态先按原逻辑算出来（锚点换算与直接跳一致），显示走过渡；
        // 过渡中连滚只重设终态，从当前画面接着走。
        let mut probe = self.view;
        probe.zoom_by(factor, cursor);
        // 按比例缩放不改 reframe：拖到空白处缩放时图要留在原地。
        self.begin_zoom_anim(probe, cursor, vlite_ui::motion::FAST, false);
        self.notice = None;
        cx.notify();
    }

    /// 启动（或接续）缩放过渡：画面按缓动追到 `probe` 的终态。
    pub(crate) fn begin_zoom_anim(
        &mut self,
        probe: View,
        anchor: (f32, f32),
        duration: std::time::Duration,
        reframe: bool,
    ) {
        self.zoom_anim = Some(ZoomAnim {
            from_scale: self.view.scale,
            to_scale: probe.scale,
            anchor,
            origin_from: self.view.origin,
            reframe,
            started: std::time::Instant::now(),
            duration,
        });
        // 档位与因子立刻取目标值：滚轮连击的倍数累积、% 标签、双击切档都以目标为基准
        self.view.zoom = probe.zoom;
        self.view.factor = probe.factor;
        // 过渡期间不解码：去抖截止推到动画结束之后，`ensure_scaled` 整段跳过
        self.decode_due = Some(std::time::Instant::now() + duration + DECODE_DEBOUNCE);
    }

    /// 取消进行中的缩放过渡（换图、拖动、重置时调用）。
    pub(crate) fn cancel_zoom_anim(&mut self) {
        self.zoom_anim = None;
    }

    /// 每帧推进缩放过渡；结束后画面就停在 `resolve` 算出的目标倍率上。
    fn apply_zoom_anim(&mut self, window: &Window) {
        let Some(anim) = self.zoom_anim else {
            return;
        };
        let t = anim.started.elapsed().as_secs_f32() / anim.duration.as_secs_f32();
        if t >= 1.0 {
            self.zoom_anim = None;
            // 只有切档才夹回视口；比例缩放保留用户拖开的位置。
            if anim.reframe {
                self.view.clamp();
            }
            return;
        }
        let eased = vlite_ui::motion::ease_out_cubic(t);
        let scale = anim.from_scale + (anim.to_scale - anim.from_scale) * eased;
        self.view.scale = scale;
        self.view.origin = zoom_frame_origin(anim.anchor, anim.origin_from, anim.from_scale, scale);
        window.request_animation_frame();
    }

    /// 显示百分比文本
    fn zoom_label(&self) -> String {
        match self.view.zoom {
            Zoom::FitWindow => "适应窗口".to_string(),
            Zoom::FitWidth => "适应宽度".to_string(),
            Zoom::Scale(f) => format!("{:.0}%", f * 100.),
        }
    }

    /// 顺时针旋转 90°，四档循环。只改显示，不写回原文件。
    ///
    /// 解码在后台线程做：大图原地旋转要几十到几百毫秒，压在渲染帧里会卡住窗口。
    /// 结果回来时校验"还是同一张图、还是同一档"，避免用户连点/翻页后旧结果覆盖新状态。
    fn rotate(&mut self, cx: &mut Context<Self>) {
        let Some(path) = self.current().map(|p| p.to_path_buf()) else {
            return;
        };
        let next = self.turn.next();
        self.turn = next;

        if !next.is_rotated() {
            // 转回原档：不需要解码，直接丢掉旋转图
            self.rotated = None;
            cx.notify();
            return;
        }
        if self.rotate_inflight {
            return;
        }
        self.rotate_inflight = true;
        // 后台闭包拿一份克隆，原 path 留给完成回调做"还是这张图"的校验。
        let bg_path = path.clone();
        cx.spawn(async move |entity, cx| {
            let result = cx
                .background_executor()
                .spawn(async move { rotate::rotate_image(&bg_path, next) })
                .await;
            let _ = entity.update(cx, |this, cx| {
                this.rotate_inflight = false;
                if this.current() == Some(path.as_path()) && this.turn == next {
                    this.rotated = result;
                }
                cx.notify();
            });
        })
        .detach();
    }

    /// 底栏工具按钮：直接复用菜单动作的分发，不另写一套逻辑。
    /// 这样键盘、右键菜单、工具栏三条入口走的是同一个 `on_menu_action`。
    fn toolbar_button(
        &self,
        p: &Palette,
        id: &'static str,
        glyph: &'static str,
        action: menu::MenuAction,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        // 底色用 transition 插值，鼠标进出是 120ms 平滑过渡而非硬切。
        let bg = vlite_ui::motion::hover_bg(
            format!("tool-bg-{id}"),
            self.hovered_tool == Some(id),
            p.surface_alt.alpha(0.0),
            p.surface_alt,
            window,
            cx,
        );
        div()
            .flex()
            .items_center()
            .justify_center()
            .w(px(24.))
            .h(px(22.))
            .rounded(p.radius_control)
            .bg(bg)
            .text_sm()
            .text_color(p.text)
            .cursor_pointer()
            .id(id)
            .on_hover(cx.listener(move |this, over: &bool, _, cx| {
                this.hovered_tool = if *over { Some(id) } else { None };
                cx.notify();
            }))
            .on_click(cx.listener(move |this, _, window, cx| {
                this.on_menu_action(action, window, cx);
            }))
            .child(glyph)
    }

    fn step(&mut self, delta: isize, cx: &mut Context<Self>) {
        if self.files.is_empty() {
            return;
        }
        self.step_to(delta);
        cx.notify();
    }

    /// 翻到第 `delta` 张，并重置视图。
    ///
    /// 与 [`Viewer::step`] 分开是为了能单测：翻页的状态变化不依赖 GPUI 上下文。
    ///
    /// 关掉"循环翻页"（`wrap_nav`）后，到头就停住并给一句提示：
    /// 按键完全没有反应会被当成失灵，比"到边界了"更让人困惑。
    fn step_to(&mut self, delta: isize) {
        let n = self.files.len() as isize;
        if n == 0 {
            return;
        }
        let raw = self.index as isize + delta;
        if self.wrap_nav {
            self.index = raw.rem_euclid(n) as usize;
        } else {
            let clamped = raw.clamp(0, n - 1);
            if clamped == self.index as isize {
                self.notice = Some(
                    if delta > 0 {
                        "已经是最后一张"
                    } else {
                        "已经是第一张"
                    }
                    .to_string(),
                );
                return;
            }
            self.index = clamped as usize;
        }
        self.notice = None;
        self.validate_current();
        // 换图后视图回到适应窗口：保留上一张的 300% 缩放会让新图只看到一角
        self.cancel_zoom_anim();
        self.view.reset();
        // 上一张残留的缩放去抖对新图没意义，别让新图白等一个窗口。
        self.decode_due = None;
    }

    /// 跳到指定的一张。超出范围则不动。
    pub(crate) fn goto(&mut self, index: usize, cx: &mut Context<Self>) {
        if index >= self.files.len() {
            return;
        }
        self.index = index;
        self.notice = None;
        self.validate_current();
        self.cancel_zoom_anim();
        self.view.reset();
        self.decode_due = None;
        cx.notify();
    }

    /// 载入一个图片文件，并把同目录列表重建为它所在的目录。
    fn load(&mut self, path: PathBuf, cx: &mut Context<Self>) {
        if !is_image(&path) {
            self.notice = Some(format!(
                "已忽略非图片文件：{}",
                path.file_name()
                    .map(|n| n.to_string_lossy().to_string())
                    .unwrap_or_default()
            ));
            cx.notify();
            return;
        }
        self.files = collect_images(&path);
        self.index = self.files.iter().position(|p| p == &path).unwrap_or(0);
        self.notice = None;
        self.validate_current();
        self.cancel_zoom_anim();
        self.view.reset();
        self.prune_thumbs();
        cx.notify();
    }

    /// 丢掉不属于当前文件列表的缩略图缓存。
    ///
    /// 打开另一个目录后，旧目录的缩略图留在缓存里就是纯占内存。
    fn prune_thumbs(&mut self) {
        let keep: std::collections::HashSet<PathBuf> = self.files.iter().cloned().collect();
        self.thumbs.retain(&keep);
        // 主图预览比缩略图贵得多：只留当前附近几张，不跟着整个目录留。
        self.prune_scaled();
    }

    /// 拖放：取第一个图片文件；没有则给出提示并保持画面不变。
    fn on_drop_paths(&mut self, paths: &ExternalPaths, cx: &mut Context<Self>) {
        match paths.0.iter().find(|p| is_image(p)).cloned() {
            Some(path) => self.load(path, cx),
            None => {
                self.notice = Some("拖入的内容里没有图片".to_string());
                cx.notify();
            }
        }
    }

    /// 当前图片的显示名。用于标题栏与系统窗口标题。
    fn current_title(&self) -> String {
        self.current()
            .map(|path| {
                path.file_name()
                    .map(|n| n.to_string_lossy().to_string())
                    .unwrap_or_else(|| path.to_string_lossy().to_string())
            })
            .unwrap_or_else(|| "无图片".to_string())
    }

    /// 把系统窗口标题同步成当前文件名。
    ///
    /// 标题栏是自绘的，但**任务栏与 Alt-Tab 用的是系统标题**——它只在开窗时
    /// 设置过一次，翻页后仍显示第一张图的名字，多图浏览时认不出当前是哪张。
    ///
    /// 只在标题真的变了时才调：`set_window_title` 会走到 Win32，
    /// 每帧调一次没有意义。
    fn sync_window_title(&mut self, window: &mut Window) {
        let title = self.current_title();
        if title == self.last_window_title {
            return;
        }
        self.last_window_title = title.clone();
        window.set_window_title(&title);
    }

    /// 关窗收尾：记住窗口位置，并把"已开窗口数"还回去（多开级联依赖它）。
    ///
    /// **幂等**：系统关闭（标题栏 X，走 `on_window_should_close`）与 Esc 键
    /// （走 `window.remove_window()`）是两条独立路径，都会走到这里。
    /// 不做保护的话计数会被减两次，之后新开窗口的级联位置就错了。
    fn finish_close(&mut self, window: &Window) {
        if self.close_done {
            return;
        }
        self.close_done = true;

        let bounds = window.window_bounds();
        let inner = bounds.get_bounds();
        let mut config = vlite_core::config::Config::load();
        // 全屏时 `window_bounds()` 是整块屏的尺寸，记下来下次会以"占满屏幕的
        // 窗口"重开（且缩不回去）——和视频播放器同一个坑。几何只在窗口态记。
        if !window.is_fullscreen() {
            let pos = (inner.origin.x.as_f32(), inner.origin.y.as_f32());
            // 尺寸也要记：查看器可缩放，用户拖大的窗口重开时不该回到 900×650。
            let size = (inner.size.width.as_f32(), inner.size.height.as_f32());
            crate::prefs::update(&mut config, |p| {
                p.pos = Some(pos);
                p.size = Some(size);
            });
        }
        // 关窗保存给 300ms 预算：后台队列线程活不过进程退出，必须在这里等；
        // 但 fsync 在 HDD 上偶发秒级，也不能无限等——超时就放弃本次写入
        // （位置丢失可接受，点关闭后卡一秒不可接受）。
        let (tx, rx) = std::sync::mpsc::channel();
        let spawned = std::thread::Builder::new()
            .name("vlite-close-save".into())
            .spawn(move || {
                let _ = tx.send(config.save());
            });
        match rx.recv_timeout(std::time::Duration::from_millis(300)) {
            Ok(Err(e)) => {
                vlite_core::log::error(format!("保存查看器窗口位置失败：{e}"));
            }
            Err(std::sync::mpsc::RecvTimeoutError::Timeout) => {
                vlite_core::log::warn("保存查看器窗口位置超时（300ms），本次放弃");
            }
            Err(std::sync::mpsc::RecvTimeoutError::Disconnected) => {
                // 保存线程起不来（极罕见）：写失败已在下面兜底记录
                if spawned.is_err() {
                    vlite_core::log::error("保存查看器窗口位置失败：无法启动保存线程");
                }
            }
            Ok(Ok(())) => {}
        }
        vlite_platform::window::viewer_closed();
    }

    /// 把窗口坐标换算成画布坐标（去掉标题栏那一条）。
    fn to_canvas(&self, position: Point<Pixels>) -> (f32, f32) {
        (
            position.x.as_f32(),
            (position.y.as_f32() - self.canvas_top()).max(0.),
        )
    }

    /// 画布顶端在窗口里的纵向偏移。
    ///
    /// 全屏没有标题栏，画布从窗口顶端开始——鼠标坐标换算必须跟着变，
    /// 否则缩放锚点会整体偏掉一个标题栏的高度。
    fn canvas_top(&self) -> f32 {
        if self.is_fullscreen() {
            0.0
        } else {
            canvas::CANVAS_TOP
        }
    }

    /// 鼠标按下：双击切档，单击开始拖动。
    ///
    /// 双击的**第二下不启动拖动**：两次 down 之间只隔着一次 up，
    /// 若第二下也记成拖动起点，松手时的微小位移会把图片拽走几像素，
    /// 用户会觉得"双击之后图歪了"。第一下的拖动已被 up 结束，这里清一下保险。
    fn on_mouse_down(&mut self, event: &MouseDownEvent, cx: &mut Context<Self>) {
        // 取色模式下左键被"锁定颜色"接管：不再启动拖动/双击切档。
        // 取色是个临时查看态，此时用户点画布是想钉住颜色，挪动画面毫无意义。
        // HUD 自身的点击有 stop_propagation，点在各行上不会走到这里。
        if self.pick_active && event.button == MouseButton::Left {
            self.lock_pick(event.position, cx);
            return;
        }
        if event.click_count >= 2 {
            self.drag = None;
            // 双击切档同样走过渡：倍率从当前画面滑到目标档位。
            // 锚点取**双击位置**而不是画布中心：放大到 1:1 时用户想细看的正是
            // 光标下那块，以中心为锚会把它推出视野（与滚轮缩放的锚点规则不一致）。
            let anchor = self.to_canvas(event.position);
            let mut probe = self.view;
            probe.set_zoom(self.view.zoom.toggled_fit());
            self.begin_zoom_anim(probe, anchor, vlite_ui::motion::BASE, true);
            cx.notify();
            return;
        }
        self.on_drag_start(event.position, cx);
    }

    /// 鼠标按下：开始拖动。
    ///
    /// **打开就能拖**：这里不再判断"图有没有溢出"。适应窗口时按住左键也能
    /// 把图在视口里挪一挪（见 [`state::clamp_offset_panned`]）——旧行为是直接
    /// 返回，用户按住没反应，只会以为拖动坏了。
    ///
    /// 落在右下角导航图上时改拖视口：按下这一刻判断一次并记进 [`Drag`]，
    /// 之后手滑出框外也继续按导航图处理，中途变卦比拖不动更难受。
    fn on_drag_start(&mut self, position: Point<Pixels>, cx: &mut Context<Self>) {
        // 拖动接管几何：进行中的缩放过渡立即让位
        self.cancel_zoom_anim();
        let at = self.to_canvas(position);
        let what = if minimap::hit(&self.view, at).is_some() {
            DragKind::Minimap
        } else {
            DragKind::Pan
        };
        self.drag = Some(Drag {
            what,
            at,
            origin: self.view.origin,
        });
        if what == DragKind::Minimap {
            self.scrub_minimap(at);
        }
        // 按下这一刻就换光标：鼠标捕获从此时开始，等到第一次移动再换，
        // 中间会闪一下箭头。按住不动也能立刻看出"抓住了"。
        vlite_platform::cursor::move_cursor();
        cx.notify();
    }

    /// 点按 Alt（或改键后的动作键）切换取色模式——由统一热键通道的
    /// [`Action::Pick`](keys::Action::Pick) 分发进来，不再监听修饰键边沿。
    ///
    /// 进入时立即用窗口当前光标取一次色（不必先移动鼠标），退出时收起 HUD。
    /// 激活期间鼠标在画布上移动会实时取色（见 `on_pointer_move`）。
    pub(crate) fn toggle_pick(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.pick_active = !self.pick_active;
        if self.pick_active {
            let pos = window.mouse_position();
            if !self.picker_hovered && self.pointer_in_canvas(pos) {
                self.pick = self.pick_at(self.to_canvas(pos));
            }
        } else {
            self.pick = None;
            // 取色是一次性会话：退出就清空锁定串，下次进入从空开始。
            // 否则上次锁的一串色会一直挂着，和当前取的色混在一起。
            self.locked_picks.clear();
        }
        cx.notify();
    }

    /// 三路 Alt 信号的统一入口：元素树的 `on_modifiers_changed`、每帧轮询
    /// `window.modifiers()`、App 级 keystroke 拦截器，都汇到这里。
    ///
    /// **只认上升沿**（false→true）toggle，且同一次按下只翻一次：
    /// 三态 `alt_phase` 把"按住期间的重复上报"与"多路同时报到"都挡掉。
    /// GPUI 的 Alt keystroke 在松开时才合成，且受 `saw_other_input` 影响
    /// （两次 Alt 之间按过别的键就不合成），所以只当兜底，不作主路。
    fn sync_alt(&mut self, alt_down: bool, window: &mut Window, cx: &mut Context<Self>) {
        // 三态：0=Idle 1=Down(本按下已 toggle，等松开) 2=Released(已处理，等 keystroke 确认)
        // 上升沿才 toggle；按住期间多路重复上报被 phase!=0 挡掉。
        if alt_down {
            // phase==1 表示当前还按着（同一次按下的重复上报），跳过；
            // phase==2 表示上次松开的 keystroke 没来、状态滞留——这是新的一次
            // 按下，必须 toggle（用户报告的"第二次没反应"就出在这里）。
            if self.alt_phase != 1 {
                self.alt_phase = 1;
                self.toggle_pick(window, cx);
            }
        } else if self.alt_phase == 1 {
            // 松开：保留"已处理"标记到 phase 2，不能回 0——否则随后到达的
            // keystroke 兜底会误判为没处理过而再翻一次。
            self.alt_phase = 2;
        }
    }

    /// keystroke 兜底：GPUI 合成的 alt keystroke 出现在**松开**时。
    /// phase==0 说明上升沿两路都漏了（静止窗口 / 焦点路径不含根），补 toggle；
    /// phase==2 说明上升沿已处理，跳过。之后归 0，迎接下一次按下。
    fn alt_keystroke_fallback(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.alt_phase == 0 {
            self.toggle_pick(window, cx);
        }
        self.alt_phase = 0;
    }

    /// 把当前预览色钉成快照存进锁定串（画布上单击）。
    ///
    /// 快照是 `Picked` 值拷贝——存下来那一刻就固定，之后鼠标怎么移都不变，
    /// 这正是"冻结"的语义。满了不覆盖旧色（用户可能还想留着），给提示先清空。
    fn lock_pick(&mut self, position: Point<Pixels>, cx: &mut Context<Self>) {
        // 按点击位置重新取色，不读冻结的 self.pick：清空后鼠标可能没移动过，
        // HUD 上冻结的那份是旧值——点在别处却锁到旧色，看起来像"锁不上"。
        let picked = if self.picker_hovered {
            self.pick
        } else {
            self.pick_at(self.to_canvas(position))
        };
        let Some(pick) = picked else {
            self.notice = Some("这里没有可锁定的颜色".to_string());
            cx.notify();
            return;
        };
        if self.locked_picks.len() >= MAX_LOCKED_PICKS {
            self.notice = Some(format!("最多锁定 {MAX_LOCKED_PICKS} 个颜色，先清空再加"));
            cx.notify();
            return;
        }
        self.locked_picks.push(pick);
        self.notice = Some(format!("已锁定 {}（点它复制）", pick.hex()));
        cx.notify();
    }

    /// 清空锁定串。HUD 上的「清空」按钮走这里；不动当前实时预览色。
    fn clear_locked_picks(&mut self, cx: &mut Context<Self>) {
        let n = self.locked_picks.len();
        self.locked_picks.clear();
        self.notice = Some(format!("已清空 {n} 个锁定颜色"));
        cx.notify();
    }

    /// 复制当前预览色（Snipaste 的 C 键）——鼠标停在目标上不用动。
    /// 取色模式下才有效；没取到色时给提示，不静默失败。
    fn copy_current_pick(&mut self, cx: &mut Context<Self>) {
        if !self.pick_active {
            return;
        }
        let Some(pick) = self.pick else {
            self.notice = Some("这里没有可复制的颜色".to_string());
            cx.notify();
            return;
        };
        self.copy_color(pick.hex(), cx);
    }

    /// 光标（窗口坐标）是否落在画布区域内。
    ///
    /// 只看纵向：画布横向铺满窗口。`canvas_top()` 在普通模式是标题栏高度、
    /// 全屏是 0；高度取当前视图视口。用于 Alt 按下瞬间的取色判定。
    fn pointer_in_canvas(&self, pos: Point<Pixels>) -> bool {
        let y = pos.y.as_f32();
        let top = self.canvas_top();
        y >= top && y < top + self.view.viewport.1
    }

    /// 指针移动的统一入口：先管取色 HUD，再交给拖动平移。
    ///
    /// 取色由 `pick_active` 单一开关控制（Alt 点按切换）。激活时鼠标在画布上
    /// 移动实时取色；停在 HUD 上则冻结当前值，好让用户从容点某一行复制。
    fn on_pointer_move(&mut self, event: &MouseMoveEvent, cx: &mut Context<Self>) {
        let next = if self.pick_active && self.canvas_hovered && !self.picker_hovered {
            self.pick_at(self.to_canvas(event.position))
        } else if self.pick_active {
            // 冻结（停在 HUD 上）或不在画布：保持现值，别把取色值改掉。
            self.pick
        } else {
            None
        };
        // 只在值真的变了才通知：鼠标每动一像素都会走这里，无脑 notify 等于
        // 按采样率重绘整个窗口。None→None 是绝大多数情况。
        if next != self.pick {
            self.pick = next;
            cx.notify();
        }
        self.on_drag_move(event, cx);
    }

    /// 鼠标移动：跟着拖动平移。
    ///
    /// **先确认左键还按着**。抬起可能发生在窗口外（捕获丢失）或者缩略图条、
    /// 底栏、标题栏上，那一次 `mouse_up` 到不了画布。若只认 `mouse_up`，
    /// `drag` 会一直挂着，鼠标再移回画布时不按左键图片也跟着跑。
    /// 移动事件自带按键状态，用它兜底。
    fn on_drag_move(&mut self, event: &MouseMoveEvent, cx: &mut Context<Self>) {
        let Some(drag) = self.drag else {
            return;
        };
        if event.pressed_button != Some(MouseButton::Left) {
            self.on_drag_end(cx);
            return;
        }
        match drag.what {
            DragKind::Minimap => self.scrub_minimap(self.to_canvas(event.position)),
            DragKind::Pan => {
                let now = self.to_canvas(event.position);
                let delta = (now.0 - drag.at.0, now.1 - drag.at.1);
                self.view
                    .pan_to((drag.origin.0 + delta.0, drag.origin.1 + delta.1));
            }
            DragKind::StripResize {
                start_y,
                start_height,
            } => {
                // 事件坐标是**窗口坐标**（条子在画布下方，to_canvas 会把负 y 夹到 0）
                let delta = start_y - event.position.y.as_f32();
                let next = strip::clamp_strip_height(start_height + delta);
                if (next - self.strip_height).abs() >= 0.5 {
                    // 条高变了画布也变：下一帧 prepare_frame 会按新高度重算布局。
                    // 松手时 on_drag_end 把高度写回配置。
                    self.strip_height = next;
                }
            }
        }
        // 捕获期间系统不再发 `WM_SETCURSOR`，光标只能自己设；
        // 不设的话它会冻在按下那一刻的箭头上（见 `vlite_platform::cursor`）。
        vlite_platform::cursor::move_cursor();
        cx.notify();
    }

    /// 在导航图上点/拖：把该点对应的源像素移到视口中心。
    ///
    /// 导航图外框的位置只取决于视口与图片尺寸，与 `origin` 无关，
    /// 所以"改了 origin 再算一次命中"不会自己追着自己跑。
    fn scrub_minimap(&mut self, at: (f32, f32)) {
        let Some(point) = minimap::hit(&self.view, at) else {
            return;
        };
        self.view.origin = minimap::origin_for_point(&self.view, point);
    }

    /// 鼠标抬起：结束拖动。
    ///
    /// **幂等**：画布自己的 `mouse_up` 与外层根节点那个兜底 `mouse_up`
    /// 会先后走到这里，重复调用不能再发一次通知——那等于每次松手多绘一帧。
    fn on_drag_end(&mut self, cx: &mut Context<Self>) {
        if let Some(drag) = self.drag.take() {
            if matches!(drag.what, DragKind::StripResize { .. }) {
                // 条高是跨窗口偏好，松手就落盘（后台线程，不冻 UI）
                self.save_prefs();
            } else {
                // 画面拖动期间 `ensure_scaled` 是关着的，这里补一次：
                // 拖到新区域时它会解出覆盖视口的那块，不会停在旧图块边缘。
                self.ensure_scaled(cx);
            }
            cx.notify();
        }
    }
}

/// 同目录图片列表与当前文件的下标（找不到时落到第一张）。
fn collect_list(path: &Path) -> (Vec<PathBuf>, usize) {
    let files = collect_images(path);
    let index = files.iter().position(|p| p == path).unwrap_or(0);
    (files, index)
}

/// 收集同目录下的图片，按**自然顺序**排序
fn collect_images(path: &Path) -> Vec<PathBuf> {
    let Some(dir) = path.parent() else {
        return vec![path.to_path_buf()];
    };
    let mut list: Vec<PathBuf> = std::fs::read_dir(dir)
        .ok()
        .into_iter()
        .flat_map(|rd| rd.filter_map(Result::ok))
        .map(|e| e.path())
        .filter(|p| is_image(p))
        .collect();
    list.sort_by(|a, b| compare_names(&file_name(a), &file_name(b)).then_with(|| a.cmp(b)));
    if list.is_empty() {
        list.push(path.to_path_buf());
    }
    list
}

impl Render for Viewer {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        // 每帧先把平台全屏状态同步进来：系统级切全屏（Alt+Enter / 任务栏）
        // 不经过我们的快捷键，只有这里看得到。翻转时 reflow，画布按新尺寸重算。
        self.sync_fullscreen(window);
        // Alt 轮询兜底：window.modifiers() 是平台侧权威状态，与元素树事件、
        // App keystroke 一起汇进 sync_alt，靠上升沿 + 去重标志只翻一次。
        let alt = window.modifiers().alt;
        self.sync_alt(alt, window, cx);
        let frame = self.frame_state(window, cx);
        let p = Palette::new(&*cx);
        let shown_image = self.shown.as_deref().and_then(|p| self.scaled.get(p));
        let target_path = self.current().map(|p| p.to_path_buf());
        let current_detail = target_path.as_deref().and_then(|p| self.scaled.get(p));
        // 要画的块：优先用能覆盖当前视口的那张。detail（高 ROI）盖不住时（典型是
        // 缩小后看见更大范围），用整图底图兜底——零解码延迟、画面完整。
        // base 按 current 路径取，翻页中 current 还没解码时它是 None，于是退回
        // shown（旧图），不会出现"新图底图 + 旧图 detail"错配。
        let current_base = target_path.as_deref().and_then(|p| self.scaled.base_for(p));
        let target_image = match self.view.source.or(self.pending_dims) {
            Some(source) => scaled::pick_tile(
                &self.view,
                source,
                current_detail.as_ref(),
                current_base.as_ref(),
            )
            .cloned(),
            None => current_detail,
        };
        self.render_root(
            &p,
            window,
            cx,
            frame,
            shown_image,
            target_image,
            target_path,
        )
    }
}

impl Viewer {
    /// 帧快照：钩子安装、视图解算、工具栏视觉状态，一次备齐。
    fn frame_state(&mut self, window: &mut Window, cx: &mut Context<Self>) -> FrameState {
        self.install_hooks(window, cx);

        let p = Palette::new(&*cx);
        // 先落成 owned 值：工具按钮的 `cx.listener` 要借 `&mut self`，
        // `zoom_label()` 的 `&self` 不能跨过它。
        let zoom_text = self.zoom_label();
        // 档位标签 / 旋转按钮的底色也走插值过渡，和工具栏按钮手感一致。
        let zoom_bg = vlite_ui::motion::hover_bg(
            "tool-bg-zoom-level",
            self.hovered_tool == Some("tool-zoom-level"),
            p.surface_alt.alpha(0.0),
            p.surface_alt,
            window,
            cx,
        );
        let rotate_bg = vlite_ui::motion::hover_bg(
            "tool-bg-rotate",
            self.hovered_tool == Some("tool-rotate"),
            p.surface_alt.alpha(0.0),
            p.surface_alt,
            window,
            cx,
        );

        let layout = self.prepare_frame(window, cx);
        let position = if self.files.is_empty() {
            String::new()
        } else {
            format!("{} / {}", self.index + 1, self.files.len())
        };
        FrameState {
            title: self.current_title(),
            zoom_text,
            zoom_bg,
            rotate_bg,
            layout,
            position,
            playing: self.slideshow.is_playing(),
            interval: self.slideshow.interval_text(),
        }
    }

    /// 根节点挂整窗事件：拖放、滚轮、捕获阶段键盘、拖动兜底。
    fn attach_root_events(root: Div, cx: &mut Context<Self>) -> Div {
        root
            // 整窗接收文件拖放（A1）：Windows 后端已实现 IDropTarget
            .on_drop(
                cx.listener(|this, paths: &ExternalPaths, _window, cx| {
                    this.on_drop_paths(paths, cx)
                }),
            )
            // 滚轮与快捷键都交给 keys.rs 统一处理
            .on_scroll(cx.listener(|this, event: &ScrollEvent, _, cx| this.on_scroll(event, cx)))
            // 键盘监听挂在根节点的**捕获阶段**：
            // 浮层（帮助 / 信息 / 首次引导）和可滚动面板拿到焦点后，冒泡到根的
            // `on_key_down` 可能被它们截住，表现就是 Esc / 翻页键时灵时不灵。
            // 捕获阶段从根往焦点节点走，先到这里再看子元素要不要处理。
            .capture_key_down(
                cx.listener(|this, event: &KeyDownEvent, window, cx| {
                    this.on_key(event, window, cx)
                }),
            )
            // 拖动兜底：在缩略图条 / 底栏 / 标题栏上松手时，画布自己收不到
            // `mouse_up`（事件只送到指针下的那个元素）。挂在外层根节点上，
            // 靠冒泡兜住这些情况，`drag` 才不会一直挂着。
            .on_mouse_up(
                MouseButton::Left,
                cx.listener(|this, _: &MouseUpEvent, _, cx| this.on_drag_end(cx)),
            )
            // 缩略图条高度拖拽的指针一直在条子上（画布的 on_mouse_move 收不到），
            // 根节点靠冒泡兜住所有拖动类型的移动。取色也挂这里：鼠标一在画布上
            // 移动就实时更新当前取到的颜色。
            .on_mouse_move(
                cx.listener(|this, event: &MouseMoveEvent, _, cx| this.on_pointer_move(event, cx)),
            )
            // Alt 按下的即时信号（主路）。派发依赖焦点路径可能漏——另有每帧
            // 轮询与 App 级 keystroke 两条兜底，三路都进 sync_alt 去重。
            .on_modifiers_changed(
                cx.listener(|this, event: &ModifiersChangedEvent, window, cx| {
                    this.sync_alt(event.modifiers.alt, window, cx);
                }),
            )
    }

    /// 根容器：标题栏 + 画布 + 缩略图条 + 底栏 + 菜单浮层。
    #[allow(clippy::too_many_arguments)]
    fn render_root(
        &mut self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
        frame: FrameState,
        shown_image: Option<Arc<scaled::ScaledImage>>,
        target_image: Option<Arc<scaled::ScaledImage>>,
        target_path: Option<PathBuf>,
    ) -> impl IntoElement {
        let root = div()
            .size_full()
            .relative()
            .flex()
            .flex_col()
            .bg(p.bg)
            .text_color(p.text);
        let root = Self::attach_root_events(root, cx);
        root
            // 自绘标题栏，标题即文件名。窗口太矮或全屏时隐藏
            .when(frame.layout.titlebar, |this| {
                this.child(vlite_ui::titlebar::app_titlebar(p, frame.title, window))
            })
            .child(self.render_canvas(p, window, cx, shown_image, target_image, target_path))
            // 缩略图导航条。窗口太矮或全屏时隐藏
            .when(frame.layout.strip, |this| {
                this.child(self.render_strip(p, cx))
            })
            // 底栏：左侧信息 / 提示，右侧播放状态、缩放与页码
            .when(frame.layout.bar, |this| {
                this.child(
                    div()
                        .h(px(BAR_HEIGHT))
                        .flex_shrink_0()
                        .flex()
                        .items_center()
                        .justify_between()
                        .px_4()
                        .border_t_1()
                        .border_color(p.border)
                        .child(self.render_info(p, cx))
                        .child(self.render_bar_right(
                            p,
                            window,
                            cx,
                            frame.zoom_text,
                            frame.zoom_bg,
                            frame.rotate_bg,
                            frame.playing,
                            frame.interval,
                            frame.position,
                        )),
                )
            })
            // 路径栏不再是一条独立的带：完整地址是底栏左侧的第一段
            // （`pathbar.rs` 的 `render_path_segment`），`P` 只控制那段显不显示
            // 右键菜单浮层：挂在最外层，才能盖住缩略图条与底栏
            .child(self.render_menu(p, window, cx))
    }
}

/// 一帧内渲染树要用的只读快照。全部 owned，避免与 `&mut self` 的借用打架。
struct FrameState {
    title: String,
    zoom_text: String,
    zoom_bg: Hsla,
    rotate_bg: Hsla,
    layout: Layout,
    position: String,
    playing: bool,
    interval: String,
}

impl Viewer {
    /// 渲染前的一次性钩子：关闭、焦点变化、Esc 拦截。
    ///
    /// 三个钩子都靠各自字段判重，render 每帧调用也只注册一次。
    fn install_hooks(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        // 关闭时记住位置，并把"已开窗口数"还回去（多开级联依赖它）
        if !self.bounds_hooked {
            self.bounds_hooked = true;
            let entity = cx.entity();
            window.on_window_should_close(&*cx, move |window, cx| {
                entity.update(cx, |this, _| this.finish_close(window));
                true
            });
        }

        // 窗口拿到 / 失去焦点时重读偏好与键位：设置页在**另一个窗口**里，
        // 用户在那边改了查看器的键位，这边不重读就还是旧键位——
        // 表现是"设置里明明写了 J，按了没反应"。
        //
        // 第一次回调是注册时立刻触发的那一次（此时正在 render，实体已被
        // 可变借用），跳过它：偏好刚在 `new()` 里读过，不需要再读。
        if self.activation_sub.is_none() {
            let mut first = true;
            self.activation_sub = Some(cx.observe_window_activation(
                window,
                move |this, _window, _cx| {
                    if first {
                        first = false;
                        return;
                    }
                    this.reload_prefs();
                },
            ));
        }

        self.install_key_interceptor(window, cx);
    }

    /// 全局热键拦截：所有"元素树捕获阶段拿不到"的键都在这里统一处理。
    ///
    /// 两类键必须走 App 级——它们进不了 `capture_key_down`：
    /// - `escape`：action binding / 浮层 Cancel 会先把它吃掉；
    /// - `alt`：修饰键按下不产生 KeyDownEvent，只有松开时 GPUI 才合成一枚
    ///   `key="alt"` 的 keystroke（见 window.rs::dispatch_key_event）。这是
    ///   Alt 唯一可靠的信号——之前监听 `on_modifiers_changed` / 每帧轮询
    ///   都在"按下那一刻"失效，才导致取色随机失灵。
    ///
    /// 命中后按**裸键查表**（[`KeyMap::intercepted_action`]）拿动作，走统一的
    /// [`dispatch_action`]，和元素树里的普通键共用同一份行为；查不到就不拦，
    /// 让事件照常派发。键位以 SHORTCUTS 表为唯一权威，用户改键自动生效。
    fn install_key_interceptor(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.keystroke_sub.is_some() {
            return;
        }
        let entity = cx.entity();
        let window_id = window.window_handle().window_id();
        self.keystroke_sub = Some(cx.intercept_keystrokes(
            move |event: &KeystrokeEvent, window, cx| {
                if window.window_handle().window_id() != window_id
                // Ctrl/Alt/Win/Fn 组合不误伤：Alt 单独松开合成的 keystroke
                // modifiers 为空，正好过这一关；AltGr(=Ctrl+Alt) 被挡在外面。
                || event.keystroke.modifiers.control
                || event.keystroke.modifiers.platform
                || event.keystroke.modifiers.function
                {
                    return;
                }
                let key = event.keystroke.key.clone();
                // 只认表里登记为"裸键"的动作（当前是 escape / alt）。
                let action =
                    cx.update_entity(&entity, |this, _| this.keys.intercepted_action(&key));
                let Some(action) = action else {
                    return;
                };
                cx.stop_propagation();
                cx.update_entity(&entity, |this, cx| {
                    // Alt 的 keystroke 是松开时合成的兜底信号，不直接 toggle——
                    // 交给 sync_alt 的三路去重，避免和上升沿重复翻。
                    if action == keys::Action::Pick {
                        this.alt_keystroke_fallback(window, cx);
                    } else {
                        this.dispatch_action(action, window, cx);
                    }
                });
            },
        ));
    }

    /// 每帧的帧准备：同步标题、提交解码结果、按布局解算视图并触发按需解码。
    fn prepare_frame(&mut self, window: &mut Window, cx: &mut Context<Self>) -> Layout {
        // 系统标题（任务栏 / Alt-Tab）跟着当前图片走
        self.sync_window_title(window);

        // 目标图解码完成后才切画面：翻页那一帧继续画旧图，不空一帧。
        // 必须放在 `resolve` 之前——切图时源尺寸要跟着一起换。
        self.commit_ready_image();
        // 被替换 / 淘汰的旧图块在这里释放图集纹理（GPUI 没有 Drop 钩子）。
        self.flush_atlas_releases(cx);

        // 画布可用区域：客户区减去**实际显示**的界面带。
        // 哪几条带占位置由窗口高度与用户偏好共同决定（见 `layout.rs`），
        // 窗口被拖矮时先收缩略图条、再收底栏与路径栏，画布不会只剩一条缝。
        let size = vlite_ui::window::client_size(window);
        let layout =
            Layout::with_strip_height(size, self.is_fullscreen(), self.strip_on, self.strip_height);
        let viewport = layout.viewport(size);
        // 倍率依赖画布尺寸与屏幕缩放比例，每次渲染重算。
        // 顺序必须是 resize → resolve → clamp：resize 用旧倍率守住画面中心，
        // 先 resolve 再 resize 的话锚点会按新倍率算，画面会漂。
        self.view.scale_factor = window.scale_factor();
        self.view.resize(viewport);
        // 手动旋转 90/270 后宽高互换：view 必须按交换后的尺寸算倍率，
        // 否则旋转图会被按原比例拉伸。源尺寸 `dims` 保持原样，元信息仍报真实尺寸。
        let display_dims = match self.turn {
            rotate::Turn::Cw90 | rotate::Turn::Cw270 => self.dims.map(|(w, h)| (h, w)),
            _ => self.dims,
        };
        self.view.resolve(display_dims, viewport);
        // 缩放过渡：resolve 给出终态倍率，这里按时间插值覆盖成本帧的值
        self.apply_zoom_anim(window);
        // 只在几何变了时重新摆位：每帧无条件 clamp 会把刚拖开的图按回正中
        self.view.settle();
        // 视图倍率确定后再问解码缓存：放大到当前分辨率不够时才升档。
        self.ensure_scaled(cx);
        self.ensure_minimap_thumb(cx);
        layout
    }

    /// 画布区：左键拖动平移、右键弹出菜单；浮层依次叠在上面。
    ///
    /// 这里**不设** `cursor_grab()`：GPUI 的 OpenHand / ClosedHand 在
    /// Windows 后端没有映射，落进兜底分支变成 `IDC_ARROW`，写了等于没写。
    /// 拖动期间的光标由 `vlite_platform::cursor` 直接调 `SetCursor` 设置
    /// （为什么不走 GPUI 那套，见那个模块的说明）。
    fn render_canvas(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
        shown_image: Option<Arc<scaled::ScaledImage>>,
        target_image: Option<Arc<scaled::ScaledImage>>,
        target_path: Option<PathBuf>,
    ) -> impl IntoElement {
        div()
            .id("viewer-canvas")
            .flex_1()
            .min_h(px(0.))
            .relative()
            .overflow_hidden()
            // 鼠标进出画布：左右翻页箭头据此一起显现/隐藏。
            // 箭头自身不抢 hover，鼠标停在箭头上时这里仍是 hovered。
            .on_hover(cx.listener(|this, over: &bool, _, cx| {
                this.canvas_hovered = *over;
                // 取色是点按切换的常驻模式：移出画布不清，只有再点 Alt / Esc 才关。
                cx.notify();
            }))
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|this, event: &MouseDownEvent, _, cx| this.on_mouse_down(event, cx)),
            )
            .on_mouse_down(
                MouseButton::Right,
                cx.listener(|this, event: &MouseDownEvent, window, cx| {
                    this.open_menu(
                        (event.position.x.as_f32(), event.position.y.as_f32()),
                        window,
                        cx,
                    )
                }),
            )
            .on_mouse_up(
                MouseButton::Left,
                cx.listener(|this, _: &MouseUpEvent, _, cx| this.on_drag_end(cx)),
            )
            .child(canvas::content(
                p,
                canvas::CanvasSource {
                    shown: shown_image,
                    target: target_image,
                    target_path,
                    source_known: self.pending_dims.is_some(),
                },
                self.rotated.clone(),
                &self.view,
                self.load_error.as_deref().or(self.decode_error.as_deref()),
            ))
            .children(self.render_canvas_overlays(p, window, cx))
    }

    /// 叠在画布上的浮层，按 z 顺序：翻页箭头 → 导航图 → 帮助 → 详情 → 引导。
    /// 引导盖在最上面：它只出现一次，出现时别的都该让位。
    fn render_canvas_overlays(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Vec<AnyElement> {
        vec![
            // 左右翻页箭头：鼠标在画布内就浮现，点击切上一张/下一张。
            self.render_nav_arrows(p, window, cx),
            // 取色读数，左下角——不与右下角导航图重叠。
            self.render_picker(p, cx),
            // 右下角导航图挂在画布上而不是窗口上，全屏时也跟着走。
            self.render_minimap(p).into_any_element(),
            self.render_help(p).into_any_element(),
            // 帮助与详情同层：两者都由 Esc 逐层退出
            self.render_detail(p, cx).into_any_element(),
            self.render_guide(p, cx).into_any_element(),
        ]
    }

    /// 复制一段取色文本到剪贴板，并给出反馈。
    ///
    /// 点 HUD 里某一行就复制那一行的格式——每种颜色都能单独复制。
    fn copy_color(&mut self, text: String, cx: &mut Context<Self>) {
        let ok = vlite_platform::clipboard::set_text(&text);
        self.notice = Some(if ok {
            format!("已复制 {text}")
        } else {
            "剪贴板被占用，复制失败".to_string()
        });
        cx.notify();
    }

    /// 取色 HUD 里的一行：点一下复制该格式的文本，悬停有底色反馈。
    ///
    /// `id` 让元素变成 Stateful 才能挂 `on_click`；`text` 移进闭包供复制。
    fn picker_row(text: String, color: Hsla, hover_bg: Hsla, cx: &mut Context<Self>) -> AnyElement {
        div()
            .id(format!("picker-{text}"))
            .cursor_pointer()
            .rounded(px(3.))
            .px_1()
            .text_xs()
            .text_color(color)
            .hover(move |style| style.bg(hover_bg))
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|_, _: &MouseDownEvent, _, cx| cx.stop_propagation()),
            )
            .on_click({
                let text = text.clone();
                cx.listener(move |this, _: &ClickEvent, _, cx| {
                    this.copy_color(text.clone(), cx);
                })
            })
            .child(text)
            .into_any_element()
    }

    /// 取色 HUD：上半实时预览，下半已锁定的色串。
    ///
    /// 没有实时色也没锁定色时渲染空 div 占位，保持浮层数量稳定（GPUI 按子树 diff）。
    /// 色块颜色来自图片像素（运行时值，非设计字面量），由 `rgb()` 从分量拼出。
    /// 鼠标停在 HUD 上冻结实时取色（见 `picker_hovered`），好从容点某一行复制。
    fn render_picker(&self, p: &Palette, cx: &mut Context<Self>) -> AnyElement {
        if self.pick.is_none() && self.locked_picks.is_empty() {
            return div().into_any_element();
        }
        let panel = div()
            .absolute()
            .bottom_4()
            .left_4()
            .flex()
            .flex_col()
            .gap_2()
            .rounded(p.radius_control)
            .border_1()
            .border_color(p.border)
            .bg(p.surface)
            .px_3()
            .py_2()
            .shadow_sm()
            .child(self.render_picker_live(p, cx))
            .child(self.render_locked_picks(p, cx));
        // 停在 HUD 上冻结取色，离开恢复；拦住 mouse_down 免得冒泡到画布启动拖动/锁定。
        panel
            .id("viewer-picker")
            .on_hover(cx.listener(|this, over: &bool, _, cx| {
                if this.picker_hovered != *over {
                    this.picker_hovered = *over;
                    cx.notify();
                }
            }))
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|_, _: &MouseDownEvent, _, cx| cx.stop_propagation()),
            )
            .into_any_element()
    }

    /// HUD 上半：实时色块 + 四种可点复制的格式 + 源坐标。
    fn render_picker_live(&self, p: &Palette, cx: &mut Context<Self>) -> AnyElement {
        let Some(pick) = self.pick else {
            return div().into_any_element();
        };
        // BGRA 已读成 RGB，这里拼回 0xRRGGBB 交给 rgb()；不是硬编码色值。
        let hex = (pick.r as u32) << 16 | (pick.g as u32) << 8 | pick.b as u32;
        div()
            .flex()
            .items_start()
            .gap_2()
            .child(Self::picker_swatch(hex, pick.hex(), p, cx))
            .child(Self::picker_info(pick, self.pick_active, p, cx))
            .into_any_element()
    }

    /// HUD 下半：已锁定的色串。每项 = 色块 + HEX + 源坐标，点一下复制 HEX。
    /// 顶部标"已锁定 N"并给清空入口——锁定是会话态，用户要能一键重来。
    fn render_locked_picks(&self, p: &Palette, cx: &mut Context<Self>) -> AnyElement {
        if self.locked_picks.is_empty() {
            return div().into_any_element();
        }
        let rows = self
            .locked_picks
            .iter()
            .enumerate()
            .map(|(i, &pick)| Self::picker_locked_row(i, pick, p, cx));
        div()
            .flex()
            .flex_col()
            .gap_1()
            .border_t_1()
            .border_color(p.border)
            .pt_2()
            .child(div().text_xs().text_color(p.text_muted).child(format!(
                "已锁定 {} · 单击画布继续锁定",
                self.locked_picks.len()
            )))
            .children(rows)
            .child(Self::picker_clear_button(p, cx))
            .into_any_element()
    }

    /// HUD 左侧色块：点一下复制 HEX。
    fn picker_swatch(
        hex: u32,
        hex_text: String,
        p: &Palette,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        div()
            .id("picker-swatch")
            .w(px(28.))
            .h(px(28.))
            .flex_shrink_0()
            .cursor_pointer()
            .rounded(px(3.))
            .border_1()
            .border_color(p.border)
            .bg(rgb(hex))
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|_, _: &MouseDownEvent, _, cx| cx.stop_propagation()),
            )
            .on_click({
                let text = hex_text;
                cx.listener(move |this, _: &ClickEvent, _, cx| {
                    this.copy_color(text.clone(), cx);
                })
            })
            .into_any_element()
    }

    /// 锁定串里的一项：小色块 + HEX + 源坐标，点一下复制这个 HEX。
    /// 色值在锁定时就存成快照，这里只读不重算——鼠标再怎么动都不变。
    fn picker_locked_row(
        index: usize,
        pick: picker::Picked,
        p: &Palette,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let hex = (pick.r as u32) << 16 | (pick.g as u32) << 8 | pick.b as u32;
        let text = pick.hex();
        div()
            .id(format!("picker-locked-{index}"))
            .flex()
            .items_center()
            .gap_2()
            .cursor_pointer()
            .rounded(px(3.))
            .px_1()
            .text_xs()
            .hover(move |style| style.bg(p.surface_alt))
            .on_click({
                let text = text.clone();
                cx.listener(move |this, _: &ClickEvent, _, cx| {
                    this.copy_color(text.clone(), cx);
                })
            })
            .child(
                div()
                    .w(px(12.))
                    .h(px(12.))
                    .flex_shrink_0()
                    .rounded(px(2.))
                    .border_1()
                    .border_color(p.border)
                    .bg(rgb(hex)),
            )
            .child(div().text_color(p.text).child(text))
            .child(
                div()
                    .text_color(p.text_muted)
                    .child(format!("{}, {}", pick.sx, pick.sy)),
            )
            .into_any_element()
    }

    /// 锁定串底部的「清空」入口。
    fn picker_clear_button(p: &Palette, cx: &mut Context<Self>) -> AnyElement {
        div()
            .id("picker-clear-locked")
            .mt_1()
            .text_xs()
            .text_color(p.link)
            .cursor_pointer()
            .hover(move |style| style.bg(p.surface_alt))
            .on_click(cx.listener(|this, _: &ClickEvent, _, cx| {
                this.clear_locked_picks(cx);
            }))
            .child("清空锁定")
            .into_any_element()
    }

    /// HUD 右侧：四种格式各一行（可单独复制）+ 像素坐标 / 常驻标记 + 复制引导。
    fn picker_info(
        pick: picker::Picked,
        pinned: bool,
        p: &Palette,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let tail = if pinned { " · 常驻" } else { "" };
        div()
            .flex()
            .flex_col()
            .gap_1()
            .child(Self::picker_row(pick.hex(), p.text, p.surface_alt, cx))
            .child(Self::picker_row(
                pick.rgb(),
                p.text_muted,
                p.surface_alt,
                cx,
            ))
            .child(Self::picker_row(
                pick.hsl(),
                p.text_muted,
                p.surface_alt,
                cx,
            ))
            .child(Self::picker_row(
                pick.cmyk(),
                p.text_muted,
                p.surface_alt,
                cx,
            ))
            .child(
                div()
                    .text_xs()
                    .text_color(p.text_muted)
                    .child(format!("像素 {}, {}{}", pick.sx, pick.sy, tail)),
            )
            // 人性化提示：告诉用户色值行可点、点哪行复制哪行。
            // 用品牌色而非次要文字色，让引导在一堆读数里跳出来。
            .child(
                div()
                    .mt(px(2.))
                    .text_xs()
                    .text_color(p.brand)
                    .child("单击画布锁定 · 按 C 复制 · 点色值复制该格式"),
            )
            .into_any_element()
    }

    /// 底栏右侧：播放状态、S1 工具栏、页码。
    #[allow(clippy::too_many_arguments)]
    fn render_bar_right(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
        zoom_text: String,
        zoom_bg: Hsla,
        rotate_bg: Hsla,
        playing: bool,
        interval: String,
        position: String,
    ) -> Div {
        // 慢解码的可见反馈：当前图的主图解码跑超过门槛才挂提示，
        // 免得每次平移都闪一下（BACKLOG B-03）。
        let decoding = self
            .current()
            .and_then(|path| self.scaled.inflight_elapsed(path))
            .is_some_and(|elapsed| elapsed >= DECODE_INDICATOR_DELAY);
        div()
            .flex()
            .items_center()
            .gap_3()
            .text_xs()
            .text_color(p.text_muted)
            .when(playing, |this| {
                this.child(
                    div()
                        .text_color(p.primary)
                        .child(format!("播放中 · {interval}")),
                )
            })
            .when(decoding, |this| this.child(div().child("解码中…")))
            .child(self.render_toolbar(p, window, cx, zoom_text, zoom_bg, rotate_bg))
            .child(div().child(position))
    }

    /// S1 工具栏：导航 / 缩放 / 档位 / 旋转，
    /// 五个入口全部复用 `on_menu_action` 的分发逻辑。
    fn render_toolbar(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
        zoom_text: String,
        zoom_bg: Hsla,
        rotate_bg: Hsla,
    ) -> Div {
        div()
            .flex()
            .items_center()
            .gap_2()
            .child(self.toolbar_button(p, "tool-prev", "‹", menu::MenuAction::Prev, window, cx))
            .child(self.toolbar_button(
                p,
                "tool-zoom-out",
                "−",
                menu::MenuAction::ZoomOut,
                window,
                cx,
            ))
            .child(self.zoom_level(p, cx, zoom_text, zoom_bg))
            .child(self.toolbar_button(
                p,
                "tool-zoom-in",
                "+",
                menu::MenuAction::ZoomIn,
                window,
                cx,
            ))
            .child(self.toolbar_button(p, "tool-next", "›", menu::MenuAction::Next, window, cx))
            .child(self.rotate_button(p, cx, rotate_bg))
    }

    /// 档位标签：点击在"适应窗口"与"100%"之间切换。
    fn zoom_level(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        zoom_text: String,
        zoom_bg: Hsla,
    ) -> impl IntoElement {
        div()
            .id("tool-zoom-level")
            .bg(zoom_bg)
            .rounded(p.radius_control)
            .text_xs()
            .text_color(p.text)
            .cursor_pointer()
            .on_hover(cx.listener(|this, over: &bool, _, cx| {
                this.hovered_tool = if *over { Some("tool-zoom-level") } else { None };
                cx.notify();
            }))
            .on_click(cx.listener(|this, _, window, cx| {
                let action = if this.view.zoom == Zoom::FitWindow {
                    menu::MenuAction::Actual
                } else {
                    menu::MenuAction::FitWindow
                };
                this.on_menu_action(action, window, cx);
            }))
            .child(zoom_text)
    }

    /// 旋转按钮：点一次顺时针转 90°。
    fn rotate_button(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        rotate_bg: Hsla,
    ) -> impl IntoElement {
        div()
            .id("tool-rotate")
            .flex()
            .items_center()
            .justify_center()
            .w(px(24.))
            .h(px(22.))
            .rounded(p.radius_control)
            .bg(rotate_bg)
            .text_sm()
            .text_color(p.text)
            .cursor_pointer()
            .on_hover(cx.listener(|this, over: &bool, _, cx| {
                this.hovered_tool = if *over { Some("tool-rotate") } else { None };
                cx.notify();
            }))
            .on_click(cx.listener(|this, _, _, cx| {
                this.rotate(cx);
            }))
            .child("⟳")
    }
}

#[cfg(test)]
mod tests;
