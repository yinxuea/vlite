"""测量「发出关闭消息 -> 进程退出」的耗时。

为什么单独测这一项：关窗慢有两种完全不同的成因。

- 我们的收尾逻辑（写窗口位置、把已开窗口数还回去）通常在 10ms 以内；
- gpui 销毁窗口与 GPU 资源那一段，在**未优化构建**里能到 1.4 秒，
  release 只要 46ms。

分不清这两者就会去改根本不该改的地方。所以这里只看"点标题栏 X 之后
到进程真正消失"的时间，并且必须分别测 debug / release 才有意义。

用法:
    python tools/measure_close.py                          # 主界面
    python tools/measure_close.py --view <图片路径>        # 查看器
    python tools/measure_close.py --exe target/release/vlite.exe --runs 5

判据说明：窗口句柄按 PID 找，不按标题找（见 docs/DEV.md 5.1 第 1 条）。
计时从 `PostMessage(WM_CLOSE)` 起，到 `Popen.poll()` 观测到进程退出止——
这段正好覆盖窗口销毁 + App drop + 进程退出，等于用户体感。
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

WM_CLOSE = 0x0010

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

EnumProc = ctypes.WINFUNCTYPE(ctypes.c_bool, wt.HWND, wt.LPARAM)


def find_visible_window(pid: int) -> int | None:
    """该进程第一个可见的顶层窗口。按 PID 找，避免命中别的程序的同名窗口。"""
    found: list[int] = []

    def callback(hwnd, _lparam):
        owner = wt.DWORD()
        user32.GetWindowThreadProcessId(hwnd, ctypes.byref(owner))
        if owner.value == pid and user32.IsWindowVisible(hwnd):
            found.append(hwnd)
            return False
        return True

    user32.EnumWindows(EnumProc(callback), 0)
    return found[0] if found else None


def measure_once(exe: str, args: list[str], settle_ms: int, timeout_s: float) -> float:
    proc = subprocess.Popen([exe, *args], cwd=ROOT)
    try:
        deadline = time.perf_counter() + 15.0
        hwnd = None
        while time.perf_counter() < deadline:
            hwnd = find_visible_window(proc.pid)
            if hwnd:
                break
            time.sleep(0.02)
        if not hwnd:
            raise RuntimeError("窗口 15 秒内没出现")

        # 等界面稳定：图片是异步解码的，刚出窗口就关会测到"半加载"状态
        time.sleep(settle_ms / 1000.0)

        started = time.perf_counter()
        user32.PostMessageW(hwnd, WM_CLOSE, 0, 0)
        while proc.poll() is None:
            if time.perf_counter() - started > timeout_s:
                raise RuntimeError(f"进程 {timeout_s}s 内没退出")
            time.sleep(0.005)
        return (time.perf_counter() - started) * 1000.0
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", default=os.path.join(ROOT, "target", "debug", "vlite.exe"))
    parser.add_argument("--view", default=None, help="只看这个图片，不给就测主界面")
    parser.add_argument("--runs", type=int, default=3)
    parser.add_argument("--settle-ms", type=int, default=1500)
    parser.add_argument("--timeout", type=float, default=10.0)
    opts = parser.parse_args()

    if not os.path.exists(opts.exe):
        print(f"exe not found: {opts.exe}")
        return 1
    args = ["--view", opts.view] if opts.view else []

    print(f"exe   = {opts.exe}")
    print(f"args  = {args or '(main window)'}")
    samples: list[float] = []
    for i in range(opts.runs):
        try:
            ms = measure_once(opts.exe, args, opts.settle_ms, opts.timeout)
        except RuntimeError as exc:
            print(f"  run {i + 1}: FAILED - {exc}")
            return 1
        samples.append(ms)
        print(f"  run {i + 1}: {ms:.0f} ms")

    print(f"mean  = {statistics.mean(samples):.0f} ms   min = {min(samples):.0f} ms   max = {max(samples):.0f} ms")
    return 0


if __name__ == "__main__":
    sys.exit(main())
