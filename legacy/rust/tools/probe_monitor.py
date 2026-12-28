"""打印所有显示器的物理 / 逻辑矩形、工作区与缩放比例，外加光标位置。

多显示器 + 混合缩放下的窗口摆放问题，靠"开一下看看"是查不出来的：
`GetMonitorInfoW` 给的是**物理像素**，GPUI 的 `Bounds` 是**逻辑像素**，
两者差一个缩放比例。窗口开错屏时，先跑这个看清楚每块屏到底占哪一段坐标。

用法:
    python tools/probe_monitor.py
"""

import ctypes
import ctypes.wintypes as wt

user32 = ctypes.windll.user32
shcore = ctypes.windll.shcore

# PER_MONITOR_AWARE_V2：不先声明感知级别，系统会把坐标虚拟化成主屏口径，
# 读出来的矩形全是错的。老系统没有这个 API，失败就算了。
try:
    user32.SetProcessDpiAwarenessContext(ctypes.c_void_p(-4))
except Exception:  # noqa: BLE001 - 探测脚本，降级即可
    pass

MDT_EFFECTIVE_DPI = 0
MONITOR_DEFAULTTONEAREST = 2


class MONITORINFO(ctypes.Structure):
    _fields_ = [
        ("cbSize", wt.DWORD),
        ("rcMonitor", wt.RECT),
        ("rcWork", wt.RECT),
        ("dwFlags", wt.DWORD),
    ]


class POINT(ctypes.Structure):
    _fields_ = [("x", wt.LONG), ("y", wt.LONG)]


MONITORENUMPROC = ctypes.WINFUNCTYPE(
    ctypes.c_int, ctypes.c_void_p, ctypes.c_void_p, ctypes.POINTER(wt.RECT), wt.LPARAM
)


def monitors():
    found = []

    def cb(handle, _hdc, _rect, _data):
        info = MONITORINFO()
        info.cbSize = ctypes.sizeof(MONITORINFO)
        if not user32.GetMonitorInfoW(handle, ctypes.byref(info)):
            return 1
        dpi_x, dpi_y = wt.UINT(), wt.UINT()
        ok = shcore.GetDpiForMonitor(handle, MDT_EFFECTIVE_DPI, ctypes.byref(dpi_x), ctypes.byref(dpi_y))
        scale = (dpi_x.value / 96.0) if ok == 0 and dpi_x.value else 1.0
        found.append((info.rcMonitor, info.rcWork, scale))
        return 1

    user32.EnumDisplayMonitors(None, None, MONITORENUMPROC(cb), 0)
    return found


def rect(r):
    return (r.left, r.top, r.right - r.left, r.bottom - r.top)


def logical(r, scale):
    return tuple(round(v / scale, 1) for v in rect(r))


def main():
    cursor = POINT()
    user32.GetCursorPos(ctypes.byref(cursor))

    print(f"光标（物理）: ({cursor.x}, {cursor.y})")
    for i, (mon, work, scale) in enumerate(monitors()):
        print(f"\n显示器 {i}: 缩放 {scale:g}x")
        print(f"  物理 屏幕 {rect(mon)}")
        print(f"  物理 工作区 {rect(work)}")
        print(f"  逻辑 屏幕 {logical(mon, scale)}")
        print(f"  逻辑 工作区 {logical(work, scale)}")

    handle = user32.MonitorFromPoint(cursor, MONITOR_DEFAULTTONEAREST)
    info = MONITORINFO()
    info.cbSize = ctypes.sizeof(MONITORINFO)
    if handle and user32.GetMonitorInfoW(handle, ctypes.byref(info)):
        print(f"\n光标所在显示器（物理）: {rect(info.rcMonitor)}")


if __name__ == "__main__":
    main()
