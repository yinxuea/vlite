"""测量「窗口出现 → 图片全部加载完成」的精确耗时。

为什么不用"CPU 空闲"判据：主窗口本身有周期性重绘（动效/滚动条），
空闲收敛的时间点被污染，测出来的数不可比。

这里改用更硬的信号：**窗口客户区像素发生变化**才算加载完成。
GPUI 的图片是异步解码+上传纹理的，解码完会触发一次重绘，
所以"画面不再变化"就是"加载完了"。

用法: python tools/measure_render.py --image <路径> [--runs 3]
"""

from __future__ import annotations

import argparse
import ctypes
import ctypes.wintypes as wt
import os
import subprocess
import sys
import time

user32 = ctypes.windll.user32
gdi32 = ctypes.windll.gdi32
user32.SetProcessDPIAware()

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
EXE = os.path.join(ROOT, "target", "debug", "vlite.exe")

EnumProc = ctypes.WINFUNCTYPE(ctypes.c_bool, wt.HWND, wt.LPARAM)


class BITMAPINFOHEADER(ctypes.Structure):
    _fields_ = [
        ("biSize", wt.DWORD),
        ("biWidth", wt.LONG),
        ("biHeight", wt.LONG),
        ("biPlanes", wt.WORD),
        ("biBitCount", wt.WORD),
        ("biCompression", wt.DWORD),
        ("biSizeImage", wt.DWORD),
        ("biXPelsPerMeter", wt.LONG),
        ("biYPelsPerMeter", wt.LONG),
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


def find_window_by_pid(pid: int) -> int:
    """按进程 PID 找窗口。

    为什么不用标题：查看器窗口刚创建时标题是 "VLite"（见
    tool-viewer/src/descriptor.rs），之后才被渲染逻辑改成文件名。
    按文件名匹配会误命中**别的**程序的同名窗口（比如聊天软件的"微信"窗口），
    测出来的数字完全不对。
    """
    found = [0]

    def cb(hwnd, _):
        if not user32.IsWindowVisible(hwnd):
            return True
        owner = wt.DWORD()
        user32.GetWindowThreadProcessId(hwnd, ctypes.byref(owner))
        if owner.value == pid:
            found[0] = hwnd
            return False
        return True

    user32.EnumWindows(EnumProc(cb), 0)
    return found[0]


def snapshot(hwnd: int) -> tuple[int, bytes]:
    """抓客户区像素，返回 (宽, 像素数据)。"""
    rect = wt.RECT()
    user32.GetClientRect(hwnd, ctypes.byref(rect))
    w, h = rect.right, rect.bottom
    if w <= 0 or h <= 0:
        return 0, b""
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
    got = gdi32.GetDIBits(mdc, bmp, 0, h, buf, ctypes.byref(bi), 0)
    data = bytes(buf) if got else b""
    gdi32.DeleteObject(bmp)
    gdi32.DeleteDC(mdc)
    user32.ReleaseDC(hwnd, hdc)
    return w, data


def measure(image: str, settle_s: float = 0.35, max_wait: float = 15.0) -> tuple[float, float]:
    """返回 (窗口出现耗时, 画面稳定耗时)。"""
    subprocess.run(
        ["taskkill", "/F", "/IM", "vlite.exe"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    time.sleep(0.5)

    t0 = time.perf_counter()
    proc = subprocess.Popen([EXE, image], cwd=ROOT)
    pid = proc.pid

    hwnd = 0
    while time.perf_counter() - t0 < max_wait:
        hwnd = find_window_by_pid(pid)
        if hwnd:
            break
        time.sleep(0.01)
    window_at = time.perf_counter() - t0

    if not hwnd:
        proc.kill()
        return window_at, max_wait

    # 等画面稳定：连续 settle_s 内快照一致
    last = b""
    stable_since = None
    settled_at = max_wait
    while time.perf_counter() - t0 < max_wait:
        _, data = snapshot(hwnd)
        if data and data == last:
            if stable_since is None:
                stable_since = time.perf_counter()
            elif (time.perf_counter() - stable_since) >= settle_s:
                settled_at = time.perf_counter() - t0
                break
        else:
            stable_since = None
            last = data
        time.sleep(0.05)

    proc.kill()
    time.sleep(0.3)
    return window_at, settled_at


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--image", required=True)
    ap.add_argument("--runs", type=int, default=3)
    args = ap.parse_args()

    if not os.path.exists(EXE):
        print(f"找不到 {EXE}，先 cargo build")
        return 1

    print(f"测量 {args.image}")
    wins, loads = [], []
    for i in range(args.runs):
        w, l = measure(args.image)
        wins.append(w)
        loads.append(l)
        print(f"  第 {i + 1} 次: 窗口出现 {w * 1000:.0f} ms | 画面稳定 {l * 1000:.0f} ms")

    wins.sort()
    loads.sort()
    print(
        f"\n窗口出现中位数 {wins[len(wins) // 2] * 1000:.0f} ms | "
        f"画面稳定中位数 {loads[len(loads) // 2] * 1000:.0f} ms"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
