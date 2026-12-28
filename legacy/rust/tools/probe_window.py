"""检查 VLite 窗口的装饰状态。

不截图，只读 Win32 样式与几何信息——用于快速验证"系统标题栏是否已移除"。

用法: python tools/probe_window.py
"""

import ctypes
import ctypes.wintypes as wt

user32 = ctypes.windll.user32
user32.SetProcessDPIAware()

WS_CAPTION = 0x00C00000
WS_THICKFRAME = 0x00040000
WS_SYSMENU = 0x00080000

# 与 src/main.rs::MAIN_WINDOW 保持一致
MAIN_SIZE = (1300, 700)

EnumProc = ctypes.WINFUNCTYPE(ctypes.c_bool, wt.HWND, wt.LPARAM)


def probe(title_prefix="VLite"):
    found = []

    def cb(hwnd, _):
        if not user32.IsWindowVisible(hwnd):
            return True
        n = user32.GetWindowTextLengthW(hwnd)
        if n == 0:
            return True
        buf = ctypes.create_unicode_buffer(n + 1)
        user32.GetWindowTextW(hwnd, buf, n + 1)
        title = buf.value
        if not title.startswith(title_prefix):
            return True

        wr = wt.RECT()
        user32.GetWindowRect(hwnd, ctypes.byref(wr))
        cr = wt.RECT()
        user32.GetClientRect(hwnd, ctypes.byref(cr))
        style = user32.GetWindowLongW(hwnd, -16)

        found.append(
            {
                "hwnd": hwnd,
                "title": title,
                "window": (wr.right - wr.left, wr.bottom - wr.top),
                "client": (cr.right, cr.bottom),
                "has_caption": bool(style & WS_CAPTION),
                "resizable": bool(style & WS_THICKFRAME),
                "sysmenu": bool(style & WS_SYSMENU),
            }
        )
        return True

    user32.EnumWindows(EnumProc(cb), 0)

    if not found:
        print("未找到 VLite 窗口（应用未运行？）")
        return 1

    ok = True
    for w in found:
        dw = w["window"][0] - w["client"][0]
        dh = w["window"][1] - w["client"][1]
        print(f"hwnd={w['hwnd']} title={w['title']!r}")
        print(f"  窗口 {w['window'][0]}x{w['window'][1]}  客户区 {w['client'][0]}x{w['client'][1]}")
        print(f"  装饰占用 宽 {dw}px 高 {dh}px")
        print(f"  WS_CAPTION={w['has_caption']} 可缩放={w['resizable']}")
        # 判定依据是装饰占用高度：只有边框（≤16px）说明客户区从窗口顶端开始，
        # 即系统标题栏未绘制。WS_CAPTION 位包含 WS_BORDER，不能用它判断。
        if dh <= 16:
            print("  ✓ 系统标题栏已移除（客户区自绘）")
        else:
            ok = False
            print(f"  ✗ 顶部被系统标题栏占用约 {dh}px")

        # 主窗口按设计是固定尺寸（main.rs::MAIN_WINDOW）；查看器保持可缩放
        if w["title"] == "VLite":
            cw, ch = w["client"]
            if w["resizable"]:
                ok = False
                print("  ✗ 主窗口可缩放，但设计要求固定尺寸")
            elif (cw, ch) != (MAIN_SIZE[0], MAIN_SIZE[1]):
                ok = False
                print(f"  ✗ 主窗口尺寸 {cw}x{ch}，期望 {MAIN_SIZE[0]}x{MAIN_SIZE[1]}")
            else:
                print(f"  ✓ 固定尺寸 {cw}x{ch}，不可缩放（按设计）")

    return 0 if ok else 1


if __name__ == "__main__":
    raise SystemExit(probe())
