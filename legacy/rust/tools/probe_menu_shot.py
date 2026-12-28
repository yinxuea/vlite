"""右键 + 立即从屏幕抓图，用来判断浮层到底画了几份。

`probe_ui.py shot` 走的是 `PrintWindow`。本项目窗口是半透明分层窗口，
`PrintWindow` 在分层窗口上常抓到上一帧的合成残留（表现为"菜单画了两份"
或"菜单根本没弹"）。这里在同一个进程里完成 SetForegroundWindow → 右键 →
等待 → BitBlt 屏幕，中间不给别的窗口抢焦点的机会。

用法：
    python tools/probe_menu_shot.py <窗口标题片段> <x> <y> <输出.bmp>
坐标是**屏幕坐标**。
"""

import ctypes
import struct
import sys
import time
from ctypes import wintypes

user32 = ctypes.WinDLL("user32", use_last_error=True)
gdi32 = ctypes.WinDLL("gdi32", use_last_error=True)

MOUSEEVENTF_RIGHTDOWN = 0x0008
MOUSEEVENTF_RIGHTUP = 0x0010
SRCCOPY = 0x00CC0020


class RECT(ctypes.Structure):
    _fields_ = [
        ("left", wintypes.LONG),
        ("top", wintypes.LONG),
        ("right", wintypes.LONG),
        ("bottom", wintypes.LONG),
    ]


WNDENUMPROC = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)


def find_window(fragment: str) -> int:
    hits = []

    def callback(hwnd, _):
        if not user32.IsWindowVisible(hwnd):
            return True
        length = user32.GetWindowTextLengthW(hwnd)
        if length == 0:
            return True
        buf = ctypes.create_unicode_buffer(length + 1)
        user32.GetWindowTextW(hwnd, buf, length + 1)
        if fragment.lower() in buf.value.lower():
            hits.append(hwnd)
        return True

    user32.EnumWindows(WNDENUMPROC(callback), 0)
    return hits[0] if hits else 0


def write_bmp(path: str, w: int, h: int, pixels: bytes) -> None:
    header = struct.pack("<2sIHHI", b"BM", 14 + 40 + len(pixels), 0, 0, 54)
    info = struct.pack("<IiiHHIIiiII", 40, w, -h, 1, 32, 0, len(pixels), 0, 0, 0, 0)
    with open(path, "wb") as f:
        f.write(header + info + pixels)


def grab(rect: RECT) -> None:
    w = rect.right - rect.left
    h = rect.bottom - rect.top
    screen = user32.GetDC(0)
    mem = gdi32.CreateCompatibleDC(screen)
    bmp = gdi32.CreateCompatibleBitmap(screen, w, h)
    gdi32.SelectObject(mem, bmp)
    gdi32.BitBlt(mem, 0, 0, w, h, screen, rect.left, rect.top, SRCCOPY)

    class BITMAPINFOHEADER(ctypes.Structure):
        _fields_ = [
            ("biSize", wintypes.DWORD),
            ("biWidth", wintypes.LONG),
            ("biHeight", wintypes.LONG),
            ("biPlanes", wintypes.WORD),
            ("biBitCount", wintypes.WORD),
            ("biCompression", wintypes.DWORD),
            ("biSizeImage", wintypes.DWORD),
            ("biXPelsPerMeter", wintypes.LONG),
            ("biYPelsPerMeter", wintypes.LONG),
            ("biClrUsed", wintypes.DWORD),
            ("biClrImportant", wintypes.DWORD),
        ]

    header = BITMAPINFOHEADER()
    header.biSize = ctypes.sizeof(BITMAPINFOHEADER)
    header.biWidth = w
    header.biHeight = -h
    header.biPlanes = 1
    header.biBitCount = 32
    buffer = ctypes.create_string_buffer(w * h * 4)
    gdi32.GetDIBits(mem, bmp, 0, h, buffer, ctypes.byref(header), 0)

    gdi32.DeleteObject(bmp)
    gdi32.DeleteDC(mem)
    user32.ReleaseDC(0, screen)

    out = sys.argv[4]
    write_bmp(out, w, h, buffer.raw)
    print(f"{out} {w}x{h}")


def main() -> None:
    if len(sys.argv) < 5:
        print(__doc__)
        return
    user32.SetProcessDPIAware()
    hwnd = find_window(sys.argv[1])
    if not hwnd:
        print(f"窗口不存在: {sys.argv[1]}")
        return
    x, y = int(sys.argv[2]), int(sys.argv[3])

    user32.SetForegroundWindow(hwnd)
    time.sleep(0.35)
    user32.SetCursorPos(x, y)
    user32.mouse_event(MOUSEEVENTF_RIGHTDOWN, 0, 0, 0, 0)
    user32.mouse_event(MOUSEEVENTF_RIGHTUP, 0, 0, 0, 0)
    time.sleep(0.9)

    rect = RECT()
    user32.GetWindowRect(hwnd, ctypes.byref(rect))
    grab(rect)


if __name__ == "__main__":
    main()
