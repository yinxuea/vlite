//! 缩略图导航条：一眼看到同目录的全部图片，点击直接跳转。
//!
//! 没有它，翻页只能靠"下一张/上一张"盲跳。

use std::path::PathBuf;

use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_ui::Palette;

use super::{Viewer, STRIP_HEIGHT_MAX, STRIP_HEIGHT_MIN};

/// 缩略图边长下限：再小就看不清内容了。
const THUMB_MIN: f32 = 40.;
/// 缩略图边长上限：再大就成了主图，挤掉画布。
const THUMB_MAX: f32 = 112.;
/// 拖拽手柄的点击高度。视觉上是一条细线，命中区域要够手指点。
const HANDLE_H: f32 = 8.;

/// 由条高算缩略图边长，并夹在上下限之间。
///
/// 条高默认 84 → 边长 64（留 20px 给上下留白）；拖高到 160 时边长封在 112，
/// 拖矮到 56 时封在 40——用户要的是"条子能大能小"，不是无限放大缩略图。
pub(crate) fn thumb_size(strip_height: f32) -> f32 {
    (strip_height - 20.).clamp(THUMB_MIN, THUMB_MAX)
}

/// 把用户拖出来的条高夹进合法范围。
pub(crate) fn clamp_strip_height(height: f32) -> f32 {
    height.clamp(STRIP_HEIGHT_MIN, STRIP_HEIGHT_MAX)
}

/// 缩略图之间的间距（逻辑像素），与 `gap_2()` 对齐。
const GAP: f32 = 8.;

/// 缩略图条左右内边距（逻辑像素），与 `px_4()` 对齐。
const STRIP_PADDING: f32 = 16.;

/// 每侧张数的默认值。
///
/// 首帧还没布局，拿不到视口宽度；用它先渲染一批，下一帧再按真实宽度重算。
const WINDOW_DEFAULT: usize = 8;

/// 每侧张数下限：窗口再窄也要能看到前后各一张，否则只能靠快捷键盲翻。
const WINDOW_MIN: usize = 2;

/// 每侧张数上限：再多就会超出视口、逼用户横向滚动找当前图。
const WINDOW_MAX: usize = 12;

/// 按视口宽度算"当前图前后各渲染几张"。
///
/// 可视格数 = (视口宽 − 左右内边距) ÷ 格宽（缩略图 + 间距）。
/// 扣掉当前图那一格后对半分给两侧；除不尽时宁可少一张——
/// 缩略图条是要"一眼看全"的，多露半格比少一格更别扭。
///
/// 上下限的作用：极窄窗口不能退化成 0 张（看不见任何缩略图），
/// 超宽屏也不能无限渲染（同目录几百张图会把 GPUI 的图片缓存打爆）。
pub(crate) fn strip_window(viewport_w: f32, thumb: f32) -> usize {
    if viewport_w <= 0. {
        // 首帧：还没有布局结果
        return WINDOW_DEFAULT;
    }
    let usable = viewport_w - 2. * STRIP_PADDING;
    let cells = (usable / (thumb + GAP)).floor();
    if cells <= 2. {
        return WINDOW_MIN;
    }
    (((cells as usize) - 1) / 2).clamp(WINDOW_MIN, WINDOW_MAX)
}

/// 缩略图条的滚动状态。
pub(super) struct StripScroll {
    /// 滚动句柄。
    ///
    /// 滚动位置必须跨帧保留：句柄每帧新建，用户滚到一半的位置会被清零。
    pub handle: ScrollHandle,
    /// 上次定位到的图片序号，用来判断"当前图换了没有"。
    last_index: usize,
    /// 上次定位时的视口宽度，窗口变宽变窄都要重新居中。
    last_viewport: f32,
    /// 上次定位时的缩略图边长，拖高条子后缩略图变大也要重新居中。
    last_thumb: f32,
}

impl StripScroll {
    pub(super) fn new() -> Self {
        Self {
            handle: ScrollHandle::new(),
            // 没有"上次"的语义，用一个不可能取到的序号表示还没定位过
            last_index: usize::MAX,
            last_viewport: 0.,
            last_thumb: 0.,
        }
    }
}

impl Viewer {
    /// 显示 / 隐藏缩略图条（`T` 键与右键菜单共用）。
    ///
    /// 隐藏只是不画：`files` / `index` 与缩略图缓存全部留着，
    /// 再打开时不用重新解码。（窗口太矮时由 `Layout` 自动收起，与这里无关。）
    pub(crate) fn toggle_strip(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.strip_on = !self.strip_on;
        // 布局变了，画布高度跟着变：拖动起点记的是旧画布坐标，先结束这次拖动
        self.drag = None;
        self.reflow(window);
        self.notice = Some(
            if self.strip_on {
                "缩略图条已显示（T 切换）"
            } else {
                "缩略图条已隐藏（T 切换）"
            }
            .to_string(),
        );
        self.save_prefs();
        cx.notify();
    }

    /// 底部缩略图导航条。
    pub(crate) fn render_strip(&mut self, p: &Palette, cx: &mut Context<Self>) -> impl IntoElement {
        if self.files.is_empty() {
            return empty_strip(p, self.strip_height).into_any_element();
        }
        // 宽度来自上一帧布局：首帧为 0，`strip_window` 会给默认值。
        // 不能在这里读窗口尺寸——渲染阶段拿不到，而且会多一次跨层调用。
        let viewport_w = self.strip_scroll.handle.bounds().size.width.as_f32();
        let thumb = thumb_size(self.strip_height);
        let window = strip_window(viewport_w, thumb);
        let (start, end) = self.strip_range(window);
        // 当前图的居中在 `strip_cells`/`aim_current` 里做：靠两侧留白 +
        // 滚动偏移，让它在首张、中间、末张时都落在视口正中。
        let row = self.strip_cells(p, cx, start, end, window, thumb);

        div()
            // 带 id 才是 Stateful：`on_hover` 挂在 StatefulInteractiveElement 上
            .id("viewer-strip")
            .flex_shrink_0()
            .h(px(self.strip_height))
            .flex()
            .flex_col()
            .border_t_1()
            .border_color(p.border)
            // 光标进出条子：滚轮在条上时改为横向滚动（见 `keys::on_scroll`）。
            // 不记这个状态的话，想横着看看前后几张，一滚就把当前图翻走了。
            .on_hover(cx.listener(|this, over: &bool, _, _cx| {
                this.strip_hovered = *over;
            }))
            // 上边缘的拖拽手柄：按住上下拖改变条高
            .child(self.render_resize_handle(p, cx))
            .child(
                div()
                    .flex_1()
                    .min_h(px(0.))
                    .flex()
                    .items_center()
                    // 这里不写 justify_center：row 是 `w_full()` 撑满的，
                    // 对撑满的子元素做主轴居中没有任何效果。真正的居中
                    // 在 `strip_cells` 里按"内容是否溢出"条件加到滚动行内部。
                    .px_4()
                    .child(row),
            )
            .into_any_element()
    }

    /// 造出条子的横向滚动行：省略块 + 当前图附近的缩略图 + 省略块。
    fn strip_cells(
        &mut self,
        p: &Palette,
        cx: &mut Context<Self>,
        start: usize,
        end: usize,
        window: usize,
        thumb: f32,
    ) -> AnyElement {
        let lead = usize::from(start > 0);
        let tail = usize::from(end + 1 < self.files.len());
        let cells = lead + (end - start + 1) + tail;
        let content_w = cells as f32 * thumb + cells.saturating_sub(1) as f32 * GAP;
        let viewport_w = self.strip_scroll.handle.bounds().size.width.as_f32();
        // 先定好两侧留白和滚动位置，再渲染格子（参数里同时借 &mut self 和 &self
        // 会撞借用检查，所以几何计算单独成一步）。
        let (pad_l, pad_r) = self.aim_current(start, thumb, content_w, viewport_w);

        let mut row = div()
            .id("strip-scroll")
            .w_full()
            // 不加这一条，flex 的自动最小尺寸会按内容宽度撑开容器，横向就滚不动了
            .min_w(px(0.))
            .flex()
            .items_center()
            .gap_2()
            // 横向滚动条例外——缩略图条靠两侧留白+居中指示位置，本就不画可见滚动条；
            // 且 aim_current 要读 handle.bounds() 做居中几何，与垂直原语结构/用途都不同。
            // audit-allow: 横向 thumb strip 不适用垂直原语 scrollable_y
            .overflow_x_scroll()
            .track_scroll(&self.strip_scroll.handle);

        // 留白是 flex 子元素：当前图贴到视口左/右侧时把整行推开，让它居中。
        if pad_l > 0. {
            row = row.child(div().w(px(pad_l)).flex_shrink_0());
        }
        if start > 0 {
            let target = more_target(self.index, window, false, self.files.len());
            row = row.child(self.more_cell(p, start, target, thumb, cx));
        }
        for index in start..=end {
            row = row.child(self.thumb(p, index, thumb, cx));
        }
        if end + 1 < self.files.len() {
            let target = more_target(self.index, window, true, self.files.len());
            row = row.child(self.more_cell(p, self.files.len() - end - 1, target, thumb, cx));
        }
        if pad_r > 0. {
            row = row.child(div().w(px(pad_r)).flex_shrink_0());
        }
        row.into_any_element()
    }

    /// 让当前图落在视口正中：算出两侧留白，并设置滚动偏移。
    ///
    /// 返回 `(pad_l, pad_r)` 供渲染；滚动在此完成，避免渲染时对 `self` 双重借用。
    fn aim_current(
        &mut self,
        start: usize,
        thumb: f32,
        content_w: f32,
        viewport_w: f32,
    ) -> (f32, f32) {
        let current_x = self.current_thumb_x(start, thumb);
        let (pad_l, pad_r) = center_pads(content_w, viewport_w, current_x, thumb);
        // 左留白占了 pad_l + 一个 GAP，当前图的坐标要跟着右移同样距离。
        let shift = if pad_l > 0. { pad_l + GAP } else { 0. };
        center_current(&mut self.strip_scroll, self.index, current_x + shift, thumb);
        (pad_l, pad_r)
    }

    /// 条子上边缘的拖拽手柄。视觉是一条细线，命中区有 8px。
    fn render_resize_handle(&self, p: &Palette, cx: &mut Context<Self>) -> impl IntoElement {
        div()
            .id("strip-resize")
            .h(px(HANDLE_H))
            .w_full()
            .flex_shrink_0()
            .flex()
            .items_center()
            .justify_center()
            .cursor_ns_resize()
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|this, event: &MouseDownEvent, _, cx| {
                    this.on_strip_resize_start(event, cx)
                }),
            )
            .child(div().w(px(40.)).h(px(2.)).rounded_full().bg(p.border))
    }

    /// 开始拖缩略图条高度。方向按钮坐标是画布坐标，条子在画布下方，
    /// 这里记的是画布坐标下的 y；拖高时 y 变小（往上拖）。
    fn on_strip_resize_start(&mut self, event: &MouseDownEvent, cx: &mut Context<Self>) {
        self.drag = Some(super::Drag {
            what: super::DragKind::StripResize {
                start_y: event.position.y.as_f32(),
                start_height: self.strip_height,
            },
            at: self.to_canvas(event.position),
            origin: self.view.origin,
        });
        cx.notify();
    }

    /// 当前图附近的缩略图区间（含首尾）。`window` 是每侧张数。
    fn strip_range(&self, window: usize) -> (usize, usize) {
        let last = self.files.len().saturating_sub(1);
        (
            self.index.saturating_sub(window),
            (self.index + window).min(last),
        )
    }

    /// 当前缩略图在条子内容里的横向位置（逻辑像素）。
    ///
    /// 条子内容是"省略块 + 若干缩略图 + 省略块"，每格宽 `THUMB + GAP`，
    /// 所以位置就是格号乘格宽。
    fn current_thumb_x(&self, start: usize, thumb: f32) -> f32 {
        let lead = usize::from(start > 0);
        (lead + (self.index - start)) as f32 * (thumb + GAP)
    }

    /// 单张缩略图。命中即跳到那张图。
    ///
    /// 缩略图来自缓存（`viewer::thumb`）：没有就发起一次异步生成，
    /// 这一帧先画占位块。生成完会触发重绘，缩略图随即出现。
    fn thumb(
        &mut self,
        p: &Palette,
        index: usize,
        thumb: f32,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let Some(path) = self.files.get(index).cloned() else {
            // 理论上到不了这里：调用方给的区间必然落在 files 内
            return div().w(px(thumb)).h(px(thumb)).into_any_element();
        };
        let selected = index == self.index;

        let mut cell = div()
            // 带 id 才是 Stateful，on_click 挂在 StatefulInteractiveElement 上
            .id(format!("thumb-{index}"))
            .w(px(thumb))
            .h(px(thumb))
            .flex_shrink_0()
            .rounded(p.radius_control)
            .overflow_hidden()
            .cursor_pointer()
            // 2px 描边是"这里和别的不一样"的强调语义（DESIGN 第 2.3 节说
            // 常规分隔统一 1px），当前图必须一眼认出来，所以这里用 2px + 主色
            .when(selected, |this| this.border_2().border_color(p.primary))
            .on_click(cx.listener(move |this, _, _, cx| this.goto(index, cx)));

        if let Some(image) = self.thumbs.get(&path) {
            // 位图固定 64×64（THUMB_SIZE），条子拉高后格子变大；img 自身
            // 必须 size_full + Contain 才会等比缩放居中，否则按固有尺寸画在
            // 左上角。淡入动画挂在撑满格子的容器上。
            cell = cell.child(vlite_ui::motion::fade_in(
                format!("thumb-img-{index}"),
                div()
                    .size_full()
                    .child(img(image).size_full().object_fit(ObjectFit::Contain)),
                vlite_ui::motion::FAST,
            ));
        } else {
            // 还没生成好：先占位，同时发起生成。
            // 不占位的话条目会忽有忽无，滚动条宽度也跟着抖。
            cell = cell.child(div().size_full().bg(p.surface_alt));
            self.request_thumb(path, cx);
        }
        cell.into_any_element()
    }

    /// 省略块：这一侧还有 `count` 张没渲染出来。点一下跳 `target`。
    ///
    /// 条子只画当前图附近的十几张（渲染几百张会把 GPUI 的图片缓存打爆），
    /// 所以远处的图需要一个"跳板"——否则只能靠按住方向键一路盲翻。
    fn more_cell(
        &self,
        p: &Palette,
        count: usize,
        target: usize,
        thumb: f32,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        div()
            // 两侧省略块的目标不同，用它做 id 既唯一又能一眼看出跳到哪
            .id(("strip-more", target))
            .w(px(thumb))
            .h(px(thumb))
            .flex_shrink_0()
            .rounded(p.radius_control)
            .border_1()
            .border_color(p.border)
            .bg(p.surface_alt)
            .flex()
            .items_center()
            .justify_center()
            .text_xs()
            .text_color(p.text_muted)
            .cursor_pointer()
            .on_click(cx.listener(move |this, _: &ClickEvent, _, cx| this.goto(target, cx)))
            .child(format!("+{count}"))
            .into_any_element()
    }

    /// 发起一次缩略图生成（异步）。
    ///
    /// 解码 + 缩放 + 编码要几十到几百毫秒，必须离开渲染路径，
    /// 否则窗口会明显卡住。生成完把结果写回缓存并触发重绘。
    ///
    /// **在渲染里发起是安全的**，因为它幂等：`thumbs.begin()` 对同一个路径
    /// 只成功一次，重复调用直接返回，不会重复发起解码。
    /// （CODE-STYLE 第 3 节禁止渲染里的副作用，前提是"会重复执行"——
    /// 这里靠标志位保证不重复。）
    fn request_thumb(&mut self, path: PathBuf, cx: &mut Context<Self>) {
        if !self.thumbs.begin(&path) {
            // 已经有人在生成这一张了，别重复发起
            return;
        }
        cx.spawn(async move |entity, cx| {
            // 后台线程做解码：这是纯 CPU 的活，不需要 UI 上下文。
            // 后台任务本身也可能失败（线程池关闭等），两种失败都要清掉
            // "生成中"标记，否则这张图再也不会被重新尝试。
            let result = cx
                .background_executor()
                .spawn({
                    let path = path.clone();
                    async move { super::thumb::thumbnail_png(&path, super::thumb::THUMB_SIZE) }
                })
                .await;

            // update 在实体已销毁时返回 Err，忽略即可——窗口都关了。
            let _ = entity.update(cx, |this, cx| {
                match result {
                    Some(png) => this.thumbs.finish(&path, super::thumb::to_gpu_image(png)),
                    None => this.thumbs.fail(&path),
                }
                cx.notify();
            });
        })
        .detach();
    }
}

/// 省略块被点击后跳到哪一张。
///
/// 规则是"跳过一屏"而不是"跳到首/尾"：`+N` 的语义是"这边还有很多张"，
/// 用户想看的是下一批，不是一下冲到目录尽头。
/// 结果必须落在 `files` 范围内——`goto` 对越界是静默忽略，
/// 算错了表现就是"点了没反应"。
fn more_target(index: usize, window: usize, forward: bool, len: usize) -> usize {
    if forward {
        (index + window + 1).min(len.saturating_sub(1))
    } else {
        index.saturating_sub(window)
    }
}

/// 让当前图落在视口正中所需的左右留白。
///
/// 滚动偏移以 0 为最左、不能为负：当前图排在渲染区间前部（比如刚打开第一张）
/// 时左边没有内容可滚，只能靠左侧留白把它推到正中；当前图靠后时右侧内容不够
/// 滚，靠右侧留白补足。图片少时两侧留白也会把整行自然居中。
///
/// 每个留白是一个 flex 子元素，和相邻格之间会产生一个 `GAP`，所以算宽度时
/// 要预留这段间距，否则会差一格。
fn center_pads(content_w: f32, viewport_w: f32, current_x: f32, thumb: f32) -> (f32, f32) {
    if viewport_w <= 0. {
        return (0., 0.);
    }
    let center = current_x + thumb / 2.;
    let half = viewport_w / 2.;
    let pad_l = (half - center - GAP).max(0.);
    let pad_r = (center + half - content_w - GAP).max(0.);
    (pad_l, pad_r)
}

/// 用滚轮位移横向滚动缩略图条。返回是否真的滚了。
///
/// `dy` 是 GPUI 的原始滚轮量（向上为正）。方向跟翻页保持一致：
/// 往上滚 = 往回看（条子往右走，offset 靠近 0）。
///
/// 返回 `false` 有两种情况，都让调用方**退回翻页**：
/// 条子根本没溢出（没得滚），或者已经顶到头了——这时候用户的意图
/// 显然是"继续往前 / 往后看"，把滚轮吞掉才是糟糕的体验。
pub(super) fn scroll_strip(scroll: &mut StripScroll, dy: f32) -> bool {
    // `max_offset` 的符号随实现而定（0.2.x 里是负的宽度），取绝对值更稳
    let max = scroll.handle.max_offset().x.as_f32().abs();
    if max <= 0. || dy == 0. {
        return false;
    }
    let current = scroll.handle.offset();
    let x = (current.x.as_f32() + dy).clamp(-max, 0.);
    if (x - current.x.as_f32()).abs() < 0.5 {
        // 已经在边界上：这一次滚轮交给翻页
        return false;
    }
    scroll.handle.set_offset(point(px(x), current.y));
    true
}

/// 没有图片时的占位。
fn empty_strip(p: &Palette, height: f32) -> impl IntoElement {
    div()
        .flex_shrink_0()
        .h(px(height))
        .flex()
        .items_center()
        .px_4()
        .border_t_1()
        .border_color(p.border)
        .text_xs()
        .text_color(p.text_muted)
        .child("无图片")
}

/// 把当前缩略图滚到视口中间。
///
/// 只在换了图或窗口尺寸变了时才动手：否则用户手动滚到的位置会被一次次拽回去。
/// 视口宽度取自上一次布局的结果——渲染阶段拿不到窗口尺寸，
/// 而句柄里存的正是上一次布局算出来的容器边界。
fn center_current(scroll: &mut StripScroll, index: usize, current_x: f32, thumb: f32) {
    let viewport = scroll.handle.bounds().size.width.as_f32();
    if viewport <= 0. {
        // 首帧还没布局，视口宽度未知：先把当前缩略图顶到左边，
        // 保证它至少是看得见的；不记定位状态，下一帧再居中
        scroll.handle.set_offset(point(px(-current_x), px(0.)));
        return;
    }
    if scroll.last_index == index
        && (viewport - scroll.last_viewport).abs() < 1.
        && (thumb - scroll.last_thumb).abs() < 1.
    {
        return;
    }
    // 目标滚动量：让当前缩略图落在视口正中。正值 = 往右滚的距离，
    // 用负 offset 交给 GPUI；超出范围的量由布局夹回来
    let target = (current_x + thumb / 2. - viewport / 2.).max(0.);
    scroll.handle.set_offset(point(px(-target), px(0.)));
    scroll.last_index = index;
    scroll.last_viewport = viewport;
    scroll.last_thumb = thumb;
}

#[cfg(test)]
mod tests {
    // gpui 的 glob 导入带进来了同名的 `test` 宏（那是 UI 测试用的），
    // 这里要标准库的内建 test 属性，得先把它遮住
    use core::prelude::v1::test;

    // 显式导入而不是 `use super::*`：本文件的顶层有 `use gpui_kit::*`，
    // 再 glob 一次会把整棵 gpui_kit 展开，撞上 rustc 默认的递归上限
    // （error: recursion limit reached while expanding `#[test]`）。
    use super::{
        clamp_strip_height, more_target, strip_window, thumb_size, Viewer, GAP, THUMB_MAX,
        THUMB_MIN, WINDOW_DEFAULT, WINDOW_MAX,
    };

    /// 默认条高下的缩略图边长（84 − 20）。
    const THUMB: f32 = 64.;

    /// 造一个临时图片目录：文件是空的，但扩展名像图片就够了。
    fn make_dir(name: &str, count: usize) -> std::path::PathBuf {
        let dir = std::env::temp_dir().join(name);
        let _ = std::fs::remove_dir_all(&dir);
        let _ = std::fs::create_dir_all(&dir);
        for i in 0..count {
            let _ = std::fs::write(dir.join(format!("img{i:03}.png")), b"x");
        }
        dir
    }

    /// 缩略图区间必须包含当前图，且不越界。
    #[test]
    fn strip_range_contains_current() {
        let dir = make_dir("vlite-viewer-strip", 30);
        let viewer = Viewer::new(dir.join("img015.png"), true);
        let window = strip_window(1200., THUMB);
        let (start, end) = viewer.strip_range(window);
        assert!(start <= viewer.index && viewer.index <= end);
        assert!(end < viewer.files.len());
        // 当前图前后各 `window` 张
        assert_eq!(end - start + 1, 2 * window + 1);
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 图片不够多时贴边，不能算出越界的区间。
    #[test]
    fn strip_range_clamps_at_edges() {
        let dir = make_dir("vlite-viewer-strip-edge", 3);
        let viewer = Viewer::new(dir.join("img000.png"), true);
        assert_eq!(viewer.strip_range(8), (0, 2));
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 张数随视口宽度变化：窄窗留得住前后一张，超宽封顶，且单调不减。
    ///
    /// 单调性是关键——宽度变大反而少一张，说明整除或夹取写反了，
    /// 用户会看到"把窗口拖大，缩略图却变少了"。
    #[test]
    fn strip_window_follows_viewport_width() {
        // 首帧：还没布局
        assert_eq!(strip_window(0., THUMB), WINDOW_DEFAULT);
        // 极窄：退到下限，不能是 0
        assert_eq!(strip_window(100., THUMB), 2);
        assert_eq!(strip_window(400., THUMB), 2);
        // 超宽：封顶
        assert_eq!(strip_window(4000., THUMB), WINDOW_MAX);

        // 单调性只看"已经布局过"的宽度：0 是首帧哨兵，返回默认值 8，
        // 和真实窄窗的 2 不是同一套语义，混进循环会让断言误判。
        let mut prev = strip_window(50., THUMB);
        for w in (100..3000).step_by(50) {
            let n = strip_window(w as f32, THUMB);
            assert!(n >= prev, "宽度 {w} 时张数反而变少：{prev} → {n}");
            prev = n;
        }
    }

    /// 内容窄于视口才居中：图片少的时候整行居中，图片多的时候保持左对齐
    /// 当前图在首/中/尾时都能被滚到视口正中。
    ///
    /// 留白的作用就是补足滚动够不到的那一侧：左边不够就加 `pad_l` 把整行
    /// 推右，右边不够就加 `pad_r` 增加可滚距离。少了它，第一张/最后一张
    /// 会贴在边上（用户看到的"居左"）。
    #[test]
    fn center_pads_let_current_reach_middle() {
        let viewport = 1200.;
        let half = viewport / 2.;
        // 当前图中心在 20 格内容里的三个代表位置
        for &center in &[32., 568., 1408.] {
            let content_w = 20. * (THUMB + GAP);
            let (pad_l, pad_r) =
                super::center_pads(content_w, viewport, center - THUMB / 2., THUMB);
            // 左侧：当前图中心加上左留白后，至少要够到视口中线
            assert!(
                center + pad_l >= half - GAP,
                "当前图偏左 {center} 时左留白不足：{pad_l}"
            );
            // 右侧：从当前图中心到内容右端再加上右留白，至少要有半屏可滚
            assert!(
                content_w + pad_r - center >= half - GAP,
                "当前图偏右 {center} 时右留白不足：{pad_r}"
            );
        }
        // 首帧无视口宽度：不猜，返回零留白
        assert_eq!(super::center_pads(1000., 0., 0., THUMB), (0., 0.));
    }

    /// 当前缩略图的位置 = 格号 × 格宽。滚动定位全靠这个数，
    /// 算错一格，条子就会滚到别的图上。
    #[test]
    fn current_thumb_x_matches_cell_layout() {
        let dir = make_dir("vlite-viewer-strip-x", 30);
        let viewer = Viewer::new(dir.join("img015.png"), true);
        let window = strip_window(1200., THUMB);
        let (start, _) = viewer.strip_range(window);
        // 前面有一块省略块占一格，当前图落在第 1 + (15 - start) 格
        let cell = 1 + (viewer.index - start);
        assert_eq!(
            viewer.current_thumb_x(start, THUMB),
            cell as f32 * (THUMB + GAP)
        );
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 条高与缩略图边长都夹在上下限内，且默认条高给出默认边长。
    #[test]
    fn strip_height_and_thumb_edge_are_clamped() {
        assert_eq!(thumb_size(84.), THUMB);
        assert_eq!(thumb_size(56.), THUMB_MIN, "条子拖到最矮也要看得清");
        assert_eq!(thumb_size(160.), THUMB_MAX, "条子拖到最高也不能糊满画布");
        // 单调：条子越高缩略图越大（到了上限才平）
        assert!(thumb_size(80.) < thumb_size(84.));
        assert!(thumb_size(100.) > thumb_size(84.));

        assert_eq!(clamp_strip_height(10.), 56.);
        assert_eq!(clamp_strip_height(999.), 160.);
        assert_eq!(clamp_strip_height(120.), 120.);
    }

    /// 省略块跳一屏，且**永不越界**：越界时 `goto` 是静默忽略，
    /// 算错的表现就是"点了没反应"。
    #[test]
    fn more_target_skips_one_screen_and_stays_in_range() {
        // 中间位置：前后各跳一屏
        assert_eq!(more_target(15, 8, true, 30), 24);
        assert_eq!(more_target(15, 8, false, 30), 7);
        // 条子左侧到底：不能算出负数（usize 会直接崩）
        assert_eq!(more_target(3, 8, false, 30), 0);
        // 右侧到头：夹到最后一张，而不是越界
        assert_eq!(more_target(27, 8, true, 30), 29);
        // 只有一张图时也算得出来
        assert_eq!(more_target(0, 8, true, 1), 0);
    }
}
