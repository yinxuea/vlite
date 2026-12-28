//! 拖进度条时的秒级缩略图：后台线程解一帧、缩成小图，UI 只取结果。
//!
//! 为什么要独立线程和独立的 `VideoReader`：视频/音频两条解码线程各自占着一个
//! COM 套间里的 reader（COM 按线程），缩略图不能在它们身上 seek——那会把正在
//! 播放的位置抢走。所以这里在**自己的线程**里打开第三个 reader，拖动时按整秒
//! 定位，解出来直接缩到 160×90 再交给 UI。
//!
//! 拖动时鼠标一秒能划过几十秒，中间的秒全都过时。请求队列只保留**最后一个**，
//! 结果带代数，UI 只认当前代数，过期的一律丢。

use std::collections::BTreeMap;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::{Duration, Instant};

use gpui_kit::RenderImage;
use smol::channel::{Receiver, Sender};
use vlite_platform::media::VideoReader;

use super::frame::to_render_image;

/// 预览图的上限尺寸（保持源比例，不会放大）。
pub(crate) const THUMB_W: u32 = 160;
pub(crate) const THUMB_H: u32 = 90;

/// 轮询间隔。缩略图不需要即时响应，20ms 足够，还能给播放解码让 CPU。
const POLL: Duration = Duration::from_millis(20);

/// UI 侧的全部缩略图状态，打包成一个字段免得 `assemble`  поле过长。
#[derive(Default)]
pub(crate) struct ThumbState {
    pub(crate) worker: Option<Thumbnails>,
    pub(crate) cache: BTreeMap<u64, Arc<RenderImage>>,
    pub(crate) gen: u64,
    pub(crate) pending: Option<u64>,
    pub(crate) live_second: Option<u64>,
    pub(crate) last_live: Option<Instant>,
}

/// 一次请求。`gen` 单调递增，用来丢掉拖动过程中过期的解帧结果。
pub(crate) struct Request {
    pub(crate) path: PathBuf,
    pub(crate) second: u64,
    pub(crate) gen: u64,
}

/// 一次结果。
pub(crate) struct Thumb {
    pub(crate) gen: u64,
    pub(crate) second: u64,
    pub(crate) image: Arc<RenderImage>,
}

/// 缩略图线程句柄。Drop 即停并 join。
pub(crate) struct Thumbnails {
    #[allow(dead_code, reason = "视频工具暂未启用；请求通道保留给恢复播放器时接入")]
    tx: Sender<Request>,
    rx: Receiver<Thumb>,
    stop: Arc<AtomicBool>,
    thread: Option<std::thread::JoinHandle<()>>,
}

impl Thumbnails {
    pub(crate) fn spawn() -> Self {
        let (req_tx, req_rx) = smol::channel::bounded::<Request>(4);
        let (thumb_tx, thumb_rx) = smol::channel::bounded::<Thumb>(2);
        let stop = Arc::new(AtomicBool::new(false));
        let flag = Arc::clone(&stop);
        let thread = std::thread::Builder::new()
            .name("vlite-video-thumbs".into())
            .spawn(move || run(req_rx, thumb_tx, &flag))
            .ok();
        Self {
            tx: req_tx,
            rx: thumb_rx,
            stop,
            thread,
        }
    }

    /// 请求某一秒的缩略图。队列满时挤掉最旧的一条——最新的才有意义。
    #[allow(dead_code, reason = "视频工具暂未启用；请求通道保留给恢复播放器时接入")]
    pub(crate) fn request(&self, path: &Path, second: u64, gen: u64) {
        let _ = self.tx.force_send(Request {
            path: path.to_path_buf(),
            second,
            gen,
        });
    }

    /// 取一个已完成的结果（非阻塞）。UI 自己比对代数。
    pub(crate) fn take(&self) -> Option<Thumb> {
        self.rx.try_recv().ok()
    }

    pub(crate) fn stop(&mut self) {
        if self.stop.swap(true, Ordering::Relaxed) {
            return;
        }
        if let Some(thread) = self.thread.take() {
            let _ = thread.join();
        }
    }
}

impl Drop for Thumbnails {
    fn drop(&mut self) {
        self.stop();
    }
}

/// 线程主体：同路径复用 reader，只处理队列里最新的请求。
fn run(requests: Receiver<Request>, thumbs: Sender<Thumb>, stop: &AtomicBool) {
    // VideoReader::open 内部会初始化本线程的 COM 套间，并自己 seek 到目标点
    let mut opened: Option<(PathBuf, VideoReader)> = None;
    while !stop.load(Ordering::Relaxed) {
        let mut latest = None;
        while let Ok(req) = requests.try_recv() {
            latest = Some(req);
        }
        let Some(req) = latest else {
            std::thread::sleep(POLL);
            continue;
        };
        let reuse = opened.as_ref().is_some_and(|(path, _)| path == &req.path);
        if !reuse {
            opened = VideoReader::open(&req.path)
                .ok()
                .map(|(reader, _, _)| (req.path.clone(), reader));
        }
        let Some((_, reader)) = opened.as_mut() else {
            continue;
        };
        if reader.seek(req.second as f64).is_err() {
            continue;
        }
        let Ok(Some(frame)) = reader.read() else {
            continue;
        };
        if let Some(image) = shrink(frame) {
            let _ = thumbs.force_send(Thumb {
                gen: req.gen,
                second: req.second,
                image,
            });
        }
    }
}

/// 缩到预览尺寸。先走 `to_render_image` 复用 stride / 行序 / alpha 的正确处理，
/// 再缩图；这样竖拍旋转过的帧在这里也是正的。
fn shrink(frame: vlite_platform::media::VideoFrame) -> Option<Arc<RenderImage>> {
    let image = to_render_image(frame);
    let (w, h) = {
        let size = image.size(0);
        (size.width.0, size.height.0)
    };
    if w <= 0 || h <= 0 {
        return None;
    }
    let bytes = image.as_bytes(0)?;
    let source = image::RgbaImage::from_raw(w as u32, h as u32, bytes.to_vec())?;
    let scale = (THUMB_W as f32 / w as f32)
        .min(THUMB_H as f32 / h as f32)
        .min(1.0);
    let tw = (w as f32 * scale).max(1.0) as u32;
    let th = (h as f32 * scale).max(1.0) as u32;
    let small = image::imageops::resize(&source, tw, th, image::imageops::FilterType::Triangle);
    Some(Arc::new(RenderImage::new(vec![image::Frame::new(small)])))
}

#[cfg(test)]
mod tests {
    use super::Thumbnails;

    /// 手动验收缩略图线程：`VLITE_TEST_VIDEO=<样片> cargo test -p tool-video -- --ignored thumb`
    ///
    /// 这条覆盖的是整条链路：独立线程打开 COM、seek 到整秒、解帧、缩图、回传。
    #[test]
    #[ignore = "需要 VLITE_TEST_VIDEO 指向一个真实视频"]
    fn thumb_is_decoded_off_the_playback_threads() {
        let Ok(path) = std::env::var("VLITE_TEST_VIDEO") else {
            return;
        };
        let thumbs = Thumbnails::spawn();
        thumbs.request(std::path::Path::new(&path), 5, 1);
        let deadline = std::time::Instant::now() + std::time::Duration::from_secs(15);
        while std::time::Instant::now() < deadline {
            if let Some(thumb) = thumbs.take() {
                assert_eq!(thumb.gen, 1);
                assert_eq!(thumb.second, 5);
                let size = thumb.image.size(0);
                assert!(
                    size.width.0 > 0 && size.width.0 <= 160,
                    "宽度 {} 异常",
                    size.width.0
                );
                assert!(
                    size.height.0 > 0 && size.height.0 <= 90,
                    "高度 {} 异常",
                    size.height.0
                );
                println!("缩略图 {}x{}", size.width.0, size.height.0);
                return;
            }
            std::thread::sleep(std::time::Duration::from_millis(20));
        }
        panic!("15 秒内没解出缩略图");
    }
}
