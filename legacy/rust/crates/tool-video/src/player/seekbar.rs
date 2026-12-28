//! 进度条纯几何：横向像素 ↔ 比例 / 秒数，以及时间文本。
//!
//! 不依赖 GPUI：控件条只负责把窗口坐标换算成条内像素，剩下的都在这里，
//! 单测直接跑。宽度为 0（首帧还没量到矩形）时一律返回 0，不许除零。

/// 进度条左右内边距：圆点半径的余量，拖到两端时圆点不越出控件区。
pub(crate) const PAD: f32 = 8.;

/// 条高。
pub(crate) const BAR: f32 = 4.;

/// 圆点直径。
pub(crate) const KNOB: f32 = 10.;

/// 横向像素 → 0..=1 的比例。
pub(crate) fn fraction(x: f64, width: f64) -> f64 {
    if width <= 0.0 || !width.is_finite() {
        return 0.0;
    }
    (x / width).clamp(0.0, 1.0)
}

/// 横向像素对应的时间点（秒）。时长未知（0）时落在 0。
pub(crate) fn seconds_at(x: f64, width: f64, duration: f64) -> f64 {
    fraction(x, width) * duration.max(0.0)
}

/// 进度填充宽度：比例与宽度都夹进合法区间，宽度为 0 时返回 0。
pub(crate) fn fill_width(ratio: f64, width: f64) -> f64 {
    let width = width.max(0.0);
    (ratio.clamp(0.0, 1.0) * width).clamp(0.0, width)
}

/// 时间文本：一小时以内 `MM:SS`，超过则 `H:MM:SS`（小时不补零）。
pub(crate) fn format_time(seconds: f64) -> String {
    let total = if seconds.is_finite() && seconds > 0.0 {
        seconds.floor() as u64
    } else {
        0
    };
    let (h, m, s) = (total / 3600, total / 60 % 60, total % 60);
    if h > 0 {
        format!("{h}:{m:02}:{s:02}")
    } else {
        format!("{m:02}:{s:02}")
    }
}

/// 倍速文本：`1×`、`0.25×`、`1.25×`。
///
/// 不能用 `{:.1}`：档位里有 0.25 / 0.75 / 1.25，一位小数会显示成 0.2 / 0.8 / 1.2，
/// 按一下 0.25 变成"0.2×"会让人以为键位坏了。
pub(crate) fn format_rate(rate: f64) -> String {
    format!("{}×", if rate.is_finite() { rate } else { 1.0 })
}

#[cfg(test)]
mod tests {
    use super::{fill_width, format_rate, format_time, fraction, seconds_at};

    /// 拖到条外、拖到负值都夹回 0..=1；宽度为 0 不许除零。
    #[test]
    fn seekbar_maps_pixels_to_seconds() {
        assert_eq!(fraction(-10.0, 200.0), 0.0);
        assert_eq!(fraction(100.0, 200.0), 0.5);
        assert_eq!(fraction(999.0, 200.0), 1.0);
        assert_eq!(seconds_at(100.0, 200.0, 60.0), 30.0);
        assert_eq!(fill_width(0.25, 200.0), 50.0);
        // 宽度为 0 不许除零
        assert_eq!(fraction(10.0, 0.0), 0.0);
    }

    /// 时间文本与各家播放器一致：分秒补零、小时不补零。
    #[test]
    fn time_text_matches_player_convention() {
        assert_eq!(format_time(0.0), "00:00");
        assert_eq!(format_time(65.4), "01:05");
        assert_eq!(format_time(3661.0), "1:01:01");
    }

    /// 倍速文本必须保留两们小数，不能四舍五入成 0.2×。
    #[test]
    fn rate_text_keeps_quarters() {
        assert_eq!(format_rate(1.0), "1×");
        assert_eq!(format_rate(0.25), "0.25×");
        assert_eq!(format_rate(1.25), "1.25×");
        assert_eq!(format_rate(2.0), "2×");
        assert_eq!(format_rate(f64::NAN), "1×");
    }
}
