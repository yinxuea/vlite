"""测量 VLite 的启动耗时与开图耗时。

不截图、不点鼠标：只测"进程启动 -> 目标窗口出现"这段时间。

用法:
    python tools/measure_time.py            # 启动 + 开图，各测 N 次
    python tools/measure_time.py --runs 5

为什么自己测: 启动慢有多种可能(资源注册/首次运行的注册表写入/图片解码),
凭猜容易改错地方。这里用 Win32 枚举窗口,拿到的是"用户能看见界面"的时刻,
和体感一致。
"""

from __future__ import annotations

import argparse
import ctypes
import ctypes.wintypes as wt
import os
import statistics
import subprocess
import sys
import time

user32 = ctypes.windll.user32
user32.SetProcessDPIAware()

EnumProc = ctypes.WINFUNCTYPE(ctypes.c_bool, wt.HWND, wt.LPARAM)

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
EXE = os.path.join(ROOT, "target", "debug", "vlite.exe")


def window_exists(title_prefix: str, exclude_hwnd: int = 0) -> int:
    """寻找标题以 prefix 开头的可见窗口，返回 hwnd（找不到返回 0）。"""
    found = [0]

    def cb(hwnd, _):
        if not user32.IsWindowVisible(hwnd):
            return True
        if hwnd == exclude_hwnd:
            return True
        n = user32.GetWindowTextLengthW(hwnd)
        if n == 0:
            return True
        buf = ctypes.create_unicode_buffer(n + 1)
        user32.GetWindowTextW(hwnd, buf, n + 1)
        if buf.value.startswith(title_prefix):
            found[0] = hwnd
            return False
        return True

    user32.EnumWindows(EnumProc(cb), 0)
    return found[0]


def wait_for_window(title_prefix: str, timeout: float, exclude: int = 0) -> tuple[int, float]:
    """轮询等待窗口出现。返回 (hwnd, 等待秒数)。超时返回 (0, timeout)。"""
    start = time.perf_counter()
    while time.perf_counter() - start < timeout:
        hwnd = window_exists(title_prefix, exclude)
        if hwnd:
            return hwnd, time.perf_counter() - start
        time.sleep(0.005)
    return 0, time.perf_counter() - start


def kill(proc) -> None:
    if proc.poll() is None:
        try:
            proc.kill()
            proc.wait(timeout=5)
        except Exception:
            pass


def kill_stale() -> None:
    """杀掉残留的 vlite.exe。

    上一轮测量的进程如果没死透，窗口还在屏幕上，下一轮的等待会立刻
    "找到"它——测出来 1ms 的假数据就是这么来的。
    """
    subprocess.run(
        ["taskkill", "/F", "/IM", "vlite.exe"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        check=False,
    )
    time.sleep(0.5)


def measure_launch(runs: int, timeout: float) -> list[float]:
    """测主窗口启动耗时: 进程创建 -> 主窗口可见。"""
    times = []
    for i in range(runs):
        kill_stale()
        proc = subprocess.Popen([EXE], cwd=ROOT)
        hwnd, elapsed = wait_for_window("VLite", timeout)
        times.append(elapsed)
        state = "ok" if hwnd else "TIMEOUT"
        print(f"  启动 #{i + 1}: {elapsed * 1000:.0f} ms  [{state}]")
        kill(proc)
        time.sleep(0.4)
    return times


def wait_for_window_pid(pid: int, timeout: float) -> tuple[int, float]:
    """轮询等待本进程的窗口出现。返回 (hwnd, 等待秒数)。"""
    start = time.perf_counter()
    while time.perf_counter() - start < timeout:
        hwnd = find_window_by_pid(pid)
        if hwnd:
            return hwnd, time.perf_counter() - start
        time.sleep(0.005)
    return 0, time.perf_counter() - start


def measure_open_image(runs: int, timeout: float, image: str) -> list[float]:
    """测开图耗时: 进程创建 -> 查看器窗口可见。

    查看器窗口标题是文件名（viewer.rs::sync_window_title 会把系统标题
    同步成当前图片名），所以用文件名做前缀匹配。
    """
    name = os.path.splitext(os.path.basename(image))[0]
    times = []
    for i in range(runs):
        kill_stale()
        proc = subprocess.Popen([EXE, image], cwd=ROOT)
        hwnd, elapsed = wait_for_window_pid(proc.pid, timeout)
        times.append(elapsed)
        state = "ok" if hwnd else "TIMEOUT"
        print(f"  开图 #{i + 1}: {elapsed * 1000:.0f} ms  [{state}]")
        kill(proc)
        time.sleep(0.4)
    return times


def summarize(name: str, times: list[float]) -> None:
    ok = [t for t in times if t > 0]
    if not ok:
        print(f"{name}: 全部超时，无有效数据")
        return
    print(
        f"{name}: 中位数 {statistics.median(ok) * 1000:.0f} ms | "
        f"最小 {min(ok) * 1000:.0f} ms | 最大 {max(ok) * 1000:.0f} ms"
    )


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--runs", type=int, default=3)
    ap.add_argument("--timeout", type=float, default=20.0)
    ap.add_argument("--image", default="")
    args = ap.parse_args()

    if not os.path.exists(EXE):
        print(f"找不到 {EXE}，先 cargo build")
        return 1

    print(f"测量目标: {EXE}")
    print("\n[启动耗时] 主窗口出现")
    startup = measure_launch(args.runs, args.timeout)
    summarize("启动", startup)

    if args.image:
        print(f"\n[开图耗时] {args.image}")
        opened = measure_open_image(args.runs, args.timeout, args.image)
        summarize("开图", opened)

    return 0


if __name__ == "__main__":
    sys.exit(main())
