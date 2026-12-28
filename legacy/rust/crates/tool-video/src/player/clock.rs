//! 播放时钟的纯函数：墙钟推进与"帧还差多久"。
//!
//! 没有音频轨时，媒体时间只能由墙钟推算（[`wall_position`]）；配速循环
//! 每次醒来问一遍 [`wait_seconds`]：还要等多久、还是已经到期。
//! 拆成纯函数是为了能单测——线程里的时间逻辑一旦写错，表现是
//! "画面忽快忽慢"，而那不是能靠肉眼稳定复现的东西。

/// 无音频时的媒体时间：以 `anchor_media` 为锚，墙钟走 `now_wall - anchor_wall`
/// 秒，媒体时间按 `rate` 倍推进。
///
/// 墙钟差夹到 ≥0：调用方传的两个时刻都来自同一个单调时钟，
/// 理论上不会倒退；夹一下只是免得一次误传把位置算成负的。
pub fn wall_position(anchor_media: f64, anchor_wall: f64, now_wall: f64, rate: f64) -> f64 {
    anchor_media + (now_wall - anchor_wall).max(0.0) * rate
}

/// 帧还差多少秒才该显示（按 `rate` 折算成墙钟时长）。
/// `None` 表示已经到期，调用方直接显示。
///
/// `rate` 只影响**等待时长**：2× 时同样的媒体时间差距只要一半墙钟。
/// 非正数按 1× 处理，避免除零或反向等待。
pub fn wait_seconds(clock: f64, pts: f64, rate: f64) -> Option<f64> {
    let ahead = pts - clock;
    if ahead <= 0.0 {
        return None;
    }
    let rate = if rate.is_finite() && rate > 0.0 {
        rate
    } else {
        1.0
    };
    Some(ahead / rate)
}

#[cfg(test)]
mod tests {
    use super::{wait_seconds, wall_position};

    #[test]
    fn wall_clock_scales_with_rate() {
        assert_eq!(wall_position(10.0, 100.0, 102.0, 1.0), 12.0);
        assert_eq!(wall_position(10.0, 100.0, 102.0, 2.0), 14.0);
        assert_eq!(wall_position(10.0, 100.0, 102.0, 0.5), 11.0);
    }

    #[test]
    fn wait_is_none_when_frame_is_due() {
        assert_eq!(wait_seconds(5.0, 5.0, 1.0), None);
        assert!(wait_seconds(5.0, 5.2, 1.0).unwrap() > 0.19);
        assert!(wait_seconds(5.0, 5.2, 2.0).unwrap() < 0.11);
    }
}
