"""验证窗口位置记忆在两条写盘路径之间是否一致。

用法: python tools/probe_session.py

位置有两处会写盘：
  1. 渲染时的自动保存（拖动窗口后 400ms 内）
  2. 关闭窗口时的保存

如果两者写出的坐标不一致，窗口就会每次启动偏移几像素。
所以这里比较"关闭前文件里的值"和"关闭后文件里的值"——没移动过窗口就不该变。

窗口尺寸固定（main.rs::MAIN_WINDOW），只校验位置。
"""

import ctypes
import ctypes.wintypes as wt
import json
import os
import time
from pathlib import Path

user32 = ctypes.windll.user32
user32.SetProcessDPIAware()

WM_CLOSE = 0x0010
EnumProc = ctypes.WINFUNCTYPE(ctypes.c_bool, wt.HWND, wt.LPARAM)

# 配置跟 exe 走（vlite_core::data_dir），不再固定写 %LOCALAPPDATA%
ROOT = Path(__file__).resolve().parent.parent
EXE = ROOT / "target" / "debug" / "vlite.exe"
CONFIG = EXE.parent / "config.json"

# 固定尺寸窗口不应再持久化这些字段
STALE_KEYS = ("window_x", "window_y", "window_w", "window_h", "window_state")


def find_main_window():
    hits = []

    def cb(hwnd, _):
        if not user32.IsWindowVisible(hwnd):
            return True
        n = user32.GetWindowTextLengthW(hwnd)
        if n == 0:
            return True
        buf = ctypes.create_unicode_buffer(n + 1)
        user32.GetWindowTextW(hwnd, buf, n + 1)
        if buf.value == "VLite":
            hits.append(hwnd)
        return True

    user32.EnumWindows(EnumProc(cb), 0)
    return hits[0] if hits else None


def read_config():
    if not CONFIG.exists():
        return None
    try:
        return json.loads(CONFIG.read_text(encoding="utf-8"))
    except Exception as e:
        return {"_error": str(e)}


def main():
    hwnd = find_main_window()
    if not hwnd:
        print("VLite 未运行")
        return 1

    before = read_config()
    if not before or "_error" in (before or {}):
        print(f"x 读不到配置或解析失败: {CONFIG}")
        return 1
    a = tuple(before.get("window_pos") or (None, None))
    print(f"关闭前 (自动保存路径) ({a[0]}, {a[1]})")

    user32.PostMessageW(hwnd, WM_CLOSE, 0, 0)
    time.sleep(2.5)

    after = read_config()
    if not after or "_error" in (after or {}):
        print("x 关闭后读不到配置")
        return 1
    b = tuple(after.get("window_pos") or (None, None))
    print(f"关闭后 (关窗路径保存) ({b[0]}, {b[1]})")

    ok = True
    if a[0] is None or a[1] is None or b[0] is None or b[1] is None:
        print("  x 缺少 window_pos")
        ok = False
    elif abs(a[0] - b[0]) > 0.5 or abs(a[1] - b[1]) > 0.5:
        print(f"  x 两条路径写出不同坐标，重启会漂移 {a} -> {b}")
        ok = False
    else:
        print("  ok 两条路径一致，重启不会漂移")

    stale = [k for k in STALE_KEYS if k in after]
    if stale:
        print(f"  x 仍有已废弃的尺寸/状态字段: {', '.join(stale)}")
        ok = False

    return 0 if ok else 1


if __name__ == "__main__":
    raise SystemExit(main())
