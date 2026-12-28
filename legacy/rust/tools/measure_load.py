"""测量「图片真正加载完成」的时间。

为什么不用窗口出现时间：GPUI 的图片是异步加载的，窗口先出来、图片后画出来。
只测"窗口出现"会低估真实体感——用户盯着的是画布里那张图。

判定方法：轮询进程 CPU，占用率回落到空闲水平 = 解码+上传纹理都完成了。

用法:
    python tools/measure_load.py --image <路径> [--runs 3]
"""

from __future__ import annotations

import argparse
import os
import subprocess
import sys
import time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
EXE = os.path.join(ROOT, "target", "debug", "vlite.exe")

# 低于这个 CPU 占比视为"空闲"（进程不再解码/上传）
IDLE_CPU = 3.0
# 连续空闲多少毫秒才算真正收敛
IDLE_HOLD_MS = 400
# 最多等多久
MAX_WAIT_S = 30.0


def kill_stale() -> None:
    subprocess.run(
        ["taskkill", "/F", "/IM", "vlite.exe"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        check=False,
    )
    time.sleep(0.5)


def cpu_percent(pid: int) -> float:
    """取进程 CPU 占用百分比（采样间隔 0.2s 内）。"""
    import ctypes
    import ctypes.wintypes as wt

    class FILETIME(ctypes.Structure):
        _fields_ = [("dwLowDateTime", wt.DWORD), ("dwHighDateTime", wt.DWORD)]

    class PROCESS_TIMES(ctypes.Structure):
        _fields_ = [
            ("CreationTime", FILETIME),
            ("ExitTime", FILETIME),
            ("KernelTime", FILETIME),
            ("UserTime", FILETIME),
        ]

    kernel32 = ctypes.windll.kernel32
    handle = kernel32.OpenProcess(0x1000, False, pid)  # PROCESS_QUERY_LIMITED_INFORMATION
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
        # FILETIME 是 100ns 单位，100ns * 100 = 1ms
        used = (times.KernelTime.dwHighDateTime << 32) | times.KernelTime.dwLowDateTime
        used += (times.UserTime.dwHighDateTime << 32) | times.UserTime.dwLowDateTime
        return used / 1e7  # 毫秒
    finally:
        kernel32.CloseHandle(handle)


def measure(image: str) -> tuple[float, float]:
    """返回 (窗口出现耗时, 图片加载完成耗时)。"""
    kill_stale()
    t0 = time.perf_counter()
    proc = subprocess.Popen([EXE, image], cwd=ROOT)
    pid = proc.pid

    # 采样 CPU
    last_cpu = 0.0
    last_sample = time.perf_counter()
    idle_since = None
    loaded_at = None
    window_at = None

    while time.perf_counter() - t0 < MAX_WAIT_S:
        now = time.perf_counter()
        total_cpu = cpu_percent(pid)
        # 这段采样区间内的占用率
        interval = now - last_sample
        pct = (total_cpu - last_cpu) / interval * 100.0 if interval > 0 else 0.0
        last_cpu = total_cpu
        last_sample = now

        if pct < IDLE_CPU:
            if idle_since is None:
                idle_since = now
            elif loaded_at is None and (now - idle_since) * 1000 >= IDLE_HOLD_MS:
                loaded_at = now - t0
                break
        else:
            idle_since = None

        time.sleep(0.05)

    if window_at is None:
        # 窗口出现时间由 measure_time.py 负责，这里只关心加载完成
        window_at = 0.0

    try:
        proc.kill()
        proc.wait(timeout=5)
    except Exception:
        pass
    return window_at, (loaded_at or MAX_WAIT_S)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--image", required=True)
    ap.add_argument("--runs", type=int, default=3)
    args = ap.parse_args()

    if not os.path.exists(EXE):
        print(f"找不到 {EXE}，先 cargo build")
        return 1

    results = []
    for i in range(args.runs):
        _, loaded = measure(args.image)
        results.append(loaded)
        print(f"  第 {i + 1} 次: 图片加载完成 {loaded * 1000:.0f} ms")

    if results:
        print(f"\n图片加载完成耗时: 中位数 {sorted(results)[len(results) // 2] * 1000:.0f} ms")
    return 0


if __name__ == "__main__":
    sys.exit(main())
