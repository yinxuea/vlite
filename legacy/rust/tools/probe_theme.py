"""抓取 VLite 窗口像素，验证主题是否真的生效。

不靠肉眼判断颜色对不对——直接读窗口客户区的像素，看背景是深色还是浅色。
这比截图目视可靠，也避免"看起来变了但其实没变"的误判。

用法: python tools/probe_theme.py
"""

from __future__ import annotations

import ctypes
import ctypes.wintypes as wt
import json
import os
import subprocess
import sys
import time

user32 = ctypes.windll.user32
gdi32 = ctypes.windll.gdi32
user32.SetProcessDPIAware()

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
EXE = os.path.join(ROOT, "target", "debug", "vlite.exe")
# 配置跟 exe 走（vlite_core::data_dir），不再固定写 %LOCALAPPDATA%
CONFIG = os.path.join(os.path.dirname(EXE), "config.json")

EnumProc = ctypes.WINFUNCTYPE(ctypes.c_bool, wt.HWND, wt.LPARAM)


def find_window(prefix: str) -> int:
    found = [0]

    def cb(hwnd, _):
        if not user32.IsWindowVisible(hwnd):
            return True
        n = user32.GetWindowTextLengthW(hwnd)
        if n == 0:
            return True
        buf = ctypes.create_unicode_buffer(n + 1)
        user32.GetWindowTextW(hwnd, buf, n + 1)
        if buf.value.startswith(prefix):
            found[0] = hwnd
            return False
        return True

    user32.EnumWindows(EnumProc(cb), 0)
    return found[0]


def sample_pixels(hwnd: int, count: int = 40) -> list[tuple[int, int, int]]:
    """用 PrintWindow 抓窗口，返回若干采样点的 RGB。"""
    rect = wt.RECT()
    user32.GetClientRect(hwnd, ctypes.byref(rect))
    w, h = rect.right, rect.bottom
    if w <= 0 or h <= 0:
        return []

    hdc = user32.GetDC(hwnd)
    mem_dc = gdi32.CreateCompatibleDC(hdc)
    bitmap = gdi32.CreateCompatibleBitmap(hdc, w, h)
    gdi32.SelectObject(mem_dc, bitmap)

    # 2 = PW_RENDERFULLCONTENT
    user32.PrintWindow(hwnd, mem_dc, 2)

    class BITMAPINFOHEADER(ctypes.Structure):
        _fields_ = [
            ("biSize", wt.DWORD),
            ("biWidth", ctypes.c_long),
            ("biHeight", ctypes.c_long),
            ("biPlanes", wt.WORD),
            ("biBitCount", wt.WORD),
            ("biCompression", wt.DWORD),
            ("biSizeImage", wt.DWORD),
            ("biXPelsPerMeter", ctypes.c_long),
            ("biYPelsPerMeter", ctypes.c_long),
            ("biClrUsed", wt.DWORD),
            ("biClrImportant", wt.DWORD),
        ]

    header = BITMAPINFOHEADER()
    header.biSize = ctypes.sizeof(BITMAPINFOHEADER)
    header.biWidth = w
    header.biHeight = -h  # 负数 = 自上而下
    header.biPlanes = 1
    header.biBitCount = 32
    header.biCompression = 0

    buf = ctypes.create_string_buffer(w * h * 4)
    got = gdi32.GetDIBits(
        mem_dc, bitmap, 0, h, buf, ctypes.byref(header), 0
    )

    pixels = []
    if got:
        step_x = max(1, w // (count + 1))
        step_y = max(1, h // (count + 1))
        for row in range(1, count + 1):
            for col in range(1, count + 1):
                x = min(w - 1, col * step_x)
                y = min(h - 1, row * step_y)
                offset = (y * w + x) * 4
                # ctypes 的字符串缓冲按下标取出来是 1 字节的 bytes，要再转成整数
                b = buf[offset][0]
                g = buf[offset + 1][0]
                r = buf[offset + 2][0]
                pixels.append((r, g, b))

    gdi32.DeleteObject(bitmap)
    gdi32.DeleteDC(mem_dc)
    user32.ReleaseDC(hwnd, hdc)
    return pixels


def brightness(pixels: list[tuple[int, int, int]]) -> float:
    if not pixels:
        return 0.0
    total = sum(0.299 * r + 0.587 * g + 0.114 * b for r, g, b in pixels)
    return total / len(pixels)


def set_theme(theme: str) -> None:
    with open(CONFIG, encoding="utf-8") as f:
        data = json.load(f)
    data["theme"] = theme
    with open(CONFIG, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False, indent=2)


def probe(theme: str) -> float:
    set_theme(theme)
    subprocess.run(
        ["taskkill", "/F", "/IM", "vlite.exe"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    time.sleep(0.6)
    proc = subprocess.Popen([EXE], cwd=ROOT)
    hwnd = 0
    deadline = time.time() + 15
    while time.time() < deadline:
        hwnd = find_window("VLite")
        if hwnd:
            break
        time.sleep(0.05)
    if not hwnd:
        print(f"  {theme}: 窗口没出现")
        proc.kill()
        return -1.0
    time.sleep(1.5)  # 等首帧画完
    pixels = sample_pixels(hwnd)
    value = brightness(pixels)
    proc.kill()
    time.sleep(0.4)
    return value


def main() -> int:
    if not os.path.exists(EXE):
        print(f"找不到 {EXE}，先 cargo build")
        return 1

    print("测量窗口平均亮度（0=纯黑, 255=纯白）")
    dark = probe("dark")
    light = probe("light")

    print(f"\n  深色主题: 亮度 {dark:.1f}")
    print(f"  浅色主题: 亮度 {light:.1f}")

    if dark < 0 or light < 0:
        print("\n✗ 未能抓取窗口")
        return 1
    if light > dark + 20:
        print("\n✓ 主题切换生效：浅色明显更亮")
        return 0
    print("\n✗ 主题切换未生效（两者亮度接近）")
    return 1


if __name__ == "__main__":
    sys.exit(main())
