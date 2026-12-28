"""测量 VLite 启动路径上各项工作的耗时。

为什么单独测：启动总耗时里，`open_window`（GPU 窗口创建）占大头且无法优化。
真正能优化的是应用层的重复工作——配置文件读了几次、注册表查了几次。
不测就不知道值不值得改。

用法: python tools/measure_startup_parts.py
"""

from __future__ import annotations

import ctypes
import ctypes.wintypes as wt
import json
import os
import statistics
import subprocess
import sys
import time

user32 = ctypes.windll.user32
kernel32 = ctypes.windll.kernel32
user32.SetProcessDPIAware()

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
EXE = os.path.join(ROOT, "target", "debug", "vlite.exe")
# 配置跟 exe 走（vlite_core::data_dir），不再固定写 %LOCALAPPDATA%
CONFIG = os.path.join(os.path.dirname(EXE), "config.json")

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
    handle = kernel32.OpenProcess(0x1000, False, pid)
    if not handle:
        return 0.0
    try:
        t = PROCESS_TIMES()
        kernel32.GetProcessTimes(
            handle,
            ctypes.byref(t.CreationTime),
            ctypes.byref(t.ExitTime),
            ctypes.byref(t.KernelTime),
            ctypes.byref(t.UserTime),
        )
        k = (t.KernelTime.dwHighDateTime << 32) | t.KernelTime.dwLowDateTime
        u = (t.UserTime.dwHighDateTime << 32) | t.UserTime.dwLowDateTime
        return (k + u) / 1e4
    finally:
        kernel32.CloseHandle(handle)


def find_window_by_pid(pid: int) -> int:
    """按 PID 找窗口。不用标题匹配：别的程序也可能叫 VLite。"""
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


def measure() -> tuple[float, float]:
    """返回 (窗口出现 ms, 进程累计 CPU ms)。"""
    subprocess.run(
        ["taskkill", "/F", "/IM", "vlite.exe"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    time.sleep(0.5)

    t0 = time.perf_counter()
    proc = subprocess.Popen([EXE], cwd=ROOT)
    pid = proc.pid

    window_ms = 0.0
    deadline = time.perf_counter() + 15
    while time.perf_counter() < deadline:
        if find_window_by_pid(pid):
            window_ms = (time.perf_counter() - t0) * 1000
            break
        time.sleep(0.005)

    # 窗口出现后再等一下，让启动期的后台工作跑完
    time.sleep(0.6)
    cpu = cpu_ms(pid)

    try:
        proc.kill()
        proc.wait(timeout=5)
    except Exception:
        pass
    time.sleep(0.3)
    return window_ms, cpu


def main() -> int:
    if not os.path.exists(EXE):
        print(f"找不到 {EXE}，先 cargo build")
        return 1

    print("启动路径测量")
    rows = []
    for i in range(5):
        w, cpu = measure()
        rows.append((w, cpu))
        print(f"  第 {i + 1} 次: 窗口出现 {w:.0f} ms | 累计 CPU {cpu:.0f} ms")

    wins = sorted(r[0] for r in rows)
    cpus = sorted(r[1] for r in rows)
    print(f"\n窗口出现中位数 {wins[len(wins) // 2]:.0f} ms")
    print(f"累计 CPU 中位数 {cpus[len(cpus) // 2]:.0f} ms")

    # 配置文件读一次的代价（启动时要读 3 次）
    if os.path.exists(CONFIG):
        t = time.perf_counter()
        for _ in range(100):
            with open(CONFIG, encoding="utf-8") as f:
                json.load(f)
        per = (time.perf_counter() - t) * 1000 / 100
        print(f"\n配置文件单次读取+解析: {per:.3f} ms（启动读 3 次 ≈ {per * 3:.2f} ms）")

    return 0


if __name__ == "__main__":
    sys.exit(main())
