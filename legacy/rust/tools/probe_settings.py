"""切到设置页并截图，验证主题切换控件真的在界面上。

为什么需要截图：前面验证的是"配置里写 theme=light，程序启动后变浅"，
但用户真正要点的是设置页里的那个控件。控件本身没渲染出来，
配置正确也没用。

做法：改配置让程序启动就停在设置页（last_page=settings），
再抓窗口像素看有没有"浅色""深色"两个字。

用法: python tools/probe_settings.py
"""

from __future__ import annotations

import ctypes
import ctypes.wintypes as wt
import json
import os
import subprocess
import sys
import time
import zlib
import struct

user32 = ctypes.windll.user32
gdi32 = ctypes.windll.gdi32
user32.SetProcessDPIAware()

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
EXE = os.path.join(ROOT, "target", "debug", "vlite.exe")
# 配置跟 exe 走（vlite_core::data_dir），不再固定写 %LOCALAPPDATA%
CONFIG = os.path.join(os.path.dirname(EXE), "config.json")

EnumProc = ctypes.WINFUNCTYPE(ctypes.c_bool, wt.HWND, wt.LPARAM)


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


def capture(hwnd: int, path: str) -> tuple[int, int]:
    rect = wt.RECT()
    user32.GetClientRect(hwnd, ctypes.byref(rect))
    w, h = rect.right, rect.bottom
    hdc = user32.GetDC(hwnd)
    mdc = gdi32.CreateCompatibleDC(hdc)
    bmp = gdi32.CreateCompatibleBitmap(hdc, w, h)
    gdi32.SelectObject(mdc, bmp)
    user32.PrintWindow(hwnd, mdc, 2)
    bi = BITMAPINFOHEADER()
    bi.biSize = ctypes.sizeof(BITMAPINFOHEADER)
    bi.biWidth = w
    bi.biHeight = -h
    bi.biPlanes = 1
    bi.biBitCount = 32
    bi.biCompression = 0
    buf = ctypes.create_string_buffer(w * h * 4)
    gdi32.GetDIBits(mdc, bmp, 0, h, buf, ctypes.byref(bi), 0)
    gdi32.DeleteObject(bmp)
    gdi32.DeleteDC(mdc)
    user32.ReleaseDC(hwnd, hdc)

    def chunk(t: bytes, d: bytes) -> bytes:
        c = t + d
        return struct.pack(">I", len(d)) + c + struct.pack(">I", zlib.crc32(c) & 0xFFFFFFFF)

    raw = b"".join(b"\x00" + bytes(buf[y * w * 4 : (y + 1) * w * 4]) for y in range(h))
    with open(path, "wb") as f:
        f.write(b"\x89PNG\r\n\x1a\n")
        f.write(chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 6, 0, 0, 0)))
        f.write(chunk(b"IDAT", zlib.compress(raw, 6)))
        f.write(chunk(b"IEND", b""))
    return w, h


def set_config(page: str, theme: str) -> None:
    with open(CONFIG, encoding="utf-8") as f:
        data = json.load(f)
    data["last_page"] = page
    data["theme"] = theme
    with open(CONFIG, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False, indent=2)


def main() -> int:
    if not os.path.exists(EXE):
        print(f"找不到 {EXE}，先 cargo build")
        return 1

    os.makedirs(os.path.join(ROOT, "target", "shot"), exist_ok=True)

    for theme in ("dark", "light"):
        set_config("settings", theme)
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
            print(f"{theme}: 窗口没出现")
            proc.kill()
            continue
        time.sleep(1.5)
        out = os.path.join(ROOT, "target", "shot", f"settings_{theme}.png")
        w, h = capture(hwnd, out)
        print(f"{theme}: 已保存 {out} ({w}x{h})")
        proc.kill()
        time.sleep(0.4)

    return 0


if __name__ == "__main__":
    sys.exit(main())
