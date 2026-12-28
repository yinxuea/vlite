//! 动效：时长、缓动与过渡原语
//!
//! GPUI 没有 CSS transition，动效只有两条路：
//!
//! 1. **一次性入场** → `with_animation`：从 0 跑到 1，跑完就停。
//! 2. **状态间平滑** → `transition`：给出目标值，它从当前值插值过去，
//!    中途改目标会从当前位置反向，不会跳回起点。
//!
//! 两档都自动尊重系统"减少动态效果"（`App::reduce_motion`），无需另外处理。
//!
//! 规则见 `docs/DESIGN.md` 第 11 节：时长只取本文件的常量，不要就地写
//! `Duration::from_millis`——由 `audit.py` 的 R10 检查。

use std::time::Duration;

use gpui_kit::base::motion::{transition, Transition, TransitionId};
use gpui_kit::prelude::*;
use gpui_kit::{px, Animation, AnimationExt as _, App, Div, ElementId, Hsla, Window};

/// 缓动函数从这里统一导出，页面代码不用直接依赖 `gpui_base`。
pub use gpui_kit::base::animation::ease_out_cubic;

/// 交互反馈：hover、按下、状态条出现。
pub const FAST: Duration = Duration::from_millis(120);

/// 内容入场：页面切换、区块出现。
pub const BASE: Duration = Duration::from_millis(150);

/// 大块位移（如抽屉、弹层）。
pub const SLOW: Duration = Duration::from_millis(200);

/// 位移距离，单位 px。动效的位移只允许这个量级——再大就像"飞入"，不稳重。
pub const SLIDE: f32 = 4.;

/// 淡入。
pub fn fade_in(id: impl Into<ElementId>, element: Div, duration: Duration) -> impl IntoElement {
    element.with_animation(
        id,
        Animation::new(duration).with_easing(ease_out_cubic),
        |el, delta| el.opacity(delta),
    )
}

/// 淡入 + 少量下移就位。用于"突然出现"的区块（确认条、提示条）。
pub fn fade_slide_in(
    id: impl Into<ElementId>,
    element: Div,
    duration: Duration,
) -> impl IntoElement {
    element.with_animation(
        id,
        Animation::new(duration).with_easing(ease_out_cubic),
        |el, delta| el.opacity(delta).mt(px(SLIDE * (1. - delta))),
    )
}

/// 给带 `.id()` 的浮层面板做淡入 + 轻移入场。
///
/// 面板为了挂 `overflow_y_scroll` / `track_scroll` 必须先 `.id()`，
/// 类型变成 `Stateful<Div>`，用不了 [`fade_slide_in`]（它只接 `Div`）。
pub fn fade_slide_in_stateful(
    id: impl Into<ElementId>,
    element: gpui_kit::Stateful<Div>,
    duration: Duration,
) -> impl IntoElement {
    element.with_animation(
        id,
        Animation::new(duration).with_easing(ease_out_cubic),
        |el, delta| el.opacity(delta).mt(px(SLIDE * (1. - delta))),
    )
}

/// 底部浮层的入场：淡入 + 从下方轻移就位。
///
/// 与 [`fade_slide_in`] 只差位移方向：那个用 `mt`（顶部锚定，往下移入位），
/// 这个用 `mb`——面板用 `bottom()` 钉在底栏上方时，`mt` 完全不影响位置，
/// 只有 `mb` 能让它从下方"上拉"上来。
pub fn fade_slide_up(
    id: impl Into<ElementId>,
    element: gpui_kit::Stateful<Div>,
    duration: Duration,
) -> impl IntoElement {
    element.with_animation(
        id,
        Animation::new(duration).with_easing(ease_out_cubic),
        |el, delta| el.opacity(delta).mb(px(SLIDE * (1. - delta))),
    )
}

/// 悬停底色过渡。
///
/// `transition` 按 id 记住上一帧的值，所以鼠标进出时会从当前颜色平滑过渡，
/// 快速来回移动也不会跳变。
pub fn hover_bg(
    id: impl Into<TransitionId>,
    hovered: bool,
    base: Hsla,
    hot: Hsla,
    window: &mut Window,
    cx: &mut App,
) -> Hsla {
    transition(
        id,
        if hovered { hot } else { base },
        Transition::new(FAST),
        window,
        cx,
    )
}
