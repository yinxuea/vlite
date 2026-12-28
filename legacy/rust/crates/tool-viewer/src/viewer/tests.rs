//! 查看器的 GPUI 相关测试：目录收集、错误提示与合法图片判定。

use super::{collect_images, zoom_frame_origin, Viewer};
use crate::viewer::state::Zoom;
use vlite_core::natural::file_name;

/// 过渡帧的锚点换算：倍率翻倍时锚点到图角的距离也翻倍，锚点下的像素不动。
#[test]
fn zoom_frame_origin_keeps_anchor_fixed() {
    let origin = zoom_frame_origin((100.0, 50.0), (80.0, 40.0), 0.5, 1.0);
    assert!((origin.0 - 60.0).abs() < 1e-4);
    assert!((origin.1 - 30.0).abs() < 1e-4);
    // 倍率没变：origin 原样返回
    let same = zoom_frame_origin((100.0, 50.0), (80.0, 40.0), 0.5, 0.5);
    assert!((same.0 - 80.0).abs() < 1e-4);
    assert!((same.1 - 40.0).abs() < 1e-4);
}

/// 同目录收集：只收图片、排除非图片、把目标文件包含在内。
#[test]
fn collect_images_filters_non_images() {
    let dir = std::env::temp_dir().join("vlite-viewer-test");
    let _ = std::fs::create_dir_all(&dir);
    let target = dir.join("b.png");
    for name in ["a.PNG", "b.png", "c.txt", "d.jpg"] {
        let _ = std::fs::write(dir.join(name), b"x");
    }

    let list = collect_images(&target);
    let names: Vec<String> = list
        .iter()
        .filter_map(|p| p.file_name().map(|n| n.to_string_lossy().to_string()))
        .collect();

    assert!(names.contains(&"b.png".to_string()));
    assert!(names.contains(&"a.PNG".to_string()));
    assert!(names.contains(&"d.jpg".to_string()));
    assert!(!names.iter().any(|n| n.ends_with(".txt")));

    let _ = std::fs::remove_dir_all(&dir);
}

/// 端到端：空文件和伪装的图片都要给出**具体原因**，而不是空白画布。
#[test]
fn validate_reports_specific_reason() {
    let dir = std::env::temp_dir().join("vlite-viewer-validate");
    let _ = std::fs::create_dir_all(&dir);

    let empty = dir.join("empty.png");
    // audit-allow: 测试断言允许 unwrap
    std::fs::write(&empty, b"").unwrap();
    let v = Viewer::new(empty, true);
    assert!(v.load_error.as_deref().unwrap_or("").contains("空"));
    assert_eq!(v.current().map(file_name).as_deref(), Some("empty.png"));

    let fake = dir.join("fake.png");
    // audit-allow: 测试断言允许 unwrap
    std::fs::write(&fake, b"this is not a png").unwrap();
    let v = Viewer::new(fake, true);
    assert!(v.load_error.as_deref().unwrap_or("").contains("格式"));

    let _ = std::fs::remove_dir_all(&dir);
}

/// 回归：损坏的 PNG——签名正确但 IHDR 宽高全 0。尺寸判定在 core 单测里，
/// 这里只验证查看器给出明确错误，而不是 load_error=None + dims=(0,0) 的空白画布。
#[test]
fn corrupted_image_with_zero_dimensions_reports_error() {
    let dir = std::env::temp_dir().join("vlite-viewer-corrupt");
    let _ = std::fs::create_dir_all(&dir);

    // 8 字节合法 PNG 签名 + 全 0 的后续字段（IHDR 宽高为 0）
    let mut broken = vec![0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A];
    broken.resize(208, 0);
    let path = dir.join("broken.png");
    // audit-allow: 测试断言允许 unwrap
    std::fs::write(&path, &broken).unwrap();

    let v = Viewer::new(path, true);
    let err = v.load_error.as_deref().unwrap_or("");
    assert!(err.contains("损坏"), "应提示图片损坏，实际：{err}");
    assert!(v.pending_dims.is_none());

    let _ = std::fs::remove_dir_all(&dir);
}

/// 对照：合法 PNG 必须被 `Viewer::new` 判定为可显示，并读出正确尺寸。
/// 与损坏用例成对存在——只测失败路径时，validate_current 一律报错也会"全绿"。
#[test]
fn viewer_new_accepts_valid_image() {
    let dir = std::env::temp_dir().join("vlite-viewer-valid");
    let _ = std::fs::create_dir_all(&dir);

    let mut png = vec![0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A];
    png.extend_from_slice(&[0, 0, 0, 13]);
    png.extend_from_slice(b"IHDR");
    png.extend_from_slice(&240u32.to_be_bytes());
    png.extend_from_slice(&180u32.to_be_bytes());
    let path = dir.join("valid.png");
    // audit-allow: 测试断言允许 unwrap
    std::fs::write(&path, &png).unwrap();

    let v = Viewer::new(path.clone(), true);
    assert!(
        v.load_error.is_none(),
        "合法图片不应报错：{:?}",
        v.load_error
    );
    // 尺寸先落在 `pending_dims`：要等首帧确认图片已解码，`dims` 才交给视图，
    // 否则切图瞬间旧图会被按新图比例拉伸。
    assert_eq!(v.pending_dims, Some((240, 180)));
    assert_eq!(v.current(), Some(path.as_path()));

    let _ = std::fs::remove_dir_all(&dir);
}

/// 打开时选了"实际大小"（`fit = false`），档位必须是 1:1 而不是适应窗口。
///
/// `image_fit` 配置项就是走这条路径：`false` = 按原始大小打开。
#[test]
fn viewer_new_honors_initial_zoom_mode() {
    let dir = std::env::temp_dir().join("vlite-viewer-zoom-mode");
    let _ = std::fs::create_dir_all(&dir);

    let mut png = vec![0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A];
    png.extend_from_slice(&[0, 0, 0, 13]);
    png.extend_from_slice(b"IHDR");
    png.extend_from_slice(&240u32.to_be_bytes());
    png.extend_from_slice(&180u32.to_be_bytes());
    let path = dir.join("a.png");
    // audit-allow: 测试断言允许 unwrap
    std::fs::write(&path, &png).unwrap();

    let fit = Viewer::new(path.clone(), true);
    assert_eq!(fit.view.zoom, Zoom::FitWindow);

    let actual = Viewer::new(path, false);
    assert_eq!(actual.view.zoom, Zoom::Scale(1.0));

    let _ = std::fs::remove_dir_all(&dir);
}

/// 首张图提交**不能**重置档位：`fit = false` 打开就该是 1:1。
///
/// 回归用：`commit_ready_image` 原来无条件 `view.reset()`，把设置里
/// "默认适应窗口"关掉的用户直接按回适应窗口，那个配置项等于失效。
#[test]
fn first_commit_keeps_initial_zoom_but_switch_resets() {
    let dir = std::env::temp_dir().join("vlite-viewer-first-commit");
    let _ = std::fs::create_dir_all(&dir);

    let mut png = vec![0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A];
    png.extend_from_slice(&[0, 0, 0, 13]);
    png.extend_from_slice(b"IHDR");
    png.extend_from_slice(&240u32.to_be_bytes());
    png.extend_from_slice(&180u32.to_be_bytes());
    for name in ["a.png", "b.png"] {
        // audit-allow: 测试断言允许 unwrap
        std::fs::write(dir.join(name), &png).unwrap();
    }

    let mut v = Viewer::new(dir.join("a.png"), false);
    assert_eq!(v.view.zoom, Zoom::Scale(1.0), "构造时就该是 1:1");

    // 塞一份"已解码"结果，模拟首图就绪
    // audit-allow: 测试断言允许 unwrap
    let first = v.current().map(|p| p.to_path_buf()).expect("应有当前图");
    v.scaled.finish(&first, dummy_scaled());
    v.commit_ready_image();
    assert_eq!(
        v.view.zoom,
        Zoom::Scale(1.0),
        "首张图提交不该把 1:1 改成适应窗口"
    );

    // 切到第二张：这时候才该回适应窗口
    v.view.zoom = Zoom::Scale(3.0);
    v.index = 1;
    // audit-allow: 测试断言允许 unwrap
    let next = v.current().map(|p| p.to_path_buf()).expect("应有下一张");
    v.scaled.finish(&next, dummy_scaled());
    v.commit_ready_image();
    assert_eq!(v.view.zoom, Zoom::FitWindow, "换图后应回适应窗口");

    let _ = std::fs::remove_dir_all(&dir);
}

/// 一份最小的 `ScaledImage`：只用来让 `commit_ready_image` 判定"已就绪"。
fn dummy_scaled() -> super::scaled::ScaledImage {
    let frame = image::Frame::new(image::RgbaImage::new(1, 1));
    super::scaled::ScaledImage {
        render: std::sync::Arc::new(gpui_kit::RenderImage::new(vec![frame])),
        region: vlite_platform::image_decode::PixelRect {
            x: 0,
            y: 0,
            width: 1,
            height: 1,
        },
        density: 1.0,
    }
}

/// 翻页后视图回到适应窗口。
///
/// 不重置的话，从 300% 翻到下一张会看到被裁掉一大半的画面——
/// 用户得手动把缩放调回去才能看全图。
#[test]
fn step_resets_view_to_fit_window() {
    let dir = std::env::temp_dir().join("vlite-viewer-step-reset");
    let _ = std::fs::create_dir_all(&dir);

    let mut png = vec![0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A];
    png.extend_from_slice(&[0, 0, 0, 13]);
    png.extend_from_slice(b"IHDR");
    png.extend_from_slice(&240u32.to_be_bytes());
    png.extend_from_slice(&180u32.to_be_bytes());
    for name in ["a.png", "b.png"] {
        // audit-allow: 测试断言允许 unwrap
        std::fs::write(dir.join(name), &png).unwrap();
    }

    let mut v = Viewer::new(dir.join("a.png"), true);
    v.view.zoom = Zoom::Scale(3.0);
    v.view.origin = (-120., -90.);

    v.step_to(1);

    assert_eq!(v.view.zoom, Zoom::FitWindow, "翻页后应回到适应窗口");
    assert_eq!(v.view.origin, (0., 0.), "翻页后应重置平移");

    let _ = std::fs::remove_dir_all(&dir);
}

/// 关掉"循环翻页"后，到首 / 尾就停住并给出提示——不能静默无反应。
///
/// 提示文案是唯一能区分"按键没接上"和"到头了"的信号，
/// 所以这里连文案一起断言。
#[test]
fn step_stops_at_ends_when_wrap_is_off() {
    let dir = std::env::temp_dir().join("vlite-viewer-wrap");
    let _ = std::fs::create_dir_all(&dir);

    let mut png = vec![0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A];
    png.extend_from_slice(&[0, 0, 0, 13]);
    png.extend_from_slice(b"IHDR");
    png.extend_from_slice(&240u32.to_be_bytes());
    png.extend_from_slice(&180u32.to_be_bytes());
    for name in ["a.png", "b.png", "c.png"] {
        // audit-allow: 测试断言允许 unwrap
        std::fs::write(dir.join(name), &png).unwrap();
    }

    let mut v = Viewer::new(dir.join("a.png"), true);
    // 这里**不能**断言 `wrap_nav` 的默认值：`Viewer::new` 读的是本机真实配置，
    // 用户在主界面关过"循环翻页"时它就是 false，测试会随机器状态红绿不定。
    // 默认值由 `vlite-core` 的配置单测负责（`Config::default()` 那一份）。
    v.wrap_nav = false;

    // 第一张再往前：停住 + 提示
    v.step_to(-1);
    assert_eq!(v.index, 0);
    assert!(v.notice.as_deref().unwrap_or("").contains("第一张"));

    // 正常翻页不受影响
    v.step_to(1);
    assert_eq!(v.index, 1);
    assert!(v.notice.is_none(), "成功翻页必须清掉上一条提示");

    // 走到最后一张，再往后还是停住
    v.step_to(1);
    v.step_to(1);
    assert_eq!(v.index, 2);
    assert!(v.notice.as_deref().unwrap_or("").contains("最后一张"));

    let _ = std::fs::remove_dir_all(&dir);
}

/// f5：5000 个文件的目录收集要快（验收口径 <50ms；CI 机器慢，放宽 5 倍防抖）。
#[test]
fn collect_images_scales_to_thousands() {
    let dir = std::env::temp_dir().join("vlite-collect-5000");
    let _ = std::fs::remove_dir_all(&dir);
    let _ = std::fs::create_dir_all(&dir);
    for i in 0..5000 {
        let _ = std::fs::File::create(dir.join(format!("img{i:04}.png")));
    }
    let target = dir.join("img2500.png");
    let t = std::time::Instant::now();
    let list = collect_images(&target);
    let ms = t.elapsed().as_millis();
    assert!(list.len() >= 5000, "全部收进列表，实际 {}", list.len());
    assert!(ms < 250, "collect_images 5000 文件耗时 {ms}ms");
    println!("collect_images 5000 files: {ms}ms");
    let _ = std::fs::remove_dir_all(&dir);
}

/// PNG 载荷的 ICO 也能解码（B-04）：WIC 不认这种条目，走 image crate。
#[test]
fn ico_with_png_entry_decodes() {
    // 32×32 纯绿 RGBA PNG，包进单条目 ICO
    let rgba = image::RgbaImage::from_pixel(32, 32, image::Rgba([0, 200, 0, 255]));
    let mut png = Vec::new();
    let mut cursor = std::io::Cursor::new(&mut png);
    let png_img = image::DynamicImage::ImageRgba8(rgba);
    // audit-allow: 测试断言允许 unwrap
    png_img
        .write_to(&mut cursor, image::ImageFormat::Png)
        .unwrap(); // audit-allow: 测试断言允许 unwrap

    let mut ico = vec![0u8, 0, 1, 0, 1, 0];
    ico.extend_from_slice(&[32, 32, 0, 0]);
    ico.extend_from_slice(&1u16.to_le_bytes());
    ico.extend_from_slice(&32u16.to_le_bytes());
    ico.extend_from_slice(&(png.len() as u32).to_le_bytes());
    ico.extend_from_slice(&22u32.to_le_bytes());
    ico.extend_from_slice(&png);

    let dir = std::env::temp_dir().join("vlite-ico-png");
    let _ = std::fs::create_dir_all(&dir);
    let path = dir.join("png-icon.ico");
    // audit-allow: 测试断言允许 unwrap
    std::fs::write(&path, &ico).unwrap();

    let image = super::scaled::decode_region_to_image(
        &path,
        vlite_platform::image_decode::PixelRect {
            x: 0,
            y: 0,
            width: 32,
            height: 32,
        },
        (32, 32),
        16,
        16,
        1.0,
        None,
    );
    // audit-allow: 测试断言允许 unwrap
    let image = image.expect("PNG 载荷 ICO 应能解码");
    assert_eq!(image.region.width, 32);
    assert!((image.density - 1.0).abs() < 1e-6);

    let _ = std::fs::remove_dir_all(&dir);
}
