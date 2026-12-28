//! 文件名的自然排序与展示：数字段按数值比较，路径统一成 Windows 写法。

use std::cmp::Ordering;
use std::path::Path;

/// 字符串切成"数字段 / 文本段"
#[derive(Debug, PartialEq, Eq)]
enum Segment {
    Num(u64),
    Text(String),
}

fn segments(s: &str) -> Vec<Segment> {
    let mut out = Vec::new();
    let mut buf = String::new();
    let mut in_digits = false;

    for ch in s.chars() {
        let is_digit = ch.is_ascii_digit();
        if is_digit != in_digits && !buf.is_empty() {
            out.push(finish_segment(&buf, in_digits));
            buf.clear();
        }
        in_digits = is_digit;
        buf.push(ch);
    }
    if !buf.is_empty() {
        out.push(finish_segment(&buf, in_digits));
    }
    out
}

fn finish_segment(buf: &str, in_digits: bool) -> Segment {
    if in_digits {
        // 超长数字段按"极大值"处理，避免溢出时排序错乱
        Segment::Num(buf.parse::<u64>().unwrap_or(u64::MAX))
    } else {
        Segment::Text(buf.to_lowercase())
    }
}

/// 自然序比较：`2.png` 排在 `10.png` 前面。
///
/// 纯字典序把数字当字符比，`10` 会跑到 `9` 前面——这是文件列表里最容易
/// 被用户一眼看出的错误。数字段按数值比，其余按小写字典序比。
pub fn natural_cmp(a: &str, b: &str) -> Ordering {
    let (sa, sb) = (segments(a), segments(b));
    for (x, y) in sa.iter().zip(sb.iter()) {
        let ord = match (x, y) {
            (Segment::Num(n1), Segment::Num(n2)) => n1.cmp(n2),
            (Segment::Text(t1), Segment::Text(t2)) => t1.cmp(t2),
            // 数字段排在文本段之前，与资源管理器一致
            (Segment::Num(_), Segment::Text(_)) => Ordering::Less,
            (Segment::Text(_), Segment::Num(_)) => Ordering::Greater,
        };
        if ord != Ordering::Equal {
            return ord;
        }
    }
    // 前缀相同：短的在前（"a" < "a2"）
    sa.len().cmp(&sb.len())
}

/// 按"主名 + 扩展名"两段比较文件名。
///
/// 直接把整串丢进自然序会出错：`a.png` 的文本段是 `a.png`，而 `a2b2.png`
/// 的第一个文本段是 `a`，于是 `a.png` 反而排在后面。先比主名再比扩展名，
/// 才符合"a、a2b2、a10b2 依次递增"的直觉。
pub fn compare_names(a: &str, b: &str) -> Ordering {
    let (stem_a, ext_a) = split_ext(a);
    let (stem_b, ext_b) = split_ext(b);
    natural_cmp(stem_a, stem_b).then_with(|| ext_a.to_lowercase().cmp(&ext_b.to_lowercase()))
}

fn split_ext(name: &str) -> (&str, &str) {
    match name.rfind('.') {
        Some(i) => (&name[..i], &name[i..]),
        None => (name, ""),
    }
}

/// 取路径的最后一段文件名（非 UTF-8 用替换字符表示）。
pub fn file_name(path: &Path) -> String {
    path.file_name()
        .map(|n| n.to_string_lossy().to_string())
        .unwrap_or_default()
}

/// 展示用完整路径：统一成反斜杠。
///
/// 命令行参数可能带正斜杠（`E:/tmp/a.png`），和资源管理器里的写法不一致；
/// 用户复制这段路径去粘贴时会觉得"怎么和别处不一样"。信息面板与底栏地址段
/// 共用这一份，避免两处分别决定要不要替换分隔符。
pub fn display_path(path: &Path) -> String {
    path.to_string_lossy().replace('/', "\\")
}

#[cfg(test)]
mod tests {
    use super::{compare_names, display_path, natural_cmp};

    /// 数字段必须按数值比较，而不是字符。
    #[test]
    fn natural_order_puts_9_before_10() {
        let mut names = vec!["10.png", "9.png", "1.png", "2.png"];
        names.sort_by(|a, b| natural_cmp(a, b));
        assert_eq!(names, vec!["1.png", "2.png", "9.png", "10.png"]);
    }

    /// 多段数字：a2 在 a10 之前；前缀相同的更短者在前。
    #[test]
    fn natural_order_handles_multiple_segments() {
        let mut names = vec!["a10b2.png", "a2b10.png", "a2b2.png", "a.png"];
        names.sort_by(|a, b| compare_names(a, b));
        assert_eq!(names, vec!["a.png", "a2b2.png", "a2b10.png", "a10b2.png"]);
    }

    /// 大小写不敏感；数字段排在文本段之前。
    #[test]
    fn natural_order_is_case_insensitive() {
        assert_eq!(natural_cmp("A2.png", "a10.png"), std::cmp::Ordering::Less);
        assert_eq!(natural_cmp("a1.png", "ab.png"), std::cmp::Ordering::Less);
        assert_eq!(natural_cmp("a1.png", "a1.png"), std::cmp::Ordering::Equal);
    }

    /// 展示路径统一反斜杠：命令行传进来的正斜杠不该出现在界面里。
    #[test]
    fn display_path_uses_backslashes() {
        assert_eq!(
            display_path(std::path::Path::new("E:/tmp/vlite/a.png")),
            "E:\\tmp\\vlite\\a.png"
        );
        assert_eq!(
            display_path(std::path::Path::new("E:\\tmp\\a.png")),
            "E:\\tmp\\a.png"
        );
    }
}
