//! WIC 缩放解码：按目标边长直接得到 RGBA 像素。
//!
//! GPUI 的 `img(path)` 走 `image` crate 的全分辨率解码：一张 16000×16000 的图
//! 会先解出约 1GB 像素，即使最终只显示 64px 或视口大小。这里改用 Windows
//! Imaging Component 的 `IWICBitmapScaler`，在解码阶段就缩到目标边长，
//! 内存与 CPU 都只跟"要显示多大"有关，不跟原图多大有关。
//!
//! 本模块只做一件事：文件 → 指定边长内的 RGBA 像素。
//! EXIF 方向校正、PNG 编码与缓存都在工具层，平台层保持纯净。

use std::fs::File;
use std::io::{Read as _, Seek as _, SeekFrom};
use std::os::windows::io::AsRawHandle;
use std::path::Path;

use windows::core::HSTRING;
use windows::Win32::Foundation::{CloseHandle, GENERIC_READ, HANDLE};
use windows::Win32::Graphics::Imaging::{
    CLSID_WICImagingFactory, GUID_WICPixelFormat32bppBGRA, IWICImagingFactory,
    WICBitmapDitherTypeNone, WICBitmapInterpolationModeFant, WICBitmapPaletteTypeCustom,
    WICDecodeMetadataCacheOnDemand, WICRect,
};
use windows::Win32::System::Com::{
    CoCreateInstance, CoInitializeEx, CoUninitialize, CLSCTX_INPROC_SERVER,
    COINIT_APARTMENTTHREADED,
};
use windows::Win32::System::Memory::{
    CreateFileMappingW, MapViewOfFile, UnmapViewOfFile, FILE_MAP_READ, MEMORY_MAPPED_VIEW_ADDRESS,
    PAGE_READONLY,
};

/// WIC 解码结果：已经按目标边长缩小，像素顺序为 **BGRA**。
///
/// 为什么是 BGRA 而不是 RGBA：GPUI 在 Windows 上的渲染目标是
/// `DXGI_FORMAT_B8G8R8A8_UNORM`，`RenderImage::as_bytes()` 直接把
/// `Frame` 的原始字节交给 `UpdateSubresource`，中间**不做任何转换**
/// （见 gpui 的 `directx_atlas.rs::upload` 与 `assets.rs::as_bytes`）。
///
/// 也就是说：谁产出 RGBA，谁就得自己再换一遍。而 BMP 源文件本身就是
/// BGR 顺序、WIC 在 Windows 上的原生格式也是 `32bppBGRA`——直接产出 BGRA
/// 是零转换路径；先写 RGBA 再由调用方换回来，等于每像素白做一次读写。
pub struct DecodedImage {
    pub width: u32,
    pub height: u32,
    pub bgra: Vec<u8>,
}

/// 源图上的一块矩形区域，坐标系是「显示坐标」：原点左上、y 向下。
///
/// 放大时只需要视口覆盖的这一小块，不需要把整张图解出来。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct PixelRect {
    pub x: u32,
    pub y: u32,
    pub width: u32,
    pub height: u32,
}

impl PixelRect {
    /// 裁剪到 `bounds` 内，并保证宽高至少为 1。
    pub fn clamped_to(self, bounds: (u32, u32)) -> Self {
        let x = self.x.min(bounds.0.saturating_sub(1));
        let y = self.y.min(bounds.1.saturating_sub(1));
        Self {
            x,
            y,
            width: self.width.min(bounds.0.saturating_sub(x)).max(1),
            height: self.height.min(bounds.1.saturating_sub(y)).max(1),
        }
    }

    /// 是否完全包含 `other`。缩放时用它判断缓存的图块够不够用。
    pub fn contains(self, other: Self) -> bool {
        self.x <= other.x
            && self.y <= other.y
            && other.x + other.width <= self.x + self.width
            && other.y + other.height <= self.y + self.height
    }
}

/// 解码源图的指定区域到 `out_w × out_h`。
///
/// 与 [`decode_scaled`] 的区别：这里不按「整图等比缩放」算目标尺寸，而是把
/// `rect` 这一块直接解成指定像素数。放大时只解视口覆盖的那一块，输出尺寸
/// 只跟视口物理像素有关——所以放大到 6400% 内存也不会涨。
/// 解码被新请求取代时的错误标记。
///
/// 取消不是失败：调用方看到它只清"在途"状态、就该重排新请求，
/// 不要弹错误面板也不要告警。
pub const DECODE_CANCELLED: &str = "解码已取消（被新请求取代）";

/// 取消令牌：共享代数 + "我是第几代"。代数对不上就提前退出。
type Cancel<'a> = Option<(&'a std::sync::atomic::AtomicU64, u64)>;

/// 令牌失配即已作废。
fn cancelled(cancel: Cancel<'_>) -> bool {
    cancel.is_some_and(|(token, generation)| {
        token.load(std::sync::atomic::Ordering::Relaxed) != generation
    })
}

pub fn decode_region(
    path: &Path,
    rect: PixelRect,
    source: (u32, u32),
    out_w: u32,
    out_h: u32,
    cancel: Cancel<'_>,
) -> Result<DecodedImage, String> {
    if out_w == 0 || out_h == 0 {
        return Err("解码目标尺寸不能为 0".to_string());
    }
    let rect = rect.clamped_to(source);
    if let Some(result) = decode_bmp_region(path, rect, out_w, out_h, cancel) {
        return result;
    }
    // WIC 的 CopyPixels 是一次整块调用，中途拦不住；进之前先看一眼令牌
    if cancelled(cancel) {
        return Err(DECODE_CANCELLED.to_string());
    }
    unsafe {
        let initialized = CoInitializeEx(None, COINIT_APARTMENTTHREADED).is_ok();
        let result = decode_wic_region(path, rect, out_w, out_h);
        if initialized {
            CoUninitialize();
        }
        result
    }
}

/// 从文件解码一张图，等比缩放到 `max_edge` 见方以内。
///
/// 每个调用线程自己初始化 COM：后台执行器里的线程并没有 STA，
/// 不配对 `CoInitializeEx` / `CoUninitialize` 会让 WIC 的工厂创建失败。
pub fn decode_scaled(path: &Path, max_edge: u32) -> Result<DecodedImage, String> {
    if max_edge == 0 {
        return Err("解码目标边长不能为 0".to_string());
    }
    // BMP 是未压缩格式：WIC 的 scaler 即使目标只有 1024px，也会先把源文件
    // 整张解成 32bpp（一张 500MB 的 BMP 就是约 700MB 像素）再缩放。这里按行
    // 采样只读取目标分辨率真正用到的行，内存与文件大小无关。
    if let Some(result) = decode_bmp_scaled(path, max_edge) {
        return result;
    }
    unsafe {
        // S_FALSE 表示本线程已经初始化过，仍需要配对一次 CoUninitialize。
        let initialized = CoInitializeEx(None, COINIT_APARTMENTTHREADED).is_ok();
        let result = decode_inner(path, max_edge);
        if initialized {
            CoUninitialize();
        }
        result
    }
}

/// 整文件只读映射。
///
/// BMP 采样要按"每输出行一次"的节奏读扫描线；机械盘上这就是几百次随机
/// 寻道（13220² 的图冷读 ≈13s，实测）。映射交给 OS 预读后，访问变成页错误、
/// 命中读取预取窗口，冷读耗时从"寻道次数"回到"吞吐"量级。
struct MappedFile {
    view: MEMORY_MAPPED_VIEW_ADDRESS,
    len: usize,
}

impl MappedFile {
    fn map(file: &File, len: usize) -> Option<Self> {
        if len == 0 {
            return None;
        }
        // SAFETY: 只读整体映射；视图生命周期由 Drop 控制，句柄在映射建立后立即关闭。
        unsafe {
            let handle = HANDLE(file.as_raw_handle() as _);
            let mapping = CreateFileMappingW(handle, None, PAGE_READONLY, 0, 0, None).ok()?;
            let view = MapViewOfFile(mapping, FILE_MAP_READ, 0, 0, 0);
            let _ = CloseHandle(mapping);
            if view.Value.is_null() {
                None
            } else {
                Some(Self { view, len })
            }
        }
    }

    fn bytes(&self) -> &[u8] {
        // SAFETY: 视图覆盖文件全部 len 字节，只读；&self 保证视图仍在前。
        unsafe { std::slice::from_raw_parts(self.view.Value as *const u8, self.len) }
    }
}

impl Drop for MappedFile {
    fn drop(&mut self) {
        // SAFETY: 视图只在这里解映射一次
        unsafe {
            let _ = UnmapViewOfFile(self.view);
        }
    }
}

/// 把采样要读的行区间批量交给 OS 异步预读。
///
/// 采样行在文件里是散布的；让映射按需逐页缺页，在机械盘上就是几百次
/// 随机寻道（实测 525MB 的 BMP 冷读 ≈13s）。`PrefetchVirtualMemory` 把
/// 它们合并成批量读，解码耗时回到吞吐量级。预读失败不影响正确性。
fn prefetch_rows(data: &[u8], info: &BmpInfo, rect: PixelRect, out_h: u32) {
    use windows::Win32::System::Memory::{PrefetchVirtualMemory, WIN32_MEMORY_RANGE_ENTRY};
    use windows::Win32::System::Threading::GetCurrentProcess;

    let mut ranges: Vec<WIN32_MEMORY_RANGE_ENTRY> = Vec::with_capacity(out_h as usize);
    for y in 0..out_h {
        let src_y = rect.y + (y as u64 * rect.height as u64 / out_h as u64) as u32;
        let src_y = src_y.min(info.height - 1);
        let row_index = if info.top_down {
            src_y
        } else {
            info.height - 1 - src_y
        } as u64;
        let start = (info.pixel_offset + row_index * info.stride as u64) as usize;
        if start.saturating_add(info.stride) > data.len() {
            continue; // 截断文件交给采样循环报错，别预读越界地址
        }
        ranges.push(WIN32_MEMORY_RANGE_ENTRY {
            VirtualAddress: data[start..].as_ptr() as *mut core::ffi::c_void,
            NumberOfBytes: info.stride,
        });
    }
    let handle = unsafe { GetCurrentProcess() };
    // 单次调用的条目数不宜过多（系统会分派给 IO 队列），按 64 条一批
    for chunk in ranges.chunks(64) {
        unsafe {
            let _ = PrefetchVirtualMemory(handle, chunk, 0);
        }
    }
}

/// 在映射好的 BMP 字节上按行采样（内存版，无系统调用）。
fn sample_bmp_bytes(
    data: &[u8],
    info: &BmpInfo,
    rect: PixelRect,
    out_w: u32,
    out_h: u32,
    cancel: Cancel<'_>,
) -> Result<Vec<u8>, String> {
    prefetch_rows(data, info, rect, out_h);
    let BmpInfo {
        width,
        height,
        top_down,
        bytes_per_pixel,
        stride,
        pixel_offset,
    } = *info;
    let mut bgra = vec![0u8; out_w as usize * out_h as usize * 4];
    for y in 0..out_h {
        // 每 8 行看一眼令牌：几何在解码途中被改掉时尽快让位，
        // 别把旧区域整幅跑完（大图一轮就是秒级）。
        if y % 8 == 0 && cancelled(cancel) {
            return Err(DECODE_CANCELLED.to_string());
        }
        // 输出行 y 映射到 rect 内的源行；rect 已经是显示坐标（顶行在前）。
        let src_y = rect.y + (y as u64 * rect.height as u64 / out_h as u64) as u32;
        let src_y = src_y.min(height - 1);
        let row_index = if top_down { src_y } else { height - 1 - src_y } as u64;
        let start = (pixel_offset + row_index * stride as u64) as usize;
        let end = start
            .checked_add(stride)
            .ok_or_else(|| "BMP 行偏移溢出".to_string())?;
        let row = data
            .get(start..end)
            .ok_or_else(|| "BMP 数据被截断".to_string())?;
        let out_row = y as usize * out_w as usize * 4;
        for x in 0..out_w {
            let src_x = (rect.x as u64 + x as u64 * rect.width as u64 / out_w as u64) as usize;
            let src_x = src_x.min(width as usize - 1) * bytes_per_pixel;
            let dst = out_row + x as usize * 4;
            // 源文件顺序就是 B,G,R（24bpp）或 B,G,R,X（32bpp），目标也是 B,G,R,A：
            // 前三字节原样搬，只补 alpha。**不要在这里做通道交换**——那会把
            // 后面上传纹理前又要换一次，两次互为抵消的纯开销。
            bgra[dst..dst + 3].copy_from_slice(&row[src_x..src_x + 3]);
            bgra[dst + 3] = 255;
        }
    }
    Ok(bgra)
}

/// BMP 按行采样的快速路径。
///
/// 只处理 BI_RGB 的 24/32bpp 位图——这两种是未压缩 BMP 的绝对主流。
/// 8bpp 调色板、RLE 压缩等变体交回 WIC，它们本来也不会解出几百 MB 像素。
///
/// 返回 `None` 表示"不是本路径能处理的 BMP，请走 WIC"；
/// `Some(Err(..))` 表示确认是 BMP 但文件损坏，直接报错而不是静默回退。
fn decode_bmp_scaled(path: &Path, max_edge: u32) -> Option<Result<DecodedImage, String>> {
    let (mut file, info) = open_bmp(path)?;
    let (width, height) = (info.width, info.height);
    let rect = PixelRect {
        x: 0,
        y: 0,
        width,
        height,
    };
    let (out_w, out_h) = fit_into(width, height, max_edge);
    let bgra = sample_bmp_mapped_or_seek(&mut file, &info, rect, out_w, out_h, None);
    Some(bgra.map(|bgra| DecodedImage {
        width: out_w,
        height: out_h,
        bgra,
    }))
}

/// BMP 头里采样需要的参数。
struct BmpInfo {
    width: u32,
    height: u32,
    top_down: bool,
    bytes_per_pixel: usize,
    stride: usize,
    pixel_offset: u64,
}

/// 打开并解析 BMP；不是本路径能处理的格式返回 `None`，交给 WIC。
fn open_bmp(path: &Path) -> Option<(File, BmpInfo)> {
    let mut file = File::open(path).ok()?;
    let mut head = [0u8; 54];
    if file.read_exact(&mut head).is_err() || &head[..2] != b"BM" {
        return None;
    }
    let pixel_offset = u32::from_le_bytes(head[10..14].try_into().ok()?) as u64;
    let dib_size = u32::from_le_bytes(head[14..18].try_into().ok()?);
    let width = i32::from_le_bytes(head[18..22].try_into().ok()?);
    let raw_height = i32::from_le_bytes(head[22..26].try_into().ok()?);
    let bpp = u16::from_le_bytes(head[28..30].try_into().ok()?);
    let compression = u32::from_le_bytes(head[30..34].try_into().ok()?);
    // 只接 BI_RGB + 24/32bpp。DIB 头至少 BITMAPINFOHEADER(40)。
    if dib_size < 40 || compression != 0 || !(bpp == 24 || bpp == 32) {
        return None;
    }
    if width <= 0 || raw_height == 0 {
        return None;
    }
    let width = width as u32;
    let bytes_per_pixel = (bpp / 8) as usize;
    Some((
        file,
        BmpInfo {
            width,
            height: raw_height.unsigned_abs(),
            top_down: raw_height < 0,
            bytes_per_pixel,
            stride: (width as usize * bytes_per_pixel).div_ceil(4) * 4,
            pixel_offset,
        },
    ))
}

/// 从 BMP 的 `rect` 区域采样出 `out_w × out_h` 的 **BGRA** 像素。
fn sample_bmp(
    file: &mut File,
    info: &BmpInfo,
    rect: PixelRect,
    out_w: u32,
    out_h: u32,
    cancel: Cancel<'_>,
) -> Result<Vec<u8>, String> {
    let BmpInfo {
        width,
        height,
        top_down,
        bytes_per_pixel,
        stride,
        pixel_offset,
    } = *info;
    let mut bgra = vec![0u8; out_w as usize * out_h as usize * 4];
    let mut row = vec![0u8; stride];
    let read_row = |file: &mut File, row_index: u32, row: &mut [u8]| -> Result<(), String> {
        let offset = pixel_offset
            .checked_add(row_index as u64 * stride as u64)
            .ok_or_else(|| "BMP 行偏移溢出".to_string())?;
        file.seek(SeekFrom::Start(offset))
            .map_err(|e| format!("BMP 定位失败：{e}"))?;
        file.read_exact(row)
            .map_err(|e| format!("BMP 读取扫描线失败：{e}"))
    };

    for y in 0..out_h {
        // 每 8 行看一眼令牌（与映射路径一致）
        if y % 8 == 0 && cancelled(cancel) {
            return Err(DECODE_CANCELLED.to_string());
        }
        // 输出行 y 映射到 rect 内的源行；rect 已经是显示坐标（顶行在前）。
        let src_y = rect.y + (y as u64 * rect.height as u64 / out_h as u64) as u32;
        let src_y = src_y.min(height - 1);
        let row_index = if top_down { src_y } else { height - 1 - src_y };
        read_row(file, row_index, &mut row)?;
        let out_row = y as usize * out_w as usize * 4;
        for x in 0..out_w {
            let src_x = (rect.x as u64 + x as u64 * rect.width as u64 / out_w as u64) as usize;
            let src_x = src_x.min(width as usize - 1) * bytes_per_pixel;
            let dst = out_row + x as usize * 4;
            // 源文件顺序就是 B,G,R（24bpp）或 B,G,R,X（32bpp），目标也是 B,G,R,A：
            // 前三字节原样搬，只补 alpha。**不要在这里做通道交换**——那会把
            // 后面上传纹理前又要换一次，两次互为抵消的纯开销。
            bgra[dst..dst + 3].copy_from_slice(&row[src_x..src_x + 3]);
            bgra[dst + 3] = 255;
        }
    }
    Ok(bgra)
}

/// 映射优先、失败退回逐行 seek 的采样入口。
fn sample_bmp_mapped_or_seek(
    file: &mut File,
    info: &BmpInfo,
    rect: PixelRect,
    out_w: u32,
    out_h: u32,
    cancel: Cancel<'_>,
) -> Result<Vec<u8>, String> {
    if let Ok(meta) = file.metadata() {
        if let Some(mapped) = MappedFile::map(file, meta.len() as usize) {
            return sample_bmp_bytes(mapped.bytes(), info, rect, out_w, out_h, cancel);
        }
    }
    sample_bmp(file, info, rect, out_w, out_h, cancel)
}

/// BMP 区域解码快速路径。
fn decode_bmp_region(
    path: &Path,
    rect: PixelRect,
    out_w: u32,
    out_h: u32,
    cancel: Cancel<'_>,
) -> Option<Result<DecodedImage, String>> {
    let (mut file, info) = open_bmp(path)?;
    Some(
        sample_bmp_mapped_or_seek(&mut file, &info, rect, out_w, out_h, cancel).map(|bgra| {
            DecodedImage {
                width: out_w,
                height: out_h,
                bgra,
            }
        }),
    )
}

/// WIC 区域解码：clipper 先裁出区域，scaler 再缩到目标尺寸。
unsafe fn decode_wic_region(
    path: &Path,
    rect: PixelRect,
    out_w: u32,
    out_h: u32,
) -> Result<DecodedImage, String> {
    let wide = HSTRING::from(path.to_string_lossy().as_ref());
    let factory: IWICImagingFactory =
        CoCreateInstance(&CLSID_WICImagingFactory, None, CLSCTX_INPROC_SERVER)
            .map_err(|e| e.to_string())?;
    let decoder = factory
        .CreateDecoderFromFilename(&wide, None, GENERIC_READ, WICDecodeMetadataCacheOnDemand)
        .map_err(|e| e.to_string())?;
    let frame = decoder.GetFrame(0).map_err(|e| e.to_string())?;
    let clipper = factory.CreateBitmapClipper().map_err(|e| e.to_string())?;
    let wic_rect = WICRect {
        X: rect.x as i32,
        Y: rect.y as i32,
        Width: rect.width as i32,
        Height: rect.height as i32,
    };
    clipper
        .Initialize(&frame, &wic_rect)
        .map_err(|e| e.to_string())?;
    let scaler = factory.CreateBitmapScaler().map_err(|e| e.to_string())?;
    scaler
        .Initialize(&clipper, out_w, out_h, WICBitmapInterpolationModeFant)
        .map_err(|e| e.to_string())?;
    let converter = factory.CreateFormatConverter().map_err(|e| e.to_string())?;
    converter
        .Initialize(
            &scaler,
            // 32bppBGRA 是 Windows 的原生顺序，也是 GPU 纹理顺序：
            // 请求 RGBA 会让 WIC 多做一次转换，换来的是调用方再换回去，纯浪费。
            &GUID_WICPixelFormat32bppBGRA,
            WICBitmapDitherTypeNone,
            None,
            0.0,
            WICBitmapPaletteTypeCustom,
        )
        .map_err(|e| e.to_string())?;
    let mut bgra = vec![0u8; out_w as usize * out_h as usize * 4];
    converter
        .CopyPixels(std::ptr::null(), out_w * 4, &mut bgra)
        .map_err(|e| e.to_string())?;
    Ok(DecodedImage {
        width: out_w,
        height: out_h,
        bgra,
    })
}

unsafe fn decode_inner(path: &Path, max_edge: u32) -> Result<DecodedImage, String> {
    let wide = HSTRING::from(path.to_string_lossy().as_ref());
    let factory: IWICImagingFactory =
        CoCreateInstance(&CLSID_WICImagingFactory, None, CLSCTX_INPROC_SERVER)
            .map_err(|e| e.to_string())?;
    let decoder = factory
        .CreateDecoderFromFilename(&wide, None, GENERIC_READ, WICDecodeMetadataCacheOnDemand)
        .map_err(|e| e.to_string())?;
    let frame = decoder.GetFrame(0).map_err(|e| e.to_string())?;

    let mut source_width = 0u32;
    let mut source_height = 0u32;
    frame
        .GetSize(&mut source_width, &mut source_height)
        .map_err(|e| e.to_string())?;
    let (width, height) = fit_into(source_width, source_height, max_edge);
    if width == 0 || height == 0 {
        return Err("图片尺寸无效，无法解码".to_string());
    }

    let scaler = factory.CreateBitmapScaler().map_err(|e| e.to_string())?;
    scaler
        .Initialize(&frame, width, height, WICBitmapInterpolationModeFant)
        .map_err(|e| e.to_string())?;
    let converter = factory.CreateFormatConverter().map_err(|e| e.to_string())?;
    converter
        .Initialize(
            &scaler,
            // 同 `decode_wic_region`：BGRA 是原生顺序，避免多一次转换。
            &GUID_WICPixelFormat32bppBGRA,
            WICBitmapDitherTypeNone,
            None,
            0.0,
            WICBitmapPaletteTypeCustom,
        )
        .map_err(|e| e.to_string())?;

    let mut bgra = vec![0u8; width as usize * height as usize * 4];
    converter
        .CopyPixels(std::ptr::null(), width * 4, &mut bgra)
        .map_err(|e| e.to_string())?;
    Ok(DecodedImage {
        width,
        height,
        bgra,
    })
}

/// 等比缩放到 `max_edge` 见方以内；小图不放大。
pub fn fit_into(width: u32, height: u32, max_edge: u32) -> (u32, u32) {
    if width == 0 || height == 0 || max_edge == 0 {
        return (0, 0);
    }
    let scale = (max_edge as f64 / width as f64)
        .min(max_edge as f64 / height as f64)
        .min(1.0);
    (
        (width as f64 * scale).round().max(1.0) as u32,
        (height as f64 * scale).round().max(1.0) as u32,
    )
}

#[cfg(test)]
mod tests {
    use std::path::Path;

    use super::{decode_bmp_scaled, decode_scaled, fit_into};

    #[test]
    fn fit_into_preserves_aspect_and_caps() {
        assert_eq!(fit_into(16000, 8000, 64), (64, 32));
        assert_eq!(fit_into(8000, 16000, 64), (32, 64));
        assert_eq!(fit_into(50, 25, 64), (50, 25));
    }

    #[test]
    fn fit_into_never_emits_zero_for_valid_input() {
        assert_eq!(fit_into(0, 10, 64), (0, 0));
        assert_eq!(fit_into(10, 0, 64), (0, 0));
        assert_eq!(fit_into(10, 10, 0), (0, 0));
        let (w, h) = fit_into(100000, 3, 64);
        assert!(w >= 1 && h >= 1);
        assert!(w <= 64 && h <= 64);
    }

    /// 造一张 bottom-up 的 24bpp BMP：宽 4 高 2，像素按 BGR 存。
    /// 顶行填红、底行填蓝，缩到 2px 后应只取顶行的红像素。
    fn make_bmp(path: &std::path::Path) {
        use std::io::Write as _;
        let width = 4u32;
        let height = 2i32;
        let stride = width as usize * 3;
        let image_size = stride * 2;
        let mut bytes = Vec::new();
        bytes.extend_from_slice(b"BM");
        bytes.extend_from_slice(&((54 + image_size) as u32).to_le_bytes());
        bytes.extend_from_slice(&[0; 4]);
        bytes.extend_from_slice(&54u32.to_le_bytes());
        bytes.extend_from_slice(&40u32.to_le_bytes());
        bytes.extend_from_slice(&width.to_le_bytes());
        bytes.extend_from_slice(&height.to_le_bytes());
        bytes.extend_from_slice(&1u16.to_le_bytes());
        bytes.extend_from_slice(&24u16.to_le_bytes());
        bytes.extend_from_slice(&0u32.to_le_bytes());
        bytes.extend_from_slice(&(image_size as u32).to_le_bytes());
        bytes.extend_from_slice(&[0; 16]);
        // bottom-up：文件第一行是图像底行（蓝），第二行是顶行（红）。
        bytes.extend_from_slice(&[255, 0, 0].repeat(4));
        bytes.extend_from_slice(&[0, 0, 255].repeat(4));
        let mut file = std::fs::File::create(path).unwrap();
        file.write_all(&bytes).unwrap();
    }

    #[test]
    fn bmp_fast_path_samples_correct_rows() {
        let dir = std::env::temp_dir().join("vlite-bmp-fast-path");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("bottom_up.bmp");
        make_bmp(&path);
        let decoded = decode_scaled(&path, 2).expect("BMP 快速路径应能解码");
        assert_eq!((decoded.width, decoded.height), (2, 1));
        assert_eq!(
            decoded.bgra,
            vec![0, 0, 255, 255, 0, 0, 255, 255],
            "缩到 1 行时应取顶行的红色像素；输出是 BGRA，红色是 B=0 G=0 R=255 A=255"
        );

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 映射路径与 seek 路径必须产出完全一致的像素（逐字节相等）。
    #[test]
    fn mapped_sampling_matches_seek_sampling() {
        let dir = std::env::temp_dir().join("vlite-bmp-mmap");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("mmap.bmp");
        make_bmp(&path);

        let (mut file, info) = super::open_bmp(&path).expect("BMP 头应能解析");
        let rect = super::PixelRect {
            x: 0,
            y: 0,
            width: info.width,
            height: info.height,
        };
        let seek = super::sample_bmp(&mut file, &info, rect, info.width, info.height, None)
            .expect("seek 采样");
        let mapped =
            super::sample_bmp_mapped_or_seek(&mut file, &info, rect, info.width, info.height, None)
                .expect("映射采样");
        assert_eq!(seek, mapped);

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn bmp_fast_path_skips_unsupported_variants() {
        let dir = std::env::temp_dir().join("vlite-bmp-skip");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("paletted.bmp");
        std::fs::write(&path, b"BM1234567890123456").unwrap();
        assert!(
            decode_bmp_scaled(&path, 64).is_none(),
            "调色板 BMP 应交回 WIC"
        );
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 造一张 8bpp 调色板 BMP，调色板里只有一个纯红。
    ///
    /// 快速路径只接 24/32bpp，所以这文件必然落到 WIC——用来验证
    /// "WIC 那条路产出的也是 BGRA"，而不是只有 BMP 快速路径对。
    fn make_paletted_red_bmp(path: &std::path::Path) {
        let width = 4usize;
        let height = 4usize;
        // 8bpp 每像素 1 字节，行对齐到 4 字节；4 像素正好对齐。
        let stride = width.div_ceil(4) * 4;
        let image_size = stride * height;
        let pixel_offset = 54 + 4; // 头 + 1 项调色板
        let mut bytes = Vec::new();
        bytes.extend_from_slice(b"BM");
        bytes.extend_from_slice(&((pixel_offset + image_size) as u32).to_le_bytes());
        bytes.extend_from_slice(&[0; 4]);
        bytes.extend_from_slice(&(pixel_offset as u32).to_le_bytes());
        bytes.extend_from_slice(&40u32.to_le_bytes());
        bytes.extend_from_slice(&(width as i32).to_le_bytes());
        bytes.extend_from_slice(&(height as i32).to_le_bytes());
        bytes.extend_from_slice(&1u16.to_le_bytes());
        bytes.extend_from_slice(&8u16.to_le_bytes());
        bytes.extend_from_slice(&0u32.to_le_bytes());
        bytes.extend_from_slice(&(image_size as u32).to_le_bytes());
        bytes.extend_from_slice(&[0; 8]); // biXPelsPerMeter / biYPelsPerMeter
        bytes.extend_from_slice(&1u32.to_le_bytes()); // biClrUsed：只有 1 项
        bytes.extend_from_slice(&1u32.to_le_bytes()); // biClrImportant
        bytes.extend_from_slice(&[0, 0, 255, 0]); // 调色板项：B=0 G=0 R=255
        bytes.extend(std::iter::repeat_n(0u8, image_size)); // 全部用第 0 项
        std::fs::write(path, &bytes).unwrap();
    }

    /// WIC 路径必须和快速路径产出同样的通道顺序。
    ///
    /// 这条断言是给"红蓝互换"兜底的：通道顺序错了画面依然"能显示"，
    /// 只是颜色全反，靠肉眼很难在渐变图上发现。
    #[test]
    fn wic_path_outputs_bgra_too() {
        let dir = std::env::temp_dir().join("vlite-wic-bgra");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("paletted_red.bmp");
        make_paletted_red_bmp(&path);

        let decoded = decode_scaled(&path, 4).expect("WIC 应能解码调色板 BMP");
        assert_eq!(
            &decoded.bgra[0..4],
            &[0, 0, 255, 255],
            "WIC 路径也必须产出 BGRA：纯红是 B=0 G=0 R=255 A=255"
        );

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 手动验证 WIC 真能解码：需要 `VLITE_TEST_IMAGE` 指向一张真实图片。
    ///
    /// 不放进默认测试集，是因为 CI 上没有稳定的测试图；本地排查解码失败时用
    /// `--ignored` 单独跑。
    #[test]
    #[ignore = "需要 VLITE_TEST_IMAGE 指向一张真实图片"]
    fn decodes_real_image_from_env() {
        let Ok(path) = std::env::var("VLITE_TEST_IMAGE") else {
            return;
        };
        let decoded = decode_scaled(Path::new(&path), 64).expect("WIC 应能解码这张图");
        assert!(decoded.width <= 64 && decoded.height <= 64);
        assert_eq!(
            decoded.bgra.len(),
            decoded.width as usize * decoded.height as usize * 4
        );
    }

    /// 取消令牌失配时采样应立即中止；代数一致时正常产出（B-02 的机制点）。
    #[test]
    fn sampling_aborts_when_cancel_token_is_stale() {
        use std::sync::atomic::AtomicU64;

        let dir = std::env::temp_dir().join("vlite-bmp-cancel");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("cancel.bmp");
        make_bmp(&path);

        let (mut file, info) = super::open_bmp(&path).expect("BMP 头应能解析");
        let rect = super::PixelRect {
            x: 0,
            y: 0,
            width: info.width,
            height: info.height,
        };
        let token = AtomicU64::new(2);
        let stale = super::sample_bmp_mapped_or_seek(
            &mut file,
            &info,
            rect,
            info.width,
            info.height,
            Some((&token, 1)),
        );
        assert_eq!(stale.unwrap_err(), super::DECODE_CANCELLED);

        token.store(1, std::sync::atomic::Ordering::Relaxed);
        let fresh = super::sample_bmp_mapped_or_seek(
            &mut file,
            &info,
            rect,
            info.width,
            info.height,
            Some((&token, 1)),
        );
        assert!(fresh.is_ok(), "代数一致时不应被取消");

        let _ = std::fs::remove_dir_all(&dir);
    }
}
