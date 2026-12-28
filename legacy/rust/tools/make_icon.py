"""生成应用图标 assets/vlite.ico（纯 Python 标准库，无第三方依赖）。

设计：主题主色 #3b82f6 的圆角方块 + 白色 V 字（VLite 首字母）。
用 4x 超采样做边缘抗锯齿，各尺寸从矢量公式现算，放大不糊。

为什么内嵌 PNG 而不是传统 DIB：
  ICO 从 Vista 起支持直接装 PNG，Windows 10/11 完全兼容；无损、体积小，
  且 256 大图标在高 DPI 下比 32bpp DIB 清晰得多。现代 windres 能正确解析。

用法： python tools/make_icon.py      生成 assets/vlite.ico
"""

from __future__ import annotations

import struct
import zlib
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "assets" / "vlite.ico"

# 主题主色（themes/override.json 的 primary）
BG = (0x3B, 0x82, 0xF6)  # #3b82f6
BG_DARK = (0x25, 0x63, 0xD1)  # 右下角稍暗，给一点立体感
FG = (0xFF, 0xFF, 0xFF)  # 白色 V

SIZES = (16, 24, 32, 48, 64, 128, 256)
SS = 4  # 超采样倍数


def seg_dist(px: float, py: float, ax: float, ay: float, bx: float, by: float) -> float:
    """点到线段 AB 的距离。"""
    vx, vy = bx - ax, by - ay
    wx, wy = px - ax, py - ay
    c1 = vx * wx + vy * wy
    if c1 <= 0:
        return ((px - ax) ** 2 + (py - ay) ** 2) ** 0.5
    c2 = vx * vx + vy * vy
    if c2 <= c1:
        return ((px - bx) ** 2 + (py - by) ** 2) ** 0.5
    t = c1 / c2
    return ((px - (ax + t * vx)) ** 2 + (py - (ay + t * vy)) ** 2) ** 0.5


def sample(x: float, y: float) -> tuple[int, int, int, int]:
    """归一化坐标 -> RGBA。圆角矩形判断是否命中，V 字用两条粗线段。"""
    rad = 0.20
    # 圆角矩形：点到内缩矩形（角点被夹到 rad..1-rad）的距离 <= rad
    cx = min(max(x, rad), 1.0 - rad)
    cy = min(max(y, rad), 1.0 - rad)
    if (x - cx) ** 2 + (y - cy) ** 2 > rad * rad:
        return (0, 0, 0, 0)  # 圆角外透明

    # V：左右两笔，中间低、两边高
    half_w = 0.052
    d = min(
        seg_dist(x, y, 0.27, 0.30, 0.50, 0.71),
        seg_dist(x, y, 0.50, 0.71, 0.73, 0.30),
    )
    if d <= half_w:
        return (*FG, 255)

    # 背景：左上亮、右下暗的对角渐变
    t = (x + y) / 2.0
    r = round(BG[0] + (BG_DARK[0] - BG[0]) * t)
    g = round(BG[1] + (BG_DARK[1] - BG[1]) * t)
    b = round(BG[2] + (BG_DARK[2] - BG[2]) * t)
    return (r, g, b, 255)


def render(size: int) -> bytes:
    """渲染一个尺寸，返回 RGBA 行主序字节。"""
    out = bytearray()
    inv = 1.0 / (size * SS)
    for py in range(size):
        for px in range(size):
            acc = [0, 0, 0, 0]
            for sy in range(SS):
                for sx in range(SS):
                    c = sample((px * SS + sx + 0.5) * inv, (py * SS + sy + 0.5) * inv)
                    for i in range(4):
                        acc[i] += c[i]
            n = SS * SS
            out.extend((acc[0] // n, acc[1] // n, acc[2] // n, acc[3] // n))
    return bytes(out)


def png_chunk(tag: bytes, data: bytes) -> bytes:
    body = tag + data
    return struct.pack(">I", len(data)) + body + struct.pack(">I", zlib.crc32(body) & 0xFFFFFFFF)


def make_png(size: int, rgba: bytes) -> bytes:
    raw = b"".join(b"\x00" + rgba[y * size * 4 : (y + 1) * size * 4] for y in range(size))
    ihdr = struct.pack(">IIBBBBB", size, size, 8, 6, 0, 0, 0)  # 8bit RGBA
    return (
        b"\x89PNG\r\n\x1a\n"
        + png_chunk(b"IHDR", ihdr)
        + png_chunk(b"IDAT", zlib.compress(raw, 9))
        + png_chunk(b"IEND", b"")
    )


def build_ico() -> bytes:
    images = [(s, make_png(s, render(s))) for s in SIZES]
    count = len(images)
    header = struct.pack("<HHH", 0, 1, count)
    offset = 6 + 16 * count
    entries = bytearray()
    blob = bytearray()
    for size, png in images:
        # 256 在 ICO 里用 0 表示
        dim = 0 if size == 256 else size
        entries.extend(struct.pack("<BBBBHHII", dim, dim, 0, 0, 1, 32, len(png), offset))
        offset += len(png)
        blob.extend(png)
    return header + bytes(entries) + bytes(blob)


def main() -> None:
    OUT.parent.mkdir(parents=True, exist_ok=True)
    data = build_ico()
    OUT.write_bytes(data)
    print(f"wrote {OUT.relative_to(ROOT)} ({len(data)} bytes, {len(SIZES)} sizes)")


if __name__ == "__main__":
    main()
