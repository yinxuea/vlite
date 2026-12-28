//! WASAPI 共享模式输出：事件驱动的 float32 渲染流。
//!
//! 只挂在默认渲染设备（eRender/eConsole）上——VLite 不做设备选择，换设备是
//! 系统设置的事。共享模式用 AUTOCONVERTPCM + SRC_DEFAULT_QUALITY 按解码器
//! 原采样率打开，采样率转换交给 Windows 音频引擎，解码路径不需要重采样。
//!
//! `write` 只在流运行中接受数据：未 `start()` 或已 `pause()` 时返回错误而不是
//! 阻塞。音频线程是单线程循环，pause 之后紧跟 write 是正常时序，不能死等设备。

use windows::core::{IUnknown, GUID};
use windows::Win32::Foundation::{CloseHandle, HANDLE, WAIT_FAILED, WAIT_OBJECT_0};
use windows::Win32::Media::Audio::{
    eConsole, eRender, IAudioClient, IAudioRenderClient, IMMDevice, IMMDeviceEnumerator,
    MMDeviceEnumerator, AUDCLNT_SHAREMODE_SHARED, AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM,
    AUDCLNT_STREAMFLAGS_EVENTCALLBACK, AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY, WAVEFORMATEX,
    WAVEFORMATEXTENSIBLE, WAVEFORMATEXTENSIBLE_0,
};
use windows::Win32::System::Com::{CoCreateInstance, CLSCTX_ALL};
use windows::Win32::System::Threading::{CreateEventW, WaitForSingleObject};

use super::mf::com_init_thread;
use super::MediaError;

/// KSDATAFORMAT_SUBTYPE_IEEE_FLOAT：crate 的 Media::Audio 模块没有导出这个常量
const KSDATAFORMAT_SUBTYPE_IEEE_FLOAT: GUID =
    GUID::from_u128(0x00000003_0000_0010_8000_00aa00389b71);
/// wFormatTag 的 WAVE_FORMAT_EXTENSIBLE，crate 里同样缺失
const WAVE_FORMAT_EXTENSIBLE: u16 = 0xFFFE;
/// 常规倍速的共享模式缓冲：100ms（100ns 单位）。
const BUFFER_DURATION_HNS: i64 = 1_000_000;
/// 缓冲满时等设备回调的上限；超时后重新查 padding，不当作错误
const WRITE_WAIT_MS: u32 = 20;
/// 连续 10 次（约 200ms）等不到空位就认定流没在跑，防止设备失效时死等
const WRITE_STALL_WAITS: u32 = 10;

/// 共享模式渲染流。`write` 阻塞到样本全部进设备缓冲；流未运行时立即返错。
pub struct AudioOutput {
    // 字段顺序即 Drop 释放顺序：先释放 render/client，事件句柄最后关（见 Drop）
    render: IAudioRenderClient,
    client: IAudioClient,
    event: EventGuard,
    buffer_size: u32,
    sample_rate: u32,
    channels: u16,
    /// 流是否处于 Start 状态；`write` 据此拒绝写入
    running: bool,
}

impl AudioOutput {
    /// 按源采样率/声道打开默认渲染设备；无设备或设备失效时返回带 HRESULT 的错误。
    /// 打开后流处于停止状态，`start()` 之前 `write` 会被拒绝。
    ///
    /// `buffer_ms` 是设备缓冲时长：慢速播放时每块拉伸后的 PCM 更长，
    /// 缓冲太小会让写线程长期堵在等设备，设备反而容易唱空。
    pub fn open(sample_rate: u32, channels: u16, buffer_ms: i64) -> Result<Self, MediaError> {
        if sample_rate == 0 || channels == 0 {
            return Err(MediaError::new("音频格式无效：采样率与声道数不能为 0"));
        }
        let duration = if buffer_ms > 0 {
            buffer_ms * 10_000
        } else {
            BUFFER_DURATION_HNS
        };
        com_init_thread();
        unsafe {
            let enumerator: IMMDeviceEnumerator =
                CoCreateInstance(&MMDeviceEnumerator, None::<&IUnknown>, CLSCTX_ALL)?;
            let device: IMMDevice = enumerator.GetDefaultAudioEndpoint(eRender, eConsole)?;
            let client: IAudioClient = device.Activate(CLSCTX_ALL, None)?;
            let format = wave_format(sample_rate, channels);
            // addr_of! 而不是 &format.Format：WAVEFORMATEXTENSIBLE 是 packed，
            // 且 WASAPI 会按 cbSize 越过 WAVEFORMATEX 读扩展字段，必须指向整块
            client.Initialize(
                AUDCLNT_SHAREMODE_SHARED,
                AUDCLNT_STREAMFLAGS_EVENTCALLBACK
                    | AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM
                    | AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY,
                duration,
                0,
                std::ptr::addr_of!(format.Format),
                None,
            )?;
            // 后面每一步都可能提前返回：句柄交给 RAII 守卫，失败路径自动 CloseHandle
            let event = EventGuard(CreateEventW(None, false, false, None)?);
            client.SetEventHandle(event.0)?;
            let render: IAudioRenderClient = client.GetService()?;
            let buffer_size = client.GetBufferSize()?;
            if buffer_size == 0 {
                return Err(MediaError::new("WASAPI 设备缓冲为 0"));
            }
            Ok(Self {
                render,
                client,
                event,
                buffer_size,
                sample_rate,
                channels,
                running: false,
            })
        }
    }

    /// 阻塞写入交错 f32，直到样本全部进入设备缓冲。
    ///
    /// 只在流运行中接受数据：未 `start()` 或已 `pause()` 时立即返回错误；
    /// 运行中若缓冲连续 200ms 没有空位（设备被拔、流被外部停掉）同样返错。
    /// 单线程音频循环 pause 后误调 `write` 不能变成永久阻塞。
    pub fn write(&mut self, samples: &[f32]) -> Result<(), MediaError> {
        if !self.running {
            return Err(MediaError::new("音频流未运行：先 start() 再 write"));
        }
        let channels = self.channels as usize;
        let total_frames = samples.len() / channels;
        let mut offset = 0usize;
        let mut stalled = 0u32;
        while offset < total_frames {
            let padding = unsafe { self.client.GetCurrentPadding()? };
            let available = self.buffer_size.saturating_sub(padding) as usize;
            if available == 0 {
                if wait_for_event(self.event.0)? {
                    stalled = 0;
                } else {
                    stalled += 1;
                    if stalled >= WRITE_STALL_WAITS {
                        return Err(MediaError::new(format!(
                            "音频设备 {}ms 未消费缓冲：流已停止或设备失效",
                            WRITE_WAIT_MS * WRITE_STALL_WAITS
                        )));
                    }
                }
                continue;
            }
            stalled = 0;
            let frames = (total_frames - offset).min(available) as u32;
            let count = frames as usize * channels;
            let begin = offset * channels;
            unsafe {
                let buffer = self.render.GetBuffer(frames)?;
                let dst = std::slice::from_raw_parts_mut(buffer as *mut f32, count);
                dst.copy_from_slice(&samples[begin..begin + count]);
                self.render.ReleaseBuffer(frames, 0)?;
            }
            offset += frames as usize;
        }
        Ok(())
    }

    /// 启动流；成功后 `write` 才接受数据，失败留在未运行态交给 `write` 报错。
    pub fn start(&mut self) {
        match unsafe { self.client.Start() } {
            Ok(()) => self.running = true,
            Err(e) => vlite_core::log::warn(format!("WASAPI Start 失败：{e}")),
        }
    }

    /// 停流；再次 `start()` 之前 `write` 立即返回错误。
    pub fn pause(&mut self) {
        // 先记未运行：即使 Stop 失败，调用方意图已是暂停，不该再收数据
        self.running = false;
        if let Err(e) = unsafe { self.client.Stop() } {
            vlite_core::log::warn(format!("WASAPI Stop 失败：{e}"));
        }
    }

    /// seek 后调用：清掉设备里旧位置的数据再从当前位置重新起跑。
    pub fn flush(&mut self) {
        self.running = false;
        unsafe {
            let _ = self.client.Stop();
            let _ = self.client.Reset();
        }
        self.start();
    }

    /// 设备缓冲对应的时长（秒）：播放线程据此估算已排队音频。
    pub fn buffer_seconds(&self) -> f64 {
        self.buffer_size as f64 / self.sample_rate as f64
    }

    /// 设备缓冲里还没播放的帧数。0 = 设备正在唱空，是"声音卡"的直接证据。
    pub fn padding_frames(&self) -> u32 {
        unsafe { self.client.GetCurrentPadding() }.unwrap_or(0)
    }
}

impl Drop for AudioOutput {
    fn drop(&mut self) {
        // 先停流，再让字段按声明顺序释放（render/client 之后才是事件句柄）：
        // 仍在 Start 的流会在宿主线程上往事件句柄发信号，句柄必须比流活得久
        if self.running {
            let _ = unsafe { self.client.Stop() };
        }
    }
}

/// 事件句柄的 RAII 守卫：构造中途任何失败路径都保证 CloseHandle 恰好一次。
struct EventGuard(HANDLE);

impl Drop for EventGuard {
    fn drop(&mut self) {
        unsafe {
            let _ = CloseHandle(self.0);
        }
    }
}

/// 等设备回调，返回事件是否真的被信号；只有句柄失效才是错误。
fn wait_for_event(event: HANDLE) -> Result<bool, MediaError> {
    let wait = unsafe { WaitForSingleObject(event, WRITE_WAIT_MS) };
    if wait == WAIT_FAILED {
        return Err(MediaError::new(
            "WaitForSingleObject 失败（音频事件句柄失效）",
        ));
    }
    Ok(wait == WAIT_OBJECT_0)
}

/// WAVEFORMATEXTENSIBLE 契约：popcount(mask) 必须等于 nChannels。
fn channel_mask(channels: u16) -> u32 {
    match channels {
        1 => 0x4, // SPEAKER_FRONT_CENTER
        2 => 0x3, // SPEAKER_FRONT_LEFT | SPEAKER_FRONT_RIGHT
        // 其它布局留 0 = 未指定，由音频引擎按 AUTOCONVERTPCM 规则决定
        _ => 0,
    }
}

/// 构造 32 位 float 的 WAVEFORMATEXTENSIBLE（cbSize = 22 带全扩展字段）。
fn wave_format(sample_rate: u32, channels: u16) -> WAVEFORMATEXTENSIBLE {
    let block_align = channels * 4;
    WAVEFORMATEXTENSIBLE {
        Format: WAVEFORMATEX {
            wFormatTag: WAVE_FORMAT_EXTENSIBLE,
            nChannels: channels,
            nSamplesPerSec: sample_rate,
            nAvgBytesPerSec: sample_rate * u32::from(block_align),
            nBlockAlign: block_align,
            wBitsPerSample: 32,
            cbSize: 22,
        },
        Samples: WAVEFORMATEXTENSIBLE_0 {
            wValidBitsPerSample: 32,
        },
        dwChannelMask: channel_mask(channels),
        SubFormat: KSDATAFORMAT_SUBTYPE_IEEE_FLOAT,
    }
}

#[cfg(test)]
mod tests {
    use super::channel_mask;

    #[test]
    fn channel_mask_matches_channel_count() {
        assert_eq!(channel_mask(1), 0x4);
        assert_eq!(channel_mask(2), 0x3);
        assert_eq!(channel_mask(6), 0);
    }

    #[test]
    fn channel_mask_popcount_equals_channels() {
        for channels in [1u16, 2] {
            assert_eq!(channel_mask(channels).count_ones(), u32::from(channels));
        }
    }
}
