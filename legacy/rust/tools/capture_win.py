import ctypes, ctypes.wintypes as wt, struct, sys

user32 = ctypes.windll.user32
gdi32 = ctypes.windll.gdi32
user32.SetProcessDPIAware()

target_pid = int(sys.argv[1]) if len(sys.argv) > 1 else 0
out_path = sys.argv[2] if len(sys.argv) > 2 else r"E:\git\vlite\shot_win.png"

EnumWindowsProc = ctypes.WINFUNCTYPE(ctypes.c_bool, wt.HWND, wt.LPARAM)

def enum_proc(hwnd, lparam):
    pid = wt.DWORD()
    user32.GetWindowThreadProcessId(hwnd, ctypes.byref(pid))
    if target_pid and pid.value != target_pid:
        return True
    if not user32.IsWindowVisible(hwnd):
        return True
    n = user32.GetWindowTextLengthW(hwnd)
    buf = ctypes.create_unicode_buffer(n + 1)
    user32.GetWindowTextW(hwnd, buf, n + 1)
    rect = wt.RECT()
    user32.GetWindowRect(hwnd, ctypes.byref(rect))
    w, h = rect.right - rect.left, rect.bottom - rect.top
    print(f"hwnd={hwnd} pid={pid.value} title={buf.value!r} size={w}x{h} at ({rect.left},{rect.top})")
    return True

user32.EnumWindows(EnumWindowsProc(enum_proc), 0)

# ---- capture chosen window ----
captured = False

def capture_proc(hwnd, lparam):
    global captured
    pid = wt.DWORD()
    user32.GetWindowThreadProcessId(hwnd, ctypes.byref(pid))
    if target_pid and pid.value != target_pid:
        return True
    if not user32.IsWindowVisible(hwnd):
        return True
    n = user32.GetWindowTextLengthW(hwnd)
    buf = ctypes.create_unicode_buffer(n + 1)
    user32.GetWindowTextW(hwnd, buf, n + 1)
    if not buf.value.strip():
        return True
    rect = wt.RECT()
    user32.GetWindowRect(hwnd, ctypes.byref(rect))
    w, h = rect.right - rect.left, rect.bottom - rect.top
    if w < 100 or h < 100:
        return True

    hdc = user32.GetWindowDC(hwnd)
    mdc = gdi32.CreateCompatibleDC(hdc)
    bmp = gdi32.CreateCompatibleBitmap(hdc, w, h)
    gdi32.SelectObject(mdc, bmp)

    # 0x2 = PW_RENDERFULLCONTENT (works for DirectComposition / GPU surfaces)
    ok = user32.PrintWindow(hwnd, mdc, 2)
    if not ok:
        user32.PrintWindow(hwnd, mdc, 0)

    class BITMAPINFOHEADER(ctypes.Structure):
        _fields_ = [("biSize", wt.DWORD), ("biWidth", wt.LONG), ("biHeight", wt.LONG),
                    ("biPlanes", wt.WORD), ("biBitCount", wt.WORD), ("biCompression", wt.DWORD),
                    ("biSizeImage", wt.DWORD), ("biXPelsPerMeter", wt.LONG), ("biYPelsPerMeter", wt.LONG),
                    ("biClrUsed", wt.DWORD), ("biClrImportant", wt.DWORD)]

    bi = BITMAPINFOHEADER()
    bi.biSize = ctypes.sizeof(BITMAPINFOHEADER)
    bi.biWidth = w
    bi.biHeight = -h
    bi.biPlanes = 1
    bi.biBitCount = 32
    bi.biCompression = 0

    buf2 = ctypes.create_string_buffer(w * h * 4)
    got = gdi32.GetDIBits(mdc, bmp, 0, h, buf2, ctypes.byref(bi), 0)

    if got and got == h:
        with open(out_path, "wb") as f:
            f.write(b"\x89PNG\r\n\x1a\n")
            # build PNG chunks
            def chunk(typ, data):
                crc = zlib.crc32(typ + data) & 0xFFFFFFFF
                return (len(data).to_bytes(4, "big") + typ + data + crc.to_bytes(4, "big"))
            import zlib
            raw = b""
            for y in range(h):
                raw += b"\x00" + bytes(buf2[y * w * 4:(y + 1) * w * 4])
            idat = zlib.compress(raw, 6)
            ihdr = struct.pack(">IIBBBBB", w, h, 8, 6, 0, 0, 0)
            f.write(chunk(b"IHDR", ihdr))
            f.write(chunk(b"IDAT", idat))
            f.write(chunk(b"IEND", b""))
        print(f"CAPTURED {out_path} ({w}x{h}) title={buf.value!r}")
        captured = True
        return False
    gdi32.DeleteObject(bmp)
    gdi32.DeleteDC(mdc)
    user32.ReleaseDC(hwnd, hdc)
    return True

import zlib
def zlib_crc32(data):
    return zlib.crc32(data)

user32.EnumWindows(EnumWindowsProc(capture_proc), 0)
if not captured:
    print("NOT CAPTURED")
