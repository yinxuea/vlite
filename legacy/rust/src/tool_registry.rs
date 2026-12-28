//! 运行时工具注册表：宿主只认 id，不认具体工具 crate。
//!
//! 契约 `ToolDescriptor` 定义在 `vlite-tool-api`（ARCHITECTURE 第 4 节），
//! 工具 crate 导出 `descriptor()`，宿主在这里收集成函数指针数组。
//! 新工具 = 加一个 crate + 在 `TOOLS` 加一行 + 在 Cargo feature 里挂上；
//! 宿主页面、导航和主窗口代码都不用改。

use std::path::Path;

use gpui_kit::App;
use vlite_tool_api::ToolDescriptor;

/// 已启用的工具 crate。每个条目都是编译期函数指针，无 vtable、无堆分配。
/// 顺序即仪表盘卡片顺序。
pub const TOOLS: &[fn() -> ToolDescriptor] = &[
    #[cfg(feature = "tool-viewer")]
    tool_viewer::descriptor,
    #[cfg(feature = "tool-video")]
    tool_video::descriptor,
];

/// 曾经随 VLite 发布过、但当前构建可能未启用的工具命令（ProgID / 别名 / 工具 id）。
///
/// **只用于诊断**：旧文件关联或旧快捷方式点名了一个没编进来的工具时，给界面
/// 一句可见的"该工具未启用"，而不是悄悄打开主窗口。正常路由永远先走
/// `TOOLS` 里的已启用 descriptor；只有匹配不到时才查这张表。
///
/// 已启用工具不需要登记；只有被禁用/移除后仍可能留有旧 ProgID 关联的工具，
/// 以及对应工具 id（`--open <id>` 用）才放进来。
const KNOWN_TOOL_COMMANDS: &[(&str, &str)] = &[
    ("VLite.Video", "视频播放器"),
    ("--play", "视频播放器"),
    ("play", "视频播放器"),
    ("video", "视频播放器"),
    ("VLite.Image", "图片查看器"),
    ("--view", "图片查看器"),
    ("view", "图片查看器"),
    ("images", "图片查看器"),
];

/// 命令名对应的已知工具显示名；未登记返回 `None`。
pub fn known_tool_name(cmd: &str) -> Option<&'static str> {
    KNOWN_TOOL_COMMANDS
        .iter()
        .find(|(name, _)| name.eq_ignore_ascii_case(cmd))
        .map(|(_, display)| *display)
}

/// 注册表中全部条目，顺序即仪表盘卡片顺序。
pub fn all_descriptors() -> Vec<ToolDescriptor> {
    TOOLS.iter().map(|factory| factory()).collect()
}

/// 按稳定 id 查工具。图标、页面等呈现细节由宿主按 id 映射，不在 descriptor 里。
pub fn find(id: &str) -> Option<ToolDescriptor> {
    all_descriptors().into_iter().find(|d| d.id == id)
}

/// 统一分发入口。工具未启用时给提示，不再产生编译期硬依赖。
pub fn open(id: &str, path: Option<&Path>, app: &mut App) {
    match find(id) {
        Some(descriptor) => (descriptor.open)(path, app),
        None => {
            let message = format!("工具 {id} 未启用（构建时未打开对应 feature）");
            vlite_core::log::warn(message.clone());
            eprintln!("{message}");
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{all_descriptors, find};

    /// 注册表内容必须与构建时打开的 feature 一一对应，顺序固定。
    #[test]
    fn descriptors_follow_enabled_features() {
        let ids: Vec<&str> = all_descriptors().iter().map(|d| d.id).collect();
        let mut sorted = ids.clone();
        sorted.sort_unstable();
        sorted.dedup();
        assert_eq!(ids.len(), sorted.len(), "id 必须唯一");

        #[cfg(all(feature = "tool-viewer", feature = "tool-video"))]
        assert_eq!(ids, ["images", "video"]);
        #[cfg(all(not(feature = "tool-viewer"), feature = "tool-video"))]
        assert_eq!(ids, ["video"]);
        #[cfg(all(feature = "tool-viewer", not(feature = "tool-video")))]
        assert_eq!(ids, ["images"]);
        #[cfg(not(any(feature = "tool-viewer", feature = "tool-video")))]
        assert!(ids.is_empty(), "没有任何工具启用时注册表为空：{ids:?}");
    }

    /// 视频条目来自工具 crate，播放核心已可用，`claimable = true`。
    #[cfg(feature = "tool-video")]
    #[test]
    fn video_descriptor_is_well_formed() {
        let video = find("video").expect("视频条目应存在");
        assert_eq!(video.prog_id, "VLite.Video");
        assert_eq!(video.scope, "video");
        assert_eq!(video.extensions, &["mp4", "mkv"]);
        assert!(video.claimable, "播放器已可用，必须能接管 .mp4/.mkv");
    }

    #[test]
    fn unknown_tool_is_absent() {
        assert!(find("pdf").is_none());
        assert!(find("VLite.Image").is_none());
    }

    /// 自描述字段必须齐全且内部自洽：宿主只按 descriptor 渲染，
    /// 任何空字段 / 重复 key 都会在界面上变成空卡片或互相覆盖的开关。
    #[test]
    fn descriptors_are_self_describing() {
        use std::collections::HashSet;

        let mut commands: HashSet<String> = HashSet::new();
        let mut setting_keys: HashSet<&str> = HashSet::new();
        let mut reset_keys: HashSet<&str> = HashSet::new();

        for d in all_descriptors() {
            assert!(!d.id.is_empty() && !d.name.is_empty(), "身份字段不能为空");
            assert!(!d.integration_name.is_empty(), "{} 缺少集成页导航名", d.id);
            assert!(!d.description.is_empty(), "{} 缺少描述", d.id);
            assert!(!d.page.subtitle.is_empty(), "{} 缺少页面副标题", d.id);
            assert!(!d.page.intro.is_empty(), "{} 缺少入口页说明", d.id);
            assert!(!d.page.action_label.is_empty(), "{} 缺少主操作文案", d.id);
            assert!(!d.shortcut_note.is_empty(), "{} 缺少快捷键说明", d.id);
            assert!(!d.prog_id.is_empty(), "{} 缺少 ProgID", d.id);
            assert!(
                d.extensions
                    .iter()
                    .all(|e| !e.is_empty() && !e.starts_with('.')),
                "{} 的扩展名不能为空或带前导点",
                d.id
            );

            // ProgID 与命令行别名是同一命名空间：互相撞名会点到别的工具
            for cmd in std::iter::once(d.prog_id).chain(d.cli_aliases.iter().copied()) {
                assert!(!cmd.is_empty(), "{} 有空的命令行名", d.id);
                assert!(
                    commands.insert(cmd.to_ascii_lowercase()),
                    "命令行名 {cmd} 重复"
                );
            }

            let config = vlite_core::config::Config::default();
            for s in d.settings {
                assert!(
                    !s.key.is_empty() && !s.label.is_empty() && !s.note.is_empty(),
                    "{} 的设置项字段不完整",
                    d.id
                );
                assert!(
                    setting_keys.insert(s.key),
                    "设置项 key {} 重复（Switch 控件 id 会撞）",
                    s.key
                );
                check_setting_control(d.id, s, &config);
            }
            for r in d.resets {
                assert!(
                    !r.key.is_empty() && !r.label.is_empty(),
                    "{} 的重置项字段不完整",
                    d.id
                );
                assert!(reset_keys.insert(r.key), "重置项 key {} 重复", r.key);
            }
        }
    }

    /// 作用域 id 必须唯一且非空：配置按 `<scope>.<action>` 存键位，
    /// 两个工具共用一个作用域等于它们开始共享键位——正是要避免的事。
    #[test]
    fn shortcut_scopes_are_unique() {
        let mut scopes: Vec<&str> = all_descriptors().iter().map(|d| d.scope).collect();
        assert!(scopes.iter().all(|s| !s.is_empty()), "作用域 id 不能为空");
        assert!(
            !scopes.contains(&vlite_tool_api::shortcuts::HOST_SCOPE),
            "工具不能占用宿主的作用域 id"
        );
        let total = scopes.len();
        scopes.sort_unstable();
        scopes.dedup();
        assert_eq!(scopes.len(), total, "作用域 id 必须唯一");
    }

    /// 设置项控件必须自洽：数值上下限合法且默认值在范围内；选项非空且不重复，
    /// 默认值必须是其中一个选项——否则设置页会渲染出空白/不可达状态。
    fn check_setting_control(
        tool_id: &str,
        setting: &vlite_tool_api::ToolSetting,
        config: &vlite_core::config::Config,
    ) {
        use std::collections::HashSet;
        use vlite_tool_api::{ToolSettingControl, ToolSettingValue};
        let value = setting.value(config);
        match setting.control {
            ToolSettingControl::Toggle { .. } => {
                assert!(
                    matches!(value, ToolSettingValue::Toggle(_)),
                    "{tool_id}/{} 开关值类型不符",
                    setting.key
                );
            }
            ToolSettingControl::Number { min, max, step, .. } => {
                assert!(
                    min < max && step > 0.0 && step.is_finite(),
                    "{tool_id}/{} 数值范围或步长非法",
                    setting.key
                );
                match value {
                    ToolSettingValue::Number(v) => assert!(
                        (min..=max).contains(&v),
                        "{tool_id}/{} 默认值 {v} 超出 [{min}, {max}]",
                        setting.key
                    ),
                    other => panic!("{tool_id}/{} 数值项值类型不符：{other:?}", setting.key),
                }
            }
            ToolSettingControl::Choice { choices, .. } => {
                assert!(!choices.is_empty(), "{tool_id}/{} 没有选项", setting.key);
                let mut ids = HashSet::new();
                for c in choices {
                    assert!(!c.id.is_empty() && !c.label.is_empty());
                    assert!(ids.insert(c.id), "{tool_id}/{} 选项 id 重复", setting.key);
                }
                match value {
                    ToolSettingValue::Choice(id) => {
                        assert!(
                            ids.contains(id),
                            "{tool_id}/{} 默认值不在选项里",
                            setting.key
                        )
                    }
                    other => panic!("{tool_id}/{} 选项项值类型不符：{other:?}", setting.key),
                }
            }
        }
    }
}
