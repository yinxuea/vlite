//! 同目录视频列表：按文件名排序、取相邻文件。
//!
//! 只回答两个问题：这个目录里有哪些视频、当前文件的上一个 / 下一个是谁。
//! 不碰 UI、不碰解码，所以能直接单测。
//!
//! ## 为什么按小写文件名排序
//!
//! Windows 的文件系统不分大小写，资源管理器排出来的顺序也是这个口径。
//! 用原始字节序排的话，`B.mp4` 会排到 `a.mp4` 前面——用户在文件夹里看到的
//! 顺序和播放器"下一个"的顺序对不上，会以为跳片了。

use std::path::{Path, PathBuf};

/// 文件名的排序键：小写。取不到文件名时退回整条路径。
fn sort_key(path: &Path) -> String {
    path.file_name()
        .map(|name| name.to_string_lossy().to_lowercase())
        .unwrap_or_else(|| path.to_string_lossy().to_lowercase())
}

/// 目录里所有通过 `accept` 的文件，按文件名排序。读不到目录时返回空表。
///
/// `accept` 由调用方给（通常是 `descriptor::is_video`），本模块不认识扩展名——
/// 认识格式的是工具，不是这个小工具。
pub(crate) fn siblings(dir: &Path, accept: impl Fn(&Path) -> bool) -> Vec<PathBuf> {
    let Ok(entries) = std::fs::read_dir(dir) else {
        return Vec::new();
    };
    let mut list: Vec<PathBuf> = entries
        .flatten()
        // 用 `entry.file_type()` 而不是 `path.is_file()`：前者取的是目录枚举时
        // 已经拿到的属性（Windows 上一次 FindNextFile 的结果），后者每个条目都要
        // 再开一次文件。目录里几千个文件时，翻页会明显卡一下。
        .filter(|entry| entry.file_type().is_ok_and(|kind| kind.is_file()))
        .map(|entry| entry.path())
        .filter(|path| accept(path))
        .collect();
    list.sort_by_key(|path| sort_key(path));
    list
}

/// 当前文件的上 / 下一个。`step` 为 `+1` / `-1`。
///
/// `wrap` 为真时到头回卷（连播用：最后一个之后回到第一个）；为假时到头返回
/// `None`（手动翻页用：用户按到边界就该停住，而不是莫名其妙跳回开头）。
/// 找不到当前文件（目录刚被改过）时也返回 `None`。
pub(crate) fn neighbor(
    list: &[PathBuf],
    current: &Path,
    step: isize,
    wrap: bool,
) -> Option<PathBuf> {
    if list.is_empty() || step == 0 {
        return None;
    }
    let key = sort_key(current);
    let index = list.iter().position(|path| sort_key(path) == key)? as isize;
    let len = list.len() as isize;
    let mut target = index + step;
    if target < 0 || target >= len {
        if !wrap {
            return None;
        }
        target = target.rem_euclid(len);
    }
    list.get(target as usize).cloned()
}

#[cfg(test)]
mod tests {
    use std::path::{Path, PathBuf};

    use super::{neighbor, siblings};

    fn list(names: &[&str]) -> Vec<PathBuf> {
        names.iter().map(PathBuf::from).collect()
    }

    /// 顺序按小写文件名：与资源管理器一致，大写文件不会跑到前面。
    #[test]
    fn siblings_sort_case_insensitively() {
        let dir = std::env::temp_dir().join(format!("vlite-siblings-{}", std::process::id()));
        let _ = std::fs::create_dir_all(&dir);
        for name in ["b.mp4", "A.mp4", "c.txt"] {
            let _ = std::fs::write(dir.join(name), b"");
        }
        let found = siblings(&dir, |p| {
            p.extension().and_then(|e| e.to_str()) == Some("mp4")
        });
        let names: Vec<String> = found
            .iter()
            .map(|p| p.file_name().unwrap().to_string_lossy().to_string())
            .collect();
        assert_eq!(names, vec!["A.mp4", "b.mp4"]);
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 正反向各走一步；到头不回卷时给 None，回卷时跳到另一端。
    #[test]
    fn neighbor_steps_and_wraps_only_when_asked() {
        let files = list(&["a.mp4", "b.mp4", "c.mp4"]);
        let b = Path::new("b.mp4");
        assert_eq!(neighbor(&files, b, 1, false), Some(PathBuf::from("c.mp4")));
        assert_eq!(neighbor(&files, b, -1, false), Some(PathBuf::from("a.mp4")));
        // 边界：不要求回卷就停住
        assert_eq!(neighbor(&files, Path::new("c.mp4"), 1, false), None);
        assert_eq!(neighbor(&files, Path::new("a.mp4"), -1, false), None);
        // 要求回卷就绕到另一端（连播靠这个）
        assert_eq!(
            neighbor(&files, Path::new("c.mp4"), 1, true),
            Some(PathBuf::from("a.mp4"))
        );
        assert_eq!(
            neighbor(&files, Path::new("a.mp4"), -1, true),
            Some(PathBuf::from("c.mp4"))
        );
    }

    /// 大小写不同也算同一个文件；不在表里 / 空表 / step=0 一律 None。
    #[test]
    fn neighbor_matches_case_insensitively_and_rejects_bad_input() {
        let files = list(&["A.mp4", "b.mp4"]);
        assert_eq!(
            neighbor(&files, Path::new("a.MP4"), 1, false),
            Some(PathBuf::from("b.mp4"))
        );
        assert_eq!(neighbor(&files, Path::new("zz.mp4"), 1, false), None);
        assert_eq!(neighbor(&[], Path::new("a.mp4"), 1, true), None);
        assert_eq!(neighbor(&files, Path::new("b.mp4"), 0, true), None);
    }
}
