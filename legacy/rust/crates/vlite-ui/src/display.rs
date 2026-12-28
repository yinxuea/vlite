//! 显示器适配：把"一块显示器的逻辑矩形"翻译成 GPUI 的 `DisplayId`。
//!
//! ## 为什么这一层在 vlite-ui，而不是 vlite-platform
//!
//! `DisplayId` 是 gpui 的类型，而 `vlite-platform` **不能依赖 gpui**（平台层只做 Win32）。
//! 但开窗时必须把它填进 `WindowOptions::display_id`，否则 gpui 一律按**主屏**建窗：
//! 它拿我们给的逻辑 bounds 算中心点、按主屏的缩放比例换算成物理点，
//! 发现不在主屏上就整块丢弃、改用主屏默认位置（`check_given_bounds`）。
//! 于是"算在哪块屏"是平台层的事，"告诉 gpui 是哪块屏"只能在这一层做。
//!
//! 宿主（`src/main.rs`）与工具（`tool-viewer/src/descriptor.rs`）都调这里。
//! 抄两份的下场是改一处忘另一处——主窗口对了、查看器还在主屏，
//! 而症状看起来和"根本没修"一模一样。

use gpui_kit::*;

/// 矩形比对的容差（逻辑像素）。
///
/// 两边问的是同一套系统枚举，缩放比例的算法也一致
/// （都是 `GetDpiForMonitor(MDT_EFFECTIVE_DPI) / 96`），差别只可能来自取整。
const TOLERANCE: f32 = 2.;

/// GPUI 那边与这块显示器对应的 `DisplayId`。
///
/// `logical` 是**整块屏幕**的逻辑矩形，来自
/// `vlite_platform::window::Monitor::bounds_logical`。
///
/// 匹配不上时返回 `None`：调用方保持 gpui 的默认行为（主屏），
/// 不会因为找不到就开不出窗口。宁可位置不理想，也不能开不出来。
pub fn display_for(app: &App, logical: (f32, f32, f32, f32)) -> Option<DisplayId> {
    let displays = app.displays();
    let rects: Vec<(f32, f32, f32, f32)> = displays
        .iter()
        .map(|d| {
            let b = d.bounds();
            (
                b.origin.x.as_f32(),
                b.origin.y.as_f32(),
                b.size.width.as_f32(),
                b.size.height.as_f32(),
            )
        })
        .collect();
    pick(&rects, logical).and_then(|i| displays.get(i).map(|d| d.id()))
}

/// 在 `rects` 里挑出与 `logical` 对应的那块，返回下标。
///
/// 两级匹配，顺序不能反：
/// 1. **矩形近似相等**——正常路径，两块屏的矩形都是同一套枚举算出来的；
/// 2. **中心点落在哪块屏**——兜底。取整口径万一不同（尺寸差了几像素），
///    矩形比对会落空，但中心点一定在某块屏里。
///
/// 抽成纯函数是为了能单测：`App` 造不出来，但"给一组矩形、挑哪块"是算术题。
fn pick(rects: &[(f32, f32, f32, f32)], logical: (f32, f32, f32, f32)) -> Option<usize> {
    let near = |a: f32, b: f32| (a - b).abs() < TOLERANCE;
    let exact = rects.iter().position(|r| {
        near(r.0, logical.0) && near(r.1, logical.1) && near(r.2, logical.2) && near(r.3, logical.3)
    });
    exact.or_else(|| {
        let (cx, cy) = (logical.0 + logical.2 / 2., logical.1 + logical.3 / 2.);
        rects
            .iter()
            .position(|r| cx >= r.0 && cx < r.0 + r.2 && cy >= r.1 && cy < r.1 + r.3)
    })
}

#[cfg(test)]
mod tests {
    // 顶层有 `use gpui_kit::*` 的 glob 导入，会把 gpui 的同名 `test` 宏带进来，
    // 这里要的是标准库的内建属性，先遮住。
    use core::prelude::v1::test;

    use super::pick;

    /// 左右两块屏：左屏在负坐标区（副屏摆在主屏左边时就是这样）。
    const LEFT: (f32, f32, f32, f32) = (-1920., 0., 1920., 1080.);
    const RIGHT: (f32, f32, f32, f32) = (0., 0., 1920., 1080.);

    #[test]
    fn exact_rect_wins() {
        let rects = [LEFT, RIGHT];
        assert_eq!(pick(&rects, LEFT), Some(0));
        assert_eq!(pick(&rects, RIGHT), Some(1));
    }

    /// 取整带来的几像素偏差仍要认出来，否则窗口会被丢回主屏。
    #[test]
    fn small_rounding_difference_still_matches() {
        let rects = [LEFT, RIGHT];
        assert_eq!(pick(&rects, (-1920.5, 0.5, 1920.5, 1079.5)), Some(0));
    }

    /// 尺寸对不上（缩放比例口径不同）时退回"中心点落在哪块屏"。
    #[test]
    fn falls_back_to_containment_when_size_differs() {
        let rects = [LEFT, RIGHT];
        // 宽高都差了几十像素：矩形比对落空，但中心点在左屏里
        assert_eq!(pick(&rects, (-1900., 20., 1800., 900.)), Some(0));
        assert_eq!(pick(&rects, (100., 20., 1800., 900.)), Some(1));
    }

    /// 哪块都不沾（拔掉副屏后留下的旧坐标）：返回 None，让调用方退回默认行为。
    #[test]
    fn unmatched_rect_returns_none() {
        let rects = [RIGHT];
        assert_eq!(pick(&rects, LEFT), None);
        assert_eq!(pick(&[], RIGHT), None);
    }
}
