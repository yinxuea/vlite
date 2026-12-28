"""生成性能基准测试图，供 internal/tools/viewer/ui 与 domain 的 Benchmark* 使用。

输出（放在仓库根 .perfimg/，已 gitignore，不进版本库）：
  huge.png        12000x8000 彩色渐变，超大像素尺寸
  huge_photo.jpg  9600x6400 高熵 JPEG，约 57MB，大文件
  noise_big.png   4000x3000 高熵 PNG，约 37MB
  tiny.png        64x64 小图

跑法：python scripts/gen_perf_images.py
需要 numpy + Pillow。
"""

from pathlib import Path

import numpy as np
from PIL import Image

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / ".perfimg"
OUT.mkdir(exist_ok=True)

rng = np.random.default_rng(42)

# 超大像素：12000x8000 渐变（用 numpy 向量化，避免逐像素 Python 循环）。
w, h = 12000, 8000
y = np.arange(h, dtype=np.uint8) * 255 // h
x = np.arange(w, dtype=np.uint8) * 255 // w
arr = np.empty((h, w, 3), dtype=np.uint8)
arr[:, :, 0] = x[None, :]
arr[:, :, 1] = y[:, None]
arr[:, :, 2] = (x[None, :] + y[:, None])
Image.fromarray(arr).save(OUT / "huge.png", compress_level=1)
print("huge.png", (w, h))

# 大文件：9600x6400 高熵 JPEG（约 57MB）。
a = rng.integers(0, 256, (6400, 9600, 3), dtype=np.uint8)
Image.fromarray(a).save(OUT / "huge_photo.jpg", quality=92)
print("huge_photo.jpg", (9600, 6400))

# 大文件：4000x3000 高熵 PNG（约 37MB）。
a = rng.integers(0, 256, (3000, 4000, 3), dtype=np.uint8)
Image.fromarray(a).save(OUT / "noise_big.png", compress_level=1)
print("noise_big.png", (4000, 3000))

# 小图。
Image.fromarray(rng.integers(0, 256, (64, 64, 3), dtype=np.uint8)).save(OUT / "tiny.png")
print("tiny.png")
