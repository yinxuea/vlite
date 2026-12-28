"""VLite UI probe: screenshot the viewer window and inject real mouse clicks.

Why ctypes instead of PowerShell + Add-Type: the sandbox blocks Add-Type, and this
is also the only way to drive a real click path (window hit-test -> GPUI listener)
that a unit test cannot reach.

Usage:
    python tools/probe_ui.py rect
    python tools/probe_ui.py shot out.bmp [--client]
    python tools/probe_ui.py click <x> <y> [right]
    python tools/probe_ui.py clip
"""

import ctypes
import os
import struct
import sys
from ctypes import wintypes

user32 = ctypes.WinDLL("user32", use_last_error=True)
gdi32 = ctypes.WinDLL("gdi32", use_last_error=True)
kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)

SRCCOPY = 0x00CC0020
PW_RENDERFULLCONTENT = 0x00000002
MOUSEEVENTF_LEFTDOWN = 0x0002
MOUSEEVENTF_LEFTUP = 0x0004
MOUSEEVENTF_RIGHTDOWN = 0x0008
MOUSEEVENTF_RIGHTUP = 0x0010
CF_UNICODETEXT = 13
GMEM_MOVEABLE = 0x0002


class RECT(ctypes.Structure):
    _fields_ = [("left", ctypes.c_long), ("top", ctypes.c_long),
                ("right", ctypes.c_long), ("bottom", ctypes.c_long)]


class BITMAPINFOHEADER(ctypes.Structure):
    _fields_ = [
        ("biSize", wintypes.DWORD), ("biWidth", ctypes.c_long),
        ("biHeight", ctypes.c_long), ("biPlanes", wintypes.WORD),
        ("biBitCount", wintypes.WORD), ("biCompression", wintypes.DWORD),
        ("biSizeImage", wintypes.DWORD), ("biXPelsPerMeter", ctypes.c_long),
        ("biYPelsPerMeter", ctypes.c_long), ("biClrUsed", wintypes.DWORD),
        ("biClrImportant", wintypes.DWORD),
    ]


class BITMAPINFO(ctypes.Structure):
    _fields_ = [("bmiHeader", BITMAPINFOHEADER), ("bmiColors", wintypes.DWORD * 3)]


WNDENUMPROC = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)


def find_window(title: str = "") -> int:
    """Top-level visible window; with `title`, only an exact title match counts."""
    found = []

    def callback(hwnd, _):
        if not user32.IsWindowVisible(hwnd):
            return True
        length = user32.GetWindowTextLengthW(hwnd)
        if length == 0:
            return True
        buf = ctypes.create_unicode_buffer(length + 1)
        user32.GetWindowTextW(hwnd, buf, length + 1)
        text = buf.value
        if title:
            if text == title:
                found.append((hwnd, text))
            return True
        if "vlite" in text.lower() or ".png" in text.lower() or ".jpg" in text.lower():
            found.append((hwnd, text))
        return True

    user32.EnumWindows(WNDENUMPROC(callback), 0)
    if not found:
        return 0
    # Prefer the tallest window: the viewer, not a leftover message box.
    def area(item):
        r = RECT()
        user32.GetWindowRect(item[0], ctypes.byref(r))
        return (r.right - r.left) * (r.bottom - r.top)

    found.sort(key=area, reverse=True)
    return found[0][0]


def rect(hwnd: int, client: bool = False) -> RECT:
    r = RECT()
    if client:
        user32.GetClientRect(hwnd, ctypes.byref(r))
        pt = wintypes.POINT(0, 0)
        user32.ClientToScreen(hwnd, ctypes.byref(pt))
        return RECT(pt.x, pt.y, pt.x + r.right, pt.y + r.bottom)
    user32.GetWindowRect(hwnd, ctypes.byref(r))
    return r


def shot(hwnd: int, path: str, client: bool = False) -> None:
    r = rect(hwnd, client)
    w, h = r.right - r.left, r.bottom - r.top
    screen_dc = user32.GetDC(0)
    mem_dc = gdi32.CreateCompatibleDC(screen_dc)
    bitmap = gdi32.CreateCompatibleBitmap(screen_dc, w, h)
    gdi32.SelectObject(mem_dc, bitmap)

    ok = user32.PrintWindow(hwnd, mem_dc, PW_RENDERFULLCONTENT)
    if not ok:
        gdi32.BitBlt(mem_dc, 0, 0, w, h, screen_dc, r.left, r.top, SRCCOPY)

    info = BITMAPINFO()
    info.bmiHeader.biSize = ctypes.sizeof(BITMAPINFOHEADER)
    info.bmiHeader.biWidth = w
    info.bmiHeader.biHeight = -h  # negative: top-down rows
    info.bmiHeader.biPlanes = 1
    info.bmiHeader.biBitCount = 32
    info.bmiHeader.biCompression = 0

    buf = ctypes.create_string_buffer(w * h * 4)
    gdi32.GetDIBits(mem_dc, bitmap, 0, h, buf, ctypes.byref(info), 0)

    row = w * 4
    pixels = bytearray()
    for y in range(h):
        line = buf.raw[y * row:(y + 1) * row]
        pixels.append(0)  # BMP filter byte? no: BMP rows carry no filter, keep as is
        pixels.extend(line)
    # Remove the placeholder byte we just added per row (BMP has no filter byte).
    clean = bytearray()
    for y in range(h):
        clean.extend(buf.raw[y * row:(y + 1) * row])

    header = struct.pack("<2sIHHI", b"BM", 14 + 40 + len(clean), 0, 0, 14 + 40)
    dib = struct.pack("<IiiHHIIiiII", 40, w, -h, 1, 32, 0, len(clean), 0, 0, 0, 0)
    with open(path, "wb") as handle:
        handle.write(header + dib + clean)

    gdi32.DeleteObject(bitmap)
    gdi32.DeleteDC(mem_dc)
    user32.ReleaseDC(0, screen_dc)
    print(f"{path} {w}x{h}")


def click(hwnd: int, x: int, y: int, right: bool) -> None:
    user32.SetForegroundWindow(hwnd)
    user32.SetCursorPos(x, y)
    down = MOUSEEVENTF_RIGHTDOWN if right else MOUSEEVENTF_LEFTDOWN
    up = MOUSEEVENTF_RIGHTUP if right else MOUSEEVENTF_LEFTUP
    user32.mouse_event(down, 0, 0, 0, 0)
    user32.mouse_event(up, 0, 0, 0, 0)
    print(f"clicked {x},{y} {'right' if right else 'left'}")


def clip() -> None:
    # HGLOBAL is pointer sized: without an explicit restype ctypes truncates the
    # handle to int and GlobalLock then dereferences garbage.
    user32.GetClipboardData.restype = wintypes.HANDLE
    kernel32.GlobalLock.argtypes = [wintypes.HGLOBAL]
    kernel32.GlobalLock.restype = ctypes.c_void_p
    kernel32.GlobalUnlock.argtypes = [wintypes.HGLOBAL]
    user32.EnumClipboardFormats.argtypes = [wintypes.UINT]
    user32.RegisterClipboardFormatW.restype = wintypes.UINT

    user32.OpenClipboard(0)
    formats = []
    fmt = user32.EnumClipboardFormats(0)
    while fmt:
        name_buf = ctypes.create_unicode_buffer(256)
        if user32.GetClipboardFormatNameW(fmt, name_buf, 256):
            formats.append(name_buf.value)
        else:
            formats.append(f"standard#{fmt}")
        fmt = user32.EnumClipboardFormats(fmt)
    print("formats: " + ", ".join(formats))

    handle = user32.GetClipboardData(CF_UNICODETEXT)
    if not handle:
        print("<clipboard has no text>")
    else:
        text = ctypes.wstring_at(kernel32.GlobalLock(handle))
        kernel32.GlobalUnlock(handle)
        print(f"<{text}>")
    user32.CloseClipboard()


def shot_screen(path: str) -> None:
    """Grab the whole virtual desktop (catches dialogs spawned by child processes)."""
    x = user32.GetSystemMetrics(76)  # SM_XVIRTUALSCREEN
    y = user32.GetSystemMetrics(77)
    w = user32.GetSystemMetrics(78)
    h = user32.GetSystemMetrics(79)
    screen_dc = user32.GetDC(0)
    mem_dc = gdi32.CreateCompatibleDC(screen_dc)
    bitmap = gdi32.CreateCompatibleBitmap(screen_dc, w, h)
    gdi32.SelectObject(mem_dc, bitmap)
    gdi32.BitBlt(mem_dc, 0, 0, w, h, screen_dc, x, y, SRCCOPY)

    info = BITMAPINFO()
    info.bmiHeader.biSize = ctypes.sizeof(BITMAPINFOHEADER)
    info.bmiHeader.biWidth = w
    info.bmiHeader.biHeight = -h
    info.bmiHeader.biPlanes = 1
    info.bmiHeader.biBitCount = 32
    info.bmiHeader.biCompression = 0
    buf = ctypes.create_string_buffer(w * h * 4)
    gdi32.GetDIBits(mem_dc, bitmap, 0, h, buf, ctypes.byref(info), 0)
    _write_bmp(path, w, h, buf.raw)

    gdi32.DeleteObject(bitmap)
    gdi32.DeleteDC(mem_dc)
    user32.ReleaseDC(0, screen_dc)
    print(f"{path} {w}x{h}")


def _write_bmp(path: str, w: int, h: int, pixels: bytes) -> None:
    header = struct.pack("<2sIHHI", b"BM", 14 + 40 + len(pixels), 0, 0, 14 + 40)
    dib = struct.pack("<IiiHHIIiiII", 40, w, -h, 1, 32, 0, len(pixels), 0, 0, 0, 0)
    with open(path, "wb") as handle:
        handle.write(header + dib + pixels)


def list_windows() -> None:
    psapi = ctypes.WinDLL("psapi")
    kernel32.OpenProcess.restype = wintypes.HANDLE

    def process_name(pid: int) -> str:
        handle = kernel32.OpenProcess(0x1000, False, pid)
        if not handle:
            return "?"
        buf = ctypes.create_unicode_buffer(260)
        size = wintypes.DWORD(260)
        ok = kernel32.QueryFullProcessImageNameW(
            handle, 0, buf, ctypes.byref(size)
        )
        kernel32.CloseHandle(handle)
        return os.path.basename(buf.value) if ok else "?"

    def callback(hwnd, _):
        if not user32.IsWindowVisible(hwnd):
            return True
        length = user32.GetWindowTextLengthW(hwnd)
        if length == 0:
            return True
        buf = ctypes.create_unicode_buffer(length + 1)
        user32.GetWindowTextW(hwnd, buf, length + 1)
        cls = ctypes.create_unicode_buffer(256)
        user32.GetClassNameW(hwnd, cls, 256)
        pid = wintypes.DWORD()
        user32.GetWindowThreadProcessId(hwnd, ctypes.byref(pid))
        r = RECT()
        user32.GetWindowRect(hwnd, ctypes.byref(r))
        print(
            f"{hwnd} ({r.left},{r.top})-({r.right},{r.bottom}) "
            f"class={cls.value!r} exe={process_name(pid.value)!r} title={buf.value!r}"
        )
        return True

    user32.EnumWindows(WNDENUMPROC(callback), 0)


def arg_value(flag: str) -> str:
    """Value of `--flag value`, or empty string."""
    if flag in sys.argv:
        index = sys.argv.index(flag)
        if index + 1 < len(sys.argv):
            return sys.argv[index + 1]
    return ""


def find_child(hwnd: int, class_name: str) -> int:
    """First descendant with the given window class ('Edit', 'Button', ...)."""
    found = []

    def callback(child, _):
        cls = ctypes.create_unicode_buffer(128)
        user32.GetClassNameW(child, cls, 128)
        if cls.value == class_name:
            found.append(child)
            return False
        return True

    user32.EnumChildWindows(hwnd, WNDENUMPROC(callback), 0)
    return found[0] if found else 0


def set_text(hwnd: int, text: str) -> None:
    edit = find_child(hwnd, "Edit")
    if not edit:
        print("no edit control")
        return
    user32.SendMessageW(edit, 0x000C, 0, ctypes.c_wchar_p(text))  # WM_SETTEXT
    print(f"set text to {text!r}")


def press_enter() -> None:
    user32.keybd_event(0x0D, 0, 0, 0)
    user32.keybd_event(0x0D, 0, 2, 0)
    print("pressed enter")


def click_button(hwnd: int, caption: str) -> None:
    """Click a child button by its caption text."""
    target = []

    def callback(child, _):
        cls = ctypes.create_unicode_buffer(128)
        user32.GetClassNameW(child, cls, 128)
        if cls.value != "Button":
            return True
        length = user32.GetWindowTextLengthW(child)
        buf = ctypes.create_unicode_buffer(length + 1)
        user32.GetWindowTextW(child, buf, length + 1)
        if caption in buf.value:
            target.append(child)
            return False
        return True

    user32.EnumChildWindows(hwnd, WNDENUMPROC(callback), 0)
    if not target:
        print(f"no button containing {caption!r}")
        return
    user32.SendMessageW(target[0], 0x00F5, 0, 0)  # BM_CLICK
    print(f"clicked button {caption!r}")


def main() -> None:
    user32.SetProcessDPIAware()
    if len(sys.argv) < 2:
        print("usage: rect | shot <path> [--client] | screen <path> | click <x> <y> [right] | clip | windows")
        return
    cmd = sys.argv[1]
    if cmd == "screen":
        shot_screen(sys.argv[2])
        return
    if cmd == "windows":
        list_windows()
        return
    hwnd = find_window(arg_value("--title"))
    if not hwnd:
        print("no vlite window found")
        return
    if cmd == "rect":
        r = rect(hwnd, "--client" in sys.argv)
        print(f"hwnd={hwnd} rect=({r.left},{r.top})-({r.right},{r.bottom})")
    elif cmd == "shot":
        shot(hwnd, sys.argv[2], "--client" in sys.argv)
    elif cmd == "click":
        click(hwnd, int(sys.argv[2]), int(sys.argv[3]), "right" in sys.argv[4:])
    elif cmd == "clip":
        clip()
    elif cmd == "settext":
        set_text(hwnd, sys.argv[2])
    elif cmd == "enter":
        press_enter()
    elif cmd == "button":
        click_button(hwnd, sys.argv[2])


if __name__ == "__main__":
    main()
