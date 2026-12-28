//! 工具元数据：唯一真相源是 `tool_registry` 的 descriptor。
//!
//! 新增工具时改 `src/tool_registry.rs` 的 `TOOLS` 一行 + Cargo feature，
//! 这里和仪表盘卡片、文件关联注册、接管列表会自动跟上。

use std::collections::HashSet;
use std::path::Path;

use gpui_kit::assets::IconName;
use vlite_platform::registry::ToolRegistration;
use vlite_tool_api::ToolIcon;

use crate::app::{Page, ToolEntry};
use crate::tool_registry;

/// 语义图标 → 具体图标库。只在这里映射一次：工具 descriptor 只声明
/// `ToolIcon`，新增工具不用改宿主，换图标库也不碰任何工具 crate。
pub fn icon_name(icon: ToolIcon) -> IconName {
    match icon {
        ToolIcon::Image => IconName::Image,
        ToolIcon::Video => IconName::Video,
        ToolIcon::Document => IconName::FileText,
        ToolIcon::Folder => IconName::Folder,
        ToolIcon::Globe => IconName::Globe,
        ToolIcon::Terminal => IconName::SquareTerminal,
        ToolIcon::File => IconName::File,
    }
}

/// 路径对应工具的语义图标（最近列表用）；没有工具能开时退回通用文件图标。
pub fn icon_for_path(path: &Path) -> IconName {
    tool_for(path)
        .and_then(tool_registry::find)
        .map(|d| icon_name(d.icon))
        .unwrap_or(IconName::File)
}

/// 仪表盘卡片。未安装的工具仍显示，只是状态为"未安装"。
pub fn all_entries(installed_ids: &HashSet<String>) -> Vec<ToolEntry> {
    tool_registry::all_descriptors()
        .iter()
        .map(|d| ToolEntry {
            id: d.id,
            name: d.name,
            description: d.description,
            icon: d.icon,
            page: Page::Tool(d.id),
            installed: installed_ids.contains(d.id),
        })
        .collect()
}

/// 单个工具的注册项。集成页已按工具拆开，注册 / 移除也要能只作用于一个工具。
pub fn registration_for(id: &str) -> Option<ToolRegistration> {
    tool_registry::find(id).map(|d| ToolRegistration {
        prog_id: d.prog_id.to_string(),
        extensions: d
            .extensions
            .iter()
            .map(|ext| format!(".{}", ext.trim_start_matches('.')))
            .collect(),
        display_name: format!("VLite {}", d.name),
    })
}

/// 文件关联注册项，由 descriptor 的 ProgID / 扩展名直接生成。
pub fn builtin_registrations() -> Vec<ToolRegistration> {
    tool_registry::all_descriptors()
        .iter()
        .filter_map(|d| registration_for(d.id))
        .collect()
}

/// 按扩展名找能打开它的已实现工具。宿主不认识具体格式。
///
/// 只看 `claimable` 的条目：尚未实现的工具不能参与路由，
/// 否则用户双击视频只会看到一个开不了的东西。
pub fn tool_for(path: &Path) -> Option<&'static str> {
    let ext = path
        .extension()
        .and_then(|s| s.to_str())?
        .to_ascii_lowercase();
    tool_registry::all_descriptors()
        .into_iter()
        // 扩展名按契约不带前导点（有单测钉住），这里只比名字、不看大小写。
        .find(|d| d.claimable && d.extensions.iter().any(|e| e.eq_ignore_ascii_case(&ext)))
        .map(|d| d.id)
}

/// 路径是否能由某个**已实现**工具打开。
///
/// 宿主不直接认识"图片"是什么——判断依据是工具 descriptor 自己声明的
/// 扩展名（`claimable` 才代表真能打开）。新增工具不用改宿主。
pub fn openable(path: &Path) -> bool {
    tool_for(path).is_some()
}

/// 可以**自动接管**的扩展名（扩展名, ProgID）。
///
/// 只取 `claimable` 的工具：播放核心没做完之前绝不能抢视频关联，
/// 否则用户双击只会得到一个开不了的窗口，等于把他的播放器废掉。
pub fn claimable() -> Vec<(String, String)> {
    let mut result = Vec::new();
    for d in tool_registry::all_descriptors() {
        if !d.claimable {
            continue;
        }
        for ext in d.extensions {
            result.push((
                format!(".{}", ext.trim_start_matches('.')),
                d.prog_id.to_string(),
            ));
        }
    }
    result
}

/// 让每个已启用工具认领旧版平铺在 `config.json` 顶层的字段。
///
/// 返回是否有任何工具做了迁移；宿主启动时若有改动就把配置写回一次，
/// 让 `tool_data` 落盘、已认领的旧字段从顶层消失。未被认领的字段由
/// `Config` 的 `legacy` map 原样保留（例如该工具本次未启用）。
pub fn migrate_legacy(config: &mut vlite_core::config::Config) -> bool {
    let mut changed = false;
    for descriptor in tool_registry::all_descriptors() {
        if (descriptor.migrate)(config) {
            changed = true;
        }
    }
    changed
}

#[cfg(test)]
mod tests {
    use super::{
        all_entries, builtin_registrations, claimable, icon_for_path, icon_name, openable, tool_for,
    };
    use crate::app::Page;
    use vlite_tool_api::ToolIcon;

    #[test]
    fn entries_come_from_registry() {
        let entries = all_entries(&Default::default());
        assert!(entries.iter().all(|e| !e.installed));
        // 每个条目都落在自己的工具页上（Page::Tool(id)），不再有写死的页面映射
        assert!(entries.iter().all(|e| matches!(e.page, Page::Tool(_))));

        #[cfg(feature = "tool-viewer")]
        assert!(
            entries
                .iter()
                .any(|e| e.id == "images" && e.page == Page::Tool("images"))
        );
        #[cfg(feature = "tool-video")]
        assert!(
            entries
                .iter()
                .any(|e| e.id == "video" && e.page == Page::Tool("video"))
        );
        #[cfg(not(any(feature = "tool-viewer", feature = "tool-video")))]
        assert!(entries.is_empty());
    }

    /// 最近列表的图标按扩展名路由到工具，再由 descriptor 的语义图标决定；
    /// 宿主不再按工具 id 写死图标。
    #[test]
    fn recent_icon_follows_descriptor() {
        use std::path::Path;

        #[cfg(feature = "tool-viewer")]
        assert_eq!(
            icon_for_path(Path::new("a.png")),
            icon_name(ToolIcon::Image)
        );
        #[cfg(feature = "tool-video")]
        assert_eq!(
            icon_for_path(Path::new("a.mp4")),
            icon_name(ToolIcon::Video)
        );
        assert_eq!(icon_for_path(Path::new("a.txt")), icon_name(ToolIcon::File));
    }

    #[test]
    fn registrations_use_static_metadata() {
        let registrations = builtin_registrations();

        #[cfg(not(any(feature = "tool-viewer", feature = "tool-video")))]
        assert!(registrations.is_empty(), "没有工具时不应注册任何关联");

        #[cfg(feature = "tool-video")]
        {
            let video = registrations.iter().find(|r| r.prog_id == "VLite.Video");
            assert!(video.is_some());
            assert_eq!(
                video.map(|r| r.display_name.as_str()),
                Some("VLite 视频播放器")
            );
            assert!(
                video
                    .expect("视频注册项")
                    .extensions
                    .contains(&".mp4".to_string())
            );
        }

        #[cfg(feature = "tool-viewer")]
        {
            let image = registrations.iter().find(|r| r.prog_id == "VLite.Image");
            assert!(
                image
                    .expect("图片注册项")
                    .extensions
                    .contains(&".png".to_string())
            );
        }
    }

    #[test]
    fn claimable_comes_from_enabled_tools() {
        let claimed = claimable();
        #[cfg(feature = "tool-viewer")]
        {
            assert!(
                claimed
                    .iter()
                    .any(|(ext, prog)| ext == ".png" && prog == "VLite.Image")
            );
        }
        #[cfg(feature = "tool-video")]
        {
            assert!(
                claimed
                    .iter()
                    .any(|(ext, prog)| ext == ".mp4" && prog == "VLite.Video")
            );
            assert!(
                claimed
                    .iter()
                    .any(|(ext, prog)| ext == ".mkv" && prog == "VLite.Video")
            );
        }
        #[cfg(not(any(feature = "tool-viewer", feature = "tool-video")))]
        assert!(claimed.is_empty());
    }

    /// 宿主判断"能不能打开"只看 claimable 工具的扩展名：大小写不敏感。
    #[test]
    fn openable_follows_claimable_descriptors() {
        use std::path::Path;

        #[cfg(feature = "tool-viewer")]
        {
            assert!(openable(Path::new("a.PNG")));
            assert!(openable(Path::new("a.ico")));
        }

        #[cfg(feature = "tool-video")]
        {
            assert!(openable(Path::new("a.MP4")));
            assert!(openable(Path::new("b.mkv")));
        }

        #[cfg(not(feature = "tool-viewer"))]
        assert!(!openable(Path::new("a.png")));
        #[cfg(not(feature = "tool-video"))]
        assert!(!openable(Path::new("a.mp4")));

        assert!(!openable(Path::new("a.txt")));
        assert!(!openable(Path::new("无扩展名")));
    }

    /// 路由只看 claimable 的条目：视频 / 图片各归自己的工具。
    #[test]
    fn tool_for_routes_by_extension() {
        use std::path::Path;

        #[cfg(feature = "tool-viewer")]
        {
            assert_eq!(tool_for(Path::new("a.PNG")), Some("images"));
            assert_eq!(tool_for(Path::new("a.gif")), Some("images"));
        }
        #[cfg(feature = "tool-video")]
        {
            assert_eq!(tool_for(Path::new("a.MP4")), Some("video"));
            assert_eq!(tool_for(Path::new("b.mkv")), Some("video"));
        }
        #[cfg(not(feature = "tool-viewer"))]
        assert_eq!(tool_for(Path::new("a.png")), None);
        #[cfg(not(feature = "tool-video"))]
        assert_eq!(tool_for(Path::new("a.mp4")), None);

        assert_eq!(tool_for(Path::new("a.txt")), None);
        assert_eq!(tool_for(Path::new("无扩展名")), None);
    }
}
