//! 工具契约层：只有签名，没有实现（ARCHITECTURE 第 4 节）。
//!
//! 宿主与各工具 crate 同时依赖本 crate，于是工具只导出 `descriptor()`，
//! 不需要实现定义在宿主里的 trait —— 避免工具反向依赖宿主形成循环依赖。
//! `vlite-platform` 保持纯净，不因注册表而引入 gpui。
//!
//! **工具自描述**：一个工具需要宿主呈现的一切都从 [`ToolDescriptor`] 来——
//! 身份、语义图标、主窗口入口页文案、文件关联、快捷键表、类型化设置项
//! （开关 / 数值 / 选项）与可重置状态、命令行别名、旧字段迁移。宿主只按
//! descriptor 渲染与分发，不认识任何具体工具 id；新增工具 = 新建 crate +
//! 注册表一行 + feature 一行，不改宿主页面，也不往 `vlite-core::Config` 加字段
//! （工具私有状态走 `Config.tool_data`，读写由工具自己的 prefs 回调完成）。

// 契约层只有函数指针与纯数据结构，任何 unsafe 都属于越权。
#![forbid(unsafe_code)]

use std::path::Path;

use gpui_kit::App;

use vlite_core::config::Config;

use crate::shortcuts::ShortcutDef;

pub mod shortcuts;

/// 工具在宿主导航 / 仪表盘 / 最近列表里使用的语义图标。
///
/// 契约不直接暴露具体图标库的 `IconName`：宿主在 `tools::icon_name` 一处
/// 把语义图标映射成具体资源，换图标库不碰任何工具 crate。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum ToolIcon {
    /// 图片 / 相册
    Image,
    /// 视频
    Video,
    /// 文档 / 文本
    Document,
    /// 文件夹
    Folder,
    /// 网络 / 网页
    Globe,
    /// 终端 / 命令行
    Terminal,
    /// 通用文件
    File,
}

/// 工具在主窗口里的入口页描述。
///
/// 每个工具都有一个宿主入口页（导航项 + 工具卡片 + 「打开…」主操作）；
/// 页面本身由宿主按这些文案统一渲染，工具不写任何宿主 UI 代码。
#[derive(Clone, Copy, Debug)]
pub struct ToolPage {
    /// 页面顶栏副标题（一句话说明这个页面是干什么的）
    pub subtitle: &'static str,
    /// 入口卡片正文（比 `description` 更完整的一句介绍）
    pub intro: &'static str,
    /// 主操作按钮文案，如「打开图片…」
    pub action_label: &'static str,
}

/// 设置项当前值的类型化表示。
///
/// 契约不再写死 `bool`：开关、数值、等价选项是三种不同语义，宿主按
/// [`ToolSettingControl`] 选择对应控件渲染，工具只声明"值是什么、怎么改"。
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum ToolSettingValue {
    /// 开 / 关
    Toggle(bool),
    /// 数值（由控件按 `min/max/step` 夹取）
    Number(f32),
    /// 选项 id（对应 [`ToolChoice::id`]）
    Choice(&'static str),
}

/// 一个选项：稳定 id + 展示文案。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct ToolChoice {
    /// 稳定 id（写进配置/回调；不要随文案改）
    pub id: &'static str,
    /// 界面显示的文案
    pub label: &'static str,
}

/// 设置项的控件类型与读写回调。
///
/// 工具声明 `get` / `set` 各自操作自己 `tool_data` 里的偏好；宿主只按这里
/// 的 kind 渲染，不认识任何具体字段。
#[derive(Clone, Copy, Debug)]
pub enum ToolSettingControl {
    /// 布尔开关，渲染为 Switch
    Toggle {
        get: fn(&Config) -> bool,
        set: fn(&mut Config, bool),
    },
    /// 数值，渲染为带上下限的步进器；`unit` 可为空串
    Number {
        min: f32,
        max: f32,
        step: f32,
        unit: &'static str,
        get: fn(&Config) -> f32,
        set: fn(&mut Config, f32),
    },
    /// 互斥选项，渲染为单选项组
    Choice {
        choices: &'static [ToolChoice],
        get: fn(&Config) -> &'static str,
        set: fn(&mut Config, &'static str),
    },
}

impl ToolSettingControl {
    /// 读取当前值。
    pub fn value(&self, config: &Config) -> ToolSettingValue {
        match *self {
            Self::Toggle { get, .. } => ToolSettingValue::Toggle(get(config)),
            Self::Number { get, .. } => ToolSettingValue::Number(get(config)),
            Self::Choice { get, .. } => ToolSettingValue::Choice(get(config)),
        }
    }

    /// 写回新值；类型不匹配时忽略（宿主只会按本控件类型传值）。
    pub fn set(&self, config: &mut Config, value: ToolSettingValue) {
        match (*self, value) {
            (Self::Toggle { set, .. }, ToolSettingValue::Toggle(v)) => set(config, v),
            (Self::Number { set, .. }, ToolSettingValue::Number(v)) => set(config, v),
            (Self::Choice { set, .. }, ToolSettingValue::Choice(v)) => set(config, v),
            _ => {}
        }
    }
}

/// 一个由工具自己声明的设置项。
///
/// 宿主只按这张表渲染并写回 `Config`（工具通过 `Config::tool_data` 的
/// 回调读写自己的偏好），不认识具体字段；工具窗口读的也是同一份配置，
/// 所以设置页与工具行为不会分叉。
#[derive(Clone, Copy, Debug)]
pub struct ToolSetting {
    /// 稳定 id（控件 id 与设置定位都用它，工具内唯一，不要随文案改）
    pub key: &'static str,
    /// 设置页标题
    pub label: &'static str,
    /// 设置页说明（与标题同行显示，窄窗口下可省略）
    pub note: &'static str,
    /// 控件类型与读写回调
    pub control: ToolSettingControl,
}

impl ToolSetting {
    /// 读取当前值（等价于 `self.control.value(config)`）。
    pub fn value(&self, config: &Config) -> ToolSettingValue {
        self.control.value(config)
    }

    /// 写回新值（等价于 `self.control.set(config, value)`）。
    pub fn set_value(&self, config: &mut Config, value: ToolSettingValue) {
        self.control.set(config, value);
    }
}

/// 一个可重置的持久化工具状态（如窗口尺寸记忆）。
///
/// 与设置项分开：它不是开关，而是"显示当前记忆值 + 一键恢复默认"的维护动作。
#[derive(Clone, Copy, Debug)]
pub struct ToolReset {
    /// 稳定 id（控件 id 用，工具内唯一）
    pub key: &'static str,
    /// 维护行标签
    pub label: &'static str,
    /// 当前值的展示文案
    pub value: fn(&Config) -> String,
    /// 恢复默认值（宿主负责落盘与刷新）
    pub reset: fn(&mut Config),
}

/// 一个可由宿主注册表发现的工具。
#[derive(Clone, Copy, Debug)]
pub struct ToolDescriptor {
    /// 稳定 id（配置、安装清单、宿主页面路由都用它）
    pub id: &'static str,
    /// 界面显示名
    pub name: &'static str,
    /// 文件关联集成页的导航名，如「图片集成」。宿主按它生成侧栏项，
    /// 不再把所有工具的关联塞进同一页。
    pub integration_name: &'static str,
    /// 只写当前真的能用的能力（ROADMAP A4）
    pub description: &'static str,
    /// 宿主导航 / 卡片 / 最近列表用的语义图标
    pub icon: ToolIcon,
    /// 主窗口入口页的文案
    pub page: ToolPage,
    /// 可接管的扩展名，不含前导点
    pub extensions: &'static [&'static str],
    /// 文件关联注册用的 ProgID（同时是文件关联调用的子命令名）
    pub prog_id: &'static str,
    /// `true` 表示可以自动接管扩展名；尚未实现的工具必须是 `false`
    pub claimable: bool,
    /// 快捷键作用域 id（配置里按 `<scope>.<action>` 存键位覆盖）。
    ///
    /// 必须与宿主、与其它工具都不同——相同等于两个功能抢同一套键位，
    /// 那就回到了"共用一张表"。宿主有单测钉住唯一性。
    pub scope: &'static str,
    /// 设置页快捷键卡片的说明（告诉用户这套键位在哪个窗口生效）
    pub shortcut_note: &'static str,
    /// 本工具**自己的**快捷键表。
    ///
    /// 宿主拿它渲染设置页，工具拿它做按键匹配，两份读的是同一份数据：
    /// 设置里写了、按了没反应这种裂缝不会出现。
    pub shortcuts: &'static [ShortcutDef],
    /// 本工具自己声明的设置项；宿主按表渲染，不写死字段
    pub settings: &'static [ToolSetting],
    /// 本工具自己声明的可重置状态
    pub resets: &'static [ToolReset],
    /// 命令行 / 文件关联点名的别名（如 `--play`）。
    ///
    /// `prog_id` 由宿主自动识别，不用在这里重复写；别名只用于兼容
    /// 短参数与历史习惯。命中后直接打开本工具，不再走扩展名路由。
    pub cli_aliases: &'static [&'static str],
    /// 把旧版平铺在 `config.json` 顶层的本工具字段认领进 `tool_data`。
    ///
    /// 一次性迁移：旧键名只有工具自己认识，core 只负责在 load 时暂存
    /// （见 `vlite_core::config::Config::take_legacy`）。返回是否有改动，
    /// 宿主启动时调用并写回。新工具没有历史字段时给一个返回 `false` 的空函数。
    pub migrate: fn(&mut Config) -> bool,
    /// `None` = 弹对话框选文件；`Some(path)` = 直接打开
    pub open: fn(Option<&Path>, &mut App),
}

// 为什么是编译期函数指针，不是 `Box<dyn Tool>`（ARCHITECTURE 第 4 节）：
// 1. 静态分发：无 vtable、无堆分配，编译期就能单态化。
// 2. 避开生命周期地狱：`dyn Tool` 的方法带 `&mut Context` 会把 Send/Sync
//    约束一路传播到 GPUI 的窗口闭包，这是 Rust GUI 里最常见的编译错误来源。
// 3. 工具不依赖宿主：工具 crate 只导出 `descriptor()`，不必实现宿主 trait
//    —— 否则工具反向依赖 `vlite-app`，形成循环依赖。

#[cfg(test)]
mod tests {
    use super::*;

    fn num_get(config: &Config) -> f32 {
        config.recent_limit as f32
    }

    fn num_set(config: &mut Config, value: f32) {
        config.recent_limit = value.max(1.0) as usize;
    }

    fn choice_get(config: &Config) -> &'static str {
        if config.check_associations {
            "on"
        } else {
            "off"
        }
    }

    fn choice_set(config: &mut Config, value: &'static str) {
        config.check_associations = value == "on";
    }

    const CHOICES: &[ToolChoice] = &[
        ToolChoice {
            id: "on",
            label: "开",
        },
        ToolChoice {
            id: "off",
            label: "关",
        },
    ];

    /// 数值控件：value/set 走同一对回调，类型不匹配的写入被忽略。
    #[test]
    fn number_control_round_trips_and_ignores_wrong_kind() {
        let control = ToolSettingControl::Number {
            min: 1.0,
            max: 50.0,
            step: 1.0,
            unit: "条",
            get: num_get,
            set: num_set,
        };
        let mut config = Config::default();
        assert_eq!(
            control.value(&config),
            ToolSettingValue::Number(config.recent_limit as f32)
        );
        control.set(&mut config, ToolSettingValue::Number(12.0));
        assert_eq!(config.recent_limit, 12);
        control.set(&mut config, ToolSettingValue::Toggle(false));
        assert_eq!(config.recent_limit, 12, "错误类型不应改动配置");
    }

    /// 选项控件：写入选项 id 后能读回同一个 id；未知类型忽略。
    #[test]
    fn choice_control_round_trips_and_ignores_wrong_kind() {
        let control = ToolSettingControl::Choice {
            choices: CHOICES,
            get: choice_get,
            set: choice_set,
        };
        let mut config = Config::default();
        assert_eq!(control.value(&config), ToolSettingValue::Choice("on"));
        control.set(&mut config, ToolSettingValue::Choice("off"));
        assert_eq!(control.value(&config), ToolSettingValue::Choice("off"));
        control.set(&mut config, ToolSettingValue::Number(1.0));
        assert_eq!(control.value(&config), ToolSettingValue::Choice("off"));
    }
}
