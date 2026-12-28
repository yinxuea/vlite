"""VLite 规范自动检查。

把 docs/DESIGN.md 与 docs/CODE-STYLE.md 里的硬约束变成可执行规则。
提交流程（见 docs/CODE-STYLE.md 第 8 节）要求本脚本与 fmt/clippy 一起全绿。

用法:
    python tools/audit.py            # 检查，失败返回 1
    python tools/audit.py --list     # 只列出规则
    python tools/audit.py --selftest # R11 自测：临时构造违规依赖，不写入项目

豁免: 在违规行上行或本行写 `// audit-allow: 理由`，该行跳过。
理由必须是真的理由，不是 "暂时不管"。
"""

from __future__ import annotations

import os
import re
import sys
import tempfile
import tomllib
from pathlib import Path

# Windows 上 Python 的 stdout 默认是 cp1252，而闸门输出里有 ✓ / ✗（U+2713/2717），
# 在 CI（cp1252 控制台）直接 UnicodeEncodeError——规则一条没查就挂了。
# 脚本自己把输出流改成 UTF-8，本地终端、CI、重定向到文件都一致，
# 不必依赖调用方记得设 PYTHONIOENCODING。
for stream in (sys.stdout, sys.stderr):
    if hasattr(stream, "reconfigure"):
        stream.reconfigure(encoding="utf-8")

ROOT = Path(__file__).resolve().parent.parent
SRC = ROOT / "src"
CRATES = ROOT / "crates"

# ---------------------------------------------------------------- 规则定义

RULES = {
    "R1": "UI 层禁止颜色字面量，一律走 Palette（DESIGN.md 2/7）",
    "R2": "固定宽度的元素禁止用 size_full()，应用 h_full()（CODE-STYLE 4.1）",
    "R3": "间距只能取 7 档：0/1/2/3/4/6/8（DESIGN.md 4）",
    "R4": "字号与字重只能取规范档位：text_xs..text_xl，字重 400/500（DESIGN.md 3）",
    "R5": "每个 render_* 函数最多 1 个 .primary() 按钮（DESIGN.md 6）",
    "R6": "每个 .rs 文件必须以 //! 模块说明开头（CODE-STYLE 6）",
    "R7": "UI 层禁止 unwrap()/expect()（CODE-STYLE 5）",
    "R8": "窗口参数走 vlite_ui::window::options（统一隐藏系统标题栏）",
    "R9": "批次脚本必须是纯 ASCII + CRLF，否则 cmd 解析乱码（DEV.md 6）",
    "R10": "动效时长必须取自 ui::motion 常量，不得就地写 Duration（DESIGN.md 11）",
    "R11": "crate 依赖方向：core/platform/ui/api/tool 不得反向依赖上层（ARCHITECTURE 1）",
    "R12": "工具技能卡必须有五节：身份/触发/能力/技术规范/自检",
    "R13": "单函数不超过 60 行（CODE-STYLE 3）",
    "R14": "vlite-core 模块白名单 config/log/natural，工具领域知识留在工具 crate（AGENTS 4）",
    "R15": "滚动必须走 vlite_ui::scroll::scrollable_y，禁止在 UI 层手写 overflow/scrollbar（AGENTS 6）",
    "R16": "unsafe 只允许在 vlite-platform；其它 crate 根须 forbid/deny(unsafe_code)，allow 必须带 reason（AGENTS 4）",
    "R17": "工具私有字段不得回流 vlite-core，工具状态一律走 Config.tool_data（ARCHITECTURE 1）",
}

# 颜色字面量：rgb(0x..)、gpui::rgb(..)、hsla(..)、#rrggbb
COLOR_PATTERNS = [
    re.compile(r"\brgb\(\s*0x"),
    re.compile(r"\bhsla\("),
    re.compile(r'"#[0-9a-fA-F]{3,8}"'),
]

# GPUI 数值间距助手：p_5 / gap_7 / mt_9 等档外值
OFF_SCALE_SPACING = re.compile(
    r"\.(?:p|px|py|pt|pb|pl|pr|m|mx|my|mt|mb|ml|mr|gap|gap_x|gap_y)_(?:5|7|9|1[0-9]|2[0-9])\b"
)

OFF_SCALE_TYPE = re.compile(
    r"\.text_(?:2xl|3xl|4xl|5xl|6xl)\b"
    r"|FontWeight::(?:SEMIBOLD|BOLD|EXTRABOLD|BLACK|EXTRA_BLACK)"
)

ALLOW_MARK = "audit-allow"


def is_comment(line: str) -> bool:
    s = line.strip()
    return s.startswith("//")


def allowed(lines: list[str], idx: int) -> bool:
    if ALLOW_MARK in lines[idx]:
        return True
    if idx > 0 and ALLOW_MARK in lines[idx - 1]:
        return True
    return False


def rust_files(base: Path) -> list[Path]:
    if not base.exists():
        return []
    return sorted(p for p in base.rglob("*.rs") if "target" not in p.parts)


def ui_files() -> list[Path]:
    """UI 层：根包 `src/` + 工具 crate 的 `src/`。

    工具 crate（`crates/tool-*`）自己画界面，和根包一样要守设计规范。
    只扫 `src/` 会让工具里的界面代码没人管——硬编码色值、档外间距都能溜过去。

    `vlite-core` / `vlite-platform` / `vlite-ui` 不在列表里：它们不渲染界面
    （core 是纯逻辑，platform 是 Win32 适配，ui 只定义 token），R1–R5/R7 对它们无意义。
    """
    files = rust_files(SRC)
    for crate in sorted(CRATES.glob("tool-*")):
        files.extend(rust_files(crate / "src"))
    return files


def all_code_files() -> list[Path]:
    """全部手写代码：根包 `src/` + 所有 crate 的 `src/`。

    R6（模块说明）与 R13（函数长度）是通用 Rust 规范，不限于 UI 层，
    必须覆盖每个 crate——否则新 crate 写多大的函数都拦不住。
    """
    files = rust_files(SRC)
    for crate in sorted(CRATES.iterdir()):
        if crate.is_dir():
            files.extend(rust_files(crate / "src"))
    return files


# ---------------------------------------------------------------- 各项检查


def check_color_literals() -> list[str]:
    out = []
    for path in ui_files():
        lines = path.read_text(encoding="utf-8").splitlines()
        for i, line in enumerate(lines):
            if is_comment(line) or allowed(lines, i):
                continue
            for pat in COLOR_PATTERNS:
                if pat.search(line):
                    out.append(f"{rel(path)}:{i + 1}  颜色字面量 → 改用 Palette token")
                    break
    return out


def check_size_full() -> list[str]:
    out = []
    for path in ui_files():
        lines = path.read_text(encoding="utf-8").splitlines()
        for i, line in enumerate(lines):
            if "size_full()" not in line or is_comment(line) or allowed(lines, i):
                continue
            # 回溯同一条 builder 链，看是否已经设过固定宽度
            for j in range(i - 1, max(-1, i - 16), -1):
                prev = lines[j]
                if re.search(r"\.w\(px\(", prev):
                    out.append(
                        f"{rel(path)}:{i + 1}  size_full() 覆盖了第 {j + 1} 行的 .w(px(..)) → 改 h_full()"
                    )
                    break
                if prev.strip().endswith(";"):
                    break
    return out


def check_spacing() -> list[str]:
    out = []
    for path in ui_files():
        lines = path.read_text(encoding="utf-8").splitlines()
        for i, line in enumerate(lines):
            if is_comment(line) or allowed(lines, i):
                continue
            m = OFF_SCALE_SPACING.search(line)
            if m:
                out.append(f"{rel(path)}:{i + 1}  档外间距 {m.group(0)} → 只能用 0/1/2/3/4/6/8")
    return out


def check_typography() -> list[str]:
    out = []
    for path in ui_files():
        lines = path.read_text(encoding="utf-8").splitlines()
        for i, line in enumerate(lines):
            if is_comment(line) or allowed(lines, i):
                continue
            m = OFF_SCALE_TYPE.search(line)
            if m:
                out.append(f"{rel(path)}:{i + 1}  档外字号/字重 {m.group(0)}")
    return out


def fn_blocks(lines: list[str]) -> list[tuple[str, int, int]]:
    """返回 (函数名, 起始行, 结束行) —— 按大括号配对。"""
    blocks = []
    i = 0
    while i < len(lines):
        m = re.search(r"\bfn\s+(render_\w+)", lines[i])
        if not m:
            i += 1
            continue
        depth = 0
        started = False
        for j in range(i, len(lines)):
            depth += lines[j].count("{") - lines[j].count("}")
            if "{" in lines[j]:
                started = True
            if started and depth <= 0:
                blocks.append((m.group(1), i, j))
                i = j + 1
                break
        else:
            i += 1
    return blocks


def check_primary_buttons() -> list[str]:
    out = []
    for path in ui_files():
        lines = path.read_text(encoding="utf-8").splitlines()
        for name, start, end in fn_blocks(lines):
            body = lines[start : end + 1]
            count = sum(1 for ln in body if ".primary()" in ln and not is_comment(ln))
            if count > 1:
                out.append(
                    f"{rel(path)}:{start + 1}  {name} 有 {count} 个 primary 按钮 → 每屏最多 1 个"
                )
    return out


def check_module_doc() -> list[str]:
    # 旧实现只查根包 src/，crates 里的新文件没有 //! 也测不出来
    out = []
    for path in all_code_files():
        text = path.read_text(encoding="utf-8").lstrip()
        if not text.startswith("//!"):
            out.append(f"{rel(path)}:1  缺少 //! 模块说明")
    return out


def test_module_ranges(lines: list[str]) -> list[tuple[int, int]]:
    """返回 `#[cfg(test)]` 块的 (起始行, 结束行)。

    测试代码允许 unwrap/expect：断言失败就该炸，包成 Result 反而看不清是哪条挂了。
    """
    ranges = []
    i = 0
    while i < len(lines):
        if lines[i].strip().startswith("#[cfg(test)]"):
            depth = 0
            started = False
            for j in range(i, len(lines)):
                depth += lines[j].count("{") - lines[j].count("}")
                if "{" in lines[j]:
                    started = True
                if started and depth <= 0:
                    ranges.append((i, j))
                    i = j + 1
                    break
            else:
                break
        else:
            i += 1
    return ranges


def check_ui_unwrap() -> list[str]:
    out = []
    pat = re.compile(r"\.unwrap\(\)|\.expect\(")
    for path in ui_files():
        lines = path.read_text(encoding="utf-8").splitlines()
        tests = test_module_ranges(lines)
        for i, line in enumerate(lines):
            if is_comment(line) or allowed(lines, i):
                continue
            if any(start <= i <= end for start, end in tests):
                continue
            if pat.search(line):
                out.append(f"{rel(path)}:{i + 1}  unwrap/expect → 返回错误或给默认值")
    return out


def check_client_titlebar() -> list[str]:
    """窗口参数必须从共用入口来：每个开窗点各拼一份，早晚会漏掉标题栏开关。"""
    shared = CRATES / "vlite-ui" / "src" / "window.rs"
    if not shared.exists() or "appears_transparent: true" not in shared.read_text(
        encoding="utf-8"
    ):
        return ["vlite-ui/src/window.rs 缺少 appears_transparent: true → 系统标题栏不会被移除"]

    for path in [*SRC.rglob("*.rs"), *CRATES.rglob("*.rs")]:
        text = path.read_text(encoding="utf-8")
        if "open_window(" in text and "vlite_ui::window::options(" not in text:
            return [
                f"{rel(path)} 直接开窗但没走 vlite_ui::window::options → 窗口参数又分叉了"
            ]

    if not any(
        "titlebar::app_titlebar" in p.read_text(encoding="utf-8") for p in ui_files()
    ):
        return ["未找到 titlebar::app_titlebar 调用 → 自绘标题栏没有挂到窗口上"]
    return []


def check_bat_encoding() -> list[str]:
    """cmd 按系统 OEM 代码页解释 .bat，UTF-8 中文会乱码并可能让命令失效。

    另外 cmd 对裸 LF 换行的容忍度不稳定，统一 CRLF。
    遍历时剪掉 target/.git/.workbuddy：target 下十万级文件，
    不剪枝的话冷缓存首跑要两分钟，闸门就没法"随时可跑"了。
    """
    out = []
    for path in bat_files():
        raw = path.read_bytes()
        if any(byte > 127 for byte in raw):
            out.append(f"{rel(path)}  含非 ASCII 字节 → cmd 会按 OEM 代码页解析成乱码")
        if b"\n" in raw.replace(b"\r\n", b""):
            out.append(f"{rel(path)}  含裸 LF 换行 → 改为 CRLF")
    return out


def bat_files() -> list[Path]:
    pruned = {"target", ".git", ".workbuddy"}
    found = []
    for dirpath, dirnames, filenames in os.walk(ROOT):
        dirnames[:] = [d for d in dirnames if d not in pruned]
        found.extend(Path(dirpath) / name for name in filenames if name.endswith(".bat"))
    return sorted(found)


def check_motion_durations() -> list[str]:
    """动效时长集中在 vlite-ui 的 motion.rs，别处不许就地写 Duration。

    散落写时长会让"整体节奏"失控：这里 150、那里 300，看起来就不像一套系统。
    motion.rs 属于 vlite-ui，不在 ui_files() 的扫描范围里，无需再开豁免。
    """
    out = []
    pattern = re.compile(r"(?:Animation|Transition)::new\s*\(\s*Duration")
    for path in ui_files():
        lines = path.read_text(encoding="utf-8").splitlines()
        for i, line in enumerate(lines):
            if is_comment(line) or allowed(lines, i):
                continue
            if pattern.search(line):
                out.append(
                    f"{rel(path)}:{i + 1}  就地写死了动效时长 → 改用 ui::motion 的 FAST/BASE/SLOW"
                )
    return out


def brace_delta(line: str) -> int:
    """一行的 `{`/`}` 净增量，跳过字符串、字符字面量与行注释。

    R13 按大括号配对算函数长度，`format!("{{}}")` 这种字符串里的括号
    不能算进深度，否则长度会飘。
    """
    delta = 0
    i = 0
    while i < len(line):
        ch = line[i]
        if ch == "/" and line.startswith("//", i):
            break
        if ch == '"':
            i += 1
            while i < len(line) and line[i] != '"':
                i += 2 if line[i] == "\\" else 1
            i += 1
            continue
        if ch == "'" and i + 2 < len(line) and line[i + 2] == "'":
            # 字符字面量 '{'，整段跳过；生命周期 'a 不满足这个形状
            i += 3
            continue
        if ch == "{":
            delta += 1
        elif ch == "}":
            delta -= 1
        i += 1
    return delta


FN_START = re.compile(r"^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(?:const\s+)?fn\s+(\w+)")


def check_function_length() -> list[str]:
    """单函数不超过 60 行（CODE-STYLE 3）。

    测试豁免：用例长一点是为了把场景写完，不代表职责没拆。
    `#[cfg(test)]` 块与 `tests.rs` 整体都算测试。
    """
    out = []
    for path in all_code_files():
        if path.name == "tests.rs":
            continue
        lines = path.read_text(encoding="utf-8").splitlines()
        tests = test_module_ranges(lines)
        i = 0
        while i < len(lines):
            m = FN_START.match(lines[i])
            if not m:
                i += 1
                continue
            depth = 0
            started = False
            end = None
            for j in range(i, len(lines)):
                depth += brace_delta(lines[j])
                if "{" in lines[j]:
                    started = True
                if started and depth <= 0:
                    end = j
                    break
            if end is None:
                i += 1
                continue
            length = end - i + 1
            # 与其它规则一致：允许函数起始行上/本行的 audit-allow 豁免。
            # 纯字段初始化表（如 Viewer::blank）加一个字段就多一行，拆无可拆。
            if (
                length > 60
                and not any(s <= i <= e for s, e in tests)
                and not allowed(lines, i)
            ):
                out.append(
                    f"{rel(path)}:{i + 1}  函数 {m.group(1)} 共 {length} 行 → 拆到 60 行以内"
                )
            i = end + 1
    return out


# ---------------------------------------------------------------- R11 依赖方向

CRATE_KINDS = {
    "vlite-core": "core",
    "vlite-platform": "platform",
    "vlite-ui": "ui",
    "vlite-tool-api": "api",
    # 重构前的根包就是宿主，按 app 看待；阶段 0 现状只会依赖 core。
    "vlite": "app",
    "vlite-app": "app",
}

# 禁止的方向 → 说明。app 可以依赖任何层，同层只有 tool 互相禁止。
FORBIDDEN_DEPS = {
    "core": {
        "platform": "领域层不能依赖平台层",
        "ui": "领域层不能依赖 UI 层",
        "api": "领域层不能依赖契约层",
        "tool": "领域层不能依赖工具",
        "app": "领域层不能依赖宿主",
    },
    "platform": {
        "ui": "平台层不能依赖 UI 层",
        "api": "平台层不能依赖契约层",
        "tool": "平台层不能依赖工具",
        "app": "平台层不能依赖宿主",
    },
    "ui": {
        "platform": "UI 层不能依赖平台层",
        "api": "UI 层不能依赖契约层",
        "tool": "UI 层不能依赖工具",
        "app": "UI 层不能依赖宿主",
    },
    # 契约只允许依赖 gpui-kit（App 签名）与 vlite-core（Config 读写回调）：
    # 引 platform / ui / 工具 / 宿主都会让工具被迫拖入上层实现。
    "api": {
        "platform": "契约层不能依赖平台层",
        "ui": "契约层不能依赖 UI 层",
        "tool": "契约层不能依赖工具",
        "app": "契约层不能依赖宿主",
    },
    "tool": {"tool": "工具之间不能互相依赖，宿主负责路由"},
}


def crate_kind(name: str) -> str | None:
    if name in CRATE_KINDS:
        return CRATE_KINDS[name]
    if name.startswith("tool-"):
        return "tool"
    return None


def parse_cargo_toml(path: Path) -> tuple[dict | None, str | None]:
    try:
        return tomllib.loads(path.read_text(encoding="utf-8")), None
    except (OSError, tomllib.TOMLDecodeError) as e:
        return None, str(e)


def dependency_names(manifest: dict) -> set[str]:
    """收集 dependencies / dev-dependencies / build-dependencies / target.* 下的依赖名。"""
    out: set[str] = set()
    for key, value in manifest.items():
        if key in {"dependencies", "dev-dependencies", "build-dependencies"}:
            if isinstance(value, dict):
                out.update(value.keys())
        elif key == "target" and isinstance(value, dict):
            for cfg in value.values():
                if isinstance(cfg, dict):
                    out.update(dependency_names(cfg))
    return out


def crate_manifests(root: Path) -> list[Path]:
    """工作区成员 + crates/* + 根包（如果存在 [package]）。"""
    found: set[Path] = set()
    workspace = root / "Cargo.toml"
    if workspace.exists():
        data, _ = parse_cargo_toml(workspace)
        if data:
            members = data.get("workspace", {}).get("members", [])
            for pattern in members:
                if not isinstance(pattern, str):
                    continue
                for candidate in root.glob(pattern):
                    manifest = candidate / "Cargo.toml" if candidate.is_dir() else candidate
                    if manifest.is_file():
                        found.add(manifest.resolve())
            if data.get("package"):
                found.add(workspace.resolve())

    # 新 crate 忘了写进 members 也要查到
    for manifest in (root / "crates").glob("*/Cargo.toml"):
        found.add(manifest.resolve())
    return sorted(found)


def check_crate_dependencies(root: Path = ROOT) -> list[str]:
    out: list[str] = []
    for manifest in crate_manifests(root):
        data, err = parse_cargo_toml(manifest)
        if data is None:
            out.append(f"{rel(manifest)}  Cargo.toml 解析失败：{err}")
            continue
        name = data.get("package", {}).get("name")
        if not isinstance(name, str):
            continue
        kind = crate_kind(name)
        if kind is None:
            continue
        forbidden = FORBIDDEN_DEPS.get(kind, {})
        for dep in sorted(dependency_names(data)):
            target_kind = crate_kind(dep)
            if target_kind and target_kind in forbidden:
                out.append(
                    f"{rel(manifest)}  {name} 依赖 {dep}"
                    f" → {forbidden[target_kind]}"
                )
    return out


def selftest_r11() -> int:
    """用临时 Cargo.toml 验证 R11 真能抓到反向依赖，不碰项目文件。"""
    expected = {
        ("vlite-ui", "vlite-platform"),
        ("vlite-ui", "vlite-app"),
        ("vlite-ui", "tool-viewer"),
        ("vlite-core", "vlite-ui"),
        ("vlite-core", "vlite-platform"),
        ("vlite-platform", "tool-viewer"),
        ("tool-viewer", "tool-video"),
        ("vlite-tool-api", "vlite-ui"),
        ("vlite-tool-api", "tool-viewer"),
    }
    try:
        with tempfile.TemporaryDirectory(prefix="vlite-r11-") as tmp:
            root = Path(tmp)
            (root / "Cargo.toml").write_text(
                '[workspace]\nmembers = ["crates/*"]\nresolver = "2"\n',
                encoding="utf-8",
            )
            crates = root / "crates"
            manifests = {
                "vlite-ui": "vlite-platform = { path = \"../vlite-platform\" }\n"
                "vlite-app = { path = \"../vlite-app\" }\n"
                "tool-viewer = { path = \"../tool-viewer\" }\n",
                "vlite-core": "vlite-ui = { path = \"../vlite-ui\" }\n"
                "vlite-platform = { path = \"../vlite-platform\" }\n",
                "vlite-platform": "tool-viewer = { path = \"../tool-viewer\" }\n",
                "tool-viewer": "tool-video = { path = \"../tool-video\" }\n",
                "tool-video": "",
                "vlite-tool-api": "vlite-ui = { path = \"../vlite-ui\" }\n"
                "tool-viewer = { path = \"../tool-viewer\" }\n",
            }
            for name, deps in manifests.items():
                folder = crates / name
                folder.mkdir(parents=True)
                (folder / "Cargo.toml").write_text(
                    f'[package]\nname = "{name}"\nversion = "0.1.0"\n\n'
                    f"[dependencies]\n{deps}\n",
                    encoding="utf-8",
                )
            problems = check_crate_dependencies(root)
    except OSError as e:
        print(f"✗ R11 自测：临时目录构造失败：{e}")
        return 1

    missing = [
        pair
        for pair in sorted(expected)
        if not any(pair[0] in p and pair[1] in p for p in problems)
    ]
    if missing:
        print(f"✗ R11 自测：未识别 {missing}，实际输出：{problems}")
        return 1
    print(f"✓ R11 自测：{len(expected)} 组违规依赖全部识别（共 {len(problems)} 条）")
    for p in problems:
        print(f"    {p}")
    return 0


SKILL_CARD_SECTIONS = ("## 身份", "## 触发", "## 能力", "## 技术规范", "## 自检")
SKILLS_DIR = ROOT / "docs" / "skills"


def check_skill_cards() -> list[str]:
    """R12：`docs/skills/*.md` 必须是完整技能卡。

    只查"五节在不在"——内容质量没法自动判。但小节缺了就是缺了：
    没有"能力"表，读的人只能翻代码猜；没有"自检"，改完不知道该跑什么。
    """
    if not SKILLS_DIR.exists():
        return []
    out = []
    for path in sorted(SKILLS_DIR.glob("*.md")):
        text = path.read_text(encoding="utf-8")
        missing = [
            heading
            for heading in SKILL_CARD_SECTIONS
            if not re.search(rf"^{re.escape(heading)}(?:\s|$)", text, re.M)
        ]
        if missing:
            out.append(
                f"{rel(path)}  技能卡缺少小节：{'、'.join(missing)}"
                " → 补五节：身份/触发/能力/技术规范/自检"
            )
    return out


# vlite-core 的模块白名单：core 只装跨工具的纯领域代码。
# 某一类工具才有的领域知识（图片格式嗅探 / EXIF / 尺寸解析……）必须留在
# 该工具自己的 crate 里；工具越来越多时 core 不许跟着长胖。
# 加模块前先确认 ≥2 个消费者（宿主 + 至少一个工具），并同步更新这里与
# AGENTS 第 4 节。2026-12-10 图片格式嗅探（原 core::image）已整体挪回 tool-viewer。
CORE_ALLOWED_MODULES = {"config", "log", "natural", "lib"}


def check_core_boundary() -> list[str]:
    """R14：`vlite-core/src` 只允许白名单模块。

    图片格式嗅探在 core 里长到 1100+ 行才挪走——给"工具数量增长时 core
    跟着膨胀"立一道机械闸门，靠自觉迟早会忘。
    """
    core_src = CRATES / "vlite-core" / "src"
    out = []
    for path in sorted(core_src.glob("*.rs")):
        if path.stem not in CORE_ALLOWED_MODULES:
            out.append(
                f"{rel(path)}  vlite-core 只装跨工具纯领域（config/log/natural）"
                " → 工具的领域知识留在工具 crate；确需加模块先更新 R14 与 AGENTS 第 4 节"
            )
    return out


# 滚动结构的底层调用只允许出现在唯一原语里（scrollable_y）。在业务 UI 里手写
# 这套结构反复出错：frame 少了 relative/overflow_hidden 就会"滚不动"，
# 滚动条挂在滚动元素自己身上就会"看不到条/thumb 不动"。
SCROLL_PRIMITIVE_CALLS = re.compile(
    r"\.(?:overflow_y_scroll|overflow_x_scroll|overflow_scroll|overflow_y_scrollbar|"
    r"overflow_x_scrollbar|overflow_scrollbar|vertical_scrollbar|horizontal_scrollbar|scrollbar)\s*\("
)


def check_scroll_primitive() -> list[str]:
    """R15：滚动结构只在 `vlite-ui/src/scroll.rs` 手写，其它 UI 一律走原语。"""
    out = []
    for path in ui_files():
        lines = path.read_text(encoding="utf-8").splitlines()
        for i, line in enumerate(lines):
            if is_comment(line) or allowed(lines, i):
                continue
            if SCROLL_PRIMITIVE_CALLS.search(line):
                out.append(
                    f"{rel(path)}:{i + 1}  手写滚动结构 → 改用 "
                    "vlite_ui::scroll::scrollable_y（见 AGENTS.md 第 6 节）"
                )
    return out


# 平台层是唯一允许自由写 unsafe 的地方；其它层在 crate 根声明 forbid/deny，
# 个别不得不碰 FFI 的位置（如 core 取本地时间）要用带 reason 的 allow 显式豁免。
ALLOW_UNSAFE_REASON = re.compile(
    r"#\[\s*allow\s*\([^\]]*unsafe_code[^\]]*reason\s*=", re.DOTALL
)
UNSAFE_TOKEN = re.compile(r"\bunsafe\b")
CRATE_UNSAFE_GUARD = re.compile(r"#!\s*\[\s*(?:forbid|deny)\(unsafe_code\)\s*\]")


def check_unsafe_boundary() -> list[str]:
    """R16：unsafe 只在 platform，其余层必须显式 deny/forbid + 带理由的 allow。"""
    out: list[str] = []
    layers: list[tuple[str, Path]] = [("vlite", SRC / "main.rs")]
    for crate in sorted(CRATES.iterdir()):
        if not crate.is_dir() or crate.name == "vlite-platform":
            continue
        root = crate / "src" / "lib.rs"
        if not root.exists():
            root = crate / "src" / "main.rs"
        layers.append((crate.name, root))

    for name, root in layers:
        if not root.exists():
            continue
        text = root.read_text(encoding="utf-8")
        if not CRATE_UNSAFE_GUARD.search(text):
            out.append(
                f"{rel(root)}  {name} 缺少 crate 级 #![forbid(unsafe_code)] / "
                "#![deny(unsafe_code)]（unsafe 只能待在 vlite-platform）"
            )

    scan: list[Path] = rust_files(SRC)
    for crate in sorted(CRATES.iterdir()):
        if crate.is_dir() and crate.name != "vlite-platform":
            scan.extend(rust_files(crate / "src"))
    for path in scan:
        text = path.read_text(encoding="utf-8")
        has_reasoned_allow = bool(ALLOW_UNSAFE_REASON.search(text))
        lines = text.splitlines()
        for i, line in enumerate(lines):
            if is_comment(line) or allowed(lines, i):
                continue
            code = line.split("//", 1)[0]
            if UNSAFE_TOKEN.search(code) and not has_reasoned_allow:
                out.append(
                    f"{rel(path)}:{i + 1}  platform 之外的 unsafe → 移回 vlite-platform，"
                    "或在文件内加带 reason 的 #[allow(unsafe_code, reason = ...)]"
                )
    return out


# 旧版 Config 曾把 viewer_* / image_fit / video_* 平铺成字段，结果每加一个工具
# 都要改 core。现在工具状态一律走 Config.tool_data；这里拦住字段回流。
CORE_TOOL_FIELD_TOKEN = re.compile(
    r"\b(?:image_fit|viewer_[a-z_]+|video_[a-z_]+)\b|\"(?:images|video)\""
)


def check_core_no_tool_fields() -> list[str]:
    """R17：vlite-core 的正式代码（非测试）不得出现工具私有字段 / 工具 id。"""
    out = []
    core_src = CRATES / "vlite-core" / "src"
    for path in sorted(core_src.rglob("*.rs")):
        text = path.read_text(encoding="utf-8")
        # 测试可以拿旧字段名/工具 id 当迁移夹具，规则只约束正式代码
        code_part = text.split("#[cfg(test)]", 1)[0]
        for i, line in enumerate(code_part.splitlines()):
            if is_comment(line):
                continue
            code = line.split("//", 1)[0]
            match = CORE_TOOL_FIELD_TOKEN.search(code)
            if match:
                out.append(
                    f"{rel(path)}:{i + 1}  core 出现工具私有字段 {match.group(0)} → "
                    "改用 Config.tool_data（字段由工具 crate 自己声明）"
                )
    return out


CHECKS = [
    ("R1", check_color_literals),
    ("R2", check_size_full),
    ("R3", check_spacing),
    ("R4", check_typography),
    ("R5", check_primary_buttons),
    ("R6", check_module_doc),
    ("R7", check_ui_unwrap),
    ("R8", check_client_titlebar),
    ("R9", check_bat_encoding),
    ("R10", check_motion_durations),
    ("R11", check_crate_dependencies),
    ("R12", check_skill_cards),
    ("R13", check_function_length),
    ("R14", check_core_boundary),
    ("R15", check_scroll_primitive),
    ("R16", check_unsafe_boundary),
    ("R17", check_core_no_tool_fields),
]


def rel(path: Path) -> str:
    try:
        return path.relative_to(ROOT).as_posix()
    except ValueError:
        return str(path)


def main() -> int:
    if "--selftest" in sys.argv:
        return selftest_r11()
    if "--list" in sys.argv:
        for rid, desc in RULES.items():
            print(f"{rid}  {desc}")
        return 0

    total = 0
    for rid, fn in CHECKS:
        problems = fn()
        if problems:
            total += len(problems)
            print(f"✗ {rid}  {RULES[rid]}")
            for p in problems:
                print(f"    {p}")
        else:
            print(f"✓ {rid}  {RULES[rid]}")

    print()
    if total:
        print(f"{total} 处违规。修完再提交。")
        return 1
    print("全部通过。")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
