//! 键盘与滚轮交互：翻页、缩放档位、全屏。
//!
//! 快捷键全部归**本工具自己的作用域**（[`SCOPE`]）所有：键位定义在本文件，
//! 用户改过的键位存在配置的 `"images.<action>"` 下。主界面有它自己的表，
//! 同一个 `t` 在两边可以绑到不同的事——见 `vlite_tool_api::shortcuts`。
//!
//! [`SHORTCUTS`] 是唯一权威：按键匹配、帮助面板、宿主设置页都读它。
//! 各写一份的话，迟早出现"设置里写了、按了没反应"。

use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_core::config::Config;
use vlite_tool_api::shortcuts::{self, ShortcutDef};

use super::state::Zoom;
use super::strip::scroll_strip;
use super::Viewer;

/// 本工具的作用域 id。既是配置里的前缀，也是宿主设置页的分组依据。
pub const SCOPE: &str = "images";

/// 全部快捷键（默认键位）。**必须是唯一的一份表**。
///
/// `keys` 用 `|` 写等价键位：`left|up|pageup` 三个键都算"上一张"，
/// 显示时由 `shortcuts::pretty` 拼成 `← / ↑ / PgUp`。
pub const SHORTCUTS: &[ShortcutDef] = &[
    ShortcutDef {
        action: "prev",
        keys: "left|up|pageup",
        label: "上一张",
    },
    ShortcutDef {
        action: "next",
        keys: "right|down|pagedown",
        label: "下一张",
    },
    ShortcutDef {
        action: "first",
        keys: "home",
        label: "第一张",
    },
    ShortcutDef {
        action: "last",
        keys: "end",
        label: "最后一张",
    },
    ShortcutDef {
        action: "toggle-fit",
        keys: "f",
        label: "适应窗口 ↔ 原始大小",
    },
    ShortcutDef {
        action: "fit-window",
        keys: "0",
        label: "适应窗口",
    },
    ShortcutDef {
        action: "actual-size",
        keys: "1",
        label: "原始大小（1:1）",
    },
    ShortcutDef {
        action: "fit-width",
        keys: "2",
        label: "适应宽度",
    },
    ShortcutDef {
        action: "zoom-in",
        // `=` 与 `+` 是同一个物理键：不按 Shift 也给放大
        keys: "=|+",
        label: "放大",
    },
    ShortcutDef {
        action: "zoom-out",
        keys: "-",
        label: "缩小",
    },
    ShortcutDef {
        action: "slideshow",
        keys: "space",
        label: "幻灯片播放 / 停止",
    },
    ShortcutDef {
        action: "info",
        keys: "i",
        label: "图片信息（尺寸 / 路径 / 修改时间）",
    },
    ShortcutDef {
        action: "strip",
        keys: "t",
        label: "缩略图条显示 / 隐藏",
    },
    ShortcutDef {
        action: "pathbar",
        keys: "p",
        label: "地址显示 / 隐藏",
    },
    ShortcutDef {
        action: "fullscreen",
        keys: "f11",
        label: "全屏",
    },
    ShortcutDef {
        action: "copy-image",
        keys: "ctrl+c",
        label: "复制图片到剪贴板",
    },
    ShortcutDef {
        // 修饰键本身不产生 KeyDownEvent，靠 App 级拦截器捕获它松开时合成的
        // keystroke（见 viewer.rs::install_key_interceptor）。仍登记在这张表里：
        // 唯一权威、帮助面板自动显示、用户改键后自动切回普通键路径。
        action: "pick",
        keys: "alt",
        label: "取色开关（点一下切换）",
    },
    ShortcutDef {
        // 取色时按 C 直接复制当前色——Snipaste 式，鼠标不用离开目标像素。
        action: "copy-color",
        keys: "c",
        label: "复制当前取到的颜色（取色时）",
    },
    ShortcutDef {
        action: "help",
        keys: "?|h",
        label: "快捷键帮助",
    },
    ShortcutDef {
        action: "close",
        keys: "ctrl+w",
        label: "关闭窗口",
    },
    ShortcutDef {
        action: "escape",
        keys: "escape",
        label: "逐层退出（菜单 → 信息 → 帮助 → 全屏）",
    },
];

/// 按键要触发的动作。
///
/// 单独抽出来是为了能单测：快捷键表是最容易写错又最难发现的东西——
/// 键名大小写写错（`pageUp` vs `pageup`）不会报错，只是那个键**静默失灵**。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum Action {
    /// 关掉当前窗口
    Close,
    /// 逐层退出：浮层 → 帮助 → 全屏 → 关窗
    Escape,
    /// 下一张
    Next,
    /// 上一张
    Prev,
    /// 第一张
    First,
    /// 最后一张
    Last,
    /// 适应窗口 / 1:1 来回切
    ToggleFit,
    /// 适应窗口
    FitWindow,
    /// 原始大小（1:1）
    Actual,
    /// 适应宽度
    FitWidth,
    /// 放大
    ZoomIn,
    /// 缩小
    ZoomOut,
    /// 进出真全屏
    Fullscreen,
    /// 开关快捷键帮助
    Help,
    /// 开关图片信息面板
    Info,
    /// 起停幻灯片
    Slideshow,
    /// 复制当前图片到剪贴板
    CopyImage,
    /// 点按切换像素取色模式
    Pick,
    /// 复制当前取到的颜色（Snipaste 的 C 键）
    CopyColor,
    /// 显示 / 隐藏缩略图条
    ToggleStrip,
    /// 显示 / 隐藏底栏里的地址段
    TogglePathbar,
}

impl Action {
    /// 动作 id → 动作。id 来自 [`SHORTCUTS`]，两边必须对得上。
    ///
    /// 认不出时返回 `None` 而不是 panic：表里多写一个还没接线的动作，
    /// 结果是"这个键暂时没用"，不该让整个窗口挂掉。
    fn from_id(id: &str) -> Option<Self> {
        Some(match id {
            "close" => Self::Close,
            "escape" => Self::Escape,
            "next" => Self::Next,
            "prev" => Self::Prev,
            "first" => Self::First,
            "last" => Self::Last,
            "toggle-fit" => Self::ToggleFit,
            "fit-window" => Self::FitWindow,
            "actual-size" => Self::Actual,
            "fit-width" => Self::FitWidth,
            "zoom-in" => Self::ZoomIn,
            "zoom-out" => Self::ZoomOut,
            "fullscreen" => Self::Fullscreen,
            "help" => Self::Help,
            "info" => Self::Info,
            "slideshow" => Self::Slideshow,
            "copy-image" => Self::CopyImage,
            "pick" => Self::Pick,
            "copy-color" => Self::CopyColor,
            "strip" => Self::ToggleStrip,
            "pathbar" => Self::TogglePathbar,
            _ => return None,
        })
    }
}

/// 一个窗口里**生效**的键位表：动作 id → 键位串。
///
/// 为什么在开窗时算一次：按键在每次 KeyDown 都要查表，读配置（磁盘）或
/// 遍历默认表再合并覆盖都太慢；而"用户改了键位"是低频事件，
/// 窗口重新获得焦点时重算一次就够了（见 `Viewer::reload_prefs`）。
pub(crate) struct KeyMap {
    entries: Vec<(&'static str, String)>,
}

impl KeyMap {
    /// 按配置里的覆盖值算出生效键位。缺项就是默认键位。
    pub(crate) fn load(config: &Config) -> Self {
        let entries = SHORTCUTS
            .iter()
            .map(|def| {
                // F11 从旧的"沉浸模式"(id `immersive`)升级为真全屏(id `fullscreen`)。
                // 老用户在设置页改过 F11 键位时，覆盖存在 `images.immersive` 下；
                // 新 id 读不到时回退到旧键，别让他的自定义键位静默失效。
                let custom = config.override_for(SCOPE, def.action).or_else(|| {
                    (def.action == "fullscreen")
                        .then(|| config.override_for(SCOPE, "immersive"))
                        .flatten()
                });
                (def.action, def.keys_with(custom).to_string())
            })
            .collect();
        Self { entries }
    }

    /// 规范串 → 动作 id。查不到就是没绑定。
    fn action(&self, chord: &str) -> Option<&'static str> {
        self.entries
            .iter()
            .find(|(_, keys)| shortcuts::contains(keys, chord))
            .map(|(action, _)| *action)
    }

    /// 裸键 → 动作。给 App 级拦截器用：Alt 松开时 GPUI 合成的是
    /// `key="alt"、modifiers=空` 的 keystroke，`escape` 也常被浮层先吃掉，
    /// 两者都走不到正常的键盘派发。这里按字面匹配键位串。
    ///
    /// **只认修饰键名与 escape**：普通键（如 `f`）虽然也在键位串里，但必须
    /// 留给元素树的 `chord()` 路径——若在这里也匹配，拦截器会把每个普通键
    /// 都拦下来 stop_propagation，等于接管了整套键盘派发。
    ///
    /// 仍读同一张 `entries`——所以用户改键后，旧的裸键自动失效、新键自动生效。
    pub(crate) fn intercepted_action(&self, key: &str) -> Option<Action> {
        let is_intercept_key = matches!(
            key,
            "alt" | "control" | "shift" | "platform" | "function" | "escape"
        );
        if !is_intercept_key {
            return None;
        }
        self.entries
            .iter()
            .find(|(_, keys)| keys.split('|').any(|part| part.trim() == key))
            .and_then(|(action, _)| Action::from_id(action))
    }

    /// 某个动作当前生效键位的显示串（帮助面板用）。
    pub(crate) fn keys_of(&self, action: &str) -> String {
        self.entries
            .iter()
            .find(|(id, _)| *id == action)
            .map(|(_, keys)| shortcuts::pretty(keys))
            .unwrap_or_default()
    }

    /// 菜单提示用的**第一个**键位（`←` / `Ctrl+C`）。
    ///
    /// 只取一个是因为菜单右侧那一列只有几十像素，`← / ↑ / PgUp` 放不下；
    /// 完整等价键在帮助面板里。同样读的是生效键位——用户把"下一张"
    /// 改成 `J` 之后，菜单里不该还写着 `→`。
    pub(crate) fn first_key(&self, action: &str) -> String {
        self.entries
            .iter()
            .find(|(id, _)| *id == action)
            .and_then(|(_, keys)| keys.split('|').next())
            .map(shortcuts::pretty)
            .unwrap_or_default()
    }

    /// 全默认键位表。只有测试用：生产路径一律走 [`KeyMap::load`]，
    /// 否则用户改过的键位会被悄悄忽略。
    #[cfg(test)]
    fn defaults() -> Self {
        Self::load(&Config::default())
    }
}

impl Viewer {
    /// 键盘快捷键。全局只在这里把按键翻译成动作。
    pub(crate) fn on_key(
        &mut self,
        event: &KeyDownEvent,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        // AltGr 在 Windows 上是 Ctrl+Alt：输入法的组合键不该被当成 Ctrl+W 关窗。
        let Some(chord) = shortcuts::chord(
            &event.keystroke.key,
            event.keystroke.modifiers.control,
            event.keystroke.modifiers.alt,
        ) else {
            return;
        };
        let Some(action) = self.keys.action(&chord).and_then(Action::from_id) else {
            return;
        };
        self.dispatch_action(action, window, cx);
    }

    /// 动作的唯一执行入口。元素树捕获的普通键（`on_key`）与 App 级拦截器
    /// 捕获的特殊键（Alt / Esc）都汇到这里——保证同一个动作只有一处行为，
    /// 不会因为走哪条路而表现不同。
    pub(crate) fn dispatch_action(
        &mut self,
        action: Action,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        match action {
            // Esc 逐层退出：先关菜单/帮助，再退全屏，最后才关窗口。
            // 用户按 Esc 通常是想"退一步"，直接关窗是最粗暴的解读。
            Action::Escape => self.escape(window, cx),
            Action::Next => self.navigate(1, cx),
            Action::Prev => self.navigate(-1, cx),
            Action::First => self.jump(0, cx),
            Action::Last => self.jump(self.files.len().saturating_sub(1), cx),
            Action::ToggleFit => self.toggle_fit(cx),
            Action::FitWindow => self.set_zoom_mode(Zoom::FitWindow, cx),
            Action::Actual => self.set_zoom_mode(Zoom::Scale(1.0), cx),
            Action::FitWidth => self.set_zoom_mode(Zoom::FitWidth, cx),
            Action::ZoomIn => self.zoom_step(super::ZOOM_STEP, cx),
            Action::ZoomOut => self.zoom_step(super::ZOOM_STEP_DOWN, cx),
            // F11 进出真全屏：窗口铺满整屏，界面带全隐藏
            Action::Fullscreen => self.toggle_fullscreen(window, cx),
            Action::Help => self.toggle_help(cx),
            Action::Slideshow => self.toggle_slideshow(cx),
            Action::Info => self.toggle_detail(cx),
            Action::CopyImage => self.copy_current_image(cx),
            // Alt 点按切换取色模式：走统一热键通道，彻底不依赖修饰键边沿事件。
            Action::Pick => self.toggle_pick(window, cx),
            // 取色时按 C 复制当前色；非取色模式是 no-op（见 copy_current_pick）。
            Action::CopyColor => self.copy_current_pick(cx),
            Action::ToggleStrip => self.toggle_strip(window, cx),
            Action::TogglePathbar => self.toggle_pathbar(window, cx),
            Action::Close => self.close_window(window),
        }
    }

    /// Esc 的层级退出。
    ///
    /// 顺序是"越临时越先退"：浮层 → 取色 → 信息 → 帮助 → 全屏 → 关窗。
    /// 反过来（先关窗）会让"想关掉帮助却把窗口关了"成为最常见的误操作。
    pub(crate) fn escape(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.menu_is_open() {
            self.close_menu(cx);
            return;
        }
        // 取色 HUD 是临时查看态，Esc 先收它——和"退一步"的直觉一致。
        if self.pick_active {
            self.toggle_pick(window, cx);
            return;
        }
        // 引导盖在所有浮层之上，先收它：用户按 Esc 想退的是眼前这一层
        if self.wheel_guide_open {
            self.dismiss_wheel_guide(cx);
            return;
        }
        if self.detail_open {
            self.toggle_detail(cx);
            return;
        }
        if self.help_open {
            self.toggle_help(cx);
            return;
        }
        if self.is_fullscreen() {
            self.exit_fullscreen(window, cx);
            return;
        }
        self.close_window(window);
    }

    /// 适应窗口与 1:1 之间来回切。
    fn toggle_fit(&mut self, cx: &mut Context<Self>) {
        self.set_zoom_mode(self.view.zoom.toggled_fit(), cx);
    }

    /// 切到指定缩放档位。
    fn set_zoom_mode(&mut self, zoom: Zoom, cx: &mut Context<Self>) {
        self.view.set_zoom(zoom);
        cx.notify();
    }

    /// 按倍率缩放，锚点取画布中心（键盘缩放没有光标可用）。
    fn zoom_step(&mut self, factor: f32, cx: &mut Context<Self>) {
        let cursor = self.view.viewport_center();
        self.zoom_by(factor, cursor, cx);
    }

    /// 键盘翻页。
    ///
    /// 顺带清掉滚轮的累积量：那是上一次滑动剩下的零头，
    /// 留着会和下一次小滚动叠在一起，让翻页来得比预期早。
    fn navigate(&mut self, delta: isize, cx: &mut Context<Self>) {
        self.scroll_accum = 0.;
        self.step(delta, cx);
    }

    /// 键盘跳转（Home / End）。同样清掉滚轮累积量。
    fn jump(&mut self, index: usize, cx: &mut Context<Self>) {
        self.scroll_accum = 0.;
        self.goto(index, cx);
    }

    /// 关掉当前窗口。
    ///
    /// Esc（无浮层、非全屏时）与 `Ctrl+W` 走同一条路径：先做关窗收尾
    /// （记住窗口位置、归还"已开窗口数"），再真正移除窗口。
    /// 顺序反了会让配置写不回、下一个窗口的级联位置错位。
    ///
    /// 只关这个窗口，不退出整个应用：`cx.quit()` 走 App::quit → PostQuitMessage，
    /// 会终止进程，主窗口一并消失。
    pub(crate) fn close_window(&mut self, window: &mut Window) {
        self.finish_close(window);
        window.remove_window();
    }

    /// 滚轮：浮层打开时滚浮层，否则 Ctrl 缩放 / 普通滚轮翻页。
    pub(crate) fn on_scroll(&mut self, event: &ScrollEvent, cx: &mut Context<Self>) {
        // 统一换算成逻辑像素：GPUI 的约定是一行 12px
        // （SCROLL_PIXELS_PER_LAYER 36 / SCROLL_LINES 3）。
        let dy = event
            .delta
            .pixel_delta(px(super::SCROLL_LINE_PX))
            .y
            .as_f32();

        if self.scroll_overlay(dy) {
            cx.notify();
            return;
        }

        // 光标停在缩略图条上：滚轮横向滚动条子，而不是翻页。
        // 条子没溢出（图片少）或已经顶到头时会返回 false，
        // 这时自然退回翻页——滚轮不至于在边界上"失灵"。
        if self.strip_hovered && scroll_strip(&mut self.strip_scroll, dy) {
            cx.notify();
            return;
        }

        if zooms(event.modifiers.control, self.ctrl_wheel_zoom) {
            // 向上滚（dy > 0）放大、向下滚缩小，与浏览器一致。
            let cursor = self.to_canvas(event.position);
            if dy > 0. {
                self.zoom_by(super::ZOOM_STEP, cursor, cx);
            } else if dy < 0. {
                self.zoom_by(super::ZOOM_STEP_DOWN, cursor, cx);
            }
            return;
        }

        self.flip_pages(dy, cx);
    }

    /// 浮层打开时滚轮归浮层：菜单 35 项、快捷键表都比窗口高，
    /// 这时滚轮该滚动面板，而不是把下面的图片翻走。
    ///
    /// 这里自己改 `ScrollHandle` 而不指望 GPUI 的命中测试：
    /// 根节点挂了 `on_scroll` 之后，滚轮事件会先到这里，
    /// 面板自己的滚动容器收不到（实测菜单不会动）。
    fn scroll_overlay(&mut self, dy: f32) -> bool {
        if self.menu_is_open() {
            if let Some(menu) = self.menu.as_ref() {
                scroll_panel(&menu.scroll, dy);
            }
            return true;
        }
        if self.help_open {
            scroll_panel(&self.help_scroll, dy);
            return true;
        }
        if self.detail_open {
            scroll_panel(&self.detail_scroll, dy);
            return true;
        }
        false
    }

    /// 翻页用**累积阈值**，不是"收到一次事件翻一页"。
    ///
    /// 鼠标滚轮一格是 3 行 = 36px，恰好越过阈值 → 翻一张。
    /// 但触控板走的是 Direct Manipulation，发的是连续小 delta（Pixels），
    /// 不设阈值的话一次滑动会连翻几十张图，看着像程序抽风。
    fn flip_pages(&mut self, dy: f32, cx: &mut Context<Self>) {
        self.scroll_accum += dy;
        let pages = (self.scroll_accum / super::SCROLL_PAGE_PX).trunc();
        if pages == 0. {
            return;
        }
        self.scroll_accum -= pages * super::SCROLL_PAGE_PX;
        // delta 为负表示向下滚（内容往后走）→ 看下一张
        let dir = if pages < 0. { 1 } else { -1 };
        self.step(pages.abs() as isize * dir, cx);
    }
}

/// 这次滚轮该缩放还是翻页。
///
/// 滚轮同一时刻只能干一件事，所以分工由一个开关决定（设置页的「Ctrl + 滚轮缩放」）：
///
/// - 开（默认）：按住 Ctrl 才缩放，不按就是翻页；
/// - 关：反过来，不按就缩放，按住 Ctrl 才是翻页。
///
/// 写成 `ctrl == on` 而不是两串 if：两种模式下"谁缩放"是同一条规则，
/// 只是 Ctrl 的含义正好相反。分开写迟早出现"两种模式都在缩放"这类漏判。
fn zooms(ctrl: bool, ctrl_wheel_zoom: bool) -> bool {
    ctrl == ctrl_wheel_zoom
}

/// 用滚轮位移滚动一个面板。
///
/// `offset` 是"内容相对容器的位移"，向下滚时是负值；
/// 因此向上滚（`dy > 0`）要让 offset 往 0 靠，向下滚往 `-max` 靠。
/// 面板还没排版（`max_offset == 0`）时什么都不做，免得把 offset 写成 NaN。
fn scroll_panel(handle: &ScrollHandle, dy: f32) -> bool {
    // `max_offset` 的符号随实现而定（0.2.x 里是负的高度），取绝对值更稳：
    // 用符号判断会把"能滚"误判成"不能滚"，表现就是滚轮完全没反应。
    let max = handle.max_offset().y.as_f32().abs();
    if max <= 0.0 || dy == 0.0 {
        return false;
    }
    let current = handle.offset();
    let y = (current.y.as_f32() - dy).clamp(-max, 0.0);
    handle.set_offset(Point {
        x: current.x,
        y: px(y),
    });
    true
}

#[cfg(test)]
mod tests {
    // 顶层 `use gpui_kit::*` 把 gpui 无条件 re-export 的 `gpui_macros::test`
    // 带进了作用域，遮蔽了标准库的内建 `#[test]`。这里显式把它拿回来。
    use core::prelude::v1::test;

    // 显式导入而不是 `use super::*`：顶层有 gpui_kit 的 glob 导入，
    // 再 glob 一次会把整棵 gpui_kit 展开，撞上 rustc 默认的递归上限。
    use super::{zooms, Action, KeyMap, SCOPE, SHORTCUTS};
    use vlite_core::config::Config;
    use vlite_tool_api::shortcuts;

    /// 滚轮分工：两种模式下 Ctrl 的含义正好相反，不能有一档两边都缩放或都不缩放。
    #[test]
    fn wheel_zoom_follows_the_preference() {
        // 开（默认）：Ctrl 缩放，不按翻页
        assert!(zooms(true, true));
        assert!(!zooms(false, true));
        // 关：不按就缩放，Ctrl 变成翻页
        assert!(!zooms(true, false));
        assert!(zooms(false, false));
    }

    /// 按键 → 动作，走的是生产路径（规范串 + 查表 + id 翻译）。
    fn action_for(map: &KeyMap, key: &str, ctrl: bool) -> Option<Action> {
        let chord = shortcuts::chord(key, ctrl, false)?;
        map.action(&chord).and_then(Action::from_id)
    }

    /// 修饰键名不是按键：GPUI 不产生 KeyDownEvent，由 App 拦截器按裸键查表。
    /// 这类键走 [`KeyMap::intercepted_action`]，不走 `chord()`。
    fn is_intercepted_key(key: &str) -> bool {
        matches!(key, "alt" | "control" | "shift" | "platform" | "function")
    }

    /// 裸键（如 Alt）必须走拦截器路径，且 `chord()` 确实拒绝它——
    /// 这条不变量钉死了"取色为什么不能靠普通键盘事件监听"。
    #[test]
    fn intercepted_keys_resolve_to_actions() {
        let map = KeyMap::defaults();
        assert_eq!(map.intercepted_action("alt"), Some(Action::Pick));
        assert_eq!(map.intercepted_action("escape"), Some(Action::Escape));
        // 普通键不进拦截器，否则会把每个按键都误拦下来
        assert_eq!(map.intercepted_action("f"), None);
        // chord 按设计拒绝修饰键名——这正是必须走 App 级拦截器的原因
        assert_eq!(shortcuts::chord("alt", false, false), None);
    }

    /// Esc 必须落到逐层退出，不能因为配置或键位表改动而静默失灵。
    #[test]
    fn escape_key_is_wired_to_layered_exit() {
        let map = KeyMap::defaults();
        assert_eq!(action_for(&map, "escape", false), Some(Action::Escape));
        // Esc 不是组合键：误按住 Ctrl 时不该触发，避免 Ctrl+Esc 误关窗口。
        assert_eq!(action_for(&map, "escape", true), None);
    }

    /// 翻页键：方向键与 PageUp/PageDown 都得认。
    ///
    /// 键名写错不会编译失败，只是那个键静默失灵——所以钉死在这里。
    #[test]
    fn navigation_keys_map_to_paging() {
        let map = KeyMap::defaults();
        assert_eq!(action_for(&map, "right", false), Some(Action::Next));
        assert_eq!(action_for(&map, "down", false), Some(Action::Next));
        assert_eq!(action_for(&map, "pagedown", false), Some(Action::Next));
        assert_eq!(action_for(&map, "left", false), Some(Action::Prev));
        assert_eq!(action_for(&map, "up", false), Some(Action::Prev));
        assert_eq!(action_for(&map, "pageup", false), Some(Action::Prev));
        assert_eq!(action_for(&map, "home", false), Some(Action::First));
        assert_eq!(action_for(&map, "end", false), Some(Action::Last));
    }

    /// 驼峰键名必须落空：GPUI 的键名表是小写。
    ///
    /// 规范串在 `shortcuts::chord` 里统一小写，所以这里不能用 camel 输入去测，
    /// 直接钉住"表里写的必须是规范串"——写 `pageUp` 进去才是真正的静默失灵。
    #[test]
    fn table_chords_are_canonical() {
        for def in SHORTCUTS {
            for key in def.keys.split('|').map(str::trim) {
                // 裸键不进 chord（它明确拒绝修饰键名），只校验规范小写即可。
                if is_intercepted_key(key) {
                    assert_eq!(
                        key.to_ascii_lowercase(),
                        key,
                        "{} 的 {key} 不是规范串",
                        def.action
                    );
                    continue;
                }
                let ctrl = key.starts_with("ctrl+");
                let base = key.strip_prefix("ctrl+").unwrap_or(key);
                assert_eq!(
                    shortcuts::chord(base, ctrl, false).as_deref(),
                    Some(key),
                    "{} 的 {key} 不是规范串",
                    def.action
                );
            }
        }
    }

    /// 缩放档位与倍率。
    #[test]
    fn zoom_keys_map_to_zoom_actions() {
        let map = KeyMap::defaults();
        assert_eq!(action_for(&map, "f", false), Some(Action::ToggleFit));
        assert_eq!(action_for(&map, "0", false), Some(Action::FitWindow));
        assert_eq!(action_for(&map, "1", false), Some(Action::Actual));
        assert_eq!(action_for(&map, "2", false), Some(Action::FitWidth));
        // "+" 与 "=" 都放大：不按 Shift 也能用
        assert_eq!(action_for(&map, "+", false), Some(Action::ZoomIn));
        assert_eq!(action_for(&map, "=", false), Some(Action::ZoomIn));
        assert_eq!(action_for(&map, "-", false), Some(Action::ZoomOut));
    }

    /// 组合键只认表里写明的；Ctrl 加上别的键不能误触发。
    #[test]
    fn only_listed_ctrl_combinations_fire() {
        let map = KeyMap::defaults();
        assert_eq!(action_for(&map, "w", true), Some(Action::Close));
        assert_eq!(action_for(&map, "c", true), Some(Action::CopyImage));
        assert_eq!(action_for(&map, "w", false), None);
        assert_eq!(action_for(&map, "escape", true), None);
        assert_eq!(action_for(&map, "0", true), None);
        assert_eq!(action_for(&map, "f", true), None);
        // 空格加 Ctrl 不是播放
        assert_eq!(action_for(&map, "space", true), None);
    }

    /// 空格起停幻灯片：这是看图软件里最通用的播放键。
    #[test]
    fn space_toggles_slideshow() {
        let map = KeyMap::defaults();
        assert_eq!(action_for(&map, "space", false), Some(Action::Slideshow));
    }

    /// 表里的每一条都必须真的接上：`SHORTCUTS` 与 [`Action::from_id`]
    /// 是两份代码，改了一处忘了另一处，用户看到的就是"写了按了没反应"。
    #[test]
    fn every_table_entry_is_wired() {
        let map = KeyMap::defaults();
        for def in SHORTCUTS {
            let Some(expected) = Action::from_id(def.action) else {
                panic!("{} 没有对应的动作", def.action);
            };
            for key in def.keys.split('|').map(str::trim) {
                // 裸键走拦截器查表，普通键走 chord 路径——两条都要接上动作。
                let wired = if is_intercepted_key(key) {
                    map.intercepted_action(key)
                } else {
                    let ctrl = key.starts_with("ctrl+");
                    let base = key.strip_prefix("ctrl+").unwrap_or(key);
                    action_for(&map, base, ctrl)
                };
                assert_eq!(wired, Some(expected), "{} 的 {key} 没接上", def.action);
            }
        }
    }

    /// 作用域内不许撞键：两个动作绑同一个键，后一个永远按不出来，
    /// 而且界面上看不出来——在设置页改键位时冲突检测也是靠这条不变量。
    #[test]
    fn no_duplicate_chords_inside_scope() {
        let mut seen: Vec<&str> = Vec::new();
        for def in SHORTCUTS {
            for key in def.keys.split('|').map(str::trim) {
                assert!(!seen.contains(&key), "键位 {key} 被绑了两次");
                seen.push(key);
            }
        }
    }

    /// 动作 id 必须唯一：配置按 id 存，重名会让两条覆盖互相覆盖。
    #[test]
    fn action_ids_are_unique() {
        let mut ids: Vec<&str> = SHORTCUTS.iter().map(|d| d.action).collect();
        let count = ids.len();
        ids.sort_unstable();
        ids.dedup();
        assert_eq!(ids.len(), count);
    }

    /// 改过键位之后：新键生效，旧键**立刻失效**。
    ///
    /// 旧键若还留着，设置页会显示"下一张 = J"，但按 → 照样翻页——
    /// 用户会以为设置没保存。
    #[test]
    fn override_rebinds_and_releases_the_old_key() {
        let mut config = Config::default();
        config.set_override(SCOPE, "next", "j");
        let map = KeyMap::load(&config);

        assert_eq!(action_for(&map, "j", false), Some(Action::Next));
        assert_eq!(action_for(&map, "right", false), None);
        assert_eq!(action_for(&map, "pagedown", false), None);
        // 别的动作不受影响
        assert_eq!(action_for(&map, "left", false), Some(Action::Prev));
        // 帮助面板显示的是生效值
        assert_eq!(map.keys_of("next"), "J");
        // 菜单提示同样跟着走（否则会与帮助面板唱反调）
        assert_eq!(map.first_key("next"), "J");
    }

    /// F11 升级成真全屏后，老用户改过的 `immersive` 键位覆盖仍要生效。
    /// 读不到新 id 就回退旧 id，自定义键位不能因为内部改名静默丢失。
    #[test]
    fn legacy_immersive_override_still_binds_fullscreen() {
        let mut config = Config::default();
        config.set_override(SCOPE, "immersive", "f12");
        let map = KeyMap::load(&config);
        assert_eq!(action_for(&map, "f12", false), Some(Action::Fullscreen));
        assert_eq!(action_for(&map, "f11", false), None);
        assert_eq!(map.keys_of("fullscreen"), "F12");

        // 新 id 优先：两个都写了时听新的，避免旧值赖着不走。
        config.set_override(SCOPE, "fullscreen", "f9");
        let map = KeyMap::load(&config);
        assert_eq!(action_for(&map, "f9", false), Some(Action::Fullscreen));
        assert_eq!(action_for(&map, "f12", false), None);
    }

    /// 菜单提示只取第一个等价键位：菜单那一列放不下 `← / ↑ / PgUp`。
    #[test]
    fn menu_hint_uses_first_alternative_only() {
        let map = KeyMap::defaults();
        assert_eq!(map.first_key("prev"), "←");
        assert_eq!(map.first_key("zoom-in"), "+");
        assert_eq!(map.first_key("close"), "Ctrl+W");
        assert_eq!(map.first_key("nobody"), "");
    }

    /// 覆盖是按作用域存的：图片查看器的键位不能影响主界面。
    #[test]
    fn overrides_do_not_leak_across_scopes() {
        let mut config = Config::default();
        config.set_override("host", "next", "j");
        let map = KeyMap::load(&config);
        assert_eq!(action_for(&map, "j", false), None);
        assert_eq!(action_for(&map, "right", false), Some(Action::Next));
    }

    /// 其余键一律不认，别把字母键抢走。
    #[test]
    fn unknown_keys_are_ignored() {
        let map = KeyMap::defaults();
        assert_eq!(action_for(&map, "q", false), None);
        assert_eq!(action_for(&map, "ctrl", false), None);
        assert_eq!(action_for(&map, "", false), None);
    }
}
