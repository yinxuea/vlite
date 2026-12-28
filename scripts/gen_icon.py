"""生成 VLite 应用图标（Fluent 风格）。

输出：
  assets/icon.png  1024×1024，供 mygo.json 的 icon 字段使用
  assets/vlite.ico 多尺寸 Windows 图标（16/24/32/48/64/128/256）

设计：靛蓝渐变圆角方底 + 白色相框 + 山峰 + 太阳，
与 UI 内联图标 internal/shell/theme.go 的 iconLogo 保持同一视觉语言。
"""

from pathlib import Path
from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "assets"
OUT.mkdir(exist_ok=True)

SIZE = 1024
BG_TOP = (79, 70, 229)      # #4F46E5
BG_BOTTOM = (99, 102, 241)  # #6366F1
WHITE = (255, 255, 255, 255)


def lerp(a, b, t):
    return tuple(int(a[i] + (b[i] - a[i]) * t) for i in range(3))


def make_base(size: int) -> Image.Image:
    """圆角渐变底 + 轻微高光，返回 RGBA。"""
    img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    radius = int(size * 0.22)
    # 垂直渐变
    for y in range(size):
        t = y / max(1, size - 1)
        color = lerp(BG_TOP, BG_BOTTOM, t)
        d.line([(0, y), (size, y)], fill=color + (255,))
    # 圆角遮罩
    mask = Image.new("L", (size, size), 0)
    md = ImageDraw.Draw(mask)
    md.rounded_rectangle([0, 0, size - 1, size - 1], radius=radius, fill=255)
    img.putalpha(mask)
    # 顶部高光：半透明白色椭圆弧
    hi = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    hd = ImageDraw.Draw(hi)
    pad = int(size * 0.06)
    hd.ellipse([pad, pad - int(size * 0.30), size - pad, pad + int(size * 0.34)],
               fill=(255, 255, 255, 26))
    img = Image.alpha_composite(img, hi)
    img.putalpha(mask)
    return img


def draw_glyph(img: Image.Image, size: int) -> None:
    """在底上画白色相框 + 山峰 + 太阳。"""
    d = ImageDraw.Draw(img)
    s = size
    # 相框外框：圆角矩形描边
    frame = [int(s * 0.20), int(s * 0.27), int(s * 0.80), int(s * 0.76)]
    lw = max(2, int(s * 0.045))
    d.rounded_rectangle(frame, radius=int(s * 0.09), outline=WHITE, width=lw)
    # 太阳
    cx, cy = int(s * 0.63), int(s * 0.40)
    r = int(s * 0.075)
    d.ellipse([cx - r, cy - r, cx + r, cy + r], fill=WHITE)
    # 山峰：折线（两相框内）
    base_y = int(s * 0.68)
    pts = [
        (int(s * 0.25), base_y),
        (int(s * 0.43), int(s * 0.50)),
        (int(s * 0.54), int(s * 0.60)),
        (int(s * 0.68), int(s * 0.46)),
        (int(s * 0.75), base_y),
    ]
    d.line(pts, fill=WHITE, width=lw, joint="curve")
    # 把山峰底边封上，形成填充三角感（与 UI 图标一致）
    d.polygon(pts + [(int(s * 0.75), base_y + lw), (int(s * 0.25), base_y + lw)], fill=WHITE)


def build(size: int) -> Image.Image:
    img = make_base(size)
    draw_glyph(img, size)
    return img.convert("RGBA")


def main() -> None:
    # 1024 PNG（MyGo 打包用）
    icon1024 = build(SIZE)
    png_path = OUT / "icon.png"
    icon1024.save(png_path, "PNG")
    print(f"wrote {png_path} ({SIZE}x{SIZE})")

    # 多尺寸 ICO（Windows 任务栏/文件关联）
    ico_sizes = [16, 24, 32, 48, 64, 128, 256]
    ico_path = OUT / "vlite.ico"
    icon1024.save(ico_path, "ICO", sizes=[(n, n) for n in ico_sizes])
    print(f"wrote {ico_path} ({', '.join(map(str, ico_sizes))})")


if __name__ == "__main__":
    main()
