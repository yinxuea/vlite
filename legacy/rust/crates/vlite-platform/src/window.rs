//! Windows 窗口几何计算（纯数值，不依赖 GPUI）
//!
//! 只返回 `(x, y, width, height)` 或坐标对；GPUI 的 `Bounds` / `WindowBounds`
//! 由宿主层组装，避免平台层反向依赖 UI 框架。
//!
//! ## 单位：物理像素进，逻辑像素出
//!
//! Win32 的显示器与光标接口一律返回**物理像素**，而 GPUI 的 `Bounds` 是**逻辑像素**
//! （建窗时才乘缩放比例）。两者混着用，在 150% 的屏上窗口会开到 1.5 倍远的地方。
//! 所以本模块对外只给 [`Monitor::work_logical`] 这种换算过的矩形，物理值留在内部。
//!
//! ## 为什么要认显示器
//!
//! 老实现用 `SystemParametersInfoW(SPI_GETWORKAREA)`，它**只返回主屏**工作区。
//! 于是副屏上双击图片、查看器却开在主屏；主窗口在副屏上关掉，下次启动又被夹回主屏。
//! 现在按"光标在哪块屏就在哪块屏开窗"，见 [`monitor_under_cursor`]。

use std::ffi::c_void;
use std::sync::atomic::{AtomicUsize, Ordering};

// Win32 结构名保持原名，便于对照官方文档
#[allow(clippy::upper_case_acronyms)]
#[repr(C)]
#[derive(Default)]
struct RECT {
    left: i32,
    top: i32,
    right: i32,
    bottom: i32,
}

#[allow(clippy::upper_case_acronyms)]
#[repr(C)]
#[derive(Default)]
struct POINT {
    x: i32,
    y: i32,
}

/// `MONITORINFO`。`cb_size` 必须先填结构体大小，否则 `GetMonitorInfoW` 直接失败。
#[allow(clippy::upper_case_acronyms)]
#[repr(C)]
#[derive(Default)]
struct MONITORINFO {
    cb_size: u32,
    rc_monitor: RECT,
    rc_work: RECT,
    dw_flags: u32,
}

/// `MonitorFromPoint`：点不在任何显示器上时取**最近**的那块。
const MONITOR_DEFAULTTONEAREST: u32 = 2;
/// `MonitorFromPoint`：点不在任何显示器上时取主屏。
const MONITOR_DEFAULTTOPRIMARY: u32 = 1;
/// `GetDpiForMonitor`：当前实际生效的 DPI（不是出厂 DPI，也不是缩放后的）。
const MDT_EFFECTIVE_DPI: u32 = 0;

#[link(name = "user32")]
unsafe extern "system" {
    fn GetCursorPos(point: *mut POINT) -> i32;
    fn MonitorFromPoint(point: POINT, flags: u32) -> *mut c_void;
    fn GetMonitorInfoW(monitor: *mut c_void, info: *mut MONITORINFO) -> i32;
    fn EnumDisplayMonitors(
        hdc: *mut c_void,
        clip: *const RECT,
        callback: Option<
            unsafe extern "system" fn(*mut c_void, *mut c_void, *mut RECT, isize) -> i32,
        >,
        data: isize,
    ) -> i32;
}

#[link(name = "shcore")]
unsafe extern "system" {
    fn GetDpiForMonitor(monitor: *mut c_void, kind: u32, dpi_x: *mut u32, dpi_y: *mut u32) -> i32;
}

/// 一块显示器。
///
/// 两个矩形都是**物理像素**（系统口径）。对外要用 [`Monitor::work_logical`] 或
/// [`Monitor::bounds_logical`]——那才是 GPUI 认的逻辑像素。
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Monitor {
    /// 整块屏幕。
    pub bounds: (f32, f32, f32, f32),
    /// 工作区：已排除任务栏与贴边的工具栏。
    pub work: (f32, f32, f32, f32),
    /// 缩放比例（物理 / 逻辑）。96 DPI = 1.0。
    pub scale: f32,
}

impl Monitor {
    /// 工作区，换算成逻辑像素。
    pub fn work_logical(&self) -> (f32, f32, f32, f32) {
        to_logical(self.work, self.scale)
    }

    /// 整块屏幕，换算成逻辑像素。
    pub fn bounds_logical(&self) -> (f32, f32, f32, f32) {
        to_logical(self.bounds, self.scale)
    }

    /// 逻辑点是否落在这块显示器里。
    ///
    /// 右 / 下边界取开区间：两块屏并排时，交界那一列像素归左边那块，
    /// 否则点正好压在交界上会同时命中两块，结果取决于枚举顺序。
    pub fn contains(&self, point: (f32, f32)) -> bool {
        let (x, y, w, h) = self.bounds_logical();
        point.0 >= x && point.0 < x + w && point.1 >= y && point.1 < y + h
    }
}

/// 物理矩形 → 逻辑矩形。
///
/// 缩放比例是"物理 / 逻辑"，所以是**除**。比例非法（0 / 负数 / NaN）时按 1:1，
/// 不能让它除出 NaN——那会让窗口开在坐标 NaN 上，等于开不出来。
fn to_logical(rect: (f32, f32, f32, f32), scale: f32) -> (f32, f32, f32, f32) {
    let s = if scale.is_finite() && scale > 0. {
        scale
    } else {
        1.
    };
    (rect.0 / s, rect.1 / s, rect.2 / s, rect.3 / s)
}

/// 光标所在的显示器。取不到光标时退回主屏。
///
/// 开窗跟着**光标**走，而不是主屏：用户多半刚在资源管理器里双击了一张图，
/// 鼠标就停在"他想看图的那块屏"上。
pub fn monitor_under_cursor() -> Monitor {
    let mut point = POINT::default();
    // SAFETY: `GetCursorPos` 只往我们给的栈上 `POINT` 写数据，指针有效且对齐。
    if unsafe { GetCursorPos(&mut point) } == 0 {
        return primary_monitor();
    }
    monitor_at(point, MONITOR_DEFAULTTONEAREST)
}

/// 主显示器。
pub fn primary_monitor() -> Monitor {
    monitor_at(POINT { x: 0, y: 0 }, MONITOR_DEFAULTTOPRIMARY)
}

/// 枚举所有显示器。系统枚举失败时返回空表。
///
/// 只在"恢复记住的位置"时用得上：窗口上次停在哪块屏，就还开在哪块屏。
/// 拔掉副屏之后那个点不在任何显示器上，调用方自然会退回
/// [`monitor_under_cursor`]，不会开出一块看不见的窗口。
pub fn monitors() -> Vec<Monitor> {
    let mut list: Vec<Monitor> = Vec::new();
    // 把栈上 Vec 的地址当 `data` 递给回调；枚举是同步的，返回时借用已结束。
    let data = &mut list as *mut Vec<Monitor> as isize;
    // SAFETY: 回调只在本次调用期间被同步调用，`data` 指向的 Vec 一直有效；
    // `clip` 传 null 表示枚举全部显示器。
    unsafe {
        EnumDisplayMonitors(
            std::ptr::null_mut(),
            std::ptr::null(),
            Some(collect_monitor),
            data,
        );
    }
    list
}

/// `EnumDisplayMonitors` 的回调：把一块显示器塞进 `data` 指向的 `Vec`。
///
/// 返回 1 = 继续枚举。单块取不到信息时也继续——不能因为一块屏异常就漏掉其余。
unsafe extern "system" fn collect_monitor(
    handle: *mut c_void,
    _hdc: *mut c_void,
    _clip: *mut RECT,
    data: isize,
) -> i32 {
    if let Some(monitor) = monitor_of(handle) {
        // SAFETY: `data` 由 `monitors()` 传入，指向一个在枚举期间存活的 `Vec<Monitor>`；
        // 回调是单线程同步调用，不会有两个回调同时写。
        unsafe { (*(data as *mut Vec<Monitor>)).push(monitor) };
    }
    1
}

/// 逻辑坐标点落在哪块显示器上。不在任何显示器上（拔掉了那块屏）时返回 `None`。
pub fn monitor_at_point(point: (f32, f32)) -> Option<Monitor> {
    monitors().into_iter().find(|m| m.contains(point))
}

/// 取某点所在（或最近）的显示器。
fn monitor_at(point: POINT, flags: u32) -> Monitor {
    // SAFETY: 句柄由系统返回，`monitor_of` 只读它，不取得所有权也不释放。
    let handle = unsafe { MonitorFromPoint(point, flags) };
    monitor_of(handle).unwrap_or_else(fallback_monitor)
}

/// 句柄 → [`Monitor`]。句柄无效或取信息失败时返回 `None`。
fn monitor_of(handle: *mut c_void) -> Option<Monitor> {
    if handle.is_null() {
        return None;
    }
    let mut info = MONITORINFO {
        cb_size: std::mem::size_of::<MONITORINFO>() as u32,
        ..MONITORINFO::default()
    };
    // SAFETY: `info` 是栈上变量，`cb_size` 已按 ABI 填好，指针有效且对齐。
    if unsafe { GetMonitorInfoW(handle, &mut info) } == 0 {
        return None;
    }
    Some(Monitor {
        bounds: rect_of(info.rc_monitor),
        work: rect_of(info.rc_work),
        scale: monitor_scale(handle),
    })
}

/// 显示器当前生效的缩放比例。
///
/// 问不到时按 1.0：位置可能偏一截，但窗口总能开出来——比拒绝开窗强。
fn monitor_scale(handle: *mut c_void) -> f32 {
    let (mut dpi_x, mut dpi_y) = (96u32, 96u32);
    // SAFETY: 三个 out 参数都是本地变量；句柄来自系统，调用期间一直有效。
    let ok = unsafe { GetDpiForMonitor(handle, MDT_EFFECTIVE_DPI, &mut dpi_x, &mut dpi_y) };
    if ok == 0 && dpi_x > 0 {
        dpi_x as f32 / 96.
    } else {
        1.
    }
}

/// 连主屏都问不出来时的兜底：按 1920×1080、工作区扣掉 48px 任务栏算。
fn fallback_monitor() -> Monitor {
    Monitor {
        bounds: (0., 0., 1920., 1080.),
        work: (0., 0., 1920., 1032.),
        scale: 1.,
    }
}

/// `RECT` → `(x, y, w, h)`。
fn rect_of(rect: RECT) -> (f32, f32, f32, f32) {
    (
        rect.left as f32,
        rect.top as f32,
        (rect.right - rect.left) as f32,
        (rect.bottom - rect.top) as f32,
    )
}

/// 在工作区内居中：两侧留白相等，不会出现"贴顶"的错觉。
///
/// 下面的三个纯函数都吃**逻辑像素**的工作区（[`Monitor::work_logical`]）。
pub fn center_in_work_area(area: (f32, f32, f32, f32), w: f32, h: f32) -> (f32, f32) {
    let (ax, ay, aw, ah) = area;
    (ax + (aw - w) / 2., ay + (ah - h) / 2.)
}

/// 把窗口左上角夹进工作区。窗口比工作区还大时贴左上角（尺寸由调用方定死，不缩）。
pub fn clamp_into_work_area(
    x: f32,
    y: f32,
    w: f32,
    h: f32,
    area: (f32, f32, f32, f32),
) -> (f32, f32) {
    let (ax, ay, aw, ah) = area;
    (
        x.clamp(ax, (ax + aw - w).max(ax)),
        y.clamp(ay, (ay + ah - h).max(ay)),
    )
}

/// 多开级联偏移：`index` 从 0 起，每个窗口错开 `step` 像素。
pub fn cascade_offset(index: usize, step: f32) -> f32 {
    index as f32 * step
}

/// 查看器窗口的最小尺寸。
///
/// 低于这个尺寸，缩略图条（84px）与底栏（30px）会把画布挤到几像素高，
/// 看上去像是窗口坏了。宽度还要容得下底栏的一行信息。
pub const MIN_WINDOW_SIZE: (f32, f32) = (640., 480.);

/// 内容区最大占工作区的比例（宽）。
const AREA_RATIO_W: f32 = 0.80;
/// 内容区最大占工作区的比例（高）。比宽度更保守：任务栏 + 窗口阴影之后
/// 留一点余量，窗口贴边时不会被系统裁掉一截。
const AREA_RATIO_H: f32 = 0.85;

/// 按图片宽高比算出首次打开的窗口尺寸（逻辑像素）。
///
/// `area` 必须是**逻辑像素**的工作区，用 [`Monitor::work_logical`] 取——
/// 拿物理像素进来，在 150% 的屏上会算出一个撑满整屏的窗口。
///
/// `chrome` 是标题栏 + 缩略图条 + 底栏占掉的高度。图片只占**内容区**，
/// 所以比例要按内容区算——把窗口尺寸直接当图片尺寸，图会被拉扁。
///
/// 三条边界：
/// - 大图按比例缩进"工作区 80% 宽 / 85% 高（再减 chrome）"的框里；
/// - 小图不放大超过 1:1（源像素当作逻辑像素的上限），100×100 不会开成满屏大窗；
/// - 结果不小于 [`MIN_WINDOW_SIZE`]，否则界面框架会压死画布。
pub fn fit_window_to_image(
    source: (u32, u32),
    area: (f32, f32, f32, f32),
    chrome: f32,
) -> (f32, f32) {
    let (_, _, area_w, area_h) = area;
    let max_w = (area_w * AREA_RATIO_W).max(1.);
    let max_h = (area_h * AREA_RATIO_H - chrome).max(1.);
    let src = (source.0.max(1) as f32, source.1.max(1) as f32);
    // 同时受宽度、高度约束；`min(1.0)` 保证小图不放大
    let scale = (max_w / src.0).min(max_h / src.1).min(1.0);
    let (w, h) = (src.0 * scale, src.1 * scale + chrome);
    (w.max(MIN_WINDOW_SIZE.0), h.max(MIN_WINDOW_SIZE.1))
}

/// 把窗口尺寸夹进工作区，且不低于最小尺寸。
///
/// 记忆的尺寸可能来自另一台显示器：换到 1366×768 的屏幕后，1200×800 还能用，
/// 而 2560×1400 会有一大半在屏幕外——标题栏的关闭键都点不到。
/// 工作区比最小尺寸还小时（极端的分屏），以工作区为准，不能夹出负数。
pub fn clamp_size_into_work_area(w: f32, h: f32, area: (f32, f32, f32, f32)) -> (f32, f32) {
    let (_, _, area_w, area_h) = area;
    let min_w = MIN_WINDOW_SIZE.0.min(area_w);
    let min_h = MIN_WINDOW_SIZE.1.min(area_h);
    // 配置被手改成 0 / 负数 / NaN 时按最小尺寸处理，不能让窗口创建失败
    let w = if w.is_finite() { w } else { min_w };
    let h = if h.is_finite() { h } else { min_h };
    (w.clamp(min_w, area_w), h.clamp(min_h, area_h))
}

/// 当前打开的查看器数量，用于多开时级联排布。
static VIEWERS_OPEN: AtomicUsize = AtomicUsize::new(0);

/// 开窗时取级联序号（0 起，模 6 循环）。
pub fn viewer_opened() -> usize {
    VIEWERS_OPEN.fetch_add(1, Ordering::Relaxed) % 6
}

/// 关窗时归还计数。
pub fn viewer_closed() {
    VIEWERS_OPEN.fetch_sub(1, Ordering::Relaxed);
}

/// 当前打开的视频窗口数量，用于多开时级联排布。
///
/// 与查看器计数**独立**：两类窗口的生活方式不同（查看器可连开十几张，
/// 播放器一般只开一两个），共用一个计数会让彼此的级联位置互相干扰。
static VIDEOS_OPEN: AtomicUsize = AtomicUsize::new(0);

/// 开视频窗口时取级联序号（0 起，模 6 循环）。
pub fn video_opened() -> usize {
    VIDEOS_OPEN.fetch_add(1, Ordering::Relaxed) % 6
}

/// 关视频窗口时归还计数。
pub fn video_closed() {
    VIDEOS_OPEN.fetch_sub(1, Ordering::Relaxed);
}

#[cfg(test)]
mod tests {
    use super::{
        cascade_offset, center_in_work_area, clamp_into_work_area, clamp_size_into_work_area,
        fit_window_to_image, video_closed, video_opened, viewer_closed, viewer_opened, Monitor,
        MIN_WINDOW_SIZE,
    };

    /// 物理 → 逻辑是**除**缩放比例。写成乘的话 150% 的屏上窗口会大 2.25 倍。
    #[test]
    fn monitor_rects_convert_to_logical_pixels() {
        let hidpi = Monitor {
            bounds: (0., 0., 3840., 2160.),
            work: (0., 0., 3840., 2088.),
            scale: 2.,
        };
        assert_eq!(hidpi.work_logical(), (0., 0., 1920., 1044.));
        assert_eq!(hidpi.bounds_logical(), (0., 0., 1920., 1080.));

        // 副屏在主屏左边时坐标是负的，按比例缩之后仍然是负的
        let left = Monitor {
            bounds: (-2560., 0., 2560., 1440.),
            work: (-2560., 0., 2560., 1400.),
            scale: 1.25,
        };
        assert_eq!(left.bounds_logical(), (-2048., 0., 2048., 1152.));
    }

    /// 缩放比例非法（0 / 负数 / NaN）时按 1:1，不能除出 NaN 或无穷。
    #[test]
    fn bad_scale_falls_back_to_one_to_one() {
        let base = Monitor {
            bounds: (0., 0., 800., 600.),
            work: (0., 0., 800., 560.),
            scale: 0.,
        };
        assert_eq!(base.work_logical(), (0., 0., 800., 560.));
        let negative = Monitor {
            scale: -1.5,
            ..base
        };
        assert_eq!(negative.bounds_logical(), (0., 0., 800., 600.));
        let nan = Monitor {
            scale: f32::NAN,
            ..base
        };
        assert_eq!(nan.work_logical(), (0., 0., 800., 560.));
    }

    /// 恢复记住的位置时靠它判断"这块屏还在不在"：
    /// 点落在屏幕内才算，交界处归左边 / 上边那块，屏外一律不算。
    #[test]
    fn point_lookup_respects_monitor_bounds() {
        let right = Monitor {
            bounds: (0., 0., 1920., 1080.),
            work: (0., 0., 1920., 1032.),
            scale: 1.,
        };
        let left = Monitor {
            bounds: (-2560., 0., 2560., 1440.),
            work: (-2560., 0., 2560., 1400.),
            scale: 1.25,
        };
        // 左屏的逻辑矩形是 -2048..0，右屏是 0..1920
        assert!(left.contains((-100., 300.)));
        assert!(right.contains((0., 300.)));
        assert!(right.contains((1919., 1079.)));
        // 右 / 下边界是开区间：交界那一列归左边那块
        assert!(!left.contains((0., 300.)));
        assert!(!right.contains((1920., 300.)));
        assert!(!right.contains((100., 1080.)));
        // 拔掉副屏后保存的坐标：不在任何屏上
        assert!(!left.contains((-3000., 300.)));
        assert!(!right.contains((100., -50.)));
    }

    #[test]
    fn center_and_clamp_keep_window_inside_work_area() {
        let area = (100., 50., 1000., 800.);
        assert_eq!(center_in_work_area(area, 400., 300.), (400., 300.));
        assert_eq!(
            clamp_into_work_area(400., 300., 400., 300., area),
            (400., 300.)
        );
        assert_eq!(
            clamp_into_work_area(-500., -500., 400., 300., area),
            (100., 50.)
        );
        assert_eq!(
            clamp_into_work_area(5000., 5000., 400., 300., area),
            (700., 550.)
        );
    }

    #[test]
    fn clamp_handles_window_larger_than_area() {
        let area = (0., 0., 800., 600.);
        assert_eq!(
            clamp_into_work_area(-10., -10., 1300., 700., area),
            (0., 0.)
        );
    }

    #[test]
    fn cascade_offset_grows_linearly() {
        assert_eq!(cascade_offset(0, 24.), 0.);
        assert_eq!(cascade_offset(3, 24.), 72.);
    }

    #[test]
    fn viewer_open_close_is_balanced() {
        // 测试可能并行，只用相对增量断言，不依赖计数绝对值。
        let first = viewer_opened();
        assert_eq!(viewer_opened(), (first + 1) % 6);
        viewer_closed();
        viewer_closed();
        assert_eq!(viewer_opened(), first);
        viewer_closed();
    }

    /// 播放器计数与查看器分开记：这里只验证它自己的开关配对。
    /// （两个计数是各自独立的静态量，互不干扰由结构保证，不用测试交叉断言——
    /// 测试并行跑时读别人的计数本来就是竞态。）
    #[test]
    fn video_open_close_is_balanced() {
        let first = video_opened();
        assert_eq!(video_opened(), (first + 1) % 6);
        video_closed();
        video_closed();
        assert_eq!(video_opened(), first);
        video_closed();
    }

    /// 大图：按比例缩进工作区，且**内容区**比例与图片一致。
    ///
    /// 只断言"不超出工作区"是不够的——把 chrome 高度忘掉时窗口仍然不超，
    /// 但图片区域会被拉扁，看起来像失真。
    #[test]
    fn big_image_keeps_ratio_inside_work_area() {
        let area = (0., 0., 1920., 1040.);
        let chrome = 154.;
        let (w, h) = fit_window_to_image((4000, 3000), area, chrome);

        assert!(w <= area.2, "宽度超出工作区：{w}");
        assert!(h <= area.3, "高度超出工作区：{h}");

        let content_ratio = w / (h - chrome);
        let image_ratio = 4000. / 3000.;
        assert!(
            (content_ratio - image_ratio).abs() < 0.01,
            "内容区比例失真：{content_ratio} vs {image_ratio}"
        );
    }

    /// 小图不放大：100×100 落在最小窗口尺寸上，而不是开成满屏。
    #[test]
    fn small_image_opens_at_minimum_size() {
        let area = (0., 0., 1920., 1040.);
        assert_eq!(fit_window_to_image((100, 100), area, 154.), MIN_WINDOW_SIZE);
    }

    /// 记忆尺寸超工作区时收窄；非法值退回最小尺寸而不是负数。
    #[test]
    fn remembered_size_is_clamped_into_work_area() {
        let area = (0., 0., 1366., 768.);
        assert_eq!(clamp_size_into_work_area(2560., 1400., area), (1366., 768.));
        // 只超高度就只收高度
        assert_eq!(clamp_size_into_work_area(1200., 800., area), (1200., 768.));
        // 配置被手改成 0 / 负数 / NaN：按最小尺寸处理
        assert_eq!(clamp_size_into_work_area(0., -5., area), MIN_WINDOW_SIZE);
        assert_eq!(
            clamp_size_into_work_area(f32::NAN, f32::NAN, area),
            MIN_WINDOW_SIZE
        );
    }

    /// 工作区比最小尺寸还小时以工作区为准，不能夹出负数或越界。
    #[test]
    fn tiny_work_area_wins_over_minimum_size() {
        let tiny = (0., 0., 400., 300.);
        assert_eq!(clamp_size_into_work_area(900., 900., tiny), (400., 300.));
    }
}
