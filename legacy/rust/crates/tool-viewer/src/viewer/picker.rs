//! 像素取色：把光标下的**已解码图块**读成一个 RGB 值。
//!
//! 不重新解码：主图缓存里那块 BGRA 纹理已经是"当前画面"的内容，直接按下标
//! 取字节即可。这样取色不触发解码、不卡渲染帧，放大到 6400% 取的也是视口里
//! 正在显示的那一个采样点。
//!
//! 坐标换算全是纯算术（[`source_to_texel`]）并且可单测；唯一碰 GPUI 的地方是
//! [`Viewer::pick_at`]，它负责从缓存取出图块和字节，再调纯函数。
//!
//! ## 坐标系
//!
//! 图块 `region` 是**显示坐标**下的源矩形（已按 EXIF 方向校正），输出纹理是
//! 把这个矩形缩放到 `ow × oh`。所以源点 `(sx, sy)` 落到纹理的
//! `(sx - region.x) / region.width * ow`，与 `canvas::placed` 的摆位互为逆运算。

use vlite_platform::image_decode::PixelRect;

use super::state::View;
use super::Viewer;

/// 取到的一个像素：8 位 RGB + 源显示坐标。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct Picked {
    pub r: u8,
    pub g: u8,
    pub b: u8,
    /// 源图像素坐标（显示坐标系，已按 EXIF 方向校正）。
    pub sx: u32,
    pub sy: u32,
}

impl Picked {
    /// `#RRGGBB` 文本。
    pub(crate) fn hex(&self) -> String {
        format!("#{:02X}{:02X}{:02X}", self.r, self.g, self.b)
    }

    /// `rgb(r, g, b)` 文本。
    pub(crate) fn rgb(&self) -> String {
        format!("rgb({}, {}, {})", self.r, self.g, self.b)
    }

    /// `hsl(h, s%, l%)` 文本。
    ///
    /// H 取整度（0–360），S / L 取整百分比。算法是 RGB→HSL 的标准形式：
    /// 先归一化到 0..=1，取 max/min 求亮度与饱和度，色相按最大分量分支。
    pub(crate) fn hsl(&self) -> String {
        let (h, s, l) = rgb_to_hsl(self.r, self.g, self.b);
        format!("hsl({}, {}%, {}%)", h, s, l)
    }

    /// `cmyk(c%, m%, y%, k%)` 文本。
    ///
    /// K = 1 − max(R,G,B)，其余按 `C=(1−R−K)/(1−K)`。黑色（K=1）时除零，
    /// 约定 C/M/Y 全 0——纯黑不需要彩色分量。
    pub(crate) fn cmyk(&self) -> String {
        let (c, m, y, k) = rgb_to_cmyk(self.r, self.g, self.b);
        format!("cmyk({}%, {}%, {}%, {}%)", c, m, y, k)
    }
}

/// RGB 8 位 → HSL（角度 0–360，饱和度 / 亮度 0–100）。纯函数，可单测。
fn rgb_to_hsl(r: u8, g: u8, b: u8) -> (u16, u8, u8) {
    let r = r as f32 / 255.0;
    let g = g as f32 / 255.0;
    let b = b as f32 / 255.0;
    let max = r.max(g).max(b);
    let min = r.min(g).min(b);
    let delta = max - min;
    let l = (max + min) / 2.0;

    let h = if delta == 0.0 {
        0.0
    } else if max == r {
        60.0 * (((g - b) / delta) % 6.0)
    } else if max == g {
        60.0 * ((b - r) / delta + 2.0)
    } else {
        60.0 * ((r - g) / delta + 4.0)
    };
    // 负色相绕回 360（红通道最大、绿小于蓝时 (g-b)/delta 为负）。
    let h = if h < 0.0 { h + 360.0 } else { h };

    let s = if delta == 0.0 {
        0.0
    } else {
        delta / (1.0 - (2.0 * l - 1.0).abs())
    };
    (
        (h.round() as u16) % 360,
        (s * 100.0).round() as u8,
        (l * 100.0).round() as u8,
    )
}

/// RGB 8 位 → CMYK（四分量都是 0–100 的整数百分比）。纯函数，可单测。
fn rgb_to_cmyk(r: u8, g: u8, b: u8) -> (u8, u8, u8, u8) {
    let r = r as f32 / 255.0;
    let g = g as f32 / 255.0;
    let b = b as f32 / 255.0;
    let k = 1.0 - r.max(g).max(b);
    if k >= 1.0 {
        return (0, 0, 0, 100);
    }
    let inv = 1.0 - k;
    (
        ((1.0 - r - k) / inv * 100.0).round() as u8,
        ((1.0 - g - k) / inv * 100.0).round() as u8,
        ((1.0 - b - k) / inv * 100.0).round() as u8,
        (k * 100.0).round() as u8,
    )
}

/// 把源显示坐标换成图块纹理里的像素下标。
///
/// `out` 是纹理的 `(宽, 高)` 像素；`bytes` 是 BGRA，长度必须是 `out.0 * out.1 * 4`。
/// 源点落在 `region` 外（拖到白区、图块还没覆盖到这里）返回 `None`。
pub(crate) fn source_to_texel(
    region: PixelRect,
    out: (u32, u32),
    src: (f32, f32),
) -> Option<usize> {
    if region.width == 0 || region.height == 0 || out.0 == 0 || out.1 == 0 {
        return None;
    }
    let rx = src.0 - region.x as f32;
    let ry = src.1 - region.y as f32;
    if rx < 0.0 || ry < 0.0 || rx >= region.width as f32 || ry >= region.height as f32 {
        return None;
    }
    // 比例换算后夹到纹理内：浮点取整可能刚好落在 ow 上，不能越界。
    let ix = (rx / region.width as f32 * out.0 as f32)
        .floor()
        .clamp(0.0, (out.0 - 1) as f32) as usize;
    let iy = (ry / region.height as f32 * out.1 as f32)
        .floor()
        .clamp(0.0, (out.1 - 1) as f32) as usize;
    Some((iy * out.0 as usize + ix) * 4)
}

/// 光标画布坐标 → 源显示坐标；倍率非法（首帧还没 resolve）时返回 `None`。
pub(crate) fn canvas_to_source(view: &View, canvas: (f32, f32)) -> Option<(f32, f32)> {
    if view.scale <= 0.0 {
        return None;
    }
    Some((
        (canvas.0 - view.origin.0) / view.scale,
        (canvas.1 - view.origin.1) / view.scale,
    ))
}

impl Viewer {
    /// 读光标下的像素。取不到（还没解码、落在图外、BGRA 布局异常）时 `None`。
    ///
    /// 调用方负责限频：鼠标每动一像素都读一次没问题（纯算术），但 `cx.notify()`
    /// 要节流——底栏 HUD 没必要按鼠标采样率重绘。
    pub(crate) fn pick_at(&self, canvas: (f32, f32)) -> Option<Picked> {
        let src = canvas_to_source(&self.view, canvas)?;
        let path = self.shown.as_deref()?;
        let block = self.scaled.get(path)?;
        let size = block.render.size(0);
        let bytes = block.render.as_bytes(0)?;
        let out = (size.width.0.max(0) as u32, size.height.0.max(0) as u32);
        let i = source_to_texel(block.region, out, src)?;
        let b = *bytes.get(i)?;
        let g = *bytes.get(i + 1)?;
        let r = *bytes.get(i + 2)?;
        Some(Picked {
            r,
            g,
            b,
            sx: src.0.max(0.0) as u32,
            sy: src.1.max(0.0) as u32,
        })
    }
}

#[cfg(test)]
mod tests {
    use super::{canvas_to_source, source_to_texel, Picked, View};
    use vlite_platform::image_decode::PixelRect;

    /// 造一块 2×2 的 BGRA：红、绿 / 蓝、白。下标按 BGRA 排。
    fn block() -> (PixelRect, (u32, u32), Vec<u8>) {
        let region = PixelRect {
            x: 10,
            y: 20,
            width: 4,
            height: 4,
        };
        let bytes = vec![
            0, 0, 255, 255, // (0,0) 红：B=0 G=0 R=255
            0, 255, 0, 255, // (1,0) 绿
            255, 0, 0, 255, // (0,1) 蓝
            255, 255, 255, 255, // (1,1) 白
        ];
        (region, (2, 2), bytes)
    }

    #[test]
    fn picks_the_four_corners() {
        let (region, out, bytes) = block();
        let at = |x: f32, y: f32| {
            let i = source_to_texel(region, out, (x, y)).unwrap();
            (bytes[i + 2], bytes[i + 1], bytes[i])
        };
        // region 是 (10,20)-(14,24)；每 2 源像素对应 1 纹理像素。
        assert_eq!(at(10.0, 20.0), (255, 0, 0)); // 红
        assert_eq!(at(12.5, 20.0), (0, 255, 0)); // 绿
        assert_eq!(at(10.0, 22.5), (0, 0, 255)); // 蓝
        assert_eq!(at(13.9, 23.9), (255, 255, 255)); // 白
    }

    #[test]
    fn source_outside_region_is_none() {
        let (region, out, _) = block();
        assert_eq!(source_to_texel(region, out, (9.9, 21.0)), None);
        assert_eq!(source_to_texel(region, out, (14.0, 21.0)), None);
        assert_eq!(source_to_texel(region, out, (11.0, 24.0)), None);
    }

    #[test]
    fn zero_sized_region_or_output_is_none() {
        let empty = PixelRect {
            x: 0,
            y: 0,
            width: 0,
            height: 0,
        };
        assert_eq!(source_to_texel(empty, (2, 2), (0.0, 0.0)), None);
        let region = PixelRect {
            x: 0,
            y: 0,
            width: 4,
            height: 4,
        };
        assert_eq!(source_to_texel(region, (0, 2), (1.0, 1.0)), None);
    }

    #[test]
    fn canvas_to_source_inverts_placement() {
        let mut view = View::new();
        view.origin = (100.0, 50.0);
        view.scale = 2.0;
        // 画布 (180, 150) → 源 ((180-100)/2, (150-50)/2) = (40, 50)
        assert_eq!(canvas_to_source(&view, (180.0, 150.0)), Some((40.0, 50.0)));
        view.scale = 0.0;
        assert_eq!(canvas_to_source(&view, (180.0, 150.0)), None);
    }

    #[test]
    fn picked_hex_is_uppercase_rrggbb() {
        let p = Picked {
            r: 0x4f,
            g: 0x46,
            b: 0xe5,
            sx: 3,
            sy: 7,
        };
        // audit-allow: 测试断言的期望字符串，不是 UI 里的硬编码颜色
        assert_eq!(p.hex(), "#4F46E5");
        assert_eq!(p.rgb(), "rgb(79, 70, 229)");
    }

    /// 三原色的 HSL：色相分别是 0/120/240，饱和度亮度都是 100%/50%。
    #[test]
    fn hsl_of_primaries() {
        let red = Picked {
            r: 255,
            g: 0,
            b: 0,
            sx: 0,
            sy: 0,
        };
        let green = Picked {
            r: 0,
            g: 255,
            b: 0,
            sx: 0,
            sy: 0,
        };
        let blue = Picked {
            r: 0,
            g: 0,
            b: 255,
            sx: 0,
            sy: 0,
        };
        assert_eq!(red.hsl(), "hsl(0, 100%, 50%)");
        assert_eq!(green.hsl(), "hsl(120, 100%, 50%)");
        assert_eq!(blue.hsl(), "hsl(240, 100%, 50%)");
    }

    /// 黑白灰：饱和度为 0，色相无意义取 0；亮度分别是 0/100/50。
    #[test]
    fn hsl_of_gray_series_has_no_hue() {
        let black = Picked {
            r: 0,
            g: 0,
            b: 0,
            sx: 0,
            sy: 0,
        };
        let white = Picked {
            r: 255,
            g: 255,
            b: 255,
            sx: 0,
            sy: 0,
        };
        let gray = Picked {
            r: 128,
            g: 128,
            b: 128,
            sx: 0,
            sy: 0,
        };
        assert_eq!(black.hsl(), "hsl(0, 0%, 0%)");
        assert_eq!(white.hsl(), "hsl(0, 0%, 100%)");
        assert_eq!(gray.hsl(), "hsl(0, 0%, 50%)");
    }

    /// CMYK：红=0/100/100/0，白=0/0/0/0，黑=0/0/0/100（不除零）。
    #[test]
    fn cmyk_of_primaries_and_gray() {
        let red = Picked {
            r: 255,
            g: 0,
            b: 0,
            sx: 0,
            sy: 0,
        };
        let white = Picked {
            r: 255,
            g: 255,
            b: 255,
            sx: 0,
            sy: 0,
        };
        let black = Picked {
            r: 0,
            g: 0,
            b: 0,
            sx: 0,
            sy: 0,
        };
        assert_eq!(red.cmyk(), "cmyk(0%, 100%, 100%, 0%)");
        assert_eq!(white.cmyk(), "cmyk(0%, 0%, 0%, 0%)");
        assert_eq!(black.cmyk(), "cmyk(0%, 0%, 0%, 100%)");
    }
}
