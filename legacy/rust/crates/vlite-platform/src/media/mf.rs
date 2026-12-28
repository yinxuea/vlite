//! Media Foundation 适配：探测、视频源读取器、像素格式转换。
//!
//! 三条约束决定了这里的形状：
//! - COM 是**按线程**的模型：每个进入解码的线程必须先把自己初始化成 MTA，
//!   MF 的解码器与 D3D 管理器都是自由线程对象；`MFStartup` 则是进程一次。
//! - 源读取器按 stream 索引工作，没有公开的 presentation descriptor 枚举口，
//!   所以流扫描靠 `GetNativeMediaType` 递增探测，越界即结束。
//! - 硬解帧留在 GPU 上，GPUI 没有共享纹理接口，必须回读到系统内存：
//!   优先让 MF 用高级视频处理输出 RGB32（BGRA 字节序），失败才退 NV12 + CPU 转换。

use std::path::Path;
use std::sync::Once;

use windows::core::{IUnknown, Interface, GUID, HSTRING};
use windows::Win32::Foundation::{HMODULE, RPC_E_CHANGED_MODE};
use windows::Win32::Graphics::Direct3D::D3D_DRIVER_TYPE_HARDWARE;
use windows::Win32::Graphics::Direct3D10::ID3D10Multithread;
use windows::Win32::Graphics::Direct3D11::{
    D3D11CreateDevice, ID3D11Device, D3D11_CREATE_DEVICE_BGRA_SUPPORT,
    D3D11_CREATE_DEVICE_VIDEO_SUPPORT, D3D11_SDK_VERSION,
};
use windows::Win32::Graphics::Dxgi::IDXGIAdapter;
use windows::Win32::Media::MediaFoundation::*;
use windows::Win32::System::Com::StructuredStorage::{
    PROPVARIANT, PROPVARIANT_0, PROPVARIANT_0_0, PROPVARIANT_0_0_0,
};
use windows::Win32::System::Com::{CoInitializeEx, COINIT_MULTITHREADED};
use windows::Win32::System::Variant::{VT_I8, VT_UI8};

use super::{AudioChunk, MediaError, MediaInfo, VideoFrame};
use crate::media::rotate;

/// 视频解码的输出格式。`VideoReader::open` 返回它，调用方据此知道
/// `VideoFrame` 里是 MF 原生 RGB32 还是平台层转过的 BGRA。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum FrameFormat {
    /// MF 直接输出 RGB32（字节序 BGRA），一行 `abs(stride)` 字节。
    Rgb32,
    /// MF 输出 NV12，平台层按 BT.709 转成 BGRA，stride 恒为正。
    Nv12,
}

static MF_INIT: Once = Once::new();

thread_local! {
    static COM_INIT: () = init_com_for_thread();
}

/// 确保**当前线程**已进入 COM 多线程套间；重复调用无副作用。
///
/// 解码线程、探测线程都要先过这里；没有配对反初始化是刻意的——
/// 线程退出时 ole32 自己回收，提前 `CoUninitialize` 反而会踩到别的组件。
pub(crate) fn com_init_thread() {
    COM_INIT.with(|_| ());
}

fn init_com_for_thread() {
    let hr = unsafe { CoInitializeEx(None, COINIT_MULTITHREADED) };
    // S_FALSE（已初始化）也是成功；RPC_E_CHANGED_MODE 说明线程已被别处初始化，
    // MF 照样能用，不该在这里阻断
    if !hr.is_ok() && hr != RPC_E_CHANGED_MODE {
        vlite_core::log::error(format!("COM MTA 初始化失败 hr={:#010x}", hr.0));
    }
}

fn mf_startup() {
    MF_INIT.call_once(|| {
        if let Err(e) = unsafe { MFStartup(MF_VERSION, MFSTARTUP_LITE) } {
            vlite_core::log::error(format!("MFStartup 失败：{e}"));
        }
    });
}

/// D3D 管理器不可用时只警告一次并继续软解——这是预期分支，不是错误。
fn try_d3d_manager() -> Option<IMFDXGIDeviceManager> {
    match create_d3d_manager() {
        Ok(manager) => {
            vlite_core::log::info("MF 硬解：D3D11 设备管理器已启用");
            Some(manager)
        }
        Err(e) => {
            vlite_core::log::warn(format!("MF 硬解不可用，改软解：{e}"));
            None
        }
    }
}

fn create_d3d_manager() -> Result<IMFDXGIDeviceManager, MediaError> {
    unsafe {
        let mut device: Option<ID3D11Device> = None;
        let flags = D3D11_CREATE_DEVICE_BGRA_SUPPORT | D3D11_CREATE_DEVICE_VIDEO_SUPPORT;
        D3D11CreateDevice(
            None::<&IDXGIAdapter>,
            D3D_DRIVER_TYPE_HARDWARE,
            HMODULE::default(),
            flags,
            None,
            D3D11_SDK_VERSION,
            Some(&mut device),
            None,
            None,
        )?;
        let device = device.ok_or_else(|| MediaError::new("D3D11CreateDevice 返回空设备"))?;
        // 解码器在工作线程提交 D3D 命令；不开多线程保护会和 UI 线程的
        // 设备使用并发冲突，表现为随机挂死
        let multithread: ID3D10Multithread = device.cast()?;
        let _ = multithread.SetMultithreadProtected(true);
        let mut token = 0u32;
        let mut manager: Option<IMFDXGIDeviceManager> = None;
        MFCreateDXGIDeviceManager(&mut token, &mut manager)?;
        let manager = manager.ok_or_else(|| MediaError::new("MFCreateDXGIDeviceManager 返回空"))?;
        let device_unknown: IUnknown = device.cast()?;
        manager.ResetDevice(&device_unknown, token)?;
        Ok(manager)
    }
}

fn create_reader(path: &Path, want_video: bool) -> Result<IMFSourceReader, MediaError> {
    mf_startup();
    // MFCreateFile 的 URL 参数接受本地路径，免得手工拼 file:/// 又踩转义
    let url = HSTRING::from(path.to_string_lossy().as_ref());
    let byte_stream = unsafe {
        MFCreateFile(
            MF_ACCESSMODE_READ,
            MF_OPENMODE_FAIL_IF_NOT_EXIST,
            MF_FILEFLAGS_NONE,
            &url,
        )?
    };
    let mut attrs_opt: Option<IMFAttributes> = None;
    unsafe { MFCreateAttributes(&mut attrs_opt, 4)? };
    let attrs = attrs_opt.ok_or_else(|| MediaError::new("MFCreateAttributes 返回空"))?;
    unsafe { attrs.SetUINT32(&MF_READWRITE_ENABLE_HARDWARE_TRANSFORMS, 1)? };
    // 高级视频处理要求 D3D 管理器在场：只设属性不给管理器会让
    // MFCreateSourceReaderFromByteStream 直接失败，所以两者同进同退
    if want_video {
        if let Some(manager) = try_d3d_manager() {
            let manager: IUnknown = manager.cast()?;
            unsafe {
                attrs.SetUINT32(&MF_SOURCE_READER_ENABLE_ADVANCED_VIDEO_PROCESSING, 1)?;
                attrs.SetUnknown(&MF_SOURCE_READER_D3D_MANAGER, &manager)?;
            }
        }
    }
    Ok(unsafe { MFCreateSourceReaderFromByteStream(&byte_stream, &attrs)? })
}

/// 枚举出来的一条流信息。
struct StreamScan {
    /// 首个视频流索引。
    video: Option<u32>,
    /// **原始**（未旋转）宽高。设置输出类型必须用它：解码器只认存储方向。
    size: (u32, u32),
    has_audio: bool,
    /// 显示时要顺时针转的角度（0/90/180/270）。
    rotation: u32,
}

/// 枚举所有 stream。上限只是防御死循环，越界返回 MF_E_INVALIDSTREAMNUMBER。
fn scan_streams(reader: &IMFSourceReader) -> Result<StreamScan, MediaError> {
    let mut scan = StreamScan {
        video: None,
        size: (0, 0),
        has_audio: false,
        rotation: 0,
    };
    let mut index = 0u32;
    while index < 64 {
        let media_type = match unsafe { reader.GetNativeMediaType(index, 0) } {
            Ok(media_type) => media_type,
            Err(e) if e.code() == MF_E_INVALIDSTREAMNUMBER => break,
            Err(e) => return Err(e.into()),
        };
        match unsafe { media_type.GetGUID(&MF_MT_MAJOR_TYPE) } {
            Ok(major) if major == MFMediaType_Video => {
                if scan.video.is_none() {
                    scan.video = Some(index);
                    scan.size = frame_size(&media_type).unwrap_or((0, 0));
                    scan.rotation = read_rotation(&media_type);
                }
            }
            Ok(major) if major == MFMediaType_Audio => scan.has_audio = true,
            _ => {}
        }
        index += 1;
    }
    Ok(scan)
}

/// 读显示旋转角。缺失或不是 90 的倍数时按 0 处理——宁可不动，也不要转歪。
///
/// 属性语义是"内容已被**逆时针**转过多少"（MS 文档原话），所以还原就是把帧
/// **顺时针**转同样的角度（见 `media::rotate`）。
fn read_rotation(media_type: &IMFMediaType) -> u32 {
    match unsafe { media_type.GetUINT32(&MF_MT_VIDEO_ROTATION) } {
        Ok(deg) if deg.is_multiple_of(90) => deg % 360,
        _ => 0,
    }
}

/// 显示尺寸：旋转 90/270 时宽高互换。
fn display_size(size: (u32, u32), rotation: u32) -> (u32, u32) {
    match rotation {
        90 | 270 => (size.1, size.0),
        _ => size,
    }
}

fn frame_size(media_type: &IMFMediaType) -> Option<(u32, u32)> {
    let packed = unsafe { media_type.GetUINT64(&MF_MT_FRAME_SIZE) }.ok()?;
    let width = (packed >> 32) as u32;
    let height = packed as u32;
    (width > 0 && height > 0).then_some((width, height))
}

fn read_duration(reader: &IMFSourceReader) -> f64 {
    let Ok(position) = (unsafe {
        reader.GetPresentationAttribute(MF_SOURCE_READER_MEDIASOURCE.0 as u32, &MF_PD_DURATION)
    }) else {
        return 0.0;
    };
    // 100ns 计数的时长的 PROPVARIANT 类型在 VT_I8 / VT_UI8 之间不统一，两种都认
    unsafe {
        let variant = &position.Anonymous.Anonymous;
        if variant.vt == VT_I8 {
            ticks_to_seconds(variant.Anonymous.hVal)
        } else if variant.vt == VT_UI8 {
            ticks_to_seconds(variant.Anonymous.uhVal as i64)
        } else {
            0.0
        }
    }
}

fn ticks_to_seconds(ticks: i64) -> f64 {
    if ticks > 0 {
        ticks as f64 / 1e7
    } else {
        0.0
    }
}

/// 打开源读取器后拿到的一切：读取器、元信息、视频流索引、原始尺寸与旋转角。
struct Opened {
    reader: IMFSourceReader,
    info: MediaInfo,
    video: Option<u32>,
    /// 解码器输出的**原始**尺寸（未旋转）。设置输出类型只能用这个。
    native: (u32, u32),
    /// 显示时要顺时针转的角度。`info` 里的宽高已经按它换过来。
    rotation: u32,
}

/// 打开源读取器并收集元信息。`want_video = false` 时不建 D3D、不选流，
/// 供 `probe` 轻量读元数据。
fn open_reader(path: &Path, want_video: bool) -> Result<Opened, MediaError> {
    com_init_thread();
    let reader = create_reader(path, want_video)?;
    let scan = scan_streams(&reader)?;
    let duration = read_duration(&reader);
    if want_video {
        if let Some(index) = scan.video {
            unsafe {
                reader.SetStreamSelection(MF_SOURCE_READER_ALL_STREAMS.0 as u32, false)?;
                reader.SetStreamSelection(index, true)?;
            }
        }
    }
    let display = display_size(scan.size, scan.rotation);
    let info = MediaInfo {
        duration,
        width: display.0,
        height: display.1,
        has_audio: scan.has_audio,
    };
    Ok(Opened {
        reader,
        info,
        video: scan.video,
        native: scan.size,
        rotation: scan.rotation,
    })
}

/// 只读元数据：不建 D3D 管理器、不设输出类型，拿不到视频轨也照样返回。
///
/// 宽高已是**显示尺寸**（竖拍视频 90/270 度互换过）：开窗与换片按它算比例，
/// 否则竖屏片子会拿到一个横窗，转正后左右两大块黑边。
pub fn probe(path: &Path) -> Result<MediaInfo, MediaError> {
    Ok(open_reader(path, false)?.info)
}

/// 视频源读取器：一次打开，之后 `read` / `seek` 都在这条 pipe 上。
pub struct VideoReader {
    reader: IMFSourceReader,
    stream: u32,
    width: u32,
    height: u32,
    /// RGB32：输出缓冲的行距（带符号，负 = 自底向上）；NV12：亮度平面行距（正）
    stride: i32,
    format: FrameFormat,
    /// 显示时要顺时针转的角度（0/90/180/270）。解码器不管这条元数据，
    /// 由 `decode_sample` 在出帧时转正——竖拍视频否则会横躺着播。
    rotation: u32,
    /// seek 命中的目标帧，下一次 `read` 直接吐出，免得丢掉正好在目标点的那帧
    pending: Option<VideoFrame>,
}

impl VideoReader {
    pub fn open(path: &Path) -> Result<(Self, MediaInfo, FrameFormat), MediaError> {
        let opened = open_reader(path, true)?;
        let Opened {
            reader,
            mut info,
            video,
            native,
            rotation,
        } = opened;
        let stream = video.ok_or_else(|| MediaError::new("此文件没有视频轨道"))?;
        if native.0 == 0 || native.1 == 0 {
            return Err(MediaError::new("无法确定视频尺寸"));
        }
        // 输出类型用**原始**尺寸：解码器只按存储方向出帧，旋转是我们自己做的。
        //
        // 这里刻意**不**按屏幕/窗口尺寸降采样。试过让源读取器的 video processor
        // 直接输出小尺寸（回读量能降到 1/4），实测反而慢 4 倍——4K 样片原生
        // 22.7ms/帧，输出 1080p 要 37.8ms、720p 要 42.8ms；1080p 样片原生
        // 8.4ms，输出 720p 变 34.4ms。缩放走的是软件 video processor，多出来的
        // 那一趟整幅转换比省下的回读还贵。真要省，只能让帧留在 GPU 上不回读。
        let format = set_output_type(&reader, stream, native.0, native.1)?;
        // 源解码器可能调整尺寸（对齐到宏块），以当前输出类型为准
        let current = unsafe { reader.GetCurrentMediaType(stream)? };
        let (width, height) = frame_size(&current).unwrap_or(native);
        let stride = read_stride(&current, width, format);
        // 元信息对外报显示尺寸：旋转 90/270 时宽高互换
        let display = display_size((width, height), rotation);
        info.width = display.0;
        info.height = display.1;
        vlite_core::log::info(format!(
            "视频解码路径：{format:?} {width}x{height} stride={stride} rotation={rotation}°"
        ));
        Ok((
            Self {
                reader,
                stream,
                width,
                height,
                stride,
                format,
                rotation,
                pending: None,
            },
            info,
            format,
        ))
    }

    /// 阻塞读一帧；`None` 表示 EOS。
    pub fn read(&mut self) -> Result<Option<VideoFrame>, MediaError> {
        if let Some(frame) = self.pending.take() {
            return Ok(Some(frame));
        }
        match self.read_sample()? {
            Some((pts, sample)) => Ok(Some(self.decode_sample(&sample, pts)?)),
            None => Ok(None),
        }
    }

    /// 只取样本与时间戳，**不转成 RGB**。
    ///
    /// `seek` 要沿关键帧一路丢到目标点，那些被丢掉的帧如果也走 `decode_sample`，
    /// 每一帧都是一次整幅拷贝 + 一次新分配（1280x720 RGB32 就 3.7MB，1080p 8MB）。
    /// 定位只关心时间戳，把这一步拆出来，只有命中的那一帧才转图。解码本身省不掉
    /// （帧间有依赖，必须一帧帧解），但"解完再整幅搬一遍又扔掉"是纯浪费。
    fn read_sample(&mut self) -> Result<Option<(f64, IMFSample)>, MediaError> {
        loop {
            let mut flags = 0u32;
            let mut timestamp = 0i64;
            let mut sample: Option<IMFSample> = None;
            unsafe {
                self.reader.ReadSample(
                    self.stream,
                    0,
                    None,
                    Some(&mut flags),
                    Some(&mut timestamp),
                    Some(&mut sample),
                )?;
            }
            if flags as i32 & MF_SOURCE_READERF_ENDOFSTREAM.0 != 0 {
                return Ok(None);
            }
            if flags as i32 & MF_SOURCE_READERF_CURRENTMEDIATYPECHANGED.0 != 0 {
                self.refresh_media_type()?;
            }
            let Some(sample) = sample else { continue };
            let pts = unsafe { sample.GetSampleTime() }
                .map(ticks_to_seconds)
                .unwrap_or_else(|_| ticks_to_seconds(timestamp));
            return Ok(Some((pts, sample)));
        }
    }

    /// 定位到 `seconds`（秒）。早于目标 50ms 的帧丢弃，命中的第一帧留给下一次 `read`。
    pub fn seek(&mut self, seconds: f64) -> Result<(), MediaError> {
        let target = seconds.max(0.0);
        // 整块构造 union 而不是逐字段写：PROPVARIANT 的字段藏在 ManuallyDrop
        // 后面，逐字段赋值会触发"写入引用调用析构"的检查
        let position = PROPVARIANT {
            Anonymous: PROPVARIANT_0 {
                Anonymous: std::mem::ManuallyDrop::new(PROPVARIANT_0_0 {
                    vt: VT_I8,
                    wReserved1: 0,
                    wReserved2: 0,
                    wReserved3: 0,
                    Anonymous: PROPVARIANT_0_0_0 {
                        hVal: (target * 1e7) as i64,
                    },
                }),
            },
        };
        // 时间格式必须传 GUID_NULL 的指针而不是空指针：实现会无条件解引用它
        let time_format = GUID::zeroed();
        unsafe {
            self.reader.SetCurrentPosition(&time_format, &position)?;
            // 定位后管道里可能还挂着旧位置的样本，flush 保证下一帧来自目标点
            self.reader.Flush(MF_SOURCE_READER_ALL_STREAMS.0 as u32)?;
        }
        self.pending = None;
        // 关键帧总在目标点之前：一边读一边丢，直到找到不早于目标的帧。
        // 这里用 `read_sample` 而不是 `read`：被丢掉的帧只需要时间戳，
        // 转图是白搬（见那里的注释）。
        while let Some((pts, sample)) = self.read_sample()? {
            if pts >= target - 0.05 {
                self.pending = Some(self.decode_sample(&sample, pts)?);
                break;
            }
        }
        Ok(())
    }

    fn decode_sample(&self, sample: &IMFSample, pts: f64) -> Result<VideoFrame, MediaError> {
        let buffer = unsafe { sample.ConvertToContiguousBuffer()? };
        let mut data = std::ptr::null_mut();
        let mut len = 0u32;
        unsafe { buffer.Lock(&mut data, None, Some(&mut len))? };
        // SAFETY: Lock 成功后 data 指向 len 字节有效缓冲，Unlock 之前一直有效
        let raw = unsafe { std::slice::from_raw_parts(data, len as usize) };
        let frame = match self.format {
            FrameFormat::Rgb32 => copy_rgb32(raw, self.stride, self.width, self.height, pts),
            FrameFormat::Nv12 => self.nv12_frame(raw, pts),
        };
        unsafe {
            let _ = buffer.Unlock();
        }
        // 转正放在解锁之后：旋转是纯内存搬运，不该占着解码缓冲
        Ok(rotate::rotate(frame, self.rotation))
    }

    fn nv12_frame(&self, raw: &[u8], pts: f64) -> VideoFrame {
        let pitch = self.stride.unsigned_abs().max(self.width) as usize;
        let data = if pitch == self.width as usize {
            nv12_to_bgra(raw, self.width, self.height)
        } else {
            nv12_to_bgra_strided(raw, self.width, self.height, pitch)
        };
        VideoFrame {
            data,
            stride: (self.width * 4) as i32,
            width: self.width,
            height: self.height,
            pts,
        }
    }

    fn refresh_media_type(&mut self) -> Result<(), MediaError> {
        let current = unsafe { self.reader.GetCurrentMediaType(self.stream)? };
        let (width, height) = frame_size(&current).unwrap_or((self.width, self.height));
        self.width = width;
        self.height = height;
        self.stride = read_stride(&current, width, self.format);
        Ok(())
    }
}

/// 协商视频输出类型：RGB32 优先，失败退 NV12 + CPU 转换。
fn set_output_type(
    reader: &IMFSourceReader,
    stream: u32,
    width: u32,
    height: u32,
) -> Result<FrameFormat, MediaError> {
    let rgb_error = match try_output_type(reader, stream, width, height, &MFVideoFormat_RGB32) {
        Ok(()) => return Ok(FrameFormat::Rgb32),
        Err(e) => e,
    };
    vlite_core::log::warn(format!(
        "MF 输出 RGB32 失败，改 NV12 + CPU 转换：{rgb_error}"
    ));
    try_output_type(reader, stream, width, height, &MFVideoFormat_NV12)
        .map(|()| FrameFormat::Nv12)
        .map_err(|nv12_error| MediaError {
            message: format!("设置视频输出类型失败：RGB32（{rgb_error}）/ NV12（{nv12_error}）"),
            code: nv12_error.code,
        })
}

fn try_output_type(
    reader: &IMFSourceReader,
    stream: u32,
    width: u32,
    height: u32,
    subtype: &GUID,
) -> Result<(), MediaError> {
    let media_type = unsafe { MFCreateMediaType()? };
    unsafe {
        media_type.SetGUID(&MF_MT_MAJOR_TYPE, &MFMediaType_Video)?;
        media_type.SetGUID(&MF_MT_SUBTYPE, subtype)?;
        // 帧尺寸打包成 (width << 32) | height
        media_type.SetUINT64(&MF_MT_FRAME_SIZE, ((width as u64) << 32) | height as u64)?;
        reader.SetCurrentMediaType(stream, None, &media_type)?;
    }
    Ok(())
}

fn read_stride(media_type: &IMFMediaType, width: u32, format: FrameFormat) -> i32 {
    let default = match format {
        FrameFormat::Rgb32 => (width * 4) as i32,
        FrameFormat::Nv12 => width as i32,
    };
    // UINT32 位型强转 i32：MF 用最高位表示"自底向上"
    unsafe { media_type.GetUINT32(&MF_MT_DEFAULT_STRIDE) }
        .map(|stride| stride as i32)
        .unwrap_or(default)
}

/// RGB32 行拷贝：源行距 `|stride|`，输出紧凑 `w*4` 行距。
///
/// 保留源 stride 的符号（负 = 自底向上），翻转行序留给工具层——
/// 这里只负责把像素搬出来，不替调用方决定朝向。
fn copy_rgb32(raw: &[u8], stride: i32, width: u32, height: u32, pts: f64) -> VideoFrame {
    let row_bytes = width as usize * 4;
    let pitch = (stride.unsigned_abs() as usize).max(row_bytes);
    let total = row_bytes * height as usize;
    // 行距正好等于行宽是解码器最常见的输出：整块一次搬完，比逐行 1000+ 次
    // memcpy 少掉循环与边界检查，4K 一帧能省 2–3ms
    let data = match raw.get(..total) {
        Some(compact) if pitch == row_bytes => compact.to_vec(),
        _ => {
            let mut data = vec![0u8; total];
            for y in 0..height as usize {
                let start = y * pitch;
                if let Some(row) = raw.get(start..start + row_bytes) {
                    data[y * row_bytes..(y + 1) * row_bytes].copy_from_slice(row);
                }
            }
            data
        }
    };
    let stride = if stride < 0 {
        -(row_bytes as i32)
    } else {
        row_bytes as i32
    };
    VideoFrame {
        data,
        stride,
        width,
        height,
        pts,
    }
}

/// NV12 → BGRA，BT.709 limited 范围整数近似；`pitch` 是亮度/UV 平面的行距。
fn nv12_to_bgra_strided(raw: &[u8], width: u32, height: u32, pitch: usize) -> Vec<u8> {
    let (width, height) = (width as usize, height as usize);
    let pitch = pitch.max(width);
    let uv_base = pitch * height;
    let mut out = vec![0u8; width * height * 4];
    for y in 0..height {
        for x in 0..width {
            let luma = byte_at(raw, y * pitch + x, 16) as i32;
            // UV 每 2×2 像素共用一对：列向下取偶，行减半
            let uv = uv_base + (y / 2) * pitch + (x & !1);
            let u = byte_at(raw, uv, 128) as i32;
            let v = byte_at(raw, uv + 1, 128) as i32;
            let (b, g, r) = yuv_to_bgr(luma, u, v);
            let offset = (y * width + x) * 4;
            out[offset] = b;
            out[offset + 1] = g;
            out[offset + 2] = r;
            out[offset + 3] = 255;
        }
    }
    out
}

fn byte_at(raw: &[u8], index: usize, fallback: u8) -> u8 {
    raw.get(index).copied().unwrap_or(fallback)
}

/// BT.709 limited（Y 16–235、UV 16–240）的定点近似，系数已放大 256 倍。
fn yuv_to_bgr(luma: i32, u: i32, v: i32) -> (u8, u8, u8) {
    let c = luma - 16;
    let d = u - 128;
    let e = v - 128;
    let r = (298 * c + 409 * e + 128) >> 8;
    let g = (298 * c - 100 * d - 208 * e + 128) >> 8;
    let b = (298 * c + 516 * d + 128) >> 8;
    (clamp_u8(b), clamp_u8(g), clamp_u8(r))
}

fn clamp_u8(value: i32) -> u8 {
    value.clamp(0, 255) as u8
}

fn nv12_to_bgra(raw: &[u8], width: u32, height: u32) -> Vec<u8> {
    nv12_to_bgra_strided(raw, width, height, width as usize)
}

/// 解码器输出的样本格式。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum AudioFormat {
    /// IEEE float32，直接原样搬运
    F32,
    /// 16 位有符号 PCM，平台层转 float
    Pcm16,
}

/// 音频源读取器：`read` 返回交错 f32，`seek` 按目标时间裁掉首块前缀。
pub struct AudioReader {
    reader: IMFSourceReader,
    stream: u32,
    sample_rate: u32,
    channels: u16,
    format: AudioFormat,
    /// seek 已按目标裁过前缀、下一次 `read` 直接吐出的块
    pending: Option<AudioChunk>,
}

impl AudioReader {
    /// 打开首个音频流。`Ok(None)` = 文件没有音频轨。
    pub fn open(path: &Path) -> Result<Option<(Self, u32, u16)>, MediaError> {
        let opened = open_reader(path, false)?;
        let reader = opened.reader;
        // open_reader(want_video = false) 不选流，音频流由这里自己找
        let Some(stream) = find_audio_stream(&reader)? else {
            return Ok(None);
        };
        unsafe {
            reader.SetStreamSelection(MF_SOURCE_READER_ALL_STREAMS.0 as u32, false)?;
            reader.SetStreamSelection(stream, true)?;
        }
        negotiate_audio_type(&reader, stream)?;
        let current = unsafe { reader.GetCurrentMediaType(stream)? };
        let (sample_rate, channels, format) = audio_format_of(&current)?;
        vlite_core::log::info(format!(
            "音频解码路径：{sample_rate}Hz/{channels}ch {format:?}"
        ));
        Ok(Some((
            Self {
                reader,
                stream,
                sample_rate,
                channels,
                format,
                pending: None,
            },
            sample_rate,
            channels,
        )))
    }

    /// 阻塞读一块 PCM；`None` 表示 EOS。
    pub fn read(&mut self) -> Result<Option<AudioChunk>, MediaError> {
        if let Some(chunk) = self.pending.take() {
            return Ok(Some(chunk));
        }
        loop {
            let mut flags = 0u32;
            let mut timestamp = 0i64;
            let mut sample: Option<IMFSample> = None;
            unsafe {
                self.reader.ReadSample(
                    self.stream,
                    0,
                    None,
                    Some(&mut flags),
                    Some(&mut timestamp),
                    Some(&mut sample),
                )?;
            }
            if flags as i32 & MF_SOURCE_READERF_ENDOFSTREAM.0 != 0 {
                return Ok(None);
            }
            if flags as i32 & MF_SOURCE_READERF_CURRENTMEDIATYPECHANGED.0 != 0 {
                self.refresh_media_type()?;
            }
            let Some(sample) = sample else { continue };
            let pts = unsafe { sample.GetSampleTime() }
                .map(ticks_to_seconds)
                .unwrap_or_else(|_| ticks_to_seconds(timestamp));
            let chunk = self.convert_sample(&sample, pts)?;
            if chunk.samples.is_empty() {
                continue;
            }
            return Ok(Some(chunk));
        }
    }

    /// 定位到 `seconds`（秒）。解码器从关键包重放，首块按样本对齐裁掉目标前的部分，
    /// 保证返回的块起点不早于目标。
    pub fn seek(&mut self, seconds: f64) -> Result<(), MediaError> {
        let target = seconds.max(0.0);
        let position = PROPVARIANT {
            Anonymous: PROPVARIANT_0 {
                Anonymous: std::mem::ManuallyDrop::new(PROPVARIANT_0_0 {
                    vt: VT_I8,
                    wReserved1: 0,
                    wReserved2: 0,
                    wReserved3: 0,
                    Anonymous: PROPVARIANT_0_0_0 {
                        hVal: (target * 1e7) as i64,
                    },
                }),
            },
        };
        // 时间格式必须传 GUID_NULL 的指针而不是空指针：实现会无条件解引用它
        let time_format = GUID::zeroed();
        unsafe {
            self.reader.SetCurrentPosition(&time_format, &position)?;
            self.reader.Flush(MF_SOURCE_READER_ALL_STREAMS.0 as u32)?;
        }
        self.pending = None;
        while let Some(mut chunk) = self.read()? {
            let samples_per_second = chunk.sample_rate as f64 * chunk.channels as f64;
            let duration = chunk.samples.len() as f64 / samples_per_second;
            // 整块都在目标之前：丢掉继续找
            if chunk.pts + duration <= target {
                continue;
            }
            if chunk.pts < target {
                // ceil 而不是 floor：裁完的起点必须确实不早于目标
                let drop_frames = ((target - chunk.pts) * chunk.sample_rate as f64).ceil() as usize;
                let dropped = (drop_frames * chunk.channels as usize).min(chunk.samples.len());
                chunk.samples.drain(..dropped);
                chunk.pts += dropped as f64 / samples_per_second;
            }
            if chunk.samples.is_empty() {
                continue;
            }
            self.pending = Some(chunk);
            break;
        }
        Ok(())
    }

    fn convert_sample(&self, sample: &IMFSample, pts: f64) -> Result<AudioChunk, MediaError> {
        let buffer = unsafe { sample.ConvertToContiguousBuffer()? };
        let mut data = std::ptr::null_mut();
        let mut len = 0u32;
        unsafe { buffer.Lock(&mut data, None, Some(&mut len))? };
        // SAFETY: Lock 成功后 data 指向 len 字节有效缓冲，Unlock 之前一直有效
        let raw = unsafe { std::slice::from_raw_parts(data, len as usize) };
        let samples = match self.format {
            AudioFormat::Pcm16 => pcm16_to_f32(raw, self.channels),
            AudioFormat::F32 => f32_from_le_bytes(raw),
        };
        unsafe {
            let _ = buffer.Unlock();
        }
        Ok(AudioChunk {
            samples,
            sample_rate: self.sample_rate,
            channels: self.channels,
            pts,
        })
    }

    fn refresh_media_type(&mut self) -> Result<(), MediaError> {
        let current = unsafe { self.reader.GetCurrentMediaType(self.stream)? };
        let (rate, channels, format) = audio_format_of(&current)?;
        if (rate, channels, format) != (self.sample_rate, self.channels, self.format) {
            // 中途变采样率/声道时播放端要重开设备；这里只记录，由调用方决定
            vlite_core::log::warn(format!(
                "音频解码类型变化：{}Hz/{}ch {:?} → {rate}Hz/{channels}ch {format:?}",
                self.sample_rate, self.channels, self.format
            ));
            self.sample_rate = rate;
            self.channels = channels;
            self.format = format;
        }
        Ok(())
    }
}

/// 枚举 stream，找首个音频流索引。
fn find_audio_stream(reader: &IMFSourceReader) -> Result<Option<u32>, MediaError> {
    let mut index = 0u32;
    // 上限只是防御死循环；正常以 MF_E_INVALIDSTREAMNUMBER 结束
    while index < 64 {
        let media_type = match unsafe { reader.GetNativeMediaType(index, 0) } {
            Ok(media_type) => media_type,
            Err(e) if e.code() == MF_E_INVALIDSTREAMNUMBER => break,
            Err(e) => return Err(e.into()),
        };
        if unsafe { media_type.GetGUID(&MF_MT_MAJOR_TYPE) } == Ok(MFMediaType_Audio) {
            return Ok(Some(index));
        }
        index += 1;
    }
    Ok(None)
}

/// 协商解码输出类型：float32 优先，其次 16 位 PCM；原生类型都没有时
/// 按原生采样率/声道显式要求 float32。
fn negotiate_audio_type(reader: &IMFSourceReader, stream: u32) -> Result<(), MediaError> {
    let mut pcm16: Option<IMFMediaType> = None;
    let mut first_audio: Option<IMFMediaType> = None;
    let mut index = 0u32;
    while index < 64 {
        // 类型枚举结束（MF_E_NO_MORE_TYPES 等）一律当 Err 处理
        let Ok(media_type) = (unsafe { reader.GetNativeMediaType(stream, index) }) else {
            break;
        };
        index += 1;
        if unsafe { media_type.GetGUID(&MF_MT_MAJOR_TYPE) } != Ok(MFMediaType_Audio) {
            continue;
        }
        let subtype = unsafe { media_type.GetGUID(&MF_MT_SUBTYPE) }.ok();
        if first_audio.is_none() {
            first_audio = Some(media_type.clone());
        }
        if subtype == Some(MFAudioFormat_Float) {
            unsafe { reader.SetCurrentMediaType(stream, None, &media_type) }?;
            return Ok(());
        }
        if subtype == Some(MFAudioFormat_PCM)
            && unsafe { media_type.GetUINT32(&MF_MT_AUDIO_BITS_PER_SAMPLE) } == Ok(16)
            && pcm16.is_none()
        {
            pcm16 = Some(media_type);
        }
    }
    if let Some(pcm16) = pcm16 {
        unsafe { reader.SetCurrentMediaType(stream, None, &pcm16) }?;
        return Ok(());
    }
    let base = first_audio.ok_or_else(|| MediaError::new("此音频流没有可用媒体类型"))?;
    set_float_output_type(reader, stream, &base)
}

/// 原生类型里没有可用的解压输出时，按 native 采样率/声道构造 float32 输出要求。
fn set_float_output_type(
    reader: &IMFSourceReader,
    stream: u32,
    base: &IMFMediaType,
) -> Result<(), MediaError> {
    let rate = unsafe { base.GetUINT32(&MF_MT_AUDIO_SAMPLES_PER_SECOND) }
        .map_err(|_| MediaError::new("音频原生类型缺少采样率"))?;
    let channels = unsafe { base.GetUINT32(&MF_MT_AUDIO_NUM_CHANNELS) }
        .map_err(|_| MediaError::new("音频原生类型缺少声道数"))?;
    let media_type = unsafe { MFCreateMediaType()? };
    unsafe {
        media_type.SetGUID(&MF_MT_MAJOR_TYPE, &MFMediaType_Audio)?;
        media_type.SetGUID(&MF_MT_SUBTYPE, &MFAudioFormat_Float)?;
        media_type.SetUINT32(&MF_MT_AUDIO_SAMPLES_PER_SECOND, rate)?;
        media_type.SetUINT32(&MF_MT_AUDIO_NUM_CHANNELS, channels)?;
        media_type.SetUINT32(&MF_MT_AUDIO_BITS_PER_SAMPLE, 32)?;
        media_type.SetUINT32(&MF_MT_AUDIO_BLOCK_ALIGNMENT, channels * 4)?;
        media_type.SetUINT32(&MF_MT_AUDIO_AVG_BYTES_PER_SECOND, rate * channels * 4)?;
        reader
            .SetCurrentMediaType(stream, None, &media_type)
            .map_err(|e| MediaError {
                message: format!("设置音频输出类型失败（float32）：{e}"),
                code: Some(e.code().0 as u32),
            })?;
    }
    Ok(())
}

/// 从当前媒体类型提取（采样率, 声道, 样本格式）；位深不在
/// {16 位 PCM, 32 位 float} 里就拒绝，宁可报错也不放噪声进设备。
fn audio_format_of(media_type: &IMFMediaType) -> Result<(u32, u16, AudioFormat), MediaError> {
    let rate = unsafe { media_type.GetUINT32(&MF_MT_AUDIO_SAMPLES_PER_SECOND) }.unwrap_or(0);
    let channels = unsafe { media_type.GetUINT32(&MF_MT_AUDIO_NUM_CHANNELS) }.unwrap_or(0);
    let bits = unsafe { media_type.GetUINT32(&MF_MT_AUDIO_BITS_PER_SAMPLE) }.unwrap_or(0);
    let subtype = unsafe { media_type.GetGUID(&MF_MT_SUBTYPE) }.ok();
    if rate == 0 || channels == 0 || channels > u16::MAX as u32 {
        return Err(MediaError::new("音频类型缺少采样率或声道数"));
    }
    let format = if subtype == Some(MFAudioFormat_Float) && (bits == 0 || bits == 32) {
        AudioFormat::F32
    } else if subtype == Some(MFAudioFormat_PCM) && bits == 16 {
        AudioFormat::Pcm16
    } else {
        return Err(MediaError::new(format!(
            "不支持的音频位深：{bits} 位（subtype {subtype:?}）"
        )));
    };
    Ok((rate, channels as u16, format))
}

/// PCM16 → f32，按原序交错输出；`channels` 只用于丢弃末尾不完整的帧。
fn pcm16_to_f32(raw: &[u8], channels: u16) -> Vec<f32> {
    let frame_bytes = 2 * usize::from(channels.max(1));
    let usable = raw.len() / frame_bytes * frame_bytes;
    raw[..usable]
        .as_chunks::<2>()
        .0
        .iter()
        .map(|b| i16::from_le_bytes(*b) as f32 / 32768.0)
        .collect()
}

/// IEEE float32 小端字节流 → f32（末尾不完整的 4 字节丢弃）。
fn f32_from_le_bytes(raw: &[u8]) -> Vec<f32> {
    raw.as_chunks::<4>()
        .0
        .iter()
        .map(|b| f32::from_le_bytes(*b))
        .collect()
}

#[cfg(test)]
mod tests {
    use super::{copy_rgb32, nv12_to_bgra, pcm16_to_f32};

    #[test]
    fn pcm16_is_converted_to_f32() {
        let raw: Vec<u8> = [0i16, 16384, -32768]
            .iter()
            .flat_map(|s| s.to_le_bytes())
            .collect();
        let out = pcm16_to_f32(&raw, 1);
        assert_eq!(out.len(), 3);
        assert!(out[0].abs() < 1e-6);
        assert!((out[1] - 0.5).abs() < 1e-3);
        assert!((out[2] + 1.0).abs() < 1e-6);
    }

    #[test]
    fn nv12_black_white_and_red_are_converted() {
        // NV12: Y 平面 w*h，UV 交错 w/2*h/2（此处用 2x2 便于手算）
        // BT.709 limited: Y=16 → 黑，Y=235 → 白。
        let black = nv12_to_bgra(&[16, 16, 16, 16, 128, 128], 2, 2);
        assert_eq!(&black[0..4], &[0, 0, 0, 255]);
        let white = nv12_to_bgra(&[235, 235, 235, 235, 128, 128], 2, 2);
        assert_eq!(&white[0..4], &[255, 255, 255, 255]);
        // BT.709 红（Y=63, U=102, V=240）：R 主导、G/B 接近 0
        let red = nv12_to_bgra(&[63, 63, 63, 63, 102, 240], 2, 2);
        assert_eq!(&red[0..4], &[2, 0, 234, 255]);
    }

    #[test]
    fn rgb32_rows_are_copied_with_signed_stride() {
        // 2x2 RGB32：第一行像素 (B,G,R,X)=(1,2,3,0)，第二行 (4,5,6,0)
        let mut raw = vec![0u8; 16];
        raw[0..4].copy_from_slice(&[1, 2, 3, 0]);
        raw[4..8].copy_from_slice(&[4, 5, 6, 0]);
        let frame = copy_rgb32(&raw, -8, 2, 2, 0.0);
        // 负 stride（自底向上）：文件里第一行其实是画面最后一行；
        // 拷贝只负责按行取出并保留 stride 符号，翻转在工具层做。
        assert_eq!(frame.stride, -8);
        assert_eq!(frame.data.len(), 16);
        assert_eq!(&frame.data[0..4], &[1, 2, 3, 0]);
    }
}
