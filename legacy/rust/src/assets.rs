//! 应用图标资源。
//!
//! gpui-kit 1.0 的 `AllAssets` 会把完整 Lucide 目录（约 1800 个 SVG）全部嵌进
//! 二进制。VLite 实际只用到其中十几个，组件库自己还需要一批默认图标。
//! 这里只额外嵌入项目用到的、默认清单里没有的图标，其余回落到组件库的 `Assets`。
//!
//! 这样组件库图标不丢，也不再为永远用不到的上千个图标付体积和启动开销。

use std::borrow::Cow;

use gpui_kit::assets::{Assets, icon_assets};
use gpui_kit::{AssetSource, Result, SharedString};

// 这 10 个图标不在 gpui-kit 的默认组件清单里；其余项目图标由 `Assets` 提供。
icon_assets!(
    VLiteIcons,
    [
        Camera, Image, Plug, Repeat2, RepeatOff, RotateCcw, Video, Volume1, Volume2, VolumeX,
    ]
);

/// 项目图标 + 组件库默认图标的合成资源源。
pub struct VLiteAssets;

impl AssetSource for VLiteAssets {
    fn load(&self, path: &str) -> Result<Option<Cow<'static, [u8]>>> {
        if let Some(bytes) = VLiteIcons.load(path)? {
            return Ok(Some(bytes));
        }
        Assets.load(path)
    }

    fn list(&self, path: &str) -> Result<Vec<SharedString>> {
        let mut names = VLiteIcons.list(path)?;
        names.extend(Assets.list(path)?);
        Ok(names)
    }
}

#[cfg(test)]
mod tests {
    use gpui_kit::assets::IconName;

    use super::VLiteAssets;
    use gpui_kit::AssetSource;

    /// 项目里实际引用的图标都必须能从合成资源源里取到。
    #[test]
    fn every_used_icon_is_available() {
        const USED: &[IconName] = &[
            IconName::Camera,
            IconName::Close,
            IconName::Copy,
            IconName::File,
            IconName::FileText,
            IconName::Folder,
            IconName::Globe,
            IconName::Image,
            IconName::LayoutDashboard,
            IconName::Maximize,
            IconName::Minimize,
            IconName::Minus,
            IconName::Pause,
            IconName::Play,
            IconName::Plug,
            IconName::Repeat2,
            IconName::RepeatOff,
            IconName::RotateCcw,
            IconName::Settings,
            IconName::Square,
            IconName::SquareTerminal,
            IconName::Video,
            IconName::Volume1,
            IconName::Volume2,
            IconName::VolumeX,
        ];
        for icon in USED {
            let path = icon.path();
            assert!(
                VLiteAssets.load(&path).unwrap().is_some(),
                "缺少图标 {path}"
            );
        }
    }
}
