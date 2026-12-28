"""测量进程累计 CPU 时间（内核态 + 用户态）。

为什么不用 CPU 占用率：GPUI 的图片解码跑在**后台线程**上，
主线程可能早就闲着了，但后台还在解码大图。占用率看不出这个，
累计 CPU 时间能——解码 17 张 4000x3000 图必然烧掉大量 CPU。

用法: python tools/measure_cpu.py --image <路径> [--runs 3]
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
kernel32 = ctypes.windll.kernel32
user32.SetProcessDPIAware()

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
EXE = os.path.join(ROOT, "target", "debug", "vlite.exe")

EnumProc = ctypes.WINFUNCTYPE(ctypes.c_bool, wt.HWND, wt.LPARAM)


class FILETIME(ctypes.Structure):
    _fields_ = [("dwLowDateTime", wt.DWORD), ("dwHighDateTime", wt.DWORD)]


class PROCESS_TIMES(ctypes.Structure):
    _fields_ = [
        ("CreationTime", FILETIME),
        ("ExitTime", FILETIME),
        ("KernelTime", FILETIME),
        ("UserTime", FILETIME),
    ]


def cpu_ms(pid: int) -> float:
    """进程累计 CPU 时间（毫秒）。"""
    handle = kernel32.OpenProcess(0x1000, False, pid)
    if not handle:
        return 0.0
    try:
        times = PROCESS_TIMES()
        if not kernel32.GetProcessTimes(
            handle,
            ctypes.byref(times.CreationTime),
            ctypes.byref(times.ExitTime),
            ctypes.byref(times.KernelTime),
            ctypes.byref(times.UserTime),
        ):
            return 0.0
        kernel = (times.KernelTime.dwHighDateTime << 32) | times.KernelTime.dwLowDateTime
        user = (times.UserTime.dwHighDateTime << 32) | times.UserTime.dwLowDateTime
        return (kernel + user) / 1e4  # 100ns -> ms
    finally:
        kernel32.CloseHandle(handle)


def find_window_by_pid(pid: int) -> int:
    """按 PID 找窗口。

    不用标题匹配：查看器窗口刚建时标题是 "VLite"，之后才改成文件名。
    按文件名匹配会误命中别的程序的同名窗口，测出来的数完全不对。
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


def measure(image: str, settle: float = 2.0) -> tuple[float, float, float]:
    """返回 (窗口出现 ms, 累计 CPU ms, 墙钟 ms)。"""
    subprocess.run(
        ["taskkill", "/F", "/IM", "vlite.exe"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    time.sleep(0.5)

    t0 = time.perf_counter()
    proc = subprocess.Popen([EXE, image], cwd=ROOT)
    pid = proc.pid

    window_ms = 0.0
    deadline = time.perf_counter() + 15
    while time.perf_counter() < deadline:
        if find_window_by_pid(pid):
            window_ms = (time.perf_counter() - t0) * 1000
            break
        time.sleep(0.01)

    # 固定等待一段时间，让后台解码跑完
    time.sleep(settle)
    cpu = cpu_ms(pid)
    wall = (time.perf_counter() - t0) * 1000

    try:
        proc.kill()
        proc.wait(timeout=5)
    except Exception:
        pass
    time.sleep(0.3)
    return window_ms, cpu, wall


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--image", required=True)
    ap.add_argument("--runs", type=int, default=3)
    ap.add_argument("--settle", type=float, default=2.0)
    args = ap.parse_args()

    if not os.path.exists(EXE):
        print(f"找不到 {EXE}，先 cargo build")
        return 1

    print(f"测量 {args.image}（等待 {args.settle}s 后统计 CPU）")
    rows = []
    for i in range(args.runs):
        w, cpu, wall = measure(args.image, args.settle)
        rows.append((w, cpu, wall))
        print(f"  第 {i + 1} 次: 窗口 {w:.0f} ms | 累计 CPU {cpu:.0f} ms | 墙钟 {wall:.0f} ms")

    cpus = sorted(r[1] for r in rows)
    print(f"\n累计 CPU 中位数 {cpus[len(cpus) // 2]:.0f} ms")
    return 0


if __name__ == "__main__":
    sys.exit(main())
