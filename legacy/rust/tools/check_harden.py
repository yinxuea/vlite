"""检查发布产物的二进制加固项，把"最高标准"从口号变成可复验的数字。

用法：
    python tools/check_harden.py target/release/vlite.exe

为什么要有这个脚本：`Cargo.toml` 里的 profile 决定优化，`.cargo/config.toml` 里的
rustflags 决定加固，但两者都只写"应该怎样"。真正发出去的 exe 到底带不带 ASLR、
DEP、CFG，只有读 PE 头才知道——配置写对了却被链接器悄悄忽略，是常见的一类假绿。

退出码：全绿 0，有缺项 1。
"""

from __future__ import annotations

import struct
import sys
from pathlib import Path

# 与 audit.py 同理：Windows runner 的 stdout 默认 cp1252，下面的中文说明
# 会直接抛 UnicodeEncodeError。脚本自己保证输出编码，不依赖调用方环境变量。
for _stream in (sys.stdout, sys.stderr):
    if hasattr(_stream, "reconfigure"):
        _stream.reconfigure(encoding="utf-8")

# DllCharacteristics 里与加固相关的位（winnt.h IMAGE_DLLCHARACTERISTICS_*）
DLL_FLAGS = [
    (0x0020, "HIGH_ENTROPY_VA", "64 位 ASLR 用 64K 粒度随机化，削弱堆喷射"),
    (0x0040, "DYNAMIC_BASE", "ASLR：镜像每次加载基址随机"),
    (0x0100, "NX_COMPAT", "DEP：数据页不可执行"),
    (0x4000, "GUARD_CF", "CFG：间接调用受入口表校验"),
]

# Load Config 里 GuardFlags 的位（winnt.h IMAGE_GUARD_*）
GUARD_FLAGS = [
    (0x00000100, "CF_INSTRUMENTED", "本镜像编译时带 CFG 检查"),
    (0x00000400, "CF_FUNCTION_TABLE_PRESENT", "入口表已写入产物"),
    (0x00000200, "CFW_INSTRUMENTED", "写检查也受 CFG 保护"),
]

# 调试目录里的 EX_DLLCHARACTERISTICS（/CETCOMPAT 写在这里）
DEBUG_TYPE_EX_DLLCHARACTERISTICS = 20
EX_CET_COMPAT = 0x1


def u16(b: bytes, o: int) -> int:
    return struct.unpack_from("<H", b, o)[0]


def u32(b: bytes, o: int) -> int:
    return struct.unpack_from("<I", b, o)[0]


def u64(b: bytes, o: int) -> int:
    return struct.unpack_from("<Q", b, o)[0]


def parse(data: bytes) -> dict:
    pe = u32(data, 0x3C)
    if data[pe : pe + 4] != b"PE\0\0":
        raise SystemExit("不是 PE 文件")

    coff = pe + 4
    sections = u16(data, coff + 2)
    opt_size = u16(data, coff + 16)
    opt = coff + 20
    magic = u16(data, opt)
    if magic == 0x20B:
        bits = 64
        dirs_at = opt + 112
    elif magic == 0x10B:
        bits = 32
        dirs_at = opt + 96
    else:
        raise SystemExit(f"未知的 Optional Header Magic: {magic:#x}")

    # DllCharacteristics 在 PE32 / PE32+ 里都落在 Optional Header 偏移 70
    dll_char = u16(data, opt + 70)

    # 节表 → RVA 到文件偏移的换算表
    sec_at = opt + opt_size
    table = []
    for i in range(sections):
        base = sec_at + i * 40
        vsize = u32(data, base + 8)
        vaddr = u32(data, base + 12)
        raw_size = u32(data, base + 16)
        raw_ptr = u32(data, base + 20)
        table.append((vaddr, max(vsize, raw_size), raw_ptr))

    def to_offset(rva: int) -> int | None:
        for vaddr, size, raw_ptr in table:
            if vaddr <= rva < vaddr + size:
                return raw_ptr + (rva - vaddr)
        return None

    # 数据目录：[0]=导出 [1]=导入 ... [6]=调试 [10]=Load Config
    data_dirs = [(u32(data, dirs_at + i * 8), u32(data, dirs_at + i * 8 + 4)) for i in range(16)]

    guard = None
    lc_rva, lc_size = data_dirs[10]
    if lc_rva and lc_size:
        off = to_offset(lc_rva)
        if off is not None and off + 148 <= len(data):
            # IMAGE_LOAD_CONFIG_DIRECTORY64 里 GuardFlags 固定在偏移 144
            guard = u32(data, off + 144)

    cet = False
    dbg_rva, dbg_size = data_dirs[6]
    if dbg_rva and dbg_size:
        off = to_offset(dbg_rva)
        if off is not None:
            for i in range(dbg_size // 28):
                entry = off + i * 28
                if u32(data, entry + 12) != DEBUG_TYPE_EX_DLLCHARACTERISTICS:
                    continue
                # 这一项的数据就是 4 字节标志，PointerToRawData 指向它——
                # 指针本身不是标志，必须解引用再判位（踩过：直接对指针 AND 永远为假）
                pos = u32(data, entry + 24)
                if 0 < pos and pos + 4 <= len(data):
                    cet = bool(u32(data, pos) & EX_CET_COMPAT)

    return {
        "bits": bits,
        "dll_char": dll_char,
        "guard": guard,
        "cet": cet,
        "sections": len(table),
    }


def main() -> int:
    if len(sys.argv) < 2:
        print(__doc__)
        return 2
    path = Path(sys.argv[1])
    data = path.read_bytes()
    info = parse(data)

    print(f"{path}  ({len(data) / 1048576:.1f} MB, PE{info['bits']})")
    missing = 0
    for bit, name, why in DLL_FLAGS:
        ok = bool(info["dll_char"] & bit)
        print(f"  [{'ok' if ok else '!!'}] {name:<18} {why}")
        missing += not ok

    if info["guard"] is None:
        print("  [!!]                   Load Config 缺失，GuardFlags 无法读取")
        missing += 1
    else:
        for bit, name, why in GUARD_FLAGS:
            # CFW 只对 32 位 / 写指针场景有意义，缺失不计错
            ok = bool(info["guard"] & bit)
            hard = name != "CFW_INSTRUMENTED"
            mark = "ok" if ok else ("--" if not hard else "!!")
            print(f"  [{mark}] {name:<18} {why}")
            if not ok and hard:
                missing += 1

    print(f"  [{'ok' if info['cet'] else '--'}] {'CET_COMPAT':<18} 声明兼容影子栈（/CETCOMPAT）")

    print("---")
    if missing:
        print(f"{missing} 项未满足")
        return 1
    print("加固项全部满足")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
