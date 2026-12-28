//! 查看器私有偏好：存进 `Config.tool_data["images"]`，不占宿主 Config 字段。
//!
//! 窗口几何、界面带显隐、缩略图条高度等只属于本工具；core 只提供按工具 id
//! 存取的 KV 槽位（`tool_data` / `set_tool_data`），不认识这些字段。
//!
//! 旧版把 `viewer_*` / `image_fit` 平铺在 `config.json` 顶层：这里在
//! [`migrate`] 里按旧键名认领一次，之后只读写 `tool_data`。

use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use vlite_core::config::Config;

use crate::viewer::{STRIP_HEIGHT, STRIP_HEIGHT_MAX, STRIP_HEIGHT_MIN};

/// 本工具在 `Config.tool_data` 里的 key，与工具 id 一致。
pub(crate) const TOOL_ID: &str = "images";

/// 查看器自己的持久化状态。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct ViewerPrefs {
    /// 新打开的图先按窗口显示（适应窗口），而不是 1:1。
    pub fit: bool,
    /// 上次关窗时的窗口位置（只在窗口态记）。
    pub pos: Option<(f32, f32)>,
    /// 记忆的窗口尺寸（逻辑像素）。
    pub size: Option<(f32, f32)>,
    /// 缩略图条是否显示。
    pub strip: bool,
    /// 缩略图条高度（逻辑像素），拖上边缘调整。
    pub strip_height: f32,
    /// 底部完整地址栏是否显示。
    pub pathbar: bool,
    /// 手动翻页是否到末尾回卷。
    pub wrap_nav: bool,
    /// 滚轮分工：`true` = Ctrl+滚轮缩放，`false` = 滚轮直接缩放。
    pub ctrl_wheel_zoom: bool,
    /// 是否已经问过"滚轮怎么用"（首次引导只弹一次）。
    pub wheel_prompted: bool,
}

impl Default for ViewerPrefs {
    fn default() -> Self {
        Self {
            fit: true,
            pos: None,
            size: None,
            strip: true,
            strip_height: STRIP_HEIGHT,
            pathbar: true,
            wrap_nav: true,
            ctrl_wheel_zoom: true,
            wheel_prompted: false,
        }
    }
}

impl ViewerPrefs {
    /// 缩略图条高度的边界与旧配置补值。
    ///
    /// 0 / NaN / Inf 来自手改配置或旧版缺字段：退回默认 84；
    /// 超范围的夹进 [MIN, MAX]，免得把画布挤没。
    fn sanitize(&mut self) {
        if !self.strip_height.is_finite() || self.strip_height <= 0. {
            self.strip_height = STRIP_HEIGHT;
        } else {
            self.strip_height = self.strip_height.clamp(STRIP_HEIGHT_MIN, STRIP_HEIGHT_MAX);
        }
    }
}

/// 读取查看器偏好（已做边界校正）。没有记录时返回默认值。
pub fn get(config: &Config) -> ViewerPrefs {
    let mut prefs: ViewerPrefs = config.tool_data(TOOL_ID);
    prefs.sanitize();
    prefs
}

/// 读-改-写查看器偏好。
pub fn update(config: &mut Config, change: impl FnOnce(&mut ViewerPrefs)) {
    let mut prefs = get(config);
    change(&mut prefs);
    config.set_tool_data(TOOL_ID, &prefs);
}

/// 取走旧版顶层字段；类型对不上时保留默认值但同样视为已认领。
fn take<T: DeserializeOwned>(config: &mut Config, key: &str, out: &mut T) -> bool {
    let Some(value) = config.take_legacy(key) else {
        return false;
    };
    if let Ok(parsed) = serde_json::from_value(value) {
        *out = parsed;
    }
    true
}

/// 把旧版平铺字段迁进 `tool_data["images"]`。返回是否有改动。
pub fn migrate(config: &mut Config) -> bool {
    let mut prefs = get(config);
    let changed = [
        take(config, "image_fit", &mut prefs.fit),
        take(config, "viewer_pos", &mut prefs.pos),
        take(config, "viewer_size", &mut prefs.size),
        take(config, "viewer_strip", &mut prefs.strip),
        take(config, "viewer_strip_height", &mut prefs.strip_height),
        take(config, "viewer_pathbar", &mut prefs.pathbar),
        take(config, "viewer_wrap_nav", &mut prefs.wrap_nav),
        take(config, "viewer_ctrl_wheel_zoom", &mut prefs.ctrl_wheel_zoom),
        take(config, "viewer_wheel_prompted", &mut prefs.wheel_prompted),
    ]
    .into_iter()
    .any(|hit| hit);
    if changed {
        prefs.sanitize();
        config.set_tool_data(TOOL_ID, &prefs);
    }
    changed
}

#[cfg(test)]
mod tests {
    use super::{get, migrate, update};
    use vlite_core::config::Config;

    /// 默认值：界面带都显示、滚轮 Ctrl 缩放、引导未问过。
    #[test]
    fn defaults_match_legacy_behaviour() {
        let p = get(&Config::default());
        assert!(p.fit);
        assert!(p.strip);
        assert_eq!(p.strip_height, 84.0);
        assert!(p.pathbar);
        assert!(p.wrap_nav);
        assert!(p.ctrl_wheel_zoom);
        assert!(!p.wheel_prompted);
    }

    /// 手改的非法高度要夹回合法范围，不能把画布挤没。
    #[test]
    fn strip_height_is_sanitized() {
        let mut c = Config::default();
        update(&mut c, |p| p.strip_height = 9999.0);
        assert_eq!(get(&c).strip_height, 160.0);
        update(&mut c, |p| p.strip_height = 0.0);
        assert_eq!(get(&c).strip_height, 84.0);
        update(&mut c, |p| p.strip_height = 10.0);
        assert_eq!(get(&c).strip_height, 56.0);
    }

    /// 旧版顶层字段一次性迁进 tool_data，且认领后不残留。
    #[test]
    fn migrates_legacy_flat_fields() {
        let mut config = Config::parse(
            r#"{
                "image_fit": false,
                "viewer_strip": false,
                "viewer_strip_height": 120.0,
                "viewer_wrap_nav": false,
                "viewer_ctrl_wheel_zoom": false,
                "viewer_wheel_prompted": true,
                "viewer_pos": [10.0, 20.0]
            }"#,
        )
        .expect("旧配置可解析");
        assert!(migrate(&mut config), "有旧字段应报告改动");
        let p = get(&config);
        assert!(!p.fit);
        assert!(!p.strip);
        assert_eq!(p.strip_height, 120.0);
        assert!(!p.wrap_nav);
        assert!(!p.ctrl_wheel_zoom);
        assert!(p.wheel_prompted);
        assert_eq!(p.pos, Some((10.0, 20.0)));
        // 认领后再调不应再报改动
        assert!(!migrate(&mut config));
    }
}
