//! 手动旋转：解码 → 旋转 → 重新编码 → GPUI Image。
//!
//! GPUI 的 `img` 元素没有旋转能力（scene 层的 `rotate` 不是元素 API），
//! 所以走与缩略图相同的路：后台解码，`image` crate 做 90° 步进旋转，
//! 编码成 PNG 后交给 `Image::from_bytes`。旋转只发生在显示层，
//! **绝不写回原文件**。
//!
//! 大图旋转要在后台线程做：4000×3000 解码约几十毫秒，放在渲染帧里会卡住窗口。

use std::path::Path;
use std::sync::Arc;

use gpui_kit::{Image, ImageFormat};

/// 顺时针旋转档位。四档循环，按一次进一档。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum Turn {
    None,
    Cw90,
    Cw180,
    Cw270,
}

impl Turn {
    /// 下一次点击落在哪一档。
    pub(crate) fn next(self) -> Self {
        match self {
            Self::None => Self::Cw90,
            Self::Cw90 => Self::Cw180,
            Self::Cw180 => Self::Cw270,
            Self::Cw270 => Self::None,
        }
    }

    /// `None` 档不需要生成旋转图。
    pub(crate) fn is_rotated(self) -> bool {
        self != Self::None
    }
}

/// 生成旋转后的 GPUI Image。读不到或解不出来返回 `None`，
/// 调用方保持原图不动——旋转失败不该把画布清空。
pub(crate) fn rotate_image(path: &Path, turn: Turn) -> Option<Arc<Image>> {
    if !turn.is_rotated() {
        return None;
    }
    let bytes = std::fs::read(path).ok()?;
    let decoded = image::load_from_memory(&bytes).ok()?;
    // 先按 EXIF 校正，再叠加用户手动旋转，否则竖拍照片的朝向会算错。
    let oriented = super::orient::oriented(decoded, crate::image::exif_orientation(path));
    let rotated = match turn {
        Turn::None => return None,
        Turn::Cw90 => oriented.rotate90(),
        Turn::Cw180 => oriented.rotate180(),
        Turn::Cw270 => oriented.rotate270(),
    };
    let mut png = Vec::new();
    rotated
        .write_to(&mut std::io::Cursor::new(&mut png), image::ImageFormat::Png)
        .ok()?;
    Some(Arc::new(Image::from_bytes(ImageFormat::Png, png)))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn turn_cycles_four_steps() {
        let mut turn = Turn::None;
        turn = turn.next();
        assert_eq!(turn, Turn::Cw90);
        turn = turn.next();
        assert_eq!(turn, Turn::Cw180);
        turn = turn.next();
        assert_eq!(turn, Turn::Cw270);
        turn = turn.next();
        assert_eq!(turn, Turn::None);
    }

    #[test]
    fn unrotated_turn_never_reads_file() {
        // 给一个不存在的路径：None 档必须直接返回，不碰磁盘
        assert!(rotate_image(Path::new("no-such-file.png"), Turn::None).is_none());
    }
}
