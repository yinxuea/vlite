//! 倍速的**唯一定义**：档位表、夹紧、前后翻档。
//!
//! 重构前倍速散在四处：`Player.rate`(f32)、`Shared.rate`(f32 位型)、
//! WSOLA 内部的 tempo、`Config.video_rate`，靠 `rate_gen` 手工同步。任何一条
//! 路径漏写就出现"界面显示 1.5、实际按 1× 播"这类看不见的错位。
//!
//! 现在统一成本模块的类型：UI 状态、引擎原子量、配置读写全都过 [`Speed`]，
//! 只有真正要算时钟 / tempo 时才转成 `f64`。

/// 全部档位。0.25× 逐句看，3× 快速扫片，1× 在索引 3。
pub(crate) const RATES: [f64; 8] = [0.25, 0.5, 0.75, 1.0, 1.25, 1.5, 2.0, 3.0];

/// 最小 / 最大倍速。配置被手改时按它夹回来。
pub(crate) const MIN: f64 = RATES[0];
pub(crate) const MAX: f64 = RATES[RATES.len() - 1];

/// 一个倍速档位。内部只存索引，杜绝浮点比较与"1.4999999 找不到高亮"。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) struct Speed(usize);

impl Speed {
    /// 默认 1×。
    pub(crate) const ONE: Self = Self(3);

    /// 从任意数值归到最近档位。非有限值、越界值都安全。
    pub(crate) fn from_value(value: f64) -> Self {
        if !value.is_finite() {
            return Self::ONE;
        }
        let value = value.clamp(MIN, MAX);
        let mut best = 0;
        let mut best_error = f64::INFINITY;
        for (i, rate) in RATES.iter().enumerate() {
            let error = (rate - value).abs();
            if error < best_error {
                best = i;
                best_error = error;
            }
        }
        Self(best)
    }

    /// 转成倍速数值，供时钟插值与 WSOLA tempo 使用。
    pub(crate) fn value(self) -> f64 {
        RATES[self.0]
    }

    /// 档位索引，原子量里存它而不是浮点位型。
    pub(crate) fn index(self) -> u32 {
        self.0 as u32
    }

    /// 从原子量里的索引还原。越界值回落到 1×。
    pub(crate) fn from_index(index: u32) -> Self {
        let index = index as usize;
        if index < RATES.len() {
            Self(index)
        } else {
            Self::ONE
        }
    }

    /// 前后翻一档，到端点停住（不回绕）。
    pub(crate) fn step(self, up: bool) -> Self {
        let index = if up {
            (self.0 + 1).min(RATES.len() - 1)
        } else {
            self.0.saturating_sub(1)
        };
        Self(index)
    }
}

impl Default for Speed {
    fn default() -> Self {
        Self::ONE
    }
}

#[cfg(test)]
mod tests {
    use super::{Speed, MAX, MIN, RATES};

    #[test]
    fn value_roundtrips_through_index() {
        for (i, rate) in RATES.iter().enumerate() {
            let speed = Speed::from_value(*rate);
            assert_eq!(speed.index() as usize, i);
            assert_eq!(speed.value(), *rate);
            assert_eq!(Speed::from_index(speed.index()), speed);
        }
    }

    #[test]
    fn out_of_range_and_nan_fall_back_safely() {
        assert_eq!(Speed::from_value(f64::NAN), Speed::ONE);
        assert_eq!(Speed::from_value(f64::INFINITY), Speed::ONE);
        assert_eq!(Speed::from_value(-1.0).value(), MIN);
        assert_eq!(Speed::from_value(99.0).value(), MAX);
        assert_eq!(Speed::from_index(999), Speed::ONE);
    }

    #[test]
    fn step_stops_at_both_ends() {
        let lowest = Speed::from_value(MIN);
        let highest = Speed::from_value(MAX);
        assert_eq!(lowest.step(false), lowest);
        assert_eq!(highest.step(true), highest);
        assert_eq!(Speed::ONE.step(true).value(), 1.25);
        assert_eq!(Speed::ONE.step(false).value(), 0.75);
        // 非档位值先归档再翻档，不会跳过中间档
        assert_eq!(Speed::from_value(1.1).step(true).value(), 1.25);
    }
}
