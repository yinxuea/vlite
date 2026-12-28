//! 播放器私有状态：窗口几何、音量、倍速、连播、全屏与续播进度。
//!
//! 存在 `Config.tool_data["video"]` 下，由本 crate 自己声明结构；`vlite-core`
//! 只提供通用 KV 存取，不认识任何视频字段。旧版平铺在 `config.json` 顶层的
//! `video_*` 字段由 [`migrate`] 一次性认领。

use std::path::Path;

use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use vlite_core::config::Config;

/// 本工具在 `Config.tool_data` 里的 key，与工具 id 一致。
pub(crate) const TOOL_ID: &str = "video";

/// 播过这么久才值得续播：片头看几秒就关，不该记住。
const MIN_RECORD_SECONDS: f64 = 10.0;
/// 到这个比例就算看完，记录删除，下次从头开始。
const FINISH_RATIO: f64 = 0.95;
/// 30 天没打开过的记录没有意义。
const PROGRESS_TTL_SECS: u64 = 30 * 24 * 3600;
/// 上限 200 条，超了淘汰最久没更新的。
const PROGRESS_MAX: usize = 200;

/// 一个文件的续播进度。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct VideoProgress {
    /// 上次停止位置（秒）
    pub seconds: f64,
    /// 文件总时长（秒），用于算完成比例
    pub duration: f64,
    /// 最后更新时间（Unix 秒）
    pub updated_at: u64,
}

/// 播放器自己的持久化偏好与进度。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct VideoPrefs {
    /// 上次关窗时的窗口位置。
    pub pos: Option<(f32, f32)>,
    /// 记忆的窗口尺寸（逻辑像素）。
    pub size: Option<(f32, f32)>,
    /// 音量 0–1。静音是窗口内状态，不持久化。
    pub volume: f32,
    /// 倍速档（0.25–3×）。数组外的值在开窗时夹回合法档位。
    pub rate: f32,
    /// 播完是否自动播同目录下一个视频（列表循环）。
    pub loop_play: bool,
    /// 上次关窗时是否全屏，下次开窗沿用。
    pub fullscreen: bool,
    /// 按文件路径记的续播进度，key 由 [`progress_key`] 规范化。
    pub progress: std::collections::BTreeMap<String, VideoProgress>,
}

impl Default for VideoPrefs {
    fn default() -> Self {
        Self {
            pos: None,
            size: None,
            volume: 1.0,
            rate: 1.0,
            loop_play: false,
            fullscreen: false,
            progress: std::collections::BTreeMap::new(),
        }
    }
}

impl VideoPrefs {
    /// 读取时把手改/旧版留下的越界音量夹回 0–1。
    fn sanitize(&mut self) {
        if !self.volume.is_finite() {
            self.volume = 1.0;
        }
        self.volume = self.volume.clamp(0.0, 1.0);
    }

    /// 续播位置。只返回「值得继续」的记录：不过短、没看完、没过期。
    pub fn resume(&self, path: &Path, now: u64) -> Option<f64> {
        let entry = self.progress.get(&progress_key(path))?;
        let fresh = now.saturating_sub(entry.updated_at) <= PROGRESS_TTL_SECS;
        let ratio = if entry.duration > 0.0 {
            entry.seconds / entry.duration
        } else {
            0.0
        };
        (fresh && entry.seconds >= MIN_RECORD_SECONDS && ratio < FINISH_RATIO)
            .then_some(entry.seconds)
    }

    /// 记录进度；不值得记或已看完时删除旧记录。
    pub fn record(&mut self, path: &Path, seconds: f64, duration: f64, now: u64) {
        let ratio = if duration > 0.0 {
            seconds / duration
        } else {
            0.0
        };
        let key = progress_key(path);
        if seconds < MIN_RECORD_SECONDS || ratio >= FINISH_RATIO {
            self.progress.remove(&key);
            return;
        }
        self.progress.insert(
            key,
            VideoProgress {
                seconds,
                duration,
                updated_at: now,
            },
        );
        self.prune(now);
    }

    /// 过期与超额清理。按 updated_at 淘汰最旧的。
    pub fn prune(&mut self, now: u64) {
        self.progress
            .retain(|_, e| now.saturating_sub(e.updated_at) <= PROGRESS_TTL_SECS);
        while self.progress.len() > PROGRESS_MAX {
            let Some(oldest) = self
                .progress
                .iter()
                .min_by_key(|(_, e)| e.updated_at)
                .map(|(k, _)| k.clone())
            else {
                break;
            };
            self.progress.remove(&oldest);
        }
    }
}

/// 续播记录的 key：Windows 路径大小写不敏感，统一小写避免同一个文件记两条。
pub fn progress_key(path: &Path) -> String {
    path.to_string_lossy().to_lowercase()
}

/// 读取播放器状态（音量已校正）。没有记录时返回默认值。
pub fn get(config: &Config) -> VideoPrefs {
    let mut prefs: VideoPrefs = config.tool_data(TOOL_ID);
    prefs.sanitize();
    prefs
}

/// 读-改-写播放器状态。
pub fn update(config: &mut Config, change: impl FnOnce(&mut VideoPrefs)) {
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

/// 把旧版平铺字段迁进 `tool_data["video"]`。返回是否有改动。
pub fn migrate(config: &mut Config) -> bool {
    let mut prefs = get(config);
    let changed = [
        take(config, "video_pos", &mut prefs.pos),
        take(config, "video_size", &mut prefs.size),
        take(config, "video_volume", &mut prefs.volume),
        take(config, "video_rate", &mut prefs.rate),
        take(config, "video_loop", &mut prefs.loop_play),
        take(config, "video_fullscreen", &mut prefs.fullscreen),
        take(config, "video_progress", &mut prefs.progress),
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
    use std::path::Path;

    use super::{get, migrate, progress_key, update, VideoPrefs};
    use vlite_core::config::Config;

    #[test]
    fn defaults_are_neutral() {
        let p = get(&Config::default());
        assert_eq!(p.volume, 1.0);
        assert_eq!(p.rate, 1.0, "默认 1×，别替用户选倍速");
        assert!(!p.loop_play, "默认不连播：不替用户决定下一集");
        assert!(!p.fullscreen, "默认不全屏：第一次用从窗口态开始");
        assert!(p.pos.is_none());
        assert!(p.size.is_none());
        assert!(p.progress.is_empty());
    }

    #[test]
    fn progress_records_only_meaningful_positions() {
        let mut p = VideoPrefs::default();
        let path = Path::new("C:/Media/A.MP4");
        // 看不到 10 秒：不记
        p.record(path, 9.9, 120.0, 1_000);
        assert!(p.progress.is_empty());
        // 正常位置：记
        p.record(path, 30.0, 120.0, 1_010);
        assert_eq!(p.progress.len(), 1);
        // 超过 95%：视为看完，记录删除
        p.record(path, 115.0, 120.0, 1_020);
        assert!(p.progress.is_empty());
    }

    #[test]
    fn resume_rejects_short_stale_and_finished_entries() {
        let now = 2_000_000u64;
        let path = Path::new("C:/Media/B.mkv");
        let mut p = VideoPrefs::default();
        p.record(path, 30.0, 120.0, now);
        assert_eq!(p.resume(path, now), Some(30.0));
        // 过期（31 天）
        assert_eq!(p.resume(path, now + 31 * 24 * 3600), None);
        // 已完成
        p.record(path, 30.0, 120.0, now);
        p.record(path, 118.0, 120.0, now);
        assert_eq!(p.resume(path, now), None);
    }

    #[test]
    fn progress_key_is_case_insensitive() {
        assert_eq!(
            progress_key(Path::new("C:\\Media\\A.MP4")),
            progress_key(Path::new("c:\\media\\a.mp4"))
        );
    }

    #[test]
    fn progress_is_lru_capped() {
        let mut p = VideoPrefs::default();
        for i in 0..201u64 {
            let path = format!("C:/Media/{i}.mp4");
            p.record(Path::new(&path), 30.0, 120.0, 1_000 + i);
        }
        assert_eq!(p.progress.len(), 200);
        // 最旧的 0.mp4 被淘汰，最新的 200.mp4 还在
        assert!(!p.progress.contains_key("c:/media/0.mp4"));
        assert!(p.progress.contains_key("c:/media/200.mp4"));
    }

    #[test]
    fn progress_prunes_by_ttl() {
        let now = 10_000_000u64;
        let mut p = VideoPrefs::default();
        p.record(
            Path::new("C:/Media/old.mp4"),
            30.0,
            120.0,
            now - 31 * 24 * 3600,
        );
        p.prune(now);
        assert!(p.progress.is_empty());
    }

    /// 旧版顶层 `video_*` 字段一次性迁进 tool_data；音量越界顺手校正。
    #[test]
    fn migrates_legacy_flat_fields() {
        let mut config = Config::parse(
            r#"{
                "video_pos": [40.0, 50.0],
                "video_size": [960.0, 540.0],
                "video_volume": 1.5,
                "video_rate": 1.5,
                "video_loop": true,
                "video_fullscreen": true,
                "video_progress": {
                    "c:/media/a.mp4": {"seconds": 42.0, "duration": 120.0, "updated_at": 7}
                }
            }"#,
        )
        .expect("旧配置可解析");
        assert!(migrate(&mut config), "有旧字段应报告改动");
        let p = get(&config);
        assert_eq!(p.pos, Some((40.0, 50.0)));
        assert_eq!(p.size, Some((960.0, 540.0)));
        assert_eq!(p.volume, 1.0, "越界音量应夹回 1.0");
        assert_eq!(p.rate, 1.5);
        assert!(p.loop_play);
        assert!(p.fullscreen);
        assert_eq!(p.progress.len(), 1);
        assert!(!migrate(&mut config), "认领后不应再报告改动");
    }

    /// 改状态后通过 Config 往返仍然是同一份数据。
    #[test]
    fn update_round_trips_through_config() {
        let mut c = Config::default();
        update(&mut c, |p| {
            p.volume = 0.5;
            p.loop_play = true;
        });
        assert_eq!(get(&c).volume, 0.5);
        assert!(get(&c).loop_play);
    }
}
