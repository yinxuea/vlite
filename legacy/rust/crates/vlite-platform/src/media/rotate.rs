//! 竖拍视频的旋转：把解码帧按容器元数据转正。
//!
//! 手机竖着拍的片子，文件里存的是 1920×1080 的横向画面 + 一条旋转元数据
//! （`MF_MT_VIDEO_ROTATION`）。解码器只按存储方向出帧，不管这条元数据——不自己转，
//! 竖拍视频就会横躺着播，头得歪 90° 看。系统播放器都转，这里也必须转，否则同一部
//! 片子在本机是歪的、在别处是正的，用户只会认为播放器坏了。
//!
//! 方向换算：MS 文档说该属性表示"内容**已被逆时针**转了这么多度"，所以还原是
//! **顺时针**转同样的角度（`MFVideoRotationFormat_90` → 顺时针 90°）。
//!
//! 只做纯函数，不碰 COM：`mf` 负责读元数据，这里负责搬像素，单测能直接跑。
//!
//! ## 为什么不做分块转置（试过了，更慢）
//!
//! 90°/270° 是转置，逐像素直转时每次只搬 4 字节、一条 64 字节缓存行只用掉
//! 1/16，看起来是明显的优化机会。两种改法都实测过，**都更慢**（4K 一帧）：
//!
//! | 做法 | 耗时 |
//! |---|---|
//! | 逐像素直转（现在这个） | 39–40ms |
//! | 64×64 分块、按目标行写 | 38.5ms（快 2%，不值） |
//! | 16×16 中转块 + 切片迭代器 | 65–69ms |
//!
//! 转置的写天然跨行（源的一行 → 目标的一列），无论怎么切块，目标侧每次
//! 64 字节写都要重新取一条缓存行；中转块又多了一趟 1KB 栈上数组的读写。
//! 真要压下去得上 SIMD 4×4 寄存器转置，收益只落在竖拍 4K 上，先不做。
//!
//! 当前实测：1080p 竖拍约 10ms/帧（≈100fps，够 30fps 三倍余量）；
//! 4K 竖拍约 40ms/帧，是已知上限（普通横拍片 `degrees == 0` 直接返回，不付代价）。

use super::VideoFrame;

/// 每像素字节数（BGRA）。
const PIXEL: usize = 4;

/// 顺时针旋转 `degrees` 度。非 90 的倍数一律当 0（元数据可疑时宁可不动）。
///
/// 返回值可能带自底向上的负 stride——那由工具层 `frame.rs` 统一翻转，
/// 和普通帧走同一条路，这里不必也不该提前归一化。
pub fn rotate(frame: VideoFrame, degrees: u32) -> VideoFrame {
    let deg = degrees % 360;
    if deg == 0 || !deg.is_multiple_of(90) {
        return frame;
    }
    let (w, h) = (frame.width as usize, frame.height as usize);
    let row = w * PIXEL;
    if w == 0 || h == 0 || frame.data.len() < row * h {
        // 尺寸不自洽时原样返回：坏数据只该表现为"画面不正"，不该 panic
        return frame;
    }
    let bottom_up = frame.stride < 0;
    let (out_w, out_h) = if deg == 180 { (w, h) } else { (h, w) };
    let mut out = vec![0u8; row * h];
    for y in 0..h {
        // 逻辑行号 → 缓冲行号：自底向上存的帧，第 0 行在缓冲末尾
        let src_row = if bottom_up { h - 1 - y } else { y };
        let src_base = src_row * row;
        for x in 0..w {
            let (ox, oy) = match deg {
                90 => (h - 1 - y, x),
                180 => (w - 1 - x, h - 1 - y),
                _ => (y, w - 1 - x),
            };
            let dst = (oy * out_w + ox) * PIXEL;
            let src = src_base + x * PIXEL;
            out[dst..dst + PIXEL].copy_from_slice(&frame.data[src..src + PIXEL]);
        }
    }
    VideoFrame {
        data: out,
        stride: (out_w * PIXEL) as i32,
        width: out_w as u32,
        height: out_h as u32,
        pts: frame.pts,
    }
}

#[cfg(test)]
mod tests {
    use super::rotate;
    use crate::media::VideoFrame;

    /// 2×1 的一行两像素：左 `A`、右 `B`（每个像素用首字节区分）。
    fn one_row() -> VideoFrame {
        VideoFrame {
            // A=(1,2,3,255) B=(4,5,6,255)
            data: vec![1, 2, 3, 255, 4, 5, 6, 255],
            stride: 8,
            width: 2,
            height: 1,
            pts: 1.5,
        }
    }

    fn px(frame: &VideoFrame, x: u32, y: u32) -> u8 {
        let index = (y as usize * frame.width as usize + x as usize) * 4;
        frame.data[index]
    }

    /// 顺时针 90：横的一行变成竖的一列，且原来的"左"到了顶上。
    #[test]
    fn clockwise_90_turns_row_into_column() {
        let out = rotate(one_row(), 90);
        assert_eq!((out.width, out.height), (1, 2));
        assert_eq!(out.stride, 4);
        assert_eq!(px(&out, 0, 0), 1, "原左侧像素应到顶部");
        assert_eq!(px(&out, 0, 1), 4, "原右侧像素应到底部");
        assert_eq!(out.pts, 1.5, "时间戳必须原样带过去");
    }

    /// 逆时针 90（270）：原来的"左"到底部。
    #[test]
    fn clockwise_270_puts_left_at_bottom() {
        let out = rotate(one_row(), 270);
        assert_eq!((out.width, out.height), (1, 2));
        assert_eq!(px(&out, 0, 0), 4);
        assert_eq!(px(&out, 0, 1), 1);
    }

    /// 180 只翻顺序，宽高不变。
    #[test]
    fn half_turn_keeps_size_and_reverses() {
        let out = rotate(one_row(), 180);
        assert_eq!((out.width, out.height), (2, 1));
        assert_eq!(px(&out, 0, 0), 4);
        assert_eq!(px(&out, 1, 0), 1);
    }

    /// 自底向上（负 stride）的帧先归到正向再转：否则竖拍片会上下颠倒。
    ///
    /// 1×2 的竖条：逻辑上「上」= 10、「下」= 20；缓冲里第 0 行是**下**，
    /// 所以 `data` 第一行是 20。转 90° 后应该变成「左 20、右 10」。
    #[test]
    fn bottom_up_is_normalized_before_rotation() {
        let frame = VideoFrame {
            data: vec![20, 0, 0, 255, 10, 0, 0, 255],
            stride: -4,
            width: 1,
            height: 2,
            pts: 0.0,
        };
        let out = rotate(frame, 90);
        assert_eq!((out.width, out.height), (2, 1));
        assert_eq!(px(&out, 0, 0), 20, "左侧应是画面下端");
        assert_eq!(px(&out, 1, 0), 10, "右侧应是画面上端");
        assert!(out.stride > 0, "旋转结果按正向布局给出");
    }

    /// 0 / 非 90 倍数的角度原样返回，不做无谓的整幅搬运。
    #[test]
    fn degenerate_angles_are_noop() {
        for deg in [0, 45, 360, 720] {
            let out = rotate(one_row(), deg);
            assert_eq!((out.width, out.height), (2, 1), "角度 {deg}");
            assert_eq!(out.data, vec![1, 2, 3, 255, 4, 5, 6, 255]);
        }
    }

    /// 每个像素都落在唯一的位置上：4×3 的图转完之后，把目标的每个像素
    /// 反查一遍，必须不重不漏（防止下标算错却"看起来还行"）。
    #[test]
    fn every_pixel_lands_exactly_once() {
        let (w, h) = (4u32, 3u32);
        let mut data = Vec::new();
        for y in 0..h {
            for x in 0..w {
                data.extend_from_slice(&[(y * w + x) as u8, 0, 0, 255]);
            }
        }
        for deg in [90u32, 180, 270] {
            let out = rotate(
                VideoFrame {
                    data: data.clone(),
                    stride: (w * 4) as i32,
                    width: w,
                    height: h,
                    pts: 0.0,
                },
                deg,
            );
            let mut seen: Vec<u8> = (0..(w * h) as usize).map(|i| out.data[i * 4]).collect();
            seen.sort_unstable();
            assert_eq!(
                seen,
                (0..(w * h) as u8).collect::<Vec<_>>(),
                "角度 {deg} 有像素重复或丢失"
            );
        }
    }

    /// 手动基准：4K 一帧 90° 转置（`--ignored` 单独跑）。
    ///
    /// 留这条是为了防止"再优化一次"——分块版实测更慢，结论见模块注释。
    #[test]
    #[ignore = "基准，手动跑"]
    fn bench_4k_transpose() {
        let (w, h) = (3840u32, 2160u32);
        let frame = VideoFrame {
            data: vec![0x40u8; w as usize * h as usize * 4],
            stride: (w * 4) as i32,
            width: w,
            height: h,
            pts: 0.0,
        };
        for _ in 0..2 {
            std::hint::black_box(rotate(frame.clone(), 90)); // 预热，别算缺页
        }
        let runs = 10;
        let started = std::time::Instant::now();
        for _ in 0..runs {
            std::hint::black_box(rotate(frame.clone(), 90));
        }
        let per = started.elapsed().as_secs_f64() * 1000.0 / f64::from(runs);
        println!("4K 90° 转置（含 33MB 克隆）：{per:.2}ms/帧");
    }
}
