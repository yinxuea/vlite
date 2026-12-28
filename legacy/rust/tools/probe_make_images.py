"""生成探针用的测试图片（纯标准库写 PNG）。

为什么不用 Pillow：仓库只保证有 Python 本体，没有第三方库。
手写 PNG 只有 IHDR/IDAT/IEND 三个块，够用且无依赖。
"""

import os
import struct
import sys
import tempfile
import zlib


def png_bytes(width: int, height: int, seed: int) -> bytes:
    rows = bytearray()
    for y in range(height):
        rows.append(0)  # 每行一个 filter 字节：0 = None
        for x in range(width):
            rows.append((x * 200 // width + seed * 40) % 256)
            rows.append((y * 255 // height) % 256)
            rows.append((seed * 70 + 80) % 256)

    def chunk(tag: bytes, data: bytes) -> bytes:
        return (
            struct.pack(">I", len(data))
            + tag
            + data
            + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)
        )

    ihdr = struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)
    return (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", ihdr)
        + chunk(b"IDAT", zlib.compress(bytes(rows), 6))
        + chunk(b"IEND", b"")
    )


def main() -> None:
    out = sys.argv[1] if len(sys.argv) > 1 else os.path.join(tempfile.gettempdir(), "vlite-probe")
    os.makedirs(out, exist_ok=True)
    for i in range(1, 4):
        path = os.path.join(out, f"probe{i}.png")
        with open(path, "wb") as handle:
            handle.write(png_bytes(1200, 800, i))
        print(f"{path} ({os.path.getsize(path)} bytes)")


if __name__ == "__main__":
    main()
