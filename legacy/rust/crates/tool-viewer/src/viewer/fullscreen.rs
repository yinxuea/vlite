//! 真全屏：窗口铺满整屏，标题栏 / 缩略图条 / 底栏一并隐藏。
//!
//! 与旧的「沉浸模式」不同，这里调用窗口后端的 `toggle_fullscreen()`，
//! 由系统真正把窗口铺满显示器（多屏时跟随当前屏），而不是在普通窗口里
//! 藏几条界面带。全屏时画面能占满整块屏幕，看大图更有用。
//!
//! 界面带的隐藏复用 [`crate::viewer::layout`] 的短路：全屏也当作
//! "所有带都不占位置"，于是标题栏、缩略图条、底栏都不画，画布从客户区
//! 顶端开始、占满整个屏幕。
//!
//! `fullscreen` 字段只是镜像，平台状态（`window.is_fullscreen()`）才是权威：
//! 系统级 Esc、任务栏切换都可能直接改平台状态，每帧同步一次才不会失配。
//! 状态不持久化：重启后仍是普通窗口。

use gpui_kit::prelude::*;
use gpui_kit::*;

use super::canvas;
use super::Viewer;

impl Viewer {
    /// 当前是否真全屏。返回的是字段镜像，权威值在平台侧。
    pub(crate) fn is_fullscreen(&self) -> bool {
        self.fullscreen
    }

    /// 每帧从平台同步真实全屏状态。
    ///
    /// 平台状态是权威：全屏的 Enter/Esc 常由系统直接处理（尤其多屏 Alt+Enter），
    /// 窗口尺寸随之改变，画面必须按新客户区重算。只有字段翻转那一帧才 reflow。
    pub(crate) fn sync_fullscreen(&mut self, window: &mut Window) {
        let fullscreen = window.is_fullscreen();
        if fullscreen == self.fullscreen {
            return;
        }
        self.fullscreen = fullscreen;
        // 全屏切换会连同界面带一起增删，拖动起点记的旧画布坐标失效。
        self.drag = None;
        self.reflow(window);
    }

    /// 进出全屏。
    ///
    /// 只发平台的 toggle，不在这里翻字段——平台状态可能延迟一帧生效，
    /// 字段由下一帧 [`Self::sync_fullscreen`] 对齐，避免"字段说全屏、
    /// 窗口其实还是普通态"的错位。
    pub(crate) fn toggle_fullscreen(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        window.toggle_fullscreen();
        // 有些平台 toggle 不发显式 resize 事件，主动请求重绘把同步和 reflow 跑起来。
        cx.notify();
    }

    /// 退出全屏（Esc 用）。本来就不在全屏时什么都不做。
    ///
    /// 与 [`Self::toggle_fullscreen`] 分开，是因为 Esc 的语义是"退一步"，
    /// 不是"切一下"——普通模式下按 Esc 不该反而进全屏。
    pub(crate) fn exit_fullscreen(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.fullscreen {
            self.toggle_fullscreen(window, cx);
        }
    }

    /// 按当前布局重算画布尺寸、倍率与平移边界。
    ///
    /// 为什么不等 `render` 那一帧再算：切全屏的同一时刻可能还排着输入事件
    /// （鼠标移动、滚轮），它们要拿 `view.viewport` 去算锚点和夹取，
    /// 用旧尺寸就会错位。这里先算一遍，下一帧 `render` 会再算一次（结果一致）。
    ///
    /// `pub(crate)`：切换缩略图条 / 地址段（`strip.rs` / `pathbar.rs`）也改布局，
    /// 同样必须立刻重算，不能等下一帧。
    pub(crate) fn reflow(&mut self, window: &mut Window) {
        let viewport = canvas::viewport(
            self.fullscreen,
            vlite_ui::window::client_size(window),
            self.strip_on,
            self.strip_height,
        );
        // 倍率依赖屏幕缩放比例，先同步再算
        self.view.scale_factor = window.scale_factor();
        // 顺序：先按新画布守住中心，再按档位重算倍率，最后夹取。
        // 反过来先 resolve 的话，锚点换算用的是新倍率，画面会漂。
        self.view.resize(viewport);
        self.view.resolve(self.dims, viewport);
        self.view.clamp();
    }
}
