//! 右键菜单：画布上点右键弹出的操作列表。
//!
//! 为什么是自绘浮层而不是系统菜单（`TrackPopupMenu`）：系统菜单是独立窗口，
//! 主题、DPI、字体都跟本项目对不上；而这些条目全都要改查看器状态，
//! 自绘一层 `absolute` 面板反而更简单，也能吃到同一套 `Palette`。
//!
//! ## 条目怎么分组
//!
//! 按"用户此刻想干什么"排，而不是按内部实现排：
//!
//! | 组 | 内容 |
//! |---|---|
//! | 文件 | 复制图片 / 文件名 / 文件 / 路径、另存为、复制到文件夹、重命名、删除 |
//! | 系统 | 定位、打开文件夹、默认程序 / 其他程序、打印、属性、设为壁纸 |
//! | 导航 | 上一张 / 下一张 / 第一张 / 最后一张 |
//! | 缩放 | 放大 / 缩小、适应窗口 / 原始大小 / 适应宽度、重置视图 |
//! | 播放 | 幻灯片、间隔、随机顺序 |
//! | 视图 | 全屏、缩略图条、地址、循环翻页、图片信息、快捷键、关闭 |
//!
//! 35 项单列会排出九百多像素，650 高的窗口一屏放不下，
//! 所以窗口够宽时排**两列**（每列 240），窄窗口退回单列并内部滚动。
//!
//! ## 删除为什么要二次确认
//!
//! 右键菜单离鼠标只有一次点击的距离，误点"删除"的代价是一张照片去了回收站。
//! 所以删除不在列表里直接执行，而是把菜单切成确认态：一行说明 + 删除/取消。

use std::path::{Path, PathBuf};

use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_core::natural::file_name;
use vlite_ui::Palette;

use super::state::Zoom;
use super::Viewer;

/// 单列宽度上限：标签（14 号字，约 12px/字）加右侧快捷键提示刚好够。
const COL_W: f32 = 240.;
/// 单列宽度下限：再窄标签就开始吞字了。
const COL_W_MIN: f32 = 164.;
/// 两列之间的间距。
const COL_GAP: f32 = 8.;
/// 两列所需的最小窗口宽度：两列各 164 + 间距 + 内边距 + 两侧边距。
///
/// 阈值压得比较低（360）是刻意的：35 项单列排下来有一千多像素，
/// 任何窗口都放不下。宁可每列窄一点、标签省略几个字，也不要让用户
/// 靠滚轮去猜菜单底下还有没有东西。
const TWO_COL_MIN_W: f32 = 360.;
/// 单个条目的高度。比 28 矮一点，两列时 17 行才装得进 650 高的窗口。
const ITEM_H: f32 = 26.;
/// 分隔条占的高度：1px 线 + 上下各 4px 留白。
const SEP_H: f32 = 9.;
/// 确认态说明文字那一行的高度（可能折成两行）。
const NOTE_H: f32 = 36.;
/// 面板内边距。
const PAD: f32 = 4.;
/// 菜单与窗口边缘的最小距离。
const MARGIN: f32 = 8.;
/// 粘贴到剪贴板的图片像素上限。
///
/// 4000×3000 是 12M 像素、36MB 的缓冲区，已经能感到卡顿；
/// 再大的图（全景、扫描件）走"复制文件"，不复制像素。
const MAX_CLIPBOARD_PIXELS: u64 = 30_000_000;
/// Windows 文件名里不允许出现的字符。
const ILLEGAL_NAME_CHARS: &str = "\\/:*?\"<>|";

/// 菜单处于哪一态。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum MenuKind {
    /// 常规操作列表。
    Actions,
    /// 删除确认。
    ConfirmDelete,
}

/// 菜单状态。
pub(crate) struct Menu {
    /// 面板左上角（窗口坐标），已经夹进窗口。
    pub at: (f32, f32),
    pub kind: MenuKind,
    /// 高度不够时的滚动位置。跨帧保留，否则每帧都被拉回顶部。
    pub scroll: ScrollHandle,
}

impl Menu {
    pub(crate) fn new(at: (f32, f32)) -> Self {
        Self {
            at,
            kind: MenuKind::Actions,
            scroll: ScrollHandle::new(),
        }
    }
}

/// 菜单条目对应的动作。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum MenuAction {
    /// 复制像素
    CopyImage,
    /// 复制文件名
    CopyFileName,
    /// 复制文件（CF_HDROP）
    CopyFile,
    /// 复制完整路径
    CopyPath,
    /// 另存为
    SaveAs,
    /// 复制到文件夹
    CopyToFolder,
    /// 重命名
    Rename,
    /// 删除到回收站（先进确认态）
    Delete,
    ConfirmDelete,
    CancelDelete,
    /// 在资源管理器中定位
    Reveal,
    /// 打开所在文件夹
    OpenFolder,
    /// 默认程序打开
    OpenWithDefault,
    /// 打开方式对话框
    OpenWithDialog,
    /// 打印
    Print,
    /// 文件属性
    Properties,
    /// 设为桌面壁纸
    SetWallpaper,
    Prev,
    Next,
    First,
    Last,
    ZoomIn,
    ZoomOut,
    FitWindow,
    Actual,
    FitWidth,
    /// 回到适应窗口并居中
    ResetView,
    Slideshow,
    Interval,
    Shuffle,
    /// 进出真全屏
    Fullscreen,
    /// 显示 / 隐藏缩略图条
    ToggleStrip,
    /// 显示 / 隐藏底栏里的地址段
    TogglePathbar,
    /// 手动翻页到头是否回卷
    WrapNav,
    Info,
    Help,
    Close,
}

/// 一行条目。
#[derive(Clone)]
enum Entry {
    /// 可点击的动作。
    Item {
        action: MenuAction,
        label: String,
        /// 右侧的快捷键提示。空串表示不显示。
        ///
        /// 是 `String` 而不是 `&'static str`：键位可以改，提示得跟着生效键位走，
        /// 否则用户把"下一张"改成 `J` 之后，菜单里还写着 `→`。
        hint: String,
        /// 当前档位打勾。
        checked: bool,
        /// 危险操作（删除）用危险色。
        danger: bool,
    },
    /// 分隔线。
    Separator,
    /// 不可点击的说明文字（确认态用）。
    Note(String),
}

/// 造一条可点条目。
fn item(action: MenuAction, label: impl Into<String>, hint: impl Into<String>) -> Entry {
    Entry::Item {
        action,
        label: label.into(),
        hint: hint.into(),
        checked: false,
        danger: false,
    }
}

impl Entry {
    /// 打勾版本。
    fn checked(self, on: bool) -> Self {
        match self {
            Entry::Item {
                action,
                label,
                hint,
                danger,
                ..
            } => Entry::Item {
                action,
                label,
                hint,
                checked: on,
                danger,
            },
            other => other,
        }
    }

    /// 危险色版本。
    fn danger(self) -> Self {
        match self {
            Entry::Item {
                action,
                label,
                hint,
                checked,
                ..
            } => Entry::Item {
                action,
                label,
                hint,
                checked,
                danger: true,
            },
            other => other,
        }
    }
}

/// 菜单定位：优先出现在光标右下，放不下就翻到左上，翻过去也放不下才夹进窗口。
///
/// 三步顺序不能变：先试原方向（最贴合点击位置），再翻转（保证整块可见），
/// 最后夹取（窗口比菜单还小时至少露出左上角）。
///
/// 最后一步以前是 `y.min(上限)`，而翻转分支里已经先 `max(MARGIN)` 把 y 抬到了 8：
/// 于是"翻上去会顶出窗口"时菜单直接跳到窗口顶端，离光标能有六百多像素，
/// 看上去就跟没弹出来一样（日志里 `光标=(214,397)` 而 `面板=(214,8)` 就是这一例）。
/// 现在翻转只在**真放得下**时才做，否则就地夹住，菜单永远贴着光标。
pub(crate) fn place(cursor: (f32, f32), menu: (f32, f32), window: (f32, f32)) -> (f32, f32) {
    (
        fit_axis(cursor.0, menu.0, window.0),
        fit_axis(cursor.1, menu.1, window.1),
    )
}

/// 单轴定位：正方向放得下就放，反向也放得下就翻，都放不下就夹在窗口内。
fn fit_axis(cursor: f32, size: f32, window: f32) -> f32 {
    // 窗口比菜单还小时上限会被压到下限，先保证 max >= min 再夹
    let max = (window - size - MARGIN).max(MARGIN);
    if cursor + size + MARGIN <= window {
        cursor
    } else if cursor - size - MARGIN >= MARGIN {
        cursor - size
    } else {
        cursor.max(MARGIN).min(max)
    }
}

/// 排几列。
///
/// 两列需要 `2×164 + 间距 + 内边距 + 两侧边距`，窗口窄了排不下，
/// 硬排会让右列被裁掉一半。
pub(crate) fn menu_columns(window_w: f32) -> usize {
    if window_w >= TWO_COL_MIN_W {
        2
    } else {
        1
    }
}

/// 单列实际宽度：两列时两列平分可用宽度，单列时随窗口收窄但不低于下限。
fn column_width(window_w: f32, columns: usize) -> f32 {
    let usable = window_w - MARGIN * 2. - PAD * 2. - COL_GAP * (columns as f32 - 1.);
    (usable / columns as f32).clamp(COL_W_MIN, COL_W)
}

/// 菜单宽度：列宽 × 列数 + 间距 + 内边距。
pub(crate) fn menu_width(window_w: f32) -> f32 {
    let columns = menu_columns(window_w);
    column_width(window_w, columns) * columns as f32 + COL_GAP * (columns as f32 - 1.) + PAD * 2.
}

/// 按当前上下文筛条目：没有文件删文件类动作，只有一张图删导航。
fn prune_menu_items(items: Vec<Entry>, has_file: bool, many: bool) -> Vec<Entry> {
    let mut items = items;
    // 没有文件时"复制/定位/打开/删除"全都无意义：留一条也不留，
    // 免得用户点了只得到一句"没有可复制的图片"
    if !has_file {
        items.retain(|entry| {
            !matches!(
                entry,
                Entry::Item {
                    action: MenuAction::CopyImage
                        | MenuAction::CopyFileName
                        | MenuAction::CopyFile
                        | MenuAction::CopyPath
                        | MenuAction::SaveAs
                        | MenuAction::CopyToFolder
                        | MenuAction::Rename
                        | MenuAction::Delete
                        | MenuAction::Reveal
                        | MenuAction::OpenFolder
                        | MenuAction::OpenWithDefault
                        | MenuAction::OpenWithDialog
                        | MenuAction::Print
                        | MenuAction::Properties
                        | MenuAction::SetWallpaper,
                    ..
                }
            )
        });
    }
    // 只有一张图时导航项无意义
    if !many {
        items.retain(|entry| {
            !matches!(
                entry,
                Entry::Item {
                    action: MenuAction::Prev
                        | MenuAction::Next
                        | MenuAction::First
                        | MenuAction::Last,
                    ..
                }
            )
        });
    }
    // 筛完条目会留下连续/首尾分隔线
    strip_duplicate_separators(items)
}

/// 去掉多余的分隔线：连续的合并，开头和末尾的都丢掉。
///
/// 条目被筛掉（例如没有文件时去掉"复制/删除"）后，原本用来分组的线
/// 会剩下两条挨着、或者停在开头，看上去像菜单顶部裂了一道缝。
fn strip_duplicate_separators(items: Vec<Entry>) -> Vec<Entry> {
    let mut out: Vec<Entry> = Vec::with_capacity(items.len());
    for entry in items {
        let separator = matches!(entry, Entry::Separator);
        // 开头是分隔线，或者上一条也是分隔线：跳过
        if separator && (out.is_empty() || matches!(out.last(), Some(Entry::Separator))) {
            continue;
        }
        out.push(entry);
    }
    while matches!(out.last(), Some(Entry::Separator)) {
        out.pop();
    }
    out
}

/// 按列切分条目。
///
/// 切完每列各自清一遍首尾的分隔线：分组线跟着条目走，
/// 被切到列首或列尾时留着就是一条悬空的横线。
fn split_columns(entries: &[Entry], columns: usize) -> Vec<Vec<Entry>> {
    if columns <= 1 {
        return vec![strip_duplicate_separators(entries.to_vec())];
    }
    let per = entries.len().div_ceil(columns);
    entries
        .chunks(per.max(1))
        .map(|chunk| strip_duplicate_separators(chunk.to_vec()))
        .collect()
}

/// 一列的高度。
fn column_height(entries: &[Entry]) -> f32 {
    let mut total = 0.;
    for entry in entries {
        total += match entry {
            Entry::Item { .. } => ITEM_H,
            Entry::Separator => SEP_H,
            Entry::Note(_) => NOTE_H,
        };
    }
    total
}

/// 按条目估算面板高度（用于定位时判断会不会出界）。
///
/// 多列时取最高的一列，再算上上下内边距。
/// 估的是"够不够翻转"，与真实渲染高度差几像素不影响结果：
/// 真正的兜底是渲染时的 `max_h` + 内部滚动。
fn menu_height(entries: &[Entry], columns: usize) -> f32 {
    split_columns(entries, columns)
        .iter()
        .map(|column| column_height(column))
        .fold(0.0_f32, f32::max)
        + PAD * 2.
}

impl Viewer {
    /// 在光标处打开菜单。
    ///
    /// 落点会写一行日志（光标、窗口尺寸、列数、面板位置与条目数）：
    /// "点了没反应"时，先要能分清是菜单根本没弹，还是弹了但点空在缝隙上。
    pub(crate) fn open_menu(
        &mut self,
        cursor: (f32, f32),
        window: &Window,
        cx: &mut Context<Self>,
    ) {
        let (win_w, win_h) = vlite_ui::window::client_size(window);
        // 先落一个"常规菜单"，再据它算条目表：菜单可能正处在删除确认态，
        // 拿确认态的条目去估高度会算错位置
        self.menu = Some(Menu::new((0., 0.)));
        // 每次打开都从"没有条目被悬停"开始，避免沿用上一次的过渡残留。
        self.hovered_menu_item = None;
        let entries = self.entries();
        let columns = menu_columns(win_w);
        let size = (menu_width(win_w), menu_height(&entries, columns));
        let at = place(cursor, size, (win_w, win_h));
        if let Some(menu) = self.menu.as_mut() {
            menu.at = at;
        }
        // 菜单的落点和条目数是"点了没反应"的第一手证据：
        // 点没命中条目时，至少能看到菜单到底有没有开、开在哪。
        vlite_core::log::info(format!(
            "菜单打开 光标=({:.0},{:.0}) 窗口=({:.0}x{:.0}) 列数={columns} 面板=({:.0},{:.0}) 尺寸=({:.0}x{:.0}) 条目={}",
            cursor.0,
            cursor.1,
            win_w,
            win_h,
            at.0,
            at.1,
            size.0,
            size.1,
            entries.len()
        ));
        cx.notify();
    }

    /// 关掉菜单（点击外部、Esc、执行完动作）。
    pub(crate) fn close_menu(&mut self, cx: &mut Context<Self>) {
        self.hovered_menu_item = None;
        if self.menu.take().is_some() {
            cx.notify();
        }
    }

    /// 菜单是否打开。Esc 的层级退出要用。
    pub(crate) fn menu_is_open(&self) -> bool {
        self.menu.is_some()
    }

    /// 当前状态对应的条目表。渲染与高度估算共用这一份。
    fn entries(&self) -> Vec<Entry> {
        let kind = self
            .menu
            .as_ref()
            .map(|menu| menu.kind)
            .unwrap_or(MenuKind::Actions);

        if kind == MenuKind::ConfirmDelete {
            return vec![
                Entry::Note(format!("删除「{}」到回收站？", self.current_title())),
                item(MenuAction::ConfirmDelete, "删除到回收站", "").danger(),
                item(MenuAction::CancelDelete, "取消", "Esc"),
            ];
        }

        let mut items = Vec::new();
        items.extend(self.entries_file());
        items.extend(self.entries_system());
        items.extend(self.entries_nav());
        items.extend(self.entries_zoom());
        items.extend(self.entries_playback());
        items.extend(self.entries_view());
        prune_menu_items(items, self.current().is_some(), self.files.len() > 1)
    }

    /// ── 文件 ──────────────────────────────────────────────
    fn entries_file(&self) -> Vec<Entry> {
        vec![
            item(
                MenuAction::CopyImage,
                "复制图片",
                self.keys.first_key("copy-image"),
            ),
            item(MenuAction::CopyFileName, "复制文件名", ""),
            item(MenuAction::CopyFile, "复制文件", ""),
            item(MenuAction::CopyPath, "复制路径", ""),
            Entry::Separator,
            item(MenuAction::SaveAs, "另存为…", ""),
            item(MenuAction::CopyToFolder, "复制到文件夹…", ""),
            item(MenuAction::Rename, "重命名…", ""),
            Entry::Separator,
            item(MenuAction::Delete, "删除到回收站", "").danger(),
            Entry::Separator,
        ]
    }

    /// ── 交给系统 ──────────────────────────────────────────
    fn entries_system(&self) -> Vec<Entry> {
        vec![
            item(MenuAction::Reveal, "在资源管理器中显示", ""),
            item(MenuAction::OpenFolder, "打开所在文件夹", ""),
            item(MenuAction::OpenWithDefault, "用默认程序打开", ""),
            item(MenuAction::OpenWithDialog, "用其他程序打开…", ""),
            Entry::Separator,
            item(MenuAction::Print, "打印…", ""),
            item(MenuAction::Properties, "文件属性", ""),
            item(MenuAction::SetWallpaper, "设为桌面壁纸", ""),
            Entry::Separator,
        ]
    }

    /// ── 导航 ──────────────────────────────────────────────
    fn entries_nav(&self) -> Vec<Entry> {
        vec![
            item(MenuAction::Prev, "上一张", self.keys.first_key("prev")),
            item(MenuAction::Next, "下一张", self.keys.first_key("next")),
            item(MenuAction::First, "第一张", self.keys.first_key("first")),
            item(MenuAction::Last, "最后一张", self.keys.first_key("last")),
            Entry::Separator,
        ]
    }

    /// ── 缩放 ──────────────────────────────────────────────
    fn entries_zoom(&self) -> Vec<Entry> {
        vec![
            item(MenuAction::ZoomIn, "放大", self.keys.first_key("zoom-in")),
            item(MenuAction::ZoomOut, "缩小", self.keys.first_key("zoom-out")),
            item(
                MenuAction::FitWindow,
                "适应窗口",
                self.keys.first_key("fit-window"),
            )
            .checked(self.view.zoom == Zoom::FitWindow),
            item(
                MenuAction::Actual,
                "原始大小",
                self.keys.first_key("actual-size"),
            )
            .checked(self.view.zoom == Zoom::Scale(1.0)),
            item(
                MenuAction::FitWidth,
                "适应宽度",
                self.keys.first_key("fit-width"),
            )
            .checked(self.view.zoom == Zoom::FitWidth),
            item(MenuAction::ResetView, "重置视图", ""),
            Entry::Separator,
        ]
    }

    /// ── 播放 ──────────────────────────────────────────────
    fn entries_playback(&self) -> Vec<Entry> {
        let playing = self.slideshow.is_playing();
        vec![
            item(
                MenuAction::Slideshow,
                if playing {
                    "停止幻灯片"
                } else {
                    "幻灯片播放"
                },
                self.keys.first_key("slideshow"),
            )
            .checked(playing),
            item(
                MenuAction::Interval,
                format!("播放间隔：{}", self.slideshow.interval_text()),
                "",
            ),
            item(MenuAction::Shuffle, "随机顺序", "").checked(self.slideshow.is_shuffle()),
            Entry::Separator,
        ]
    }

    /// ── 视图与帮助 ────────────────────────────────────────
    fn entries_view(&self) -> Vec<Entry> {
        vec![
            item(
                MenuAction::Fullscreen,
                "全屏",
                self.keys.first_key("fullscreen"),
            )
            .checked(self.fullscreen),
            // 两条可切换的界面带：打勾表示"现在显示着"，点一下即收起
            item(
                MenuAction::ToggleStrip,
                "缩略图条",
                self.keys.first_key("strip"),
            )
            .checked(self.strip_on),
            item(
                MenuAction::TogglePathbar,
                "地址",
                self.keys.first_key("pathbar"),
            )
            .checked(self.pathbar_on),
            item(MenuAction::WrapNav, "循环翻页", "").checked(self.wrap_nav),
            item(MenuAction::Info, "图片信息", self.keys.first_key("info")),
            item(MenuAction::Help, "快捷键", self.keys.first_key("help")),
            item(MenuAction::Close, "关闭窗口", self.keys.first_key("close")),
        ]
    }

    /// 渲染菜单浮层。未打开时什么都不画。
    pub(crate) fn render_menu(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let Some(menu) = self.menu.as_ref() else {
            // 关闭时用不占位的空节点：0×0 的绝对定位元素会被 R2 规则误判
            return div().hidden().into_any_element();
        };
        let (win_w, win_h) = vlite_ui::window::client_size(window);
        let entries = self.entries();
        let columns = menu_columns(win_w);
        let width = menu_width(win_w);
        let max_h = (win_h - 2. * MARGIN).max(120.);

        // 多列横向排列，交给统一滚动原语处理纵向溢出 + 常显滚动条。
        let content = self
            .menu_column_els(p, window, cx, &entries, columns)
            .into_iter()
            .fold(div().flex().gap_2(), |col_els, col| col_els.child(col));

        // absolute 定位 / occlude / 淡入都留在外层 carrier：滚动原语会加 relative，
        // 定位若在 frame 上会被覆盖。滚动结构与滚动条只在内层。
        let carrier = div()
            .id("viewer-menu-panel")
            .absolute()
            .occlude()
            .left(px(menu.at.0))
            .top(px(menu.at.1))
            .child(vlite_ui::scroll::scrollable_y(
                self.menu_panel(p, width, max_h),
                "viewer-menu",
                &menu.scroll,
                content,
            ));

        // "点外面关掉"必须靠一层透明遮罩：点击面板之外的区域时，
        // 面板根本不在事件路径里，挂在它自己身上的回调收不到。
        //
        // 遮罩与面板是**兄弟**而不是父子：面板若包在遮罩里，
        // 点条目会冒泡到遮罩，菜单当场就被关掉，动作也就没机会执行。
        div()
            .absolute()
            .size_full()
            .child(self.menu_overlay(cx))
            .child(vlite_ui::motion::fade_slide_in_stateful(
                "viewer-menu-anim",
                carrier,
                vlite_ui::motion::FAST,
            ))
            .into_any_element()
    }

    /// 按列渲染条目：每列内部再纵向排列，行号参与悬停 key。
    fn menu_column_els(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
        entries: &[Entry],
        columns: usize,
    ) -> Vec<Div> {
        let mut cols = Vec::new();
        for (col, chunk) in split_columns(entries, columns).into_iter().enumerate() {
            let mut column = div().flex_1().min_w(px(0.)).flex().flex_col();
            for (row, entry) in chunk.into_iter().enumerate() {
                column = match entry {
                    Entry::Separator => column.child(
                        div()
                            .flex_shrink_0()
                            .py_1()
                            .child(div().h(px(1.)).w_full().bg(p.border)),
                    ),
                    Entry::Note(text) => column.child(
                        div()
                            .flex_shrink_0()
                            .min_h(px(NOTE_H))
                            .px_2()
                            .py_1()
                            .text_xs()
                            .text_color(p.text_muted)
                            .child(text),
                    ),
                    Entry::Item {
                        action,
                        label,
                        hint,
                        checked,
                        danger,
                    } => column.child(self.menu_row(
                        p,
                        window,
                        cx,
                        action,
                        label,
                        hint,
                        checked,
                        danger,
                        col * 1024 + row,
                    )),
                };
            }
            cols.push(column);
        }
        cols
    }

    /// 菜单面板的视觉外框（不含定位、滚动与条目）。
    ///
    /// 面板必须"挡住"身后的遮罩。`occlude()` 把命中测试设成 BlockMouse，
    /// 到它为止；少了它，点条目时遮罩的 mouse_down 照样收到、菜单当场关掉，
    /// 条目的 on_click 永远等不到 mouse_up——表现就是"菜单弹得出来，点哪儿都没反应"。
    /// 定位与 occlude 由外层 carrier 负责，滚动结构与滚动条由 scrollable_y 负责；
    /// 这里只留边框、底色、圆角和内边距。多列内容用 flex 行由调用方在 content 上设置。
    fn menu_panel(&self, p: &Palette, width: f32, max_h: f32) -> Div {
        div()
            .w(px(width))
            .max_h(px(max_h))
            .bg(p.surface)
            .border_1()
            .border_color(p.border)
            .rounded(p.radius_card)
            .p_1()
    }

    /// 单个菜单条目行。悬停底色做插值过渡：38 个条目硬切会很"毛"。
    #[allow(clippy::too_many_arguments)]
    fn menu_row(
        &self,
        p: &Palette,
        window: &mut Window,
        cx: &mut Context<Self>,
        action: MenuAction,
        label: String,
        hint: String,
        checked: bool,
        danger: bool,
        key: usize,
    ) -> Stateful<Div> {
        let ink = if danger { p.danger } else { p.text };
        let click = cx.listener(move |this, _: &ClickEvent, window, cx| {
            this.on_menu_action(action, window, cx)
        });
        let bg = vlite_ui::motion::hover_bg(
            format!("menu-bg-{key}"),
            self.hovered_menu_item == Some(key),
            p.accent.alpha(0.0),
            p.accent,
            window,
            cx,
        );

        let mut row_el = div()
            .id(("viewer-menu-item", key))
            .flex_shrink_0()
            .h(px(ITEM_H))
            .px_2()
            .rounded(p.radius_control)
            .bg(bg)
            .flex()
            .items_center()
            .justify_between()
            .gap_2()
            .text_xs()
            .text_color(ink)
            .cursor_pointer()
            .on_hover(cx.listener(move |this, over: &bool, _, cx| {
                this.hovered_menu_item = if *over { Some(key) } else { None };
                cx.notify();
            }))
            .on_click(click)
            .child(div().min_w(px(0.)).truncate().child(label));

        if checked {
            // 勾选只做颜色区分，不用第二个主色块（R5 的"主次"）
            row_el = row_el.child(div().flex_shrink_0().text_color(p.primary).child("✓"));
        } else if !hint.is_empty() {
            row_el = row_el.child(div().flex_shrink_0().text_color(p.text_muted).child(hint));
        }
        row_el
    }

    /// 全屏透明遮罩：点面板外面（含右键）关掉菜单。
    fn menu_overlay(&self, cx: &mut Context<Self>) -> Stateful<Div> {
        div()
            .id("viewer-menu-overlay")
            .absolute()
            .size_full()
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|this, event: &MouseDownEvent, _, cx| {
                    // 这行是"菜单点了没反应"的分水岭：如果点击落在面板范围内、
                    // 却由遮罩关掉了菜单，说明遮挡没生效，条目来不及收到 mouse_up。
                    let (x, y) = (event.position.x.as_f32(), event.position.y.as_f32());
                    if let Some(menu) = this.menu.as_ref() {
                        vlite_core::log::info(format!(
                            "菜单遮罩关闭 光标=({x:.0},{y:.0}) 面板左上=({:.0},{:.0})",
                            menu.at.0, menu.at.1
                        ));
                    }
                    this.close_menu(cx)
                }),
            )
            // 右键也算"点外面"：遮罩盖住了画布，右键不会再走开菜单的逻辑，
            // 不接这一下的话右键就没反应了
            .on_mouse_down(
                MouseButton::Right,
                cx.listener(|this, _: &MouseDownEvent, _, cx| this.close_menu(cx)),
            )
    }

    /// 执行菜单动作。
    pub(crate) fn on_menu_action(
        &mut self,
        action: MenuAction,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        // 日志先行：菜单动作到底有没有进到分发，只能靠这一行区分
        // "点了没命中条目" 和 "命中了但系统调用失败"。
        vlite_core::log::info(format!(
            "菜单动作 {action:?} 当前文件={}",
            self.current()
                .map(|p| p.display().to_string())
                .unwrap_or_else(|| "无".to_string())
        ));
        if self.menu_action_file(action, cx)
            || self.menu_action_system(action, cx)
            || self.menu_action_nav(action, cx)
            || self.menu_action_zoom(action, cx)
            || self.menu_action_slideshow(action, cx)
            || self.menu_action_view(action, window, cx)
            || self.menu_action_close(action, window, cx)
        {
            return;
        }
        // MenuAction 是封闭枚举，走不到这里；真到了说明分发组漏了一条
        vlite_core::log::warn(format!("未分发的菜单动作 {action:?}"));
    }

    /// 文件类动作：复制 / 另存 / 重命名。
    fn menu_action_file(&mut self, action: MenuAction, cx: &mut Context<Self>) -> bool {
        match action {
            MenuAction::CopyImage => {
                self.close_menu(cx);
                self.copy_current_image(cx);
            }
            MenuAction::CopyFileName => {
                self.close_menu(cx);
                match self.current() {
                    Some(path) => {
                        let name = file_name(path);
                        let ok = vlite_platform::clipboard::set_text(&name);
                        self.notice =
                            Some(text_or(ok, &format!("已复制文件名：{name}"), COPY_BUSY));
                    }
                    None => self.notice = Some("没有可复制的文件名".to_string()),
                }
                cx.notify();
            }
            MenuAction::CopyFile => {
                self.close_menu(cx);
                match self.current().map(Path::to_path_buf) {
                    Some(path) => {
                        let ok = vlite_platform::clipboard::set_files(&[path]);
                        self.notice = Some(text_or(ok, "已复制文件", COPY_BUSY));
                    }
                    None => self.notice = Some("没有可复制的文件".to_string()),
                }
                cx.notify();
            }
            MenuAction::CopyPath => {
                self.close_menu(cx);
                // 与底栏地址段点击同一条路径：文案与成败判断只有一份
                self.copy_current_path(cx);
            }
            MenuAction::SaveAs => {
                self.close_menu(cx);
                self.save_as(cx);
            }
            MenuAction::CopyToFolder => {
                self.close_menu(cx);
                self.copy_to_folder(cx);
            }
            MenuAction::Rename => {
                self.close_menu(cx);
                self.rename_current(cx);
            }
            _ => return false,
        }
        true
    }

    /// 系统集成动作：定位 / 打开 / 打印 / 属性 / 壁纸。
    fn menu_action_system(&mut self, action: MenuAction, cx: &mut Context<Self>) -> bool {
        if !matches!(
            action,
            MenuAction::Reveal
                | MenuAction::OpenFolder
                | MenuAction::OpenWithDefault
                | MenuAction::OpenWithDialog
                | MenuAction::Print
                | MenuAction::Properties
                | MenuAction::SetWallpaper
        ) {
            return false;
        }
        self.close_menu(cx);
        match action {
            MenuAction::OpenFolder => self.notice = Some(self.open_folder_notice()),
            MenuAction::SetWallpaper => self.notice = Some(self.set_wallpaper_notice()),
            _ => {
                if let Some(text) = self.system_notice(action) {
                    self.notice = Some(text);
                }
            }
        }
        cx.notify();
        true
    }

    /// 定位 / 打开 / 打印 / 属性这类动作的提示；没有当前文件时返回 None（静默）。
    fn system_notice(&self, action: MenuAction) -> Option<String> {
        use vlite_platform::shell;
        let path = self.current()?;
        let text = match action {
            MenuAction::Reveal => text_or(
                shell::reveal(path),
                "已在资源管理器中定位",
                "无法打开资源管理器",
            ),
            MenuAction::OpenWithDefault => text_or(
                shell::open_with_default(path),
                "已用默认程序打开",
                "没有可用的默认程序",
            ),
            MenuAction::OpenWithDialog => text_or(
                shell::open_with_dialog(path),
                "已打开「打开方式」",
                "无法打开「打开方式」",
            ),
            MenuAction::Print => text_or(
                shell::print(path),
                "已发送到打印机",
                "打印失败（可能没有可用打印机）",
            ),
            MenuAction::Properties => text_or(
                shell::show_properties(path),
                "已打开文件属性",
                "无法打开文件属性",
            ),
            _ => return None,
        };
        Some(text)
    }

    /// 打开所在文件夹的提示；找不到父目录时给专门的文案。
    fn open_folder_notice(&self) -> String {
        match self
            .current()
            .and_then(|path| path.parent())
            .map(Path::to_path_buf)
        {
            Some(dir) => text_or(
                vlite_platform::shell::open_folder(&dir),
                "已打开所在文件夹",
                "无法打开文件夹",
            ),
            None => "找不到所在文件夹".to_string(),
        }
    }

    /// 设为壁纸的提示；没文件时给专门的文案。
    fn set_wallpaper_notice(&self) -> String {
        match self.current().map(Path::to_path_buf) {
            Some(path) => text_or(
                vlite_platform::shell::set_wallpaper(&path),
                "已设为桌面壁纸",
                "设置壁纸失败（格式可能不受支持）",
            ),
            None => "没有可设为壁纸的图片".to_string(),
        }
    }

    /// 导航动作：上一张 / 下一张 / 首张 / 末张。
    fn menu_action_nav(&mut self, action: MenuAction, cx: &mut Context<Self>) -> bool {
        match action {
            MenuAction::Prev => {
                self.close_menu(cx);
                self.scroll_accum = 0.;
                self.step(-1, cx);
            }
            MenuAction::Next => {
                self.close_menu(cx);
                self.scroll_accum = 0.;
                self.step(1, cx);
            }
            MenuAction::First => {
                self.close_menu(cx);
                self.scroll_accum = 0.;
                self.goto(0, cx);
            }
            MenuAction::Last => {
                self.close_menu(cx);
                let last = self.files.len().saturating_sub(1);
                self.scroll_accum = 0.;
                self.goto(last, cx);
            }
            _ => return false,
        }
        true
    }

    /// 缩放动作。
    fn menu_action_zoom(&mut self, action: MenuAction, cx: &mut Context<Self>) -> bool {
        match action {
            MenuAction::ZoomIn => self.zoom_from_menu(super::ZOOM_STEP, cx),
            MenuAction::ZoomOut => self.zoom_from_menu(super::ZOOM_STEP_DOWN, cx),
            MenuAction::FitWindow => self.set_zoom_from_menu(Zoom::FitWindow, cx),
            MenuAction::Actual => self.set_zoom_from_menu(Zoom::Scale(1.0), cx),
            MenuAction::FitWidth => self.set_zoom_from_menu(Zoom::FitWidth, cx),
            MenuAction::ResetView => {
                self.close_menu(cx);
                self.cancel_zoom_anim();
                self.view.reset();
                self.notice = None;
                cx.notify();
            }
            _ => return false,
        }
        true
    }

    /// 幻灯片动作。
    fn menu_action_slideshow(&mut self, action: MenuAction, cx: &mut Context<Self>) -> bool {
        match action {
            MenuAction::Slideshow => {
                self.close_menu(cx);
                self.toggle_slideshow(cx);
            }
            MenuAction::Interval => {
                self.close_menu(cx);
                self.cycle_slideshow_interval(cx);
            }
            MenuAction::Shuffle => {
                self.close_menu(cx);
                self.toggle_slideshow_shuffle(cx);
            }
            _ => return false,
        }
        true
    }

    /// 视图与帮助动作。
    fn menu_action_view(
        &mut self,
        action: MenuAction,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> bool {
        match action {
            MenuAction::Fullscreen => {
                self.close_menu(cx);
                self.toggle_fullscreen(window, cx);
            }
            MenuAction::ToggleStrip => {
                self.close_menu(cx);
                self.toggle_strip(window, cx);
            }
            MenuAction::TogglePathbar => {
                self.close_menu(cx);
                self.toggle_pathbar(window, cx);
            }
            MenuAction::WrapNav => {
                self.close_menu(cx);
                self.wrap_nav = !self.wrap_nav;
                self.notice = Some(
                    if self.wrap_nav {
                        "循环翻页：开（到头回到第一张）"
                    } else {
                        "循环翻页：关（到头停住）"
                    }
                    .to_string(),
                );
                // 与设置页共用同一个偏好：关了它就写进配置，
                // 只活在当前窗口的话，下一个窗口又变回循环。
                self.save_prefs();
                cx.notify();
            }
            MenuAction::Info => {
                self.close_menu(cx);
                self.toggle_detail(cx);
            }
            MenuAction::Help => {
                self.close_menu(cx);
                self.toggle_help(cx);
            }
            _ => return false,
        }
        true
    }

    /// 删除与关闭动作。
    fn menu_action_close(
        &mut self,
        action: MenuAction,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> bool {
        match action {
            MenuAction::Delete => {
                // 不直接删：把菜单切成确认态
                if let Some(menu) = self.menu.as_mut() {
                    menu.kind = MenuKind::ConfirmDelete;
                }
                cx.notify();
            }
            MenuAction::ConfirmDelete => {
                self.close_menu(cx);
                self.delete_current(cx);
            }
            MenuAction::CancelDelete => self.close_menu(cx),
            MenuAction::Close => {
                self.close_menu(cx);
                self.close_window(window);
            }
            _ => return false,
        }
        true
    }

    fn set_zoom_from_menu(&mut self, zoom: Zoom, cx: &mut Context<Self>) {
        self.close_menu(cx);
        // 终态先算出（中心锚点与直接跳一致），显示走过渡；
        // 工具栏档位点击 / 双击切档 / 菜单都汇到这一条路径。
        let mut probe = self.view;
        probe.set_zoom(zoom);
        self.begin_zoom_anim(
            probe,
            self.view.viewport_center(),
            vlite_ui::motion::BASE,
            true,
        );
        self.notice = None;
        cx.notify();
    }

    fn zoom_from_menu(&mut self, factor: f32, cx: &mut Context<Self>) {
        self.close_menu(cx);
        let cursor = self.view.viewport_center();
        self.zoom_by(factor, cursor, cx);
    }

    /// "另存为"：后台弹系统保存对话框，选好后再复制。
    ///
    /// 对话框本身是**模态阻塞**的，所以必须离开 UI 线程；但也**不能**用
    /// `background_executor().spawn`——那是有限线程池，几个并发的模态对话框
    /// 就能把它占满，之后连"复制图片"都排队不动（上一版"右键全部失效"的根因）。
    /// 统一走 [`Viewer::run_dialog`]：独立线程 + channel 回传。
    fn save_as(&mut self, cx: &mut Context<Self>) {
        if self.dialog_busy {
            return;
        }
        let Some(src) = self.current().map(Path::to_path_buf) else {
            self.notice = Some("没有可另存为的图片".to_string());
            cx.notify();
            return;
        };
        let dir = src.parent().map(Path::to_path_buf).unwrap_or_default();
        let name = file_name(&src);
        let filter = image_filter(&src);
        self.dialog_busy = true;
        self.notice = Some("正在选择保存位置…".to_string());
        cx.notify();

        self.run_dialog(
            cx,
            move || vlite_platform::dialog::save_image(&filter, &name, &dir),
            move |this, picked| match picked {
                Some(dst) => this.finish_copy_to(&src, &dst),
                // 取消不是错误，不要把"用户点了取消"写成提示
                None => this.notice = None,
            },
        );
    }

    /// "复制到文件夹"：后台选目录，再复制一份（重名自动加序号）。
    fn copy_to_folder(&mut self, cx: &mut Context<Self>) {
        if self.dialog_busy {
            return;
        }
        let Some(src) = self.current().map(Path::to_path_buf) else {
            self.notice = Some("没有可复制的图片".to_string());
            cx.notify();
            return;
        };
        let start = src.parent().map(Path::to_path_buf).unwrap_or_default();
        self.dialog_busy = true;
        self.notice = Some("正在选择目标文件夹…".to_string());
        cx.notify();

        self.run_dialog(
            cx,
            move || vlite_platform::dialog::pick_folder(&start),
            move |this, picked| match picked {
                Some(dir) => {
                    this.finish_copy_to(&src, &unique_path(&dir, &file_name(&src), |p| p.exists()))
                }
                None => this.notice = None,
            },
        );
    }

    /// 把文件复制到目标路径并给出提示。目标与原文件相同时拒绝。
    fn finish_copy_to(&mut self, src: &Path, dst: &Path) {
        if same_file(src, dst) {
            self.notice = Some("目标与原文件相同，没有复制".to_string());
            return;
        }
        self.notice = Some(match std::fs::copy(src, dst) {
            Ok(_) => format!("已复制到：{}", dst.display()),
            Err(e) => format!("复制失败：{e}"),
        });
    }

    /// "重命名"：后台弹输入框，确认后改名并更新文件列表。
    fn rename_current(&mut self, cx: &mut Context<Self>) {
        if self.dialog_busy {
            return;
        }
        let Some(src) = self.current().map(Path::to_path_buf) else {
            self.notice = Some("没有可重命名的图片".to_string());
            cx.notify();
            return;
        };
        let old = file_name(&src);
        self.dialog_busy = true;
        self.notice = Some("正在等待输入新文件名…".to_string());
        cx.notify();

        self.run_dialog(
            cx,
            move || vlite_platform::dialog::ask_text("重命名", "输入新的文件名（含扩展名）", &old),
            move |this, input| match input {
                Some(name) => this.apply_rename(&src, &name),
                None => this.notice = None,
            },
        );
    }

    /// 把一段模态对话框放到独立线程跑，结果回 UI 线程。
    ///
    /// 为什么不用 GPUI 的后台执行器：它是**有限线程池**，而对话框要阻塞到
    /// 用户点确定为止。连续几次这类动作就会把线程池占满，之后所有异步任务
    /// （复制图片、缩略图解码）一起排队——用户看到的是"整个菜单都废了"。
    ///
    /// 独立线程不参与任何池子，最多叠一个（`dialog_busy` 挡着），
    /// 即使某个对话框永久挂住，也不会影响查看器其余功能。
    fn run_dialog<T, F, A>(&mut self, cx: &mut Context<Self>, work: F, apply: A)
    where
        T: Send + 'static,
        F: FnOnce() -> Option<T> + Send + 'static,
        A: FnOnce(&mut Self, Option<T>) + 'static,
    {
        let (tx, rx) = smol::channel::bounded(1);
        std::thread::spawn(move || {
            // 对话框线程只做一件事：跑完把结果丢回 channel。
            let _ = tx.send_blocking(work());
        });
        cx.spawn(async move |entity, cx| {
            let picked = rx.recv().await.ok().flatten();
            let _ = entity.update(cx, |this, cx| {
                // 无论成功、取消还是线程崩了，闸门都要打开，
                // 否则一次失败就把"另存为"永久锁死。
                this.dialog_busy = false;
                apply(this, picked);
                cx.notify();
            });
        })
        .detach();
    }

    /// 校验并执行改名。
    fn apply_rename(&mut self, src: &Path, name: &str) {
        if let Err(reason) = validate_file_name(name) {
            self.notice = Some(reason);
            return;
        }
        let Some(dir) = src.parent() else {
            self.notice = Some("找不到所在文件夹".to_string());
            return;
        };
        let dst = dir.join(name);
        if same_file(src, &dst) {
            self.notice = None;
            return;
        }
        if dst.exists() {
            self.notice = Some(format!("已存在同名文件：{name}"));
            return;
        }
        if let Err(e) = std::fs::rename(src, &dst) {
            self.notice = Some(format!("重命名失败：{e}"));
            return;
        }
        // 列表里的路径要跟着换，否则下一次翻页会去读旧名字
        if let Some(slot) = self.files.get_mut(self.index) {
            *slot = dst;
        }
        self.notice = Some(format!("已重命名为：{name}"));
        self.validate_current();
    }

    /// 复制当前图片的**像素**到剪贴板（解码 + 编码在后台线程）。
    ///
    /// 菜单项与 `Ctrl+C` 共用：两个入口必须是同一条路径，
    /// 否则很容易出现"菜单能复制、快捷键不能"的诡异差异。
    pub(crate) fn copy_current_image(&mut self, cx: &mut Context<Self>) {
        let Some(path) = self.current().map(Path::to_path_buf) else {
            self.notice = Some("没有可复制的图片".to_string());
            cx.notify();
            return;
        };
        self.notice = Some("正在复制图片…".to_string());
        cx.notify();

        cx.spawn(async move |entity, cx| {
            let result = cx
                .background_executor()
                .spawn({
                    let path = path.clone();
                    async move { encode_for_clipboard(&path) }
                })
                .await;
            let _ = entity.update(cx, |this, cx| {
                this.notice = Some(match result {
                    Ok(()) => "已复制图片到剪贴板".to_string(),
                    Err(reason) => reason,
                });
                cx.notify();
            });
        })
        .detach();
    }

    /// 删除当前图片到回收站（已由确认态批准）。
    fn delete_current(&mut self, cx: &mut Context<Self>) {
        let Some(path) = self.current().map(Path::to_path_buf) else {
            self.notice = Some("没有可删除的图片".to_string());
            cx.notify();
            return;
        };
        let name = file_name(&path);

        if !vlite_platform::shell::delete_to_recycle_bin(&path) {
            self.notice = Some(format!("删除失败：{name}（文件可能正在被占用）"));
            cx.notify();
            return;
        }

        self.files.remove(self.index);
        // 删的是最后一张时索引越界，退到新的最后一张
        if self.index >= self.files.len() {
            self.index = self.files.len().saturating_sub(1);
        }
        self.notice = Some(format!("已删除到回收站：{name}"));
        self.validate_current();
        self.cancel_zoom_anim();
        self.view.reset();
        self.prune_thumbs();
        cx.notify();
    }
}

/// 剪贴板被占用的统一文案。
const COPY_BUSY: &str = "剪贴板被占用，复制失败";

/// 按成败挑一句提示。
fn text_or(ok: bool, success: &str, failure: &str) -> String {
    if ok {
        success.to_string()
    } else {
        failure.to_string()
    }
}

/// 校验用户输入的文件名。
///
/// 只做 Windows 层面的硬规则；"能不能放得下"交给文件系统。
/// 允许改扩展名——有人就是想把 `.jpeg` 改成 `.jpg`，拦着反而碍事。
fn validate_file_name(name: &str) -> Result<(), String> {
    let trimmed = name.trim();
    if trimmed.is_empty() {
        return Err("文件名不能为空".to_string());
    }
    if trimmed == "." || trimmed == ".." {
        return Err("文件名不能是 . 或 ..".to_string());
    }
    if let Some(ch) = trimmed.chars().find(|c| ILLEGAL_NAME_CHARS.contains(*c)) {
        return Err(format!("文件名不能包含 {ch}（\\ / : * ? \" < > |）"));
    }
    if trimmed.chars().any(|c| c.is_control()) {
        return Err("文件名不能包含控制字符".to_string());
    }
    Ok(())
}

/// 目标目录里找一个不重名的路径：`a.png` → `a (1).png` → `a (2).png`。
///
/// 用"文件名 + 空格 + 括号序号"而不是时间戳：用户在资源管理器里
/// 一眼能看出哪张是复制出来的，也能自己排顺序。
fn unique_path(dir: &Path, name: &str, taken: impl Fn(&Path) -> bool) -> PathBuf {
    let first = dir.join(name);
    if !taken(&first) {
        return first;
    }
    let (stem, ext) = split_name(name);
    for n in 1..1000 {
        let candidate = dir.join(format!("{stem} ({n}){ext}"));
        if !taken(&candidate) {
            return candidate;
        }
    }
    // 一千个同名副本还没找到空位：加个时间戳兜底，绝不覆盖已有文件
    let stamp = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    dir.join(format!("{stem}-{stamp}{ext}"))
}

/// 拆出主名与扩展名（含点）。`a.tar.gz` → (`a.tar`, `.gz`)。
fn split_name(name: &str) -> (&str, &str) {
    match name.rfind('.') {
        Some(index) if index > 0 => (&name[..index], &name[index..]),
        _ => (name, ""),
    }
}

/// 两个路径是否指向同一个文件。比较不了（文件不存在）时按字符串比。
fn same_file(a: &Path, b: &Path) -> bool {
    match (std::fs::canonicalize(a), std::fs::canonicalize(b)) {
        (Ok(a), Ok(b)) => a == b,
        _ => a == b,
    }
}

/// 保存对话框的扩展名过滤器。跟着源文件的格式走，避免默认存成另一种格式。
fn image_filter(path: &Path) -> String {
    let ext = path
        .extension()
        .and_then(|e| e.to_str())
        .unwrap_or_default()
        .to_ascii_lowercase();
    let label = match ext.as_str() {
        "jpg" | "jpeg" => "JPEG 图片|*.jpg;*.jpeg",
        "png" => "PNG 图片|*.png",
        "gif" => "GIF 图片|*.gif",
        "bmp" => "BMP 图片|*.bmp",
        "webp" => "WebP 图片|*.webp",
        "tif" | "tiff" => "TIFF 图片|*.tif;*.tiff",
        _ => "图片文件|*.png;*.jpg;*.jpeg;*.gif;*.bmp;*.webp",
    };
    format!("{label}|所有文件|*.*")
}

/// 把一张图片编码成剪贴板要的两份数据（RGB 像素 + PNG），并写入剪贴板。
///
/// 在后台线程跑：解码一张 4000×3000 的 JPEG 要几百毫秒，
/// 放在 UI 线程会明显卡一下。
fn encode_for_clipboard(path: &Path) -> Result<(), String> {
    let bytes = std::fs::read(path).map_err(|e| format!("读取图片失败：{e}"))?;
    let image = image::load_from_memory(&bytes).map_err(|_| "无法解码这张图片".to_string())?;
    // 同缩略图：`image` 不解 EXIF 方向，不校正粘出去的照片会躺倒
    let image = super::orient::oriented(image, crate::image::exif_orientation(path));

    let (width, height) = (image.width(), image.height());
    if u64::from(width) * u64::from(height) > MAX_CLIPBOARD_PIXELS {
        return Err("图片过大，请改用「复制文件」".to_string());
    }

    let rgb = image.to_rgb8();
    // PNG 带 alpha，支持透明的软件会优先取它
    let mut png = std::io::Cursor::new(Vec::new());
    let png = match image.write_to(&mut png, image::ImageFormat::Png) {
        Ok(()) => Some(png.into_inner()),
        Err(_) => None,
    };

    if vlite_platform::clipboard::set_image(width, height, rgb.as_raw(), png.as_deref()) {
        Ok(())
    } else {
        Err(COPY_BUSY.to_string())
    }
}

#[cfg(test)]
mod tests {
    use core::prelude::v1::test;

    use super::{
        item, menu_columns, menu_height, menu_width, place, split_columns,
        strip_duplicate_separators, unique_path, validate_file_name, Entry, MenuAction,
    };

    fn entry() -> Entry {
        item(MenuAction::CopyPath, "复制路径", "")
    }

    /// 窗口中间：菜单就出现在光标处（右下展开）。
    #[test]
    fn menu_opens_down_right_when_there_is_room() {
        let at = place((200., 150.), (240., 300.), (1000., 800.));
        assert_eq!(at, (200., 150.));
    }

    /// 靠近右边缘：向左翻转，而不是被窗口裁掉右半边。
    #[test]
    fn menu_flips_left_at_right_edge() {
        let at = place((950., 100.), (240., 300.), (1000., 800.));
        assert_eq!(at.0, 950. - 240.);
        assert_eq!(at.1, 100.);
    }

    /// 靠近下边缘：向上翻转。
    #[test]
    fn menu_flips_up_at_bottom_edge() {
        let at = place((100., 780.), (240., 300.), (1000., 800.));
        assert_eq!(at.0, 100.);
        assert_eq!(at.1, 780. - 300.);
    }

    /// 窗口比菜单还小：至少留出边距，不能算出负坐标。
    #[test]
    fn menu_stays_inside_tiny_window() {
        let at = place((10., 10.), (240., 300.), (200., 180.));
        assert!(at.0 >= 8. && at.1 >= 8.);
    }

    /// 宽度随窗口收窄；够宽时两列平分，窄到放不下才降为单列。
    #[test]
    fn menu_width_follows_window() {
        assert_eq!(menu_columns(1400.), 2);
        assert_eq!(menu_width(1400.), 496.);
        // 460 宽：仍然两列，每列平分（约 214），总宽不超过窗口
        assert_eq!(menu_columns(460.), 2);
        let narrow = menu_width(460.);
        assert!(narrow <= 460. - 16. + 0.1, "菜单比窗口还宽：{narrow}");
        assert!(narrow > 400., "两列被挤得太窄：{narrow}");
        // 200 宽只够一列：减去左右边距
        assert_eq!(menu_columns(200.), 1);
        assert_eq!(menu_width(200.), 184.);
        // 窄到极限也不低于下限
        assert_eq!(menu_width(100.), 172.);
    }

    /// 两列必须把条目分完，一列则原样保留（只清分隔线）。
    #[test]
    fn columns_cover_all_entries() {
        let entries: Vec<Entry> = (0..9).map(|_| entry()).collect();
        let one = split_columns(&entries, 1);
        assert_eq!(one.len(), 1);
        assert_eq!(one[0].len(), 9);
        let two = split_columns(&entries, 2);
        assert_eq!(two.len(), 2);
        assert_eq!(two[0].len() + two[1].len(), 9);
        assert_eq!(two[0].len(), 5);
    }

    /// 分隔线不能停在列首或列尾：切分后各列都要清干净。
    #[test]
    fn column_boundary_separators_are_removed() {
        let mut entries = Vec::new();
        for i in 0..8 {
            entries.push(entry());
            if i % 2 == 1 {
                entries.push(Entry::Separator);
            }
        }
        // 第 4 条之后是分隔线，正好落在第二列开头
        let two = split_columns(&entries, 2);
        for column in &two {
            assert!(
                !matches!(column.first(), Some(Entry::Separator)),
                "列首出现分隔线"
            );
            assert!(
                !matches!(column.last(), Some(Entry::Separator)),
                "列尾出现分隔线"
            );
        }
    }

    /// 高度估算：两列时取最高的那一列，不能把两列高度相加。
    #[test]
    fn menu_height_uses_tallest_column() {
        let entries: Vec<Entry> = (0..10).map(|_| entry()).collect();
        let one = menu_height(&entries, 1);
        let two = menu_height(&entries, 2);
        assert!(one > 10. * 26. - 0.1);
        assert!((two - (5. * 26. + 8.)).abs() < 0.1, "两列高度不对：{two}");
    }

    /// 文件名校验：空、路径分隔符、通配符、点目录都要拒绝。
    #[test]
    fn file_name_validation_rejects_illegal_input() {
        assert!(validate_file_name("photo.png").is_ok());
        assert!(validate_file_name("  照片 01.jpg ").is_ok());
        assert!(validate_file_name("").is_err());
        assert!(validate_file_name("   ").is_err());
        assert!(validate_file_name(".").is_err());
        assert!(validate_file_name("..").is_err());
        for bad in ["a/b.png", "a\\b.png", "a:b.png", "a*.png", "a?.png"] {
            assert!(validate_file_name(bad).is_err(), "{bad} 不该通过");
        }
    }

    /// 重名时依次加序号，永不覆盖已有文件；扩展名要留在最后。
    #[test]
    fn unique_path_appends_number_before_extension() {
        let dir = std::path::Path::new("C:\\pics");
        let free = unique_path(dir, "a.png", |_| false);
        assert_eq!(free, dir.join("a.png"));

        // 只把 a.png 当作已存在
        let taken = unique_path(dir, "a.png", |p| p.ends_with("a.png"));
        assert_eq!(taken, dir.join("a (1).png"));

        // a.png 与 a (1).png 都被占
        let taken = unique_path(dir, "a.png", |p| {
            p.ends_with("a.png") || p.ends_with("a (1).png")
        });
        assert_eq!(taken, dir.join("a (2).png"));
    }

    /// 没有扩展名时不该生成 "a.txt (1)" 这种怪名字。
    #[test]
    fn unique_path_handles_missing_extension() {
        let dir = std::path::Path::new("C:\\pics");
        assert_eq!(
            unique_path(dir, "README", |p| p.ends_with("README")),
            dir.join("README (1)")
        );
    }

    /// 连续分隔线合并，开头与末尾的分隔线丢掉。
    #[test]
    fn duplicate_separators_are_collapsed() {
        let items = vec![
            Entry::Separator,
            entry(),
            Entry::Separator,
            Entry::Separator,
            entry(),
            Entry::Separator,
        ];
        let out = strip_duplicate_separators(items);
        assert_eq!(out.len(), 3);
        assert!(matches!(out[0], Entry::Item { .. }), "开头不该是分隔线");
        assert!(matches!(out[1], Entry::Separator));
        assert!(matches!(out[2], Entry::Item { .. }));
    }

    /// 空文件列表时菜单不含"复制 / 删除"这类无意义项。
    ///
    /// 用临时目录造一个空列表：路径本身不是图片，`files` 会退化成单元素，
    /// 所以这里换成"不存在的文件"来触发空列表分支。
    #[test]
    fn entries_hide_file_actions_without_current_file() {
        use crate::viewer::Viewer;
        let missing = std::env::temp_dir().join("vlite-menu-no-file.png");
        let mut viewer = Viewer::new(missing, true);
        viewer.files.clear();
        viewer.index = 0;

        let entries = viewer.entries();
        let has_copy = entries.iter().any(|entry| {
            matches!(
                entry,
                Entry::Item {
                    action: MenuAction::CopyImage,
                    ..
                }
            )
        });
        assert!(!has_copy, "没有文件时不该出现复制项");
        // 缩放与关闭仍然可用
        let has_close = entries.iter().any(|entry| {
            matches!(
                entry,
                Entry::Item {
                    action: MenuAction::Close,
                    ..
                }
            )
        });
        assert!(has_close);
    }

    /// 菜单必须覆盖全部能力：少一项就是用户找不到的功能。
    ///
    /// 这条断言故意写得"罗嗦"：新增能力时忘了加进菜单，
    /// 用户不会报错，只会以为程序没有这个功能。
    #[test]
    fn menu_covers_all_expected_actions() {
        use crate::viewer::Viewer;
        let dir = std::env::temp_dir().join("vlite-menu-coverage");
        let _ = std::fs::remove_dir_all(&dir);
        let _ = std::fs::create_dir_all(&dir);
        for i in 0..3 {
            let _ = std::fs::write(dir.join(format!("img{i}.png")), b"x");
        }
        let viewer = Viewer::new(dir.join("img1.png"), true);
        let entries = viewer.entries();
        let has = |action: MenuAction| {
            entries.iter().any(|entry| {
                matches!(
                    entry,
                    Entry::Item {
                        action: a,
                        ..
                    } if *a == action
                )
            })
        };
        for action in [
            MenuAction::CopyImage,
            MenuAction::CopyFileName,
            MenuAction::CopyFile,
            MenuAction::CopyPath,
            MenuAction::SaveAs,
            MenuAction::CopyToFolder,
            MenuAction::Rename,
            MenuAction::Delete,
            MenuAction::Reveal,
            MenuAction::OpenFolder,
            MenuAction::OpenWithDefault,
            MenuAction::OpenWithDialog,
            MenuAction::Print,
            MenuAction::Properties,
            MenuAction::SetWallpaper,
            MenuAction::Prev,
            MenuAction::Next,
            MenuAction::First,
            MenuAction::Last,
            MenuAction::ZoomIn,
            MenuAction::ZoomOut,
            MenuAction::FitWindow,
            MenuAction::Actual,
            MenuAction::FitWidth,
            MenuAction::ResetView,
            MenuAction::Slideshow,
            MenuAction::Interval,
            MenuAction::Shuffle,
            MenuAction::Fullscreen,
            MenuAction::ToggleStrip,
            MenuAction::TogglePathbar,
            MenuAction::WrapNav,
            MenuAction::Info,
            MenuAction::Help,
            MenuAction::Close,
        ] {
            assert!(has(action), "菜单缺少 {action:?}");
        }
        let _ = std::fs::remove_dir_all(&dir);
    }
}
