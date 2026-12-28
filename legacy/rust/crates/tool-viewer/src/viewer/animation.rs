//! GIF / WebP 动图播放：独立线程逐帧解码，帧经 channel 送回 UI。
//!
//! 现有解码管线一次只产出一帧：主图走 WIC 的 ROI 解码，`.ico` 走 image crate
//! 的最佳帧。动图沿用同样的分工——GIF 与带 ANIM 标志的 WebP 交给 image crate
//! （它自带帧合成与逐帧延迟），在一个独立线程里顺序解码，每帧替换
//! `ScaledCache` 里当前图的纹理。选「线程 + channel」而不是 `smol::Timer`，
//! 原因同幻灯片：GPUI 的执行器没有 reactor，定时器会永久挂住。
//!
//! ## 行为约定（2026-12-10 定）
//!
//! - 打开即自动播放、永远循环，不受文件里的循环次数约束；
//! - 帧按「适应窗口」所需物理像素解码（不放大超过源尺寸），内存只留当前
//!   一帧；放大不中断播放，超过解码清晰度由 GPU 拉伸兜底；
//! - 帧延迟按浏览器惯例钳制：低于 20ms 的按 100ms 播，0 延迟 GIF 不会把
//!   线程跑满；超过 10 秒的按 10 秒算；
//! - 系统「减少动态效果」开启、手动旋转生效、文件有加载错误时都不启动
//!   驱动，静态管线照常解出首帧。

use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::Duration;

use gpui_kit::prelude::*;
use gpui_kit::RenderImage;
use image::AnimationDecoder;

use super::scaled::{self, ScaledImage, MAX_FALLBACK_PIXELS};
use super::Viewer;
use crate::image::Format;
use vlite_platform::image_decode::PixelRect;

/// 延迟低于这个值的帧按 [`ZERO_DELAY_REPLACEMENT`] 播（浏览器同款）。
const MIN_DELAY: Duration = Duration::from_millis(20);

/// 0 延迟 / 超短延迟 GIF 的替代间隔：不替代的话线程会无间隔狂转。
const ZERO_DELAY_REPLACEMENT: Duration = Duration::from_millis(100);

/// 单帧延迟上限：异常文件写几百秒也不该把播放卡死。
const MAX_DELAY: Duration = Duration::from_secs(10);

/// 睡眠分片：换图/关窗时线程最多这么多毫秒就会看到停止位。
const SLEEP_SLICE: Duration = Duration::from_millis(25);

/// 一次动图播放的句柄。`Drop` 置停止位，线程在下一个检查点退出。
pub(crate) struct AnimationRun {
    path: PathBuf,
    stop: Arc<AtomicBool>,
    /// 线程已自然结束（单帧文件 / 中途失败）。避免每帧重新拉起驱动。
    finished: Arc<AtomicBool>,
}

impl AnimationRun {
    fn is_active_for(&self, path: &Path) -> bool {
        self.path == path && !self.finished.load(Ordering::Relaxed)
    }

    fn finished_for(&self, path: &Path) -> bool {
        self.path == path && self.finished.load(Ordering::Relaxed)
    }
}

impl Drop for AnimationRun {
    fn drop(&mut self) {
        self.stop.store(true, Ordering::Relaxed);
    }
}

/// 解码线程发回 UI 的消息。
enum AnimMsg {
    Frame(Arc<RenderImage>),
    Failed(String),
}

impl Viewer {
    /// 当前目标文件是否走动图驱动：GIF 一律；WebP 仅带 ANIM 标志的。
    fn animation_format(&self) -> Option<Format> {
        match self.current_format? {
            Format::Gif => Some(Format::Gif),
            Format::Webp if self.webp_animated => Some(Format::Webp),
            _ => None,
        }
    }

    /// 驱动是否正在为当前文件供帧。放大时据此跳过 ROI 解码。
    pub(crate) fn anim_active(&self) -> bool {
        let Some(path) = self.current() else {
            return false;
        };
        self.anim
            .as_ref()
            .is_some_and(|run| run.is_active_for(path))
    }

    /// 每帧调用：按当前文件 / 旋转 / 减少动态效果启停驱动。
    pub(crate) fn ensure_animation(&mut self, cx: &mut Context<Self>) {
        let Some(path) = self.current().map(|p| p.to_path_buf()) else {
            self.anim = None;
            return;
        };
        let Some(format) = self.animation_format() else {
            self.anim = None;
            return;
        };
        // 旋转中屏幕上是静态旋转图：暂停驱动，转回原角度再重新起播。
        if cx.reduce_motion()
            || self.rotated.is_some()
            || self.load_error.is_some()
            || self.decode_error.is_some()
        {
            self.anim = None;
            return;
        }
        match self.anim.as_ref() {
            Some(run) if run.is_active_for(&path) => return,
            Some(run) if run.finished_for(&path) => return,
            _ => {}
        }
        self.anim = None;
        self.start_animation(path, format, cx);
    }

    /// 起一个解码线程为 `path` 供帧。
    fn start_animation(&mut self, path: PathBuf, format: Format, cx: &mut Context<Self>) {
        let Some(source) = self.pending_dims else {
            return;
        };
        let pixels = source.0 as u64 * source.1 as u64;
        if pixels > MAX_FALLBACK_PIXELS {
            // 不启动也不报错：静态管线还能显示首帧，错误面板反而更糟。
            // 记一次「已决」防止每帧重试。
            vlite_core::log::warn(format!(
                "动图跳过（{}x{} 超过 image crate 解码预算）：{}",
                source.0,
                source.1,
                path.display()
            ));
            self.anim = Some(AnimationRun {
                path,
                stop: Arc::new(AtomicBool::new(false)),
                finished: Arc::new(AtomicBool::new(true)),
            });
            return;
        }
        let out = frame_out_size(source, self.view.viewport, self.view.scale_factor);
        let stop = Arc::new(AtomicBool::new(false));
        let finished = Arc::new(AtomicBool::new(false));
        let (tx, rx) = smol::channel::bounded::<AnimMsg>(1);
        let thread_stop = Arc::clone(&stop);
        let thread_finished = Arc::clone(&finished);
        let thread_path = path.clone();
        let spawned = std::thread::Builder::new()
            .name("vlite-anim".into())
            .spawn(move || {
                run_animation(
                    &thread_path,
                    format,
                    out,
                    &thread_stop,
                    &thread_finished,
                    &tx,
                );
            });
        if spawned.is_err() {
            vlite_core::log::warn("动图解码线程创建失败");
            return;
        }
        self.anim = Some(AnimationRun {
            path: path.clone(),
            stop,
            finished: Arc::clone(&finished),
        });
        Self::receive_animation(rx, path, source, out, cx);
    }

    /// 接收解码线程送来的帧；实体没了或已换图就退出。
    fn receive_animation(
        rx: smol::channel::Receiver<AnimMsg>,
        path: PathBuf,
        dims: (u32, u32),
        out: (u32, u32),
        cx: &mut Context<Self>,
    ) {
        cx.spawn(async move |entity, cx| {
            while let Ok(msg) = rx.recv().await {
                match msg {
                    AnimMsg::Frame(render) => {
                        let applied = entity.update(cx, |this, cx| {
                            // 已换图 / 已旋转：这一帧作废，继续等驱动自行停止
                            if this.current() != Some(path.as_path()) {
                                return false;
                            }
                            let frame = ScaledImage {
                                render,
                                region: PixelRect {
                                    x: 0,
                                    y: 0,
                                    width: dims.0,
                                    height: dims.1,
                                },
                                density: out.0 as f32 / dims.0.max(1) as f32,
                            };
                            let old = this.scaled.set_frame(&path, frame);
                            this.stash_atlas_release(old);
                            cx.notify();
                            true
                        });
                        if !matches!(applied, Ok(true)) {
                            break;
                        }
                    }
                    AnimMsg::Failed(reason) => {
                        let _ = entity.update(cx, |this, cx| {
                            if this.current() != Some(path.as_path()) {
                                return;
                            }
                            vlite_core::log::warn(format!(
                                "动图解码失败 {}: {reason}",
                                path.display()
                            ));
                            this.decode_error = Some(format!("解码失败：{reason}"));
                            this.scaled.fail(&path);
                            cx.notify();
                        });
                        break;
                    }
                }
            }
        })
        .detach();
    }
}

/// 解码线程主体：一遍遍顺序解帧，帧延迟由自己睡够。
///
/// 单帧（静态 GIF / 静态 WebP 走不到这里，但 GIF 无法提前知道帧数）只播一遍；
/// 两帧以上循环重开解码器，永远循环。
fn run_animation(
    path: &Path,
    format: Format,
    out: (u32, u32),
    stop: &AtomicBool,
    finished: &AtomicBool,
    tx: &smol::channel::Sender<AnimMsg>,
) {
    'pass: loop {
        let frames = match open_frames(path, format) {
            Ok(frames) => frames,
            Err(reason) => {
                let _ = tx.send_blocking(AnimMsg::Failed(reason));
                break;
            }
        };
        let mut decoded = 0usize;
        let mut failed = false;
        for frame in frames {
            if stop.load(Ordering::Relaxed) {
                return; // 被换图/关窗打断：不是自然结束，不置 finished
            }
            let built = match frame {
                Ok(frame) => build_frame(frame, out),
                Err(err) => Err(format!("动图帧解码失败：{err}")),
            };
            let (render, delay) = match built {
                Ok(pair) => pair,
                Err(reason) => {
                    if decoded == 0 {
                        let _ = tx.send_blocking(AnimMsg::Failed(reason));
                    } else {
                        vlite_core::log::warn(format!("动图提前停止 {}: {reason}", path.display()));
                    }
                    failed = true;
                    break;
                }
            };
            decoded += 1;
            // UI 侧已经退出（关窗）：发不出去就收工
            if tx.send_blocking(AnimMsg::Frame(render)).is_err() {
                return;
            }
            if !sleep_cancellable(delay, stop) {
                return;
            }
        }
        if failed || decoded <= 1 {
            break 'pass;
        }
        if stop.load(Ordering::Relaxed) {
            return;
        }
    }
    finished.store(true, Ordering::Relaxed);
}

/// 打开 GIF / WebP 的逐帧迭代器（image crate 已做帧合成与延迟解析）。
fn open_frames(path: &Path, format: Format) -> Result<image::Frames<'static>, String> {
    let file = std::fs::File::open(path).map_err(|e| format!("打开文件失败：{e}"))?;
    let reader = std::io::BufReader::new(file);
    match format {
        Format::Gif => image::codecs::gif::GifDecoder::new(reader)
            .map(|decoder| decoder.into_frames())
            .map_err(|e| format!("GIF 解码器初始化失败：{e}")),
        Format::Webp => image::codecs::webp::WebPDecoder::new(reader)
            .map(|decoder| decoder.into_frames())
            .map_err(|e| format!("WebP 解码器初始化失败：{e}")),
        _ => Err("不是动图格式".to_string()),
    }
}

/// 一帧 RGBA → 缩放到 `out` → 换成 BGRA 的 GPUI 纹理。
fn build_frame(
    frame: image::Frame,
    out: (u32, u32),
) -> Result<(Arc<RenderImage>, Duration), String> {
    let delay = frame_delay(&frame);
    let rgba = frame.into_buffer();
    let scaled = if (rgba.width(), rgba.height()) == out {
        rgba
    } else {
        image::imageops::resize(&rgba, out.0, out.1, image::imageops::FilterType::Triangle)
    };
    // RGBA → BGRA：GPU 纹理是 B8G8R8A8，渲染时不再转换（同主图解码路径）
    let mut bytes = scaled.into_raw();
    for pixel in bytes.as_chunks_mut::<4>().0 {
        pixel.swap(0, 2);
    }
    let buffer = image::RgbaImage::from_raw(out.0, out.1, bytes)
        .ok_or_else(|| "动图帧尺寸与缓冲区不匹配".to_string())?;
    Ok((
        Arc::new(RenderImage::new(vec![image::Frame::new(buffer)])),
        delay,
    ))
}

/// 帧延迟钳制：<20ms 按 100ms，>10s 按 10s。
fn frame_delay(frame: &image::Frame) -> Duration {
    let delay = Duration::from(frame.delay());
    if delay < MIN_DELAY {
        ZERO_DELAY_REPLACEMENT
    } else {
        delay.min(MAX_DELAY)
    }
}

/// 动图帧的输出尺寸：按「适应窗口」的物理像素，不放大超过源尺寸。
fn frame_out_size(source: (u32, u32), viewport: (f32, f32), scale_factor: f32) -> (u32, u32) {
    let edge = scaled::preview_edge_for(viewport, scale_factor, source);
    vlite_platform::image_decode::fit_into(source.0, source.1, edge)
}

/// 睡够一帧，但每 [`SLEEP_SLICE`] 看一眼停止位。返回 `false` 表示被叫停。
fn sleep_cancellable(delay: Duration, stop: &AtomicBool) -> bool {
    let deadline = std::time::Instant::now() + delay;
    loop {
        if stop.load(Ordering::Relaxed) {
            return false;
        }
        let now = std::time::Instant::now();
        if now >= deadline {
            return true;
        }
        std::thread::sleep((deadline - now).min(SLEEP_SLICE));
    }
}

#[cfg(test)]
mod tests {
    use core::prelude::v1::test;

    use std::time::Duration;

    use super::{build_frame, frame_delay, frame_out_size, open_frames};
    use crate::image::Format;

    fn frame_with_delay(numer: u32, denom: u32) -> image::Frame {
        image::Frame::from_parts(
            image::RgbaImage::new(1, 1),
            0,
            0,
            image::Delay::from_numer_denom_ms(numer, denom),
        )
    }

    /// 延迟钳制：0 / 超短按 100ms，超长按 10s，正常值原样保留。
    #[test]
    fn delay_clamps_like_browsers() {
        assert_eq!(
            frame_delay(&frame_with_delay(0, 1)),
            Duration::from_millis(100)
        );
        assert_eq!(
            frame_delay(&frame_with_delay(10, 1)),
            Duration::from_millis(100)
        );
        assert_eq!(
            frame_delay(&frame_with_delay(50, 1)),
            Duration::from_millis(50)
        );
        assert_eq!(
            frame_delay(&frame_with_delay(20_000, 1)),
            Duration::from_secs(10)
        );
    }

    /// 帧输出尺寸：小图不放大，大图按窗口收；宽高比保持。
    #[test]
    fn frame_out_size_never_upscales() {
        assert_eq!(frame_out_size((200, 100), (1200.0, 600.0), 1.0), (200, 100));
        let (w, h) = frame_out_size((8000, 4000), (1200.0, 600.0), 1.0);
        assert!(w > 0 && h > 0 && w <= 1600 && h <= 800, "按窗口收：{w}x{h}");
        assert!((w as f32 / h as f32 - 2.0).abs() < 0.1, "宽高比应保持");
    }

    /// 两帧 GIF：解码顺序、延迟与 BGRA 通道顺序都要对。
    #[test]
    fn gif_frames_decode_with_delays_and_bgra() {
        let dir = std::env::temp_dir().join("vlite-anim-gif");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("anim.gif");
        // 编码器必须先 drop：GIF 的结束符（trailer）在 gif crate 的 Drop 里写，
        // 不 drop 就打开文件，解码端会在 EOF 前提前读错甚至空转（夹具踩过）。
        {
            let file = std::fs::File::create(&path).unwrap();
            let mut encoder = image::codecs::gif::GifEncoder::new(file);
            encoder
                .encode_frames(vec![
                    image::Frame::from_parts(
                        image::RgbaImage::from_pixel(4, 4, image::Rgba([255, 0, 0, 255])),
                        0,
                        0,
                        image::Delay::from_numer_denom_ms(50, 1),
                    ),
                    image::Frame::from_parts(
                        image::RgbaImage::from_pixel(4, 4, image::Rgba([0, 255, 0, 255])),
                        0,
                        0,
                        image::Delay::from_numer_denom_ms(150, 1),
                    ),
                ])
                .unwrap();
        }

        let frames: Vec<_> = open_frames(&path, Format::Gif)
            .unwrap()
            .map(|f| f.unwrap())
            .collect();
        assert_eq!(frames.len(), 2, "应解出两帧");
        assert_eq!(frame_delay(&frames[0]), Duration::from_millis(50));
        assert_eq!(frame_delay(&frames[1]), Duration::from_millis(150));

        // 第一帧纯红，缩到 2×2 后首个像素应是 BGRA 的 [0,0,255,255]
        let (render, _) = build_frame(frames[0].clone(), (2, 2)).unwrap();
        let bytes = render.as_bytes(0).expect("首帧字节");
        assert_eq!(&bytes[0..4], &[0, 0, 255, 255], "BGRA 通道顺序");
        assert_eq!(render.size(0).width.0, 2);

        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 单帧 GIF（静态）：帧数必须是 1——驱动据此决定不循环。
    #[test]
    fn single_frame_gif_reports_one_frame() {
        let dir = std::env::temp_dir().join("vlite-anim-static");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("static.gif");
        // 同两帧用例：先 drop 编码器写 trailer，再解码。
        {
            let file = std::fs::File::create(&path).unwrap();
            let mut encoder = image::codecs::gif::GifEncoder::new(file);
            encoder
                .encode_frames(vec![image::Frame::from_parts(
                    image::RgbaImage::from_pixel(2, 2, image::Rgba([0, 0, 255, 255])),
                    0,
                    0,
                    image::Delay::from_numer_denom_ms(100, 1),
                )])
                .unwrap();
        }
        let count = open_frames(&path, Format::Gif).unwrap().count();
        assert_eq!(count, 1);
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 静态 WebP：解码器报告 0 个动画帧——这正是嗅探（ANIM 标志）先行的原因，
    /// 静态文件永远不会进驱动；即使进了也解不出任何帧。
    #[test]
    fn static_webp_has_no_animation_frames() {
        let dir = std::env::temp_dir().join("vlite-anim-webp");
        let _ = std::fs::create_dir_all(&dir);
        let path = dir.join("still.webp");
        let rgba = image::RgbaImage::from_pixel(3, 2, image::Rgba([10, 20, 30, 255]));
        let file = std::fs::File::create(&path).unwrap();
        let mut writer = std::io::BufWriter::new(file);
        image::codecs::webp::WebPEncoder::new_lossless(&mut writer)
            .encode(rgba.as_raw(), 3, 2, image::ExtendedColorType::Rgba8)
            .unwrap();
        drop(writer);
        let count = open_frames(&path, Format::Webp).unwrap().count();
        assert_eq!(count, 0, "静态 WebP 没有动画帧");
        let _ = std::fs::remove_dir_all(&dir);
    }
}
