"""测量 Windows 关联 API（AssocQueryStringW）的单次耗时。

为什么单独测：VLite 启动时要问系统"每个扩展名现在由谁打开"，一共 8 个扩展名。
这个 API  notoriously 慢，如果它是启动耗时的大头，那优化方向就完全不同
（改成异步/缓存），而不是去抠别的地方。

用法: python tools/measure_assoc.py
"""

import ctypes
import statistics
import time
from ctypes import wintypes

shell32 = ctypes.WinDLL("shlwapi", use_last_error=True)
shell32.AssocQueryStringW.argtypes = [
    ctypes.c_void_p,
    ctypes.c_int,
    ctypes.c_wchar_p,
    ctypes.c_void_p,
    ctypes.c_wchar_p,
    ctypes.POINTER(ctypes.c_uint),
]

ASSOCSTR_EXECUTABLE = 2


def query(ext: str) -> tuple[str, float]:
    start = time.perf_counter()
    # 第一轮只问长度
    need = ctypes.c_uint(0)
    shell32.AssocQueryStringW(
        0, ASSOCSTR_EXECUTABLE, ext, None, None, ctypes.byref(need)
    )
    if need.value == 0:
        return "", time.perf_counter() - start
    buf = ctypes.create_unicode_buffer(need.value)
    # 第二轮取内容
    shell32.AssocQueryStringW(
        0, ASSOCSTR_EXECUTABLE, ext, None, buf, ctypes.byref(need)
    )
    return buf.value, time.perf_counter() - start


def main() -> None:
    exts = [".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".tif", ".tiff"]
    times = []
    for ext in exts:
        result, elapsed = query(ext)
        times.append(elapsed)
        print(f"  {ext:<8} {elapsed * 1000:7.2f} ms  -> {result[:60]}")
    print(
        f"\n单个中位数 {statistics.median(times) * 1000:.2f} ms | "
        f"8 个合计 {sum(times) * 1000:.0f} ms"
    )

    # 二次调用（热缓存）对比
    times2 = []
    for ext in exts:
        _, elapsed = query(ext)
        times2.append(elapsed)
    print(
        f"热缓存中位数 {statistics.median(times2) * 1000:.2f} ms | "
        f"8 个合计 {sum(times2) * 1000:.0f} ms"
    )


if __name__ == "__main__":
    main()
