//! 窗口布局自适应：按窗口尺寸与用户偏好决定显示哪几条界面带。
//!
//! 图片查看器可缩放，窗口被拖矮时"标题栏 + 缩略图条 + 底栏"会把画布
//! 压成一条缝——三条带合计 154px，窗口只剩 400 高时画布就只剩 246。
//!
//! 策略是**按价值从低到高依次收起**：
//!
//! | 带 | 高度 | 收起条件 | 为什么按这个顺序 |
//! |---|---|---|---|
//! | 缩略图条 | 84 | 高 < 520 或用户关掉 | 最占地方，且翻页还有键盘与滚轮 |
//! | 底栏 | 30 | 高 < 420 | 信息是"锦上添花"，右键菜单里也能查到 |
//! | 标题栏 | 40 | 永不 | 没有它就没法拖动窗口 |
//!
//! 完整地址**不单独占一层**，它是底栏里的一段（见 `pathbar.rs`）：
//! 早期版本把它做在底栏下面的 22px 独立带里，结果是窗口底部两条横线叠着，
//! 底下那条还随时可能被裁掉。合进底栏后，`P` 开关只控制这一段显不显示。
//!
//! 两个维度互不覆盖：**用户关掉**就永远不显示，**窗口太矮**只是这一次收起来
//! （窗口拖高后自动回来）。两者合成一次 [`Layout`] 交给渲染与几何共用——
//! 各算一份的话，会出现"条子没画、画布却按有条子算"的错位。
//!
//! 断点只有两个，写在常量里。

use super::BAR_HEIGHT;

/// 缩略图条收起的高度阈值。
pub const STRIP_MIN_WINDOW_HEIGHT: f32 = 520.;
/// 底栏收起的高度阈值。
pub const BAR_MIN_WINDOW_HEIGHT: f32 = 420.;

/// 一次布局计算的结果：哪几条带要占位置，以及缩略图条占多高。
#[derive(Clone, Copy, PartialEq, Debug)]
pub struct Layout {
    /// 自绘标题栏。
    pub titlebar: bool,
    /// 缩略图导航条。
    pub strip: bool,
    /// 底部信息栏（完整地址是它里面的一段）。
    pub bar: bool,
    /// 缩略图条当前高度（用户可拖上边缘调整）。
    pub strip_height: f32,
}

impl Layout {
    /// 按窗口客户区尺寸、沉浸标志与"用户是否留着缩略图条"算出布局。
    ///
    /// `strip` 是用户偏好（`tool_data["images"].strip`），与高度阈值是两个维度：
    /// 偏好关掉就永远不显示，太矮只是这一次收起来。地址段已并入底栏，
    /// 不占高度，所以这里不再有它的参数。
    ///
    /// 全屏的语义就是"全都不占"，直接短路——它不该再受高度阈值影响，
    /// 否则在小屏里进全屏反而会冒出一条底栏。
    /// 带上用户调整过的缩略图条高度。
    pub fn with_strip_height(
        size: (f32, f32),
        immersive: bool,
        strip: bool,
        strip_height: f32,
    ) -> Self {
        if immersive {
            return Self {
                titlebar: false,
                strip: false,
                bar: false,
                strip_height,
            };
        }
        let height = size.1;
        Self {
            titlebar: true,
            strip: strip && height >= STRIP_MIN_WINDOW_HEIGHT,
            bar: height >= BAR_MIN_WINDOW_HEIGHT,
            strip_height,
        }
    }

    /// 这几条带一共占掉的纵向高度。
    pub fn chrome(&self) -> f32 {
        let mut total = 0.;
        if self.titlebar {
            total += super::canvas::CANVAS_TOP;
        }
        if self.strip {
            total += self.strip_height;
        }
        if self.bar {
            total += BAR_HEIGHT;
        }
        total
    }

    /// 画布可用尺寸。高度至少留 1：窗口被压得极矮时不能是 0，倍率会除出 NaN。
    pub fn viewport(&self, size: (f32, f32)) -> (f32, f32) {
        (size.0, (size.1 - self.chrome()).max(1.))
    }
}

#[cfg(test)]
mod tests {
    use super::{Layout, BAR_MIN_WINDOW_HEIGHT, STRIP_MIN_WINDOW_HEIGHT};
    use crate::viewer::STRIP_HEIGHT;

    /// 高窗口：三条带都在。
    #[test]
    fn tall_window_keeps_every_band() {
        let layout = Layout::with_strip_height((900., 650.), false, true, STRIP_HEIGHT);
        assert!(layout.titlebar && layout.strip && layout.bar);
    }

    /// 断点边界归入"保留"的一档：520 整仍显示缩略图条，519 收起。
    #[test]
    fn strip_hides_below_threshold() {
        assert!(
            Layout::with_strip_height((900., STRIP_MIN_WINDOW_HEIGHT), false, true, STRIP_HEIGHT)
                .strip
        );
        assert!(
            !Layout::with_strip_height(
                (900., STRIP_MIN_WINDOW_HEIGHT - 1.),
                false,
                true,
                STRIP_HEIGHT
            )
            .strip
        );
    }

    /// 再矮一档才轮到收底栏，且这时缩略图条已经没了。
    #[test]
    fn bar_hides_last() {
        let layout = Layout::with_strip_height(
            (900., BAR_MIN_WINDOW_HEIGHT - 1.),
            false,
            true,
            STRIP_HEIGHT,
        );
        assert!(layout.titlebar, "标题栏永远保留");
        assert!(!layout.strip && !layout.bar);
    }

    /// 用户关掉缩略图条：窗口再高也不占位置，chrome 相应变少。
    ///
    /// 这条同时锁住"偏好与高度是两个维度"——把两者混成一个 `if`，
    /// 用户关掉缩略图条后拖矮再拖高，条子会自己回来。
    #[test]
    fn user_preference_hides_band_even_in_tall_window() {
        let full = Layout::with_strip_height((900., 650.), false, true, STRIP_HEIGHT);
        let hidden = Layout::with_strip_height((900., 650.), false, false, STRIP_HEIGHT);
        assert!(!hidden.strip);
        assert!(hidden.bar && hidden.titlebar, "关掉的不该连带别人");
        assert!(
            (full.chrome() - hidden.chrome() - STRIP_HEIGHT).abs() < 1e-4,
            "关掉缩略图条应腾出 {STRIP_HEIGHT}px"
        );
    }

    /// 全屏模式一律不占地方，也不受高度阈值影响——
    /// 小屏里进全屏不该冒出一条底栏。
    #[test]
    fn immersive_never_reserves_chrome() {
        let layout = Layout::with_strip_height((900., 300.), true, true, STRIP_HEIGHT);
        assert_eq!(layout.chrome(), 0.);
        assert_eq!(layout.viewport((900., 300.)), (900., 300.));
    }

    /// 画布高度 = 窗口高 − 实际占用，并且不为负。
    #[test]
    fn viewport_follows_visible_bands() {
        let full = Layout::with_strip_height((900., 650.), false, true, STRIP_HEIGHT);
        assert!((full.viewport((900., 650.)).1 - (650. - full.chrome())).abs() < 1e-4);

        let no_strip = Layout::with_strip_height((900., 500.), false, true, STRIP_HEIGHT);
        assert!(no_strip.chrome() < full.chrome(), "收起缩略图条应腾出高度");
        assert!((no_strip.viewport((900., 500.)).1 - (500. - no_strip.chrome())).abs() < 1e-4);

        // 极矮窗口：至少 1px
        let tiny = Layout::with_strip_height((900., 10.), false, true, STRIP_HEIGHT);
        assert_eq!(tiny.viewport((900., 10.)).1, 1.);
    }
}
