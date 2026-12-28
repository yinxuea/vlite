//! 图片格式判断与文件头解析：扩展名、魔数和像素尺寸。

use std::path::Path;

/// 查看器支持的图片扩展名。注册表与收集目录必须共用这一份，否则会出现
/// "能拖进来但翻页列表里没有"这种不一致。
pub const IMAGE_EXTS: [&str; 9] = [
    "jpg", "jpeg", "png", "gif", "bmp", "webp", "tif", "tiff", "ico",
];

/// 判断路径是否是本查看器能打开的图片（按扩展名，大小写不敏感）。
pub fn is_image(path: &Path) -> bool {
    path.extension()
        .and_then(|s| s.to_str())
        .map(|s| IMAGE_EXTS.contains(&s.to_ascii_lowercase().as_str()))
        .unwrap_or(false)
}

/// 读图片的像素尺寸。
///
/// GPUI 的 `img` 拿不到解码后的内在尺寸，而缩放必须知道"100% 是多大"。
/// 这里只解析文件头，不解码像素：PNG/GIF/BMP 是定长字段，JPEG 扫到 SOF，
/// WebP 看 VP8/VP8L/VP8X 三种变体。
pub fn image_size(path: &Path) -> Option<(u32, u32)> {
    let head = read_head(path)?;
    let format = sniff_format(&head)?;
    size_of_format(&format, &head)
}

/// 读图片的**显示**尺寸：已按 EXIF Orientation 校正。
///
/// 与 [`image_size`] 的区别只在 JPEG：手机竖拍的照片在文件里存的是横的
/// （EXIF orientation = 6），解码器会旋转 90° 再显示，所以**显示出来的宽高
/// 与文件头里的宽高是反的**。GPUI 的解码走 `image` crate，会应用 EXIF 方向，
/// 因此这里必须算同样的结果，否则：
///
/// - 缩放按错误的宽高比算 → 图片被拉伸变形
/// - "适应窗口"的倍率算错 → 上下留白不对称
pub fn display_size(path: &Path) -> Option<(u32, u32)> {
    let head = read_head(path)?;
    let format = sniff_format(&head)?;
    let size = size_of_format(&format, &head)?;
    // 只有 90°/270° 的四种方向会交换宽高，水平/垂直翻转不改变尺寸。
    if swaps_axes(head_orientation(&head, format)) {
        return Some((size.1, size.0));
    }
    Some(size)
}

/// 从头部解析 EXIF 方向（按容器取位），读不到或非法值返回 1（不旋转）。
///
/// 方向分散在三种容器里：JPEG 的 APP1、PNG 的 `eXIf` 块、TIFF 的 IFD0。
/// 尺寸声明与解码旋转必须都走这一处，否则会出现"面板说竖的、画面是躺的"。
fn head_orientation(head: &[u8], format: Format) -> u8 {
    let raw = match format {
        Format::Jpeg => jpeg_exif_orientation(head),
        Format::Png => png_exif_tiff(head).and_then(tiff_orientation),
        Format::Tiff => tiff_orientation(head),
        _ => None,
    };
    // 非法值（0、9 以上）按不旋转处理：宁可方向不对，也不能让图翻出个空白
    match raw {
        Some(value) if (1..=8).contains(&value) => value,
        _ => 1,
    }
}

/// 读 JPEG 的 EXIF 方向（1..=8）。读不到、非 JPEG 或值非法时返回 1（不旋转）。
///
/// 给**自己解码**的地方用：`image` crate 的解码不会自动应用 EXIF 方向，
/// 缩略图与剪贴板位图必须自己按它旋转，否则手机竖拍的照片会躺倒。
/// GPUI 的 `img` 走的是另一条路径（会应用方向），所以两边必须得出同一结果——
/// 否则会出现"大图是正的、缩略图是躺着的"。
pub fn exif_orientation(path: &Path) -> u8 {
    let Some(head) = read_head(path) else {
        return 1;
    };
    let Some(format) = sniff_format(&head) else {
        return 1;
    };
    head_orientation(&head, format)
}

/// 读文件头：最多 512KB。
///
/// JPEG 的 SOF 一般在头部，但 EXIF 可能很长；EXIF 段本身在 SOF 之前，
/// 所以这个上限足够覆盖两者。
fn read_head(path: &Path) -> Option<Vec<u8>> {
    use std::io::Read as _;

    let mut buf = vec![0u8; 512 * 1024];
    let mut file = std::fs::File::open(path).ok()?;
    let n = file.read(&mut buf).ok()?;
    buf.truncate(n);
    Some(buf)
}

/// 按格式解析文件头里的宽高。
fn size_of_format(format: &Format, head: &[u8]) -> Option<(u32, u32)> {
    let size = match format {
        Format::Png => {
            // IHDR 紧跟 8 字节签名 + 4 字节长度 + 4 字节类型
            let w = u32::from_be_bytes(head.get(16..20)?.try_into().ok()?);
            let h = u32::from_be_bytes(head.get(20..24)?.try_into().ok()?);
            Some((w, h))
        }
        Format::Gif => {
            let w = u16::from_le_bytes(head.get(6..8)?.try_into().ok()?);
            let h = u16::from_le_bytes(head.get(8..10)?.try_into().ok()?);
            Some((w as u32, h as u32))
        }
        Format::Bmp => {
            let w = i32::from_le_bytes(head.get(18..22)?.try_into().ok()?);
            let h = i32::from_le_bytes(head.get(22..26)?.try_into().ok()?);
            // 高度为负表示自上而下存储
            Some((w.unsigned_abs(), h.unsigned_abs()))
        }
        Format::Jpeg => jpeg_size(head),
        Format::Webp => webp_size(head),
        // TIFF：第一 IFD 的宽高标签；解析不出来（异常变体）交回 GPUI 兜底
        Format::Tiff => tiff_size(head),
        Format::Ico => ico_size(head),
    };
    // 宽高任一为 0 都是非法尺寸（例如损坏 PNG 的 IHDR 全 0）。
    // 放过它会让 Fixed 模式算出 0×0，画布一片空白又没有任何提示。
    size.filter(|(w, h)| *w > 0 && *h > 0)
}

/// EXIF Orientation 值是否会让宽高互换。
///
/// 只有 90°/270° 的四种（5..=8）会交换；2/3/4 是镜像，不改尺寸。
/// EXIF 方向值是否会让宽高互换（5..=8 是 90°/270° 类）。
pub fn swaps_axes(orientation: u8) -> bool {
    matches!(orientation, 5..=8)
}

/// 解析 JPEG 的 EXIF Orientation（1..=8），读不到按 1（不旋转）处理。
///
/// JPEG 的 EXIF 放在 APP1 段里，结构是：`Exif\0\0` + TIFF 头 + IFD 目录。
/// 这里只取一个标签（Orientation = 0x0112），不解析其余 EXIF。
fn jpeg_exif_orientation(head: &[u8]) -> Option<u8> {
    jpeg_exif_tiff(head).and_then(tiff_orientation)
}

/// 找到 JPEG 的 EXIF APP1 段，返回其中的 TIFF 载荷。
///
/// SOI 之后是一串段：FF <marker> <长度:2> <载荷>。
/// APP1(0xE1) 里有 EXIF；扫描数据(0xDA)之后不用再找。
fn jpeg_exif_tiff(head: &[u8]) -> Option<&[u8]> {
    let mut i = 2;
    while i + 4 <= head.len() {
        if head[i] != 0xFF {
            i += 1;
            continue;
        }
        let marker = head[i + 1];
        // 填充字节 FF FF：跳过第一个 FF
        if marker == 0xFF {
            i += 1;
            continue;
        }
        // 没有长度字段的标记：SOI/EOI/SOI 之后的 RSTn、以及 TEM
        if (0xD0..=0xD9).contains(&marker) || marker == 0x01 {
            i += 2;
            continue;
        }
        let len = u16::from_be_bytes([head[i + 2], head[i + 3]]) as usize;
        if len < 2 {
            return None;
        }
        let end = (i + 2 + len).min(head.len());
        let segment = head.get(i + 4..end)?;
        if marker == 0xE1 && segment.starts_with(b"Exif\0\0") {
            return segment.get(6..);
        }
        // 到了扫描数据，EXIF 必在它之前
        if marker == 0xDA {
            return None;
        }
        i += 2 + len;
    }
    None
}

/// 常用 EXIF 字段（信息面板展示用）。没有的字段为 `None`，不占行。
#[derive(Clone, Debug, Default, PartialEq)]
pub struct ExifSummary {
    /// 拍摄时间（DateTimeOriginal 优先，退回 DateTime）
    pub datetime: Option<String>,
    /// 相机（厂商 + 型号）
    pub camera: Option<String>,
    /// 光圈（f/2.8）
    pub aperture: Option<String>,
    /// 快门（1/250 s）
    pub shutter: Option<String>,
    /// 感光度（ISO 100）
    pub iso: Option<String>,
}

/// 一次读头得到的探测结果：尺寸/格式/方向/EXIF。
///
/// 换图时调一次就够——以前尺寸、方向、元信息各读一遍 512KB 头部，
/// 机械盘上同一张图要寻道好几次。
#[derive(Clone, Debug)]
pub struct Inspect {
    pub format: Option<Format>,
    /// 显示尺寸（已按 EXIF 方向校正）
    pub size: Option<(u32, u32)>,
    pub orientation: u8,
    pub exif: ExifSummary,
}

pub fn inspect(path: &Path) -> Option<Inspect> {
    let head = read_head(path)?;
    let format = sniff_format(&head);
    let mut size = format.and_then(|f| size_of_format(&f, &head));
    let mut orientation = 1u8;
    let mut exif = ExifSummary::default();
    match format {
        Some(Format::Jpeg) => {
            if let Some(tiff) = jpeg_exif_tiff(&head) {
                exif = exif_summary_tiff(tiff);
            }
        }
        // PNG 1.5+ 把 EXIF 放在 eXIf 块里（载荷就是 TIFF 结构）
        Some(Format::Png) => {
            if let Some(tiff) = png_exif_tiff(&head) {
                exif = exif_summary_tiff(tiff);
            }
        }
        // TIFF 本身就是 IFD 结构：拍摄参数就在文件头附近
        Some(Format::Tiff) => exif = exif_summary_tiff(&head),
        _ => {}
    }
    // 方向三种容器都认（JPEG APP1 / PNG eXIf / TIFF IFD0）；
    // 解码侧（scaled/thumb/clipboard）统一走 exif_orientation，声明与实际一致。
    if let Some(f) = format {
        if matches!(f, Format::Jpeg | Format::Png | Format::Tiff) {
            orientation = head_orientation(&head, f);
            if swaps_axes(orientation) {
                if let Some((w, h)) = size {
                    size = Some((h, w));
                }
            }
        }
    }
    Some(Inspect {
        format,
        size,
        orientation,
        exif,
    })
}

/// 找到 PNG 的 `eXIf` 块，返回其中的 TIFF 载荷（PNG 1.5+ 标准位置）。
fn png_exif_tiff(head: &[u8]) -> Option<&[u8]> {
    let mut i = 8; // 跳过 PNG 签名
    while i + 8 <= head.len() {
        let len = u32::from_be_bytes(head.get(i..i + 4)?.try_into().ok()?) as usize;
        let kind = head.get(i + 4..i + 8)?;
        if kind == b"eXIf" {
            let start = i + 8;
            return head.get(start..start + len);
        }
        // IDAT 之后是像素数据，元数据不会再出现
        if kind == b"IDAT" || kind == b"IEND" {
            return None;
        }
        i = i.checked_add(12 + len)?;
    }
    None
}

/// 从 EXIF 的 TIFF 载荷里取展示用的常用字段。
fn exif_summary_tiff(tiff: &[u8]) -> ExifSummary {
    let Some(t) = Tiff::new(tiff) else {
        return ExifSummary::default();
    };
    let Some(ifd0) = t.first_ifd() else {
        return ExifSummary::default();
    };
    let mut summary = ExifSummary {
        camera: join_camera(
            t.find(ifd0, 0x010F).and_then(|e| t.ascii(e)),
            t.find(ifd0, 0x0110).and_then(|e| t.ascii(e)),
        ),
        datetime: t
            .find(ifd0, 0x0132)
            .and_then(|e| t.ascii(e))
            .map(pretty_datetime),
        ..ExifSummary::default()
    };
    // 拍摄参数在 Exif 子目录（0x8769）里
    let Some(exif_ifd) = t.find(ifd0, 0x8769).and_then(|e| t.long_value(e)) else {
        return summary;
    };
    let exif_ifd = exif_ifd as usize;
    if let Some(dt) = t.find(exif_ifd, 0x9003).and_then(|e| t.ascii(e)) {
        summary.datetime = Some(pretty_datetime(dt));
    }
    summary.shutter = t
        .find(exif_ifd, 0x829A)
        .and_then(|e| t.rational(e))
        .map(pretty_shutter);
    summary.aperture = t
        .find(exif_ifd, 0x829D)
        .and_then(|e| t.rational(e))
        .map(|v| format!("f/{}", trim_decimal(v)));
    summary.iso = t
        .find(exif_ifd, 0x8827)
        .and_then(|e| t.short_value(e))
        .filter(|v| *v > 0)
        .map(|v| format!("ISO {v}"));
    summary
}

fn join_camera(make: Option<String>, model: Option<String>) -> Option<String> {
    match (make, model) {
        (Some(make), Some(model)) => {
            // 很多相机的型号本身就带厂商名（"Canon EOS R6"），别叠成
            // "Canon Canon EOS R6"
            if model.to_lowercase().starts_with(&make.to_lowercase()) {
                Some(model)
            } else {
                Some(format!("{make} {model}"))
            }
        }
        (make, model) => make.or(model),
    }
}

/// "2023:05:01 12:34:56" → "2023-05-01 12:34:56"。
fn pretty_datetime(raw: String) -> String {
    match raw.split_once(' ') {
        Some((date, time)) => format!("{} {time}", date.replace(':', "-")),
        None => raw,
    }
}

/// 曝光时间：≥1 秒写 "N s"，更短的写 "1/N s"。
fn pretty_shutter(seconds: f64) -> String {
    if seconds >= 1.0 {
        format!("{} s", trim_decimal(seconds))
    } else if seconds > 0.0 {
        format!("1/{:.0} s", 1.0 / seconds)
    } else {
        "0 s".to_string()
    }
}

/// 去掉多余小数位（2.80 → 2.8，4.00 → 4）。
fn trim_decimal(v: f64) -> String {
    let s = format!("{v:.1}");
    s.trim_end_matches('0').trim_end_matches('.').to_string()
}

/// TIFF/EXIF 目录读取器。JPEG 的 APP1 载荷与独立 TIFF 文件共用同一套结构。
struct Tiff<'a> {
    data: &'a [u8],
    le: bool,
}

impl<'a> Tiff<'a> {
    fn new(data: &'a [u8]) -> Option<Self> {
        let le = match data.get(0..2)? {
            b"II" => true,
            b"MM" => false,
            _ => return None,
        };
        let t = Self { data, le };
        // 魔数 42：确认确实是 TIFF 目录再往里走
        if t.u16(2)? != 42 {
            return None;
        }
        Some(t)
    }

    fn u16(&self, off: usize) -> Option<u16> {
        let b = self.data.get(off..off + 2)?;
        Some(if self.le {
            u16::from_le_bytes([b[0], b[1]])
        } else {
            u16::from_be_bytes([b[0], b[1]])
        })
    }

    fn u32(&self, off: usize) -> Option<u32> {
        let b = self.data.get(off..off + 4)?;
        Some(if self.le {
            u32::from_le_bytes([b[0], b[1], b[2], b[3]])
        } else {
            u32::from_be_bytes([b[0], b[1], b[2], b[3]])
        })
    }

    /// 第一 IFD 的偏移。
    fn first_ifd(&self) -> Option<usize> {
        self.u32(4).map(|v| v as usize)
    }

    /// 在 IFD 里找标签。
    fn find(&self, ifd: usize, tag: u16) -> Option<Entry> {
        let count = self.u16(ifd)? as usize;
        for i in 0..count {
            let at = ifd + 2 + i * 12;
            if self.u16(at)? == tag {
                return Some(Entry {
                    ty: self.u16(at + 2)?,
                    count: self.u32(at + 4)?,
                    at: at + 8,
                });
            }
        }
        None
    }

    /// ASCII 值（类型 2），内联（≤4 字节）与偏移两种存放都支持。
    fn ascii(&self, e: Entry) -> Option<String> {
        if e.ty != 2 || e.count == 0 || e.count > 4096 {
            return None;
        }
        let start = if e.count <= 4 {
            e.at
        } else {
            self.u32(e.at)? as usize
        };
        let bytes = self.data.get(start..start + e.count as usize)?;
        let text = String::from_utf8_lossy(bytes)
            .trim_end_matches('\0')
            .trim()
            .to_string();
        (!text.is_empty()).then_some(text)
    }

    /// SHORT 单值（类型 3）。
    fn short_value(&self, e: Entry) -> Option<u16> {
        if e.ty != 3 {
            return None;
        }
        self.u16(e.at)
    }

    /// LONG 单值（类型 4）。
    fn long_value(&self, e: Entry) -> Option<u32> {
        if e.ty != 4 {
            return None;
        }
        self.u32(e.at)
    }

    /// RATIONAL 单值（类型 5）折算成浮点；分母为 0 视为坏值。
    fn rational(&self, e: Entry) -> Option<f64> {
        if e.ty != 5 || e.count == 0 {
            return None;
        }
        let off = self.u32(e.at)? as usize;
        let num = self.u32(off)? as f64;
        let den = self.u32(off + 4)? as f64;
        (den > 0.0).then(|| num / den).filter(|v| v.is_finite())
    }
}

/// 一个 IFD 目录项：类型、个数、值字段在文件里的偏移。
#[derive(Clone, Copy)]
struct Entry {
    ty: u16,
    count: u32,
    at: usize,
}

/// 从 TIFF 结构里取 Orientation 标签（0x0112）。
fn tiff_orientation(tiff: &[u8]) -> Option<u8> {
    let t = Tiff::new(tiff)?;
    let e = t.find(t.first_ifd()?, 0x0112)?;
    let value = t.short_value(e)?;
    u8::try_from(value).ok().filter(|v| (1..=8).contains(v))
}

/// TIFF 第一 IFD 的宽高（0x0100 / 0x0101）。
fn tiff_size(head: &[u8]) -> Option<(u32, u32)> {
    let t = Tiff::new(head)?;
    let ifd = t.first_ifd()?;
    let dim = |tag| {
        t.find(ifd, tag)
            .and_then(|e| t.long_value(e).or_else(|| t.short_value(e).map(u32::from)))
    };
    let (w, h) = (dim(0x0100)?, dim(0x0101)?);
    Some((w, h))
}

/// ICO 里显示哪一帧：与 `image` crate 的选帧规则一致——先比位深、再比面积。
///
/// 多尺寸图标（16/32/48/256 各一条目录项）取第一项会拿到 16px，放大即糊；
/// 解码器实际解的是"最佳帧"，尺寸必须跟它对齐，否则 ROI 倍率全错。
fn ico_size(head: &[u8]) -> Option<(u32, u32)> {
    let count = u16::from_le_bytes(head.get(4..6)?.try_into().ok()?) as usize;
    let side = |v: u8| if v == 0 { 256u32 } else { v as u32 };
    let mut best: Option<((u16, u32), (u32, u32))> = None;
    for i in 0..count {
        let entry = head.get(6 + i * 16..6 + i * 16 + 16)?;
        let bpp = u16::from_le_bytes([entry[6], entry[7]]);
        let (w, h) = (side(entry[0]), side(entry[1]));
        let score = (bpp, w * h);
        if best
            .as_ref()
            .is_none_or(|(best_score, _)| score > *best_score)
        {
            best = Some((score, (w, h)));
        }
    }
    best.map(|(_, dims)| dims)
}

/// 扫 JPEG 段直到 SOFn（0xC0..=0xCF，排除 C4/C8/CC 三个非 SOF 标记）
fn jpeg_size(head: &[u8]) -> Option<(u32, u32)> {
    let mut i = 2;
    // 读到 SOF 的宽高字段需要访问 head[i+8]，所以缓冲区至少要覆盖到 i+9。
    // 之前写成 `<` 会在 SOF 恰好贴着缓冲区末尾时漏掉（如 11 字节的最小 SOF0 段）。
    while i + 9 <= head.len() {
        if head[i] != 0xFF {
            i += 1;
            continue;
        }
        let marker = head[i + 1];
        // 无参数标记
        if (0xD0..=0xD9).contains(&marker) {
            i += 2;
            continue;
        }
        let len = u16::from_be_bytes([head[i + 2], head[i + 3]]) as usize;
        let is_sof = (0xC0..=0xCF).contains(&marker) && !matches!(marker, 0xC4 | 0xC8 | 0xCC);
        if is_sof {
            let h = u16::from_be_bytes([head[i + 5], head[i + 6]]) as u32;
            let w = u16::from_be_bytes([head[i + 7], head[i + 8]]) as u32;
            return Some((w, h));
        }
        i += 2 + len;
    }
    None
}

/// WebP 文件是否带 ANIM 标志（VP8X 扩展格式里的动画位）。
///
/// 只读文件头判断，不解码；GIF 不在此列——GIF 的多帧只能靠解码发现。
/// 查看器据此决定是否启动动图播放驱动：带动画位的 WebP 一律走
/// `image` crate 逐帧解码，不再经过 WIC（Win10 的 WIC 默认没有 WebP 解码器）。
pub fn webp_is_animated(path: &Path) -> bool {
    let Some(head) = read_head(path) else {
        return false;
    };
    // RIFF(4) + 大小(4) + WEBP(4) + "VP8X"(4) + 块大小(4)，标志位在第 21 字节：
    // bit1 = 动画，bit4 = alpha（见 WebP 容器的 VP8X 特性位定义）。
    head.get(12..16) == Some(b"VP8X".as_slice()) && head.get(20).is_some_and(|f| f & 0x02 != 0)
}

/// WebP：VP8（有损）/ VP8L（无损）/ VP8X（扩展，带画布尺寸）
fn webp_size(head: &[u8]) -> Option<(u32, u32)> {
    let chunk = head.get(12..16)?;
    match chunk {
        b"VP8 " => {
            // 帧头：3 字节起始码 + 2 字节宽 + 2 字节高（各 14 位有效）
            let w = u16::from_le_bytes(head.get(26..28)?.try_into().ok()?) & 0x3FFF;
            let h = u16::from_le_bytes(head.get(28..30)?.try_into().ok()?) & 0x3FFF;
            Some((w as u32, h as u32))
        }
        b"VP8L" => {
            let b = head.get(21..25)?;
            let w = 1 + (((b[1] as u32 & 0x3F) << 8) | b[0] as u32);
            let h = 1
                + (((b[3] as u32 & 0x0F) << 10) | (b[2] as u32) << 2 | ((b[1] as u32 & 0xC0) >> 6));
            Some((w, h))
        }
        b"VP8X" => {
            let w = 1
                + (head
                    .get(24..27)?
                    .iter()
                    .rev()
                    .fold(0u32, |acc, &b| (acc << 8) | b as u32)
                    & 0xFFFFFF);
            let h = 1
                + (head
                    .get(27..30)?
                    .iter()
                    .rev()
                    .fold(0u32, |acc, &b| (acc << 8) | b as u32)
                    & 0xFFFFFF);
            Some((w, h))
        }
        _ => None,
    }
}

/// 支持的图片格式（按文件头魔数识别，用于判断"外表像图片、内容并不是"）
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Format {
    Png,
    Jpeg,
    Gif,
    Bmp,
    Webp,
    Tiff,
    Ico,
}

/// 按文件头魔数识别图片格式，识别不出来返回 `None`。
pub fn sniff_format(head: &[u8]) -> Option<Format> {
    if head.starts_with(&[0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A]) {
        return Some(Format::Png);
    }
    if head.starts_with(&[0xFF, 0xD8, 0xFF]) {
        return Some(Format::Jpeg);
    }
    if head.starts_with(b"GIF87a") || head.starts_with(b"GIF89a") {
        return Some(Format::Gif);
    }
    if head.starts_with(b"BM") {
        return Some(Format::Bmp);
    }
    if head.starts_with(b"RIFF") && head.len() >= 12 && &head[8..12] == b"WEBP" {
        return Some(Format::Webp);
    }
    if head.starts_with(b"II*\0") || head.starts_with(b"MM\0*") {
        return Some(Format::Tiff);
    }
    // ICO：保留字(2)=0 + 类型(2)=1 + 数量>0。魔数只有 4 字节，必须查数量，
    // 否则任何以 00 00 01 00 开头的文件都会被误认。
    if head.len() >= 6
        && head[0..2] == [0, 0]
        && head[2..4] == [1, 0]
        && u16::from_le_bytes([head[4], head[5]]) > 0
    {
        return Some(Format::Ico);
    }
    None
}

#[cfg(test)]
mod tests {
    use super::{
        display_size, exif_orientation, image_size, inspect, is_image, sniff_format, Format,
        IMAGE_EXTS,
    };
    use std::path::Path;

    /// 扩展名判断必须忽略大小写，否则大写后缀的图片拖进来会被拒。
    #[test]
    fn is_image_is_case_insensitive() {
        assert!(is_image(Path::new("a.png")));
        assert!(is_image(Path::new("a.PNG")));
        assert!(is_image(Path::new("a.JpEg")));
        assert!(!is_image(Path::new("a.txt")));
        assert!(!is_image(Path::new("无扩展名")));
    }

    /// 拖放过滤共用的扩展名表：支持的都要认，非图片和没有扩展名的都要拒。
    #[test]
    fn is_image_filters_supported_extensions() {
        for ext in IMAGE_EXTS {
            assert!(
                is_image(Path::new(&format!("photo.{ext}"))),
                "{ext} 应被识别"
            );
            assert!(is_image(Path::new(&format!(
                "photo.{}",
                ext.to_uppercase()
            ))));
        }
    }

    /// 魔数识别：扩展名对但内容不对的文件必须被识别出来，
    /// 否则用户只会看到一个空白画布，不知道哪里出了问题。
    #[test]
    fn sniff_format_recognizes_headers() {
        assert_eq!(
            sniff_format(&[0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A]),
            Some(Format::Png)
        );
        assert_eq!(sniff_format(&[0xFF, 0xD8, 0xFF, 0xE0]), Some(Format::Jpeg));
        assert_eq!(sniff_format(b"GIF89a......"), Some(Format::Gif));
        assert_eq!(sniff_format(b"BM12345678"), Some(Format::Bmp));
        assert_eq!(sniff_format(b"RIFFsizeWEBPVP8 "), Some(Format::Webp));
        assert_eq!(sniff_format(b"II*\0......"), Some(Format::Tiff));
    }

    /// 伪装的文本文件 / 空内容 / 过短内容都不能被当成图片。
    #[test]
    fn sniff_format_rejects_non_images() {
        assert_eq!(sniff_format(b"hello world!!!"), None);
        assert_eq!(sniff_format(b""), None);
        // RIFF 但容器不是 WEBP（例如 wav）
        assert_eq!(sniff_format(b"RIFFsizeWAVEfmt "), None);
    }

    /// VP8X 动画位识别：只有带 ANIM 标志（bit1）的 WebP 才算动图；
    /// 无 VP8X 的单帧格式（VP8/VP8L）与标志位为 0 的扩展格式都不算。
    #[test]
    fn webp_animation_flag_is_detected() {
        let dir = std::env::temp_dir().join("vlite-core-webp-anim");
        let _ = std::fs::create_dir_all(&dir);

        let mut animated = Vec::from(*b"RIFF\x00\x00\x00\x00WEBPVP8X\x0A\x00\x00\x00");
        animated.push(0x02); // ANIM
        animated.extend_from_slice(&[0; 9]);
        let path = dir.join("anim.webp");
        std::fs::write(&path, &animated).unwrap();
        assert!(super::webp_is_animated(&path));

        let mut still = Vec::from(*b"RIFF\x00\x00\x00\x00WEBPVP8X\x0A\x00\x00\x00");
        still.push(0x10); // ALPHA，不是动画
        still.extend_from_slice(&[0; 9]);
        let still_path = dir.join("still.webp");
        std::fs::write(&still_path, &still).unwrap();
        assert!(!super::webp_is_animated(&still_path));

        // 有损单帧格式没有 VP8X 块
        let lossy_path = dir.join("lossy.webp");
        std::fs::write(&lossy_path, b"RIFF\x00\x00\x00\x00WEBPVP8 \x00\x00\x00\x00").unwrap();
        assert!(!super::webp_is_animated(&lossy_path));

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 尺寸解析：四种格式的头部字段位置各不相同，各自验一条。
    /// 这些字节是手搓的，只保证头部合法——解析器不解码像素，所以够了。
    #[test]
    fn image_size_reads_each_format() {
        let dir = std::env::temp_dir().join("vlite-core-image-size");
        let _ = std::fs::create_dir_all(&dir);

        // PNG: 宽 800 高 600，写在 IHDR 的 16..24
        let mut png = vec![0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A];
        png.extend_from_slice(&[0, 0, 0, 13]);
        png.extend_from_slice(b"IHDR");
        png.extend_from_slice(&800u32.to_be_bytes());
        png.extend_from_slice(&600u32.to_be_bytes());

        // GIF: 宽 320 高 200，小端
        let mut gif = b"GIF89a".to_vec();
        gif.extend_from_slice(&320u16.to_le_bytes());
        gif.extend_from_slice(&200u16.to_le_bytes());

        // BMP: 宽 128 高 64，偏移 18 / 22
        let mut bmp = b"BM".to_vec();
        bmp.resize(18, 0);
        bmp.extend_from_slice(&128i32.to_le_bytes());
        bmp.extend_from_slice(&64i32.to_le_bytes());

        // JPEG: SOF0 段，高在 +5..7、宽在 +7..9（相对标记起点）
        let mut jpg = vec![0xFF, 0xD8];
        jpg.extend_from_slice(&[0xFF, 0xC0, 0x00, 0x11, 0x08]);
        jpg.extend_from_slice(&480u16.to_be_bytes());
        jpg.extend_from_slice(&640u16.to_be_bytes());

        let cases = [
            ("a.png", png, (800, 600)),
            ("a.gif", gif, (320, 200)),
            ("a.bmp", bmp, (128, 64)),
            ("a.jpg", jpg, (640, 480)),
        ];
        for (name, bytes, expected) in cases {
            let path = dir.join(name);
            std::fs::write(&path, &bytes).unwrap();
            assert_eq!(image_size(&path), Some(expected), "{name} 尺寸解析错误");
        }

        // 非图片内容必须返回 None，而不是瞎猜一个尺寸
        let bad = dir.join("bad.png");
        std::fs::write(&bad, b"not an image").unwrap();
        assert_eq!(image_size(&bad), None);

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 回归：损坏的 PNG——签名正确但 IHDR 宽高全 0（真实案例：从「最近打开」
    /// 点开一张 208 字节的坏图）。core 只负责判定尺寸无效；查看器给出具体
    /// 错误提示的断言留在 viewer.rs，两者合起来才是完整回归。
    #[test]
    fn corrupted_image_with_zero_dimensions_reports_error() {
        let dir = std::env::temp_dir().join("vlite-core-image-corrupt");
        let _ = std::fs::create_dir_all(&dir);

        // 8 字节合法 PNG 签名 + 全 0 的后续字段（IHDR 宽高为 0）
        let mut broken = vec![0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A];
        broken.resize(208, 0);
        let path = dir.join("broken.png");
        std::fs::write(&path, &broken).unwrap();

        assert_eq!(image_size(&path), None);

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 造一段带 EXIF Orientation 的 JPEG 头。
    ///
    /// 结构：`SOI` + `APP1(Exif)` + `SOF0`。
    /// EXIF 内部是 TIFF 结构：字节序 + 42 + IFD 偏移 + IFD 目录。
    /// 这里用大端（"MM"），Orientation 标签 0x0112，SHORT 类型 3。
    fn jpeg_with_exif_orientation(orientation: u8, width: u16, height: u16) -> Vec<u8> {
        let mut tiff = Vec::new();
        tiff.extend_from_slice(b"MM");
        tiff.extend_from_slice(&42u16.to_be_bytes());
        tiff.extend_from_slice(&8u32.to_be_bytes()); // IFD0 紧跟在 TIFF 头后面
        tiff.extend_from_slice(&1u16.to_be_bytes()); // 1 个目录项
        tiff.extend_from_slice(&0x0112u16.to_be_bytes()); // Orientation 标签
        tiff.extend_from_slice(&3u16.to_be_bytes()); // SHORT
        tiff.extend_from_slice(&1u32.to_be_bytes()); // 个数
                                                     // 值放在 4 字节字段的高 2 位（大端），后面补 0
        tiff.extend_from_slice(&u16::from(orientation).to_be_bytes());
        tiff.extend_from_slice(&[0, 0]);
        tiff.extend_from_slice(&0u32.to_be_bytes()); // 无下一个 IFD

        let mut exif = b"Exif\0\0".to_vec();
        exif.extend_from_slice(&tiff);

        let mut jpg = vec![0xFF, 0xD8];
        // APP1 段：长度字段含自身 2 字节，不含 marker
        jpg.extend_from_slice(&[0xFF, 0xE1]);
        jpg.extend_from_slice(&((exif.len() + 2) as u16).to_be_bytes());
        jpg.extend_from_slice(&exif);
        // SOF0：高度在 +5..7、宽在 +7..9（相对标记起点）
        jpg.extend_from_slice(&[0xFF, 0xC0, 0x00, 0x11, 0x08]);
        jpg.extend_from_slice(&height.to_be_bytes());
        jpg.extend_from_slice(&width.to_be_bytes());
        jpg
    }

    /// EXIF 方向为 6（旋转 90°）时，显示宽高与文件头宽高互换。
    ///
    /// 这是手机竖拍照片的常态：文件里存的是横图 + orientation=6，
    /// 解码器旋转后显示成竖图。查看器若按文件头宽高算缩放就会拉变形。
    #[test]
    fn display_size_accounts_for_exif_orientation() {
        let dir = std::env::temp_dir().join("vlite-core-exif");
        let _ = std::fs::create_dir_all(&dir);

        // 文件头是 640x480（横），EXIF 说转 90° → 显示应为 480x640（竖）
        let path = dir.join("rotated.jpg");
        std::fs::write(&path, jpeg_with_exif_orientation(6, 640, 480)).unwrap();

        assert_eq!(image_size(&path), Some((640, 480)), "原始尺寸不应被改动");
        assert_eq!(
            display_size(&path),
            Some((480, 640)),
            "显示尺寸应按 EXIF 方向交换宽高"
        );

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 方向为 1（正常）或 2/3/4（镜像）时，显示尺寸与原始尺寸一致。
    #[test]
    fn display_size_ignores_non_rotating_orientations() {
        let dir = std::env::temp_dir().join("vlite-core-exif-normal");
        let _ = std::fs::create_dir_all(&dir);

        for orientation in [1u8, 2, 3, 4] {
            let path = dir.join(format!("o{orientation}.jpg"));
            std::fs::write(&path, jpeg_with_exif_orientation(orientation, 640, 480)).unwrap();
            assert_eq!(
                display_size(&path),
                Some((640, 480)),
                "orientation={orientation} 不应交换宽高"
            );
        }

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 没有 EXIF 的普通 JPEG：显示尺寸就是原始尺寸。
    #[test]
    fn display_size_without_exif_equals_raw_size() {
        let dir = std::env::temp_dir().join("vlite-core-exif-none");
        let _ = std::fs::create_dir_all(&dir);

        let mut jpg = vec![0xFF, 0xD8];
        jpg.extend_from_slice(&[0xFF, 0xC0, 0x00, 0x11, 0x08]);
        jpg.extend_from_slice(&480u16.to_be_bytes());
        jpg.extend_from_slice(&640u16.to_be_bytes());

        let path = dir.join("plain.jpg");
        std::fs::write(&path, &jpg).unwrap();
        assert_eq!(display_size(&path), Some((640, 480)));

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// ICO：魔数（保留字+类型+数量）与最佳帧的宽高字节（多尺寸取最大）。
    #[test]
    fn ico_size_reads_best_entry() {
        let dir = std::env::temp_dir().join("vlite-core-ico");
        let _ = std::fs::create_dir_all(&dir);

        let mut ico = vec![0u8, 0, 1, 0, 1, 0]; // 保留字 0 + 类型 1 + 1 张
        ico.extend_from_slice(&[32, 16, 0, 0]); // 宽 32、高 16
        ico.extend_from_slice(&[0u8; 12]);
        let path = dir.join("app.ico");
        std::fs::write(&path, &ico).unwrap();

        assert_eq!(sniff_format(&ico), Some(Format::Ico));
        assert_eq!(display_size(&path), Some((32, 16)));

        // 宽/高为 0 表示 256
        let mut big = vec![0u8, 0, 1, 0, 1, 0];
        big.extend_from_slice(&[0, 0, 0, 0]);
        big.extend_from_slice(&[0u8; 12]);
        std::fs::write(&path, &big).unwrap();
        assert_eq!(display_size(&path), Some((256, 256)));

        // 多尺寸：取"最佳帧"而不是第一项（16px 在前，应选 256px）
        let mut multi = vec![0u8, 0, 1, 0, 2, 0];
        multi.extend_from_slice(&[16, 16, 0, 0]);
        multi.extend_from_slice(&0u16.to_le_bytes());
        multi.extend_from_slice(&32u16.to_le_bytes());
        multi.extend_from_slice(&[0u8; 8]);
        multi.extend_from_slice(&[0, 0, 0, 0]);
        multi.extend_from_slice(&0u16.to_le_bytes());
        multi.extend_from_slice(&32u16.to_le_bytes());
        multi.extend_from_slice(&[0u8; 8]);
        std::fs::write(&path, &multi).unwrap();
        assert_eq!(display_size(&path), Some((256, 256)));

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// TIFF：第一 IFD 的宽高标签（SHORT 与 LONG 两种类型都要接）。
    #[test]
    fn tiff_size_reads_first_ifd() {
        let dir = std::env::temp_dir().join("vlite-core-tiff");
        let _ = std::fs::create_dir_all(&dir);

        let mut t: Vec<u8> = Vec::new();
        t.extend_from_slice(b"II");
        t.extend_from_slice(&42u16.to_le_bytes());
        t.extend_from_slice(&8u32.to_le_bytes());
        t.extend_from_slice(&2u16.to_le_bytes());
        // 0x0100 宽：SHORT
        t.extend_from_slice(&0x0100u16.to_le_bytes());
        t.extend_from_slice(&3u16.to_le_bytes());
        t.extend_from_slice(&1u32.to_le_bytes());
        t.extend_from_slice(&640u16.to_le_bytes());
        t.extend_from_slice(&[0, 0]);
        // 0x0101 高：LONG
        t.extend_from_slice(&0x0101u16.to_le_bytes());
        t.extend_from_slice(&4u16.to_le_bytes());
        t.extend_from_slice(&1u32.to_le_bytes());
        t.extend_from_slice(&480u32.to_le_bytes());
        t.extend_from_slice(&0u32.to_le_bytes());

        let path = dir.join("scan.tif");
        std::fs::write(&path, &t).unwrap();
        assert_eq!(sniff_format(&t), Some(Format::Tiff));
        assert_eq!(display_size(&path), Some((640, 480)));

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 一个 TIFF 目录项：标签/类型/个数/值字段（4 字节）。
    fn exif_entry(t: &mut Vec<u8>, tag: u16, ty: u16, count: u32, value: u32) {
        t.extend_from_slice(&tag.to_le_bytes());
        t.extend_from_slice(&ty.to_le_bytes());
        t.extend_from_slice(&count.to_le_bytes());
        t.extend_from_slice(&value.to_le_bytes());
    }

    /// 带完整拍摄参数的 JPEG：IFD0 里相机型号，Exif 子目录里时间/曝光/光圈/ISO。
    /// 一段完整的 EXIF TIFF 载荷：IFD0 相机型号 + Exif 子目录拍摄参数。
    fn exif_tiff_payload() -> Vec<u8> {
        let mut t: Vec<u8> = Vec::new();
        t.extend_from_slice(b"II");
        t.extend_from_slice(&42u16.to_le_bytes());
        t.extend_from_slice(&8u32.to_le_bytes());
        // IFD0：3 项，数据区从 50 开始
        t.extend_from_slice(&3u16.to_le_bytes());
        exif_entry(&mut t, 0x010F, 2, 5, 50); // Make → "Acme\0"
        exif_entry(&mut t, 0x0110, 2, 9, 55); // Model → "Acme Cam\0"
        exif_entry(&mut t, 0x8769, 4, 1, 64); // Exif 子目录在 64
        t.extend_from_slice(&0u32.to_le_bytes());
        t.extend_from_slice(b"Acme\0"); // 50..55
        t.extend_from_slice(b"Acme Cam\0"); // 55..64
                                            // Exif 子目录：4 项，数据区从 118 开始
        t.extend_from_slice(&4u16.to_le_bytes());
        exif_entry(&mut t, 0x9003, 2, 20, 118); // DateTimeOriginal
        exif_entry(&mut t, 0x829A, 5, 1, 138); // ExposureTime 1/250
        exif_entry(&mut t, 0x829D, 5, 1, 146); // FNumber 28/10
        exif_entry(&mut t, 0x8827, 3, 1, 200); // ISO 200（内联）
        t.extend_from_slice(&0u32.to_le_bytes());
        t.extend_from_slice(b"2023:05:01 12:34:56\0"); // 118..138
        t.extend_from_slice(&1u32.to_le_bytes()); // 138
        t.extend_from_slice(&250u32.to_le_bytes());
        t.extend_from_slice(&28u32.to_le_bytes()); // 146
        t.extend_from_slice(&10u32.to_le_bytes());
        t
    }

    fn jpeg_with_exif_summary() -> Vec<u8> {
        let mut exif = b"Exif\0\0".to_vec();
        exif.extend_from_slice(&exif_tiff_payload());
        let mut jpg = vec![0xFF, 0xD8];
        jpg.extend_from_slice(&[0xFF, 0xE1]);
        jpg.extend_from_slice(&((exif.len() + 2) as u16).to_be_bytes());
        jpg.extend_from_slice(&exif);
        jpg.extend_from_slice(&[0xFF, 0xC0, 0x00, 0x11, 0x08]);
        jpg.extend_from_slice(&600u16.to_be_bytes());
        jpg.extend_from_slice(&800u16.to_be_bytes());
        jpg
    }

    /// 通用 PNG 块（CRC 不校验，置零）。
    fn png_chunk(kind: &[u8; 4], data: &[u8]) -> Vec<u8> {
        let mut out = Vec::new();
        out.extend_from_slice(&(data.len() as u32).to_be_bytes());
        out.extend_from_slice(kind);
        out.extend_from_slice(data);
        out.extend_from_slice(&0u32.to_be_bytes());
        out
    }

    /// PNG：签名 + IHDR(800×600) + eXIf(EXIF 载荷) + IEND。
    fn png_with_exif_summary() -> Vec<u8> {
        let mut ihdr = Vec::new();
        ihdr.extend_from_slice(&800u32.to_be_bytes());
        ihdr.extend_from_slice(&600u32.to_be_bytes());
        ihdr.extend_from_slice(&[8, 2, 0, 0, 0]); // 8bpp RGB
        let mut png = b"\x89PNG\r\n\x1a\n".to_vec();
        png.extend_from_slice(&png_chunk(b"IHDR", &ihdr));
        png.extend_from_slice(&png_chunk(b"eXIf", &exif_tiff_payload()));
        png.extend_from_slice(&png_chunk(b"IEND", b""));
        png
    }

    /// 只含方向标签的最小 TIFF 载荷。
    fn tiff_orientation_payload(value: u8) -> Vec<u8> {
        let mut t = Vec::new();
        t.extend_from_slice(b"II");
        t.extend_from_slice(&42u16.to_le_bytes());
        t.extend_from_slice(&8u32.to_le_bytes());
        t.extend_from_slice(&1u16.to_le_bytes());
        exif_entry(&mut t, 0x0112, 3, 1, value as u32);
        t.extend_from_slice(&0u32.to_le_bytes());
        t
    }

    /// `inspect` 一次读头要同时给出尺寸、方向与常用 EXIF。
    #[test]
    fn inspect_collects_exif_summary_in_one_pass() {
        let dir = std::env::temp_dir().join("vlite-core-inspect");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("shot.jpg");
        std::fs::write(&path, jpeg_with_exif_summary()).unwrap();

        let i = inspect(&path).expect("头部应能解析");
        assert_eq!(i.format, Some(Format::Jpeg));
        assert_eq!(i.size, Some((800, 600)));
        assert_eq!(i.orientation, 1);
        assert_eq!(i.exif.camera.as_deref(), Some("Acme Cam"));
        assert_eq!(i.exif.datetime.as_deref(), Some("2023-05-01 12:34:56"));
        assert_eq!(i.exif.shutter.as_deref(), Some("1/250 s"));
        assert_eq!(i.exif.aperture.as_deref(), Some("f/2.8"));
        assert_eq!(i.exif.iso.as_deref(), Some("ISO 200"));

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// PNG 的 eXIf 块也要读出拍摄参数（B-05）。
    #[test]
    fn inspect_png_reads_exif_chunk() {
        let dir = std::env::temp_dir().join("vlite-core-png-exif");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("shot.png");
        std::fs::write(&path, png_with_exif_summary()).unwrap();

        let i = super::inspect(&path).expect("PNG 头部应能解析");
        assert_eq!(i.format, Some(Format::Png));
        assert_eq!(i.size, Some((800, 600)));
        assert_eq!(i.exif.camera.as_deref(), Some("Acme Cam"));
        assert_eq!(i.exif.datetime.as_deref(), Some("2023-05-01 12:34:56"));
        assert_eq!(i.exif.shutter.as_deref(), Some("1/250 s"));
        assert_eq!(i.exif.aperture.as_deref(), Some("f/2.8"));
        assert_eq!(i.exif.iso.as_deref(), Some("ISO 200"));

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 独立 TIFF：拍摄参数直接来自 IFD0 / Exif 子目录（B-05）。
    #[test]
    fn inspect_tiff_reads_exif() {
        let dir = std::env::temp_dir().join("vlite-core-tiff-exif");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("shot.tif");
        std::fs::write(&path, exif_tiff_payload()).unwrap();

        let i = super::inspect(&path).expect("TIFF 头部应能解析");
        assert_eq!(i.format, Some(Format::Tiff));
        // 合成载荷没有宽高标签：TIFF 尺寸允许为空（交给解码器兜底）
        assert!(i.size.is_none());
        assert_eq!(i.exif.camera.as_deref(), Some("Acme Cam"));
        assert_eq!(i.exif.shutter.as_deref(), Some("1/250 s"));

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// TIFF / PNG 的 EXIF 方向也要交换宽高并进入 inspect（B-13）。
    #[test]
    fn tiff_and_png_orientation_swaps_size() {
        let dir = std::env::temp_dir().join("vlite-core-orient-tp");
        let _ = std::fs::create_dir_all(&dir);

        // TIFF：640×480 + 方向 6（顺时针 90°）
        let mut t: Vec<u8> = Vec::new();
        t.extend_from_slice(b"II");
        t.extend_from_slice(&42u16.to_le_bytes());
        t.extend_from_slice(&8u32.to_le_bytes());
        t.extend_from_slice(&3u16.to_le_bytes());
        exif_entry(&mut t, 0x0100, 3, 1, 640);
        exif_entry(&mut t, 0x0101, 3, 1, 480);
        exif_entry(&mut t, 0x0112, 3, 1, 6);
        t.extend_from_slice(&0u32.to_le_bytes());
        let tif = dir.join("rot.tif");
        std::fs::write(&tif, &t).unwrap();
        assert_eq!(
            display_size(&tif),
            Some((480, 640)),
            "TIFF 方向 6 应交换宽高"
        );
        assert_eq!(exif_orientation(&tif), 6);
        let i = super::inspect(&tif).expect("TIFF 头部应能解析");
        assert_eq!((i.orientation, i.size), (6, Some((480, 640))));

        // PNG：640×480 + eXIf(方向 6)
        let mut ihdr = Vec::new();
        ihdr.extend_from_slice(&640u32.to_be_bytes());
        ihdr.extend_from_slice(&480u32.to_be_bytes());
        ihdr.extend_from_slice(&[8, 2, 0, 0, 0]);
        let mut png = b"\x89PNG\r\n\x1a\n".to_vec();
        png.extend_from_slice(&png_chunk(b"IHDR", &ihdr));
        png.extend_from_slice(&png_chunk(b"eXIf", &tiff_orientation_payload(6)));
        png.extend_from_slice(&png_chunk(b"IEND", b""));
        let pp = dir.join("rot.png");
        std::fs::write(&pp, &png).unwrap();
        assert_eq!(display_size(&pp), Some((480, 640)), "PNG 方向 6 应交换宽高");
        assert_eq!(exif_orientation(&pp), 6);

        let _ = std::fs::remove_dir_all(&dir);
    }
}
