//! EXIF 方向校正：让**我们自己解码**出来的像素和屏幕上的方向一致。
//!
//! GPUI 的 `img` 解码会应用 EXIF Orientation，所以主画面朝着正确方向；
//! 但缩略图（`viewer::thumb`）与剪贴板位图（`viewer::menu`）用的是
//! `image` crate 直接解码——它**不管** EXIF。不校正就会出现
//! "主图是正的、缩略图躺着"这种一眼就看出不对的差异。
//!
//! 方向值的含义（EXIF 2.3 的 1..=8）：
//!
//! | 值 | 变换 | 值 | 变换 |
//! |---|---|---|---|
//! | 1 | 原样 | 5 | 转置（沿主对角线翻） |
//! | 2 | 水平镜像 | 6 | 顺时针 90° |
//! | 3 | 旋转 180° | 7 | 反转置 |
//! | 4 | 垂直镜像 | 8 | 逆时针 90° |
//!
//! 手机竖拍最常见的是 6 和 8，其次是 3。

/// 按 EXIF 方向变换图片。未知方向原样返回。
pub(crate) fn oriented(image: image::DynamicImage, orientation: u8) -> image::DynamicImage {
    match orientation {
        2 => image.fliph(),
        3 => image.rotate180(),
        4 => image.flipv(),
        // 转置 = 顺时针 90° 再水平翻；反转置 = 逆时针 90° 再水平翻
        5 => image.rotate90().fliph(),
        6 => image.rotate90(),
        7 => image.rotate270().fliph(),
        8 => image.rotate270(),
        _ => image,
    }
}

#[cfg(test)]
mod tests {
    use core::prelude::v1::test;

    use image::{Rgb, RgbImage};

    use super::oriented;

    /// 造一张 2×1 的图：左红右蓝。
    fn two_pixels() -> image::DynamicImage {
        let mut img = RgbImage::new(2, 1);
        img.put_pixel(0, 0, Rgb([255, 0, 0]));
        img.put_pixel(1, 0, Rgb([0, 0, 255]));
        image::DynamicImage::ImageRgb8(img)
    }

    /// 方向 1 / 未知值：什么都不做。
    #[test]
    fn identity_keeps_pixels() {
        for value in [0, 1, 9] {
            let out = oriented(two_pixels(), value);
            assert_eq!((out.width(), out.height()), (2, 1));
            assert_eq!(out.to_rgb8().get_pixel(0, 0), &Rgb([255, 0, 0]));
        }
    }

    /// 方向 6（顺时针 90°）：横图变竖图，原来的左像素跑到上面。
    ///
    /// 这是手机竖拍最常见的情况，弄反了整张照片就是躺着的。
    #[test]
    fn rotate_right_for_orientation_six() {
        let out = oriented(two_pixels(), 6);
        assert_eq!((out.width(), out.height()), (1, 2));
        assert_eq!(out.to_rgb8().get_pixel(0, 0), &Rgb([255, 0, 0]));
        assert_eq!(out.to_rgb8().get_pixel(0, 1), &Rgb([0, 0, 255]));
    }

    /// 方向 8（逆时针 90°）：原左像素跑到下面。
    #[test]
    fn rotate_left_for_orientation_eight() {
        let out = oriented(two_pixels(), 8);
        assert_eq!((out.width(), out.height()), (1, 2));
        assert_eq!(out.to_rgb8().get_pixel(0, 0), &Rgb([0, 0, 255]));
        assert_eq!(out.to_rgb8().get_pixel(0, 1), &Rgb([255, 0, 0]));
    }

    /// 方向 2（水平镜像）与 3（旋转 180°）不改变尺寸，但像素顺序要变。
    #[test]
    fn mirror_and_half_turn_reorder_pixels() {
        let mirrored = oriented(two_pixels(), 2).to_rgb8();
        assert_eq!(mirrored.get_pixel(0, 0), &Rgb([0, 0, 255]));

        let turned = oriented(two_pixels(), 3).to_rgb8();
        assert_eq!(turned.get_pixel(0, 0), &Rgb([0, 0, 255]));
        assert_eq!((turned.width(), turned.height()), (2, 1));
    }
}
