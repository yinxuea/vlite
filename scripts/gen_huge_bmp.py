"""生成超大 BMP 图片，用于查看器极限压力测试（解码耗时 / 内存占用）。

BMP 未压缩、文件头简单，可精确控制大小；用分块流式写入，峰值内存只有几十 MB。

用法：
    python scripts/gen_huge_bmp.py 500M 1G
    python scripts/gen_huge_bmp.py 500M          # 只生成一个
    python scripts/gen_huge_bmp.py 1G --seed 42  # 指定随机种子

输出在 .perfimg/ 下（已 gitignore）。
"""

import os
import re
import struct
import sys
from pathlib import Path

import numpy as np

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / ".perfimg"
OUT.mkdir(exist_ok=True)

# 大小参数只接受纯数字 + 可选单位，杜绝 ../ 等路径字符混进文件名。
SIZE_RE = re.compile(r"\d+(?:\.\d+)?[KMGB]?\Z", re.IGNORECASE)
# 输出文件名只允许安全字符。
NAME_RE = re.compile(r"[A-Za-z0-9_.-]+\Z")

WIDTH = 16384  # 宽 16384，行字节 16384*3=49152（4 字节对齐）
ROW_BYTES = WIDTH * 3
HEADER = 54  # BITMAPFILEHEADER(14) + BITMAPINFOHEADER(40)
CHUNK_ROWS = 512  # 每块 512 行 ≈ 24MB，流式写


def parse_size(spec: str) -> int:
    s = spec.strip()
    if not SIZE_RE.fullmatch(s):
        raise ValueError(f"非法的大小参数: {spec!r}（只接受如 500M / 1G / 1048576）")
    s = s.upper()
    mult = {"B": 1, "K": 1024, "M": 1024**2, "G": 1024**3}
    for suffix in ("G", "M", "K", "B"):
        if s.endswith(suffix):
            return int(float(s[:-1]) * mult[suffix])
    return int(s)


def gen_bmp(filename: str, target: int, seed: int) -> tuple[int, int, int]:
    # 净化：只取 basename 并严格校验；拼接固定目录 OUT，路径不含任何外部目录成分。
    safe_name = os.path.basename(filename)
    if not NAME_RE.fullmatch(safe_name) or safe_name in (".", ".."):
        raise ValueError(f"非法的输出文件名: {filename!r}")
    out_path = OUT / safe_name

    height = (target - HEADER) // ROW_BYTES
    total = HEADER + height * ROW_BYTES
    rng = np.random.default_rng(seed)

    with out_path.open("wb") as f:
        # BITMAPFILEHEADER: 'BM', 文件大小, 保留, 保留, 像素数据偏移
        f.write(struct.pack("<2sIHHI", b"BM", total, 0, 0, HEADER))
        # BITMAPINFOHEADER: 结构大小, 宽, 高, 平面数, 24bpp, 压缩=0,
        #   图像大小, x/y 分辨率, 调色板数, 重要颜色数
        f.write(
            struct.pack(
                "<IiiHHIIiiII",
                40, WIDTH, height, 1, 24, 0, height * ROW_BYTES, 0, 0, 0, 0,
            )
        )
        left = height
        while left > 0:
            rows = min(CHUNK_ROWS, left)
            buf = rng.integers(0, 256, (rows, ROW_BYTES), dtype=np.uint8)
            f.write(buf.tobytes())
            left -= rows

    return total, WIDTH, height


def main() -> None:
    args = [a for a in sys.argv[1:] if not a.startswith("--")]
    seed = 42
    if "--seed" in sys.argv:
        i = sys.argv.index("--seed")
        if i + 1 < len(sys.argv):
            seed = int(sys.argv[i + 1])
    if not args:
        print(__doc__)
        return
    for spec in args:
        target = parse_size(spec)  # 先严格校验，非法值（含 ../）在此被拒
        filename = f"huge_{spec.upper()}.bmp"
        print(f"生成 {OUT / filename} 目标 {target} 字节 ...", flush=True)
        total, w, h = gen_bmp(filename, target, seed)
        print(
            f"  完成: {w}x{h}, {total} 字节 "
            f"({total / 1024**2:.1f} MiB)",
            flush=True,
        )


if __name__ == "__main__":
    main()
