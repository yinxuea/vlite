//! VLite 主窗口：图形化底座
//!
//! 左侧导航 + 内容区。工具通过 ToolEntry 注册，点击卡片打开独立窗口。
//!
//! 视觉规范见 `docs/DESIGN.md`：本文件**不得出现任何颜色字面量**，
//! 全部经 `Palette` 取主题 token。布局约定见 `docs/CODE-STYLE.md` 第 4 节。

#[path = "host.rs"]
mod host;
#[path = "pages/mod.rs"]
mod pages;

use gpui_kit::assets::IconName;
use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_core::config::Config;
use vlite_tool_api::ToolIcon;

use crate::tool_registry;
use crate::tools;
use vlite_ui::{Palette, motion};

/// 窗口几何写盘的节流间隔。拖拽时为每帧都变，不节流会持续写盘。
const GEOM_SAVE_THROTTLE: std::time::Duration = std::time::Duration::from_millis(400);

/// 导航顺序：工作台 → 按启用工具动态生成的工具页 → 系统页。
///
/// 页面不再用写死的枚举变体：工具从注册表 descriptor 派生 `Page::Tool(id)`，
/// 新增或删掉工具时导航、快捷键、设置分区自动跟着变。
///
/// 文件关联不再是独立页面：它作为工具页里的第二个 tab 存在（见 `ToolTab`），
/// 侧栏不再为它单列一组。
pub(crate) fn pages() -> Vec<Page> {
    let mut pages = vec![Page::Dashboard];
    pages.extend(
        tool_registry::all_descriptors()
            .iter()
            .map(|d| Page::Tool(d.id)),
    );
    pages.push(Page::Settings);
    pages
}

/// 当前显示的页面
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Page {
    Dashboard,
    /// 某个已注册工具的入口页，载荷是 `ToolDescriptor.id`
    ///
    /// 页内两个 tab：工具入口 / 文件关联。tab 是窗口内的临时状态，
    /// 不参与页面路由，也不进配置——侧栏只认这一页。
    Tool(&'static str),
    Settings,
}

/// 工具页内的 tab。只活在窗口内，切走再回来默认回入口 tab；
/// 从侧栏底部状态卡 / hero「管理文件关联」进来时直达集成 tab。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum ToolTab {
    Entry,
    Integration,
}

impl Page {
    pub(crate) fn label(self) -> &'static str {
        match self {
            Page::Dashboard => "仪表盘",
            Page::Tool(id) => tool_registry::find(id).map(|d| d.name).unwrap_or("工具"),
            Page::Settings => "设置",
        }
    }

    /// 工具页主操作按钮文案；非工具页返回 `None`。
    pub(crate) fn action_label(self) -> Option<&'static str> {
        match self {
            Page::Tool(id) => tool_registry::find(id).map(|d| d.page.action_label),
            _ => None,
        }
    }

    /// 导航图标，Lucide 线条风格，尺寸随字号
    pub(crate) fn icon(self) -> IconName {
        match self {
            Page::Dashboard => IconName::LayoutDashboard,
            Page::Tool(id) => tool_registry::find(id)
                .map(|d| tools::icon_name(d.icon))
                .unwrap_or(IconName::File),
            Page::Settings => IconName::Settings,
        }
    }

    /// 持久化用的稳定标识。**不要用 `label()`**：中文显示名会随文案调整而变，
    /// 存进配置后旧值就对不上了。工具页用工具 id，与旧配置里的
    /// `"images"` / `"video"` 兼容。
    pub(crate) fn key(self) -> String {
        match self {
            Page::Dashboard => "dashboard".to_string(),
            Page::Tool(id) => id.to_string(),
            Page::Settings => "settings".to_string(),
        }
    }

    /// 从配置恢复页面。认不出的 key 一律回仪表盘，不让坏配置卡住启动。
    ///
    /// 旧版集成页的 key（`integration` / `integration:<id>`）映射到工具页，
    /// 不再有 `Page::Integration`。落回哪个 tab 由 `MainWindow::new` 按
    /// 原始 key 决定——`Page` 本身不携带 tab 状态。
    pub(crate) fn from_key(key: &str) -> Page {
        let legacy = key
            .strip_prefix("integration:")
            .and_then(tool_registry::find)
            .map(|d| Page::Tool(d.id))
            .or_else(|| {
                (key == "integration")
                    .then(|| pages().into_iter().find(|p| matches!(p, Page::Tool(_))))
                    .flatten()
            });
        legacy
            .or_else(|| pages().into_iter().find(|p| p.key() == key))
            .unwrap_or(Page::Dashboard)
    }

    /// 在导航里的下标。用于切页动画的 key——换页即换 key，动画会重新播放。
    pub(crate) fn index(self) -> usize {
        pages().iter().position(|p| *p == self).unwrap_or(0)
    }
}

/// 一个可显示在界面上的工具
#[derive(Clone)]
pub struct ToolEntry {
    pub id: &'static str,
    pub name: &'static str,
    pub description: &'static str,
    pub icon: ToolIcon,
    pub page: Page,
    pub installed: bool,
}

/// 设置页内的分区：**一个功能一块**，各管各的选项与快捷键。
///
/// 宿主固定两块（通用 / 主界面），工具分区按注册表 descriptor 动态生成：
/// 每个工具一块，装它自己声明的设置项、可重置状态与快捷键表。
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum SettingsSection {
    /// 外观与启动：全局，不归任何工具
    General,
    /// 主窗口自己的快捷键
    Host,
    /// 某个工具的设置分区，载荷是 `ToolDescriptor.id`
    Tool(&'static str),
}

impl SettingsSection {
    /// 分区顺序 = 左侧导航顺序：通用 → 主界面 → 按注册顺序排列的工具。
    pub(crate) fn all() -> Vec<SettingsSection> {
        let mut all = vec![SettingsSection::General, SettingsSection::Host];
        all.extend(
            tool_registry::all_descriptors()
                .iter()
                .map(|d| SettingsSection::Tool(d.id)),
        );
        all
    }

    pub(crate) fn label(self) -> &'static str {
        match self {
            SettingsSection::General => "通用",
            SettingsSection::Host => "主界面",
            SettingsSection::Tool(id) => tool_registry::find(id).map(|d| d.name).unwrap_or("工具"),
        }
    }
}

/// 主窗口状态
pub struct MainWindow {
    page: Page,
    /// 工具页当前 tab。窗口内临时状态：切走再回来默认回入口 tab，
    /// 只有从「管理文件关联」深链进来才直达集成 tab。
    pub(crate) tool_tab: ToolTab,
    /// 配置的内存副本。快捷键的录制流程在 `shortcuts.rs`（另一个模块），
    /// 所以这几个字段对 crate 内可见；改它们请走 `host.rs` / `shortcuts.rs`
    /// 里的方法，别在渲染函数里就地写。
    pub(crate) config: Config,
    tools: Vec<ToolEntry>,
    status: Vec<(String, String)>,
    /// 真正由本程序解析的扩展名数量。
    ///
    /// **不能**用 `status` 里的 ProgId 前缀来判断：UserChoice 写着 `VLite.*`
    /// 不等于系统真的用它（哈希被拒、UCPD 回滚都会让写入失效）。
    /// 以 `AssocQueryString` 的实际解析结果为准，且只在刷新时算一次，
    /// 避免每帧调用十几次 shell API。
    taken: usize,
    /// 与 `status` 一一对应：该扩展名当前是否真的解析到本程序
    status_ours: Vec<bool>,
    /// 底栏那一句提示。快捷键录制 / 冲突提示也走这里（见 `shortcuts.rs`）。
    pub(crate) message: Option<String>,
    /// 提示条自动消失的代次：每次新提示自增，旧定时器醒来对不上就不清空。
    pub(crate) toast_seq: u64,
    /// 是否显示"确认移除注册"对话框
    confirm_uninstall: bool,
    /// 是否已挂上"关闭时保存窗口几何"的钩子。
    /// `on_window_should_close` 每帧调用会重复注册，用这个标志确保只挂一次。
    bounds_hooked: bool,
    /// 上一次观察到的窗口位置 (x, y)，用于判断是否变化。尺寸固定，不参与比较。
    last_geom: Option<(f32, f32)>,
    /// 上次写盘时间，用于节流；拖动窗口时不会每帧都写
    last_geom_save: Option<std::time::Instant>,
    /// 当前悬停的工具卡片下标。hover 底色过渡需要知道"现在悬停在哪一个"。
    hover_card: Option<usize>,
    /// 当前悬停的最近文件下标
    hover_recent: Option<usize>,
    /// 每条最近文件是否已不存在（索引与 recent_files 对齐）
    ///
    /// 只在刷新时算一次：每帧对最多 20 条做 `exists()` 是没必要的磁盘 IO。
    missing_recent: Vec<bool>,
    /// 是否显示"清空最近记录"确认条
    confirm_clear_recent: bool,
    /// 设置页当前分区。只活在窗口内，不进配置：
    /// 它决定"打开设置时先看哪块"，而设置页每次都是从导航点进来的。
    pub(crate) settings_section: SettingsSection,
    /// 正在录制的那一条快捷键。`None` = 正常模式。
    ///
    /// 放在主窗口状态里而不是设置页局部：按键事件从根节点来，
    /// 渲染函数拿不到"下一次按键"。
    pub(crate) capture: Option<crate::shortcuts::Capture>,
    /// 全局 keystroke 拦截订阅。
    ///
    /// 录制时焦点还停在刚点过的「改」按钮上，元素树上的 `on_key_down`
    /// 走冒泡阶段，按键会被按钮 / 组件库先吃掉——表现为"点了改、按新键没反应"。
    /// 改到 App 的拦截阶段，并按窗口 id 过滤，避免抢走查看器的按键。
    /// `Subscription` 一 drop 就取消订阅，必须存在这里。
    keystroke_sub: Option<Subscription>,
    /// 页面滚动区的位置。
    ///
    /// 用普通 `overflow_y_scroll` + 这个句柄，不用 `overflow_scrollbar()`：
    /// 后者会额外套一层带双轴滚动和主题滚动条的包装，页面内容在那一层里
    /// 拿不到确定高度，超出的部分就被裁掉、滚也滚不动。查看器的帮助面板与
    /// 右键菜单也是这条路径，只有页面区一处用过包装版，出问题的正好是它。
    pub(crate) page_scroll: ScrollHandle,
    /// 设置页右侧内容的滚动位置。
    ///
    /// 设置页自己管滚动（左侧分区导航钉住不动），所以不能跟 `page_scroll`
    /// 共用：共用一个句柄时，切分区会把位置带到别的分区上，而且两个滚动区
    /// 会互相把对方的 offset 拉过去。
    pub(crate) settings_scroll: ScrollHandle,
}

/// 每行是否真的由本程序打开。
///
/// 只读 UserChoice 的 ProgId 不够：写入失效（哈希被拒、UCPD 回滚）时
/// ProgId 照样留在注册表里，界面会显示"已接管"而双击仍是别的程序。
fn compute_ours(status: &[(String, String)]) -> Vec<bool> {
    status
        .iter()
        .map(|(ext, _)| resolved_is_ours(ext))
        .collect()
}

/// 扩展名 → 我们自己的 ProgID（来自内置工具表，唯一真相源）
fn own_prog_id(ext: &str) -> Option<String> {
    tools::builtin_registrations()
        .into_iter()
        .find(|t| {
            t.extensions.iter().any(|e| {
                let normalized = e.trim_start_matches('.');
                format!(".{normalized}") == ext
            })
        })
        .map(|t| t.prog_id)
}

/// 系统当前是否把这个扩展名解析到本程序。
///
/// 这是唯一可信的成功判据：写 UserChoice 返回成功不代表系统采纳。
fn resolved_is_ours(ext: &str) -> bool {
    vlite_platform::fta::resolved_exe(ext)
        .map(|exe| exe.to_lowercase().contains("vlite"))
        .unwrap_or(false)
}

impl Render for MainWindow {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        self.install_hooks(window, cx);

        let p = Palette::new(&*cx);
        let page = self.page;
        let message = self.message.clone().unwrap_or_default();
        // 先拷一份句柄：下面链上还要 `&mut self` 渲染各页，
        // 直接写 `&self.page_scroll` 会把整个 self 冻住
        let page_scroll = self.page_scroll.clone();
        // 顶栏标题全部去掉：侧栏已标出当前页，页内再顶一行标题就是重复占位。
        // 省下的高度全给内容（设置页原本就没有顶栏，现在各页一致）。

        div()
            .size_full()
            .flex()
            .flex_col()
            .bg(p.bg)
            .text_color(p.text)
            // 整窗接收文件拖放（ROADMAP A1）
            .on_drop(
                cx.listener(|this, paths: &ExternalPaths, _window, cx| {
                    this.on_drop_paths(paths, cx)
                }),
            )
            // 兜底：拦截订阅正常情况下先处理并 stop_propagation，这里收不到；
            // 万一订阅没挂上，捕获阶段仍能接到按键，不至于整个快捷键失灵。
            .capture_key_down(cx.listener(|this, event: &KeyDownEvent, _window, cx| {
                let _ = this.on_key(&event.keystroke, cx);
            }))
            // 自绘标题栏，替代系统标题栏
            .child(vlite_ui::titlebar::app_titlebar(&p, "VLite", window))
            .child(self.render_content(window, cx, &p, page, page_scroll, message))
    }
}

impl MainWindow {
    /// 渲染前的一次性钩子：关窗保存 + 快捷键拦截。
    fn install_hooks(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        // 关闭窗口时把位置与尺寸写回配置，下次启动恢复（见 docs/DEV.md「无缝重启」）。
        // 钩子只能挂一次：每帧重复注册会叠加回调。
        if !self.bounds_hooked {
            self.bounds_hooked = true;
            let entity = cx.entity();
            window.on_window_should_close(&*cx, move |window, cx| {
                let bounds = window.window_bounds();
                // update 返回 ()，不需要接；实体已销毁时静默失败（窗口正在关）
                entity.update(cx, |this, _| this.persist_bounds(bounds));
                // true = 允许关闭
                true
            });
        }
        // 启动提示（首次接管结果 / 未接管提醒）由 `new` 直接写入、没经过
        // `show_message`，这里补上自动消失：否则它会一直盖住状态行右侧的
        // 「接管 / 还原」，看起来像那几个按钮点不动。
        if self.message.is_some() && self.toast_seq == 0 {
            self.toast_seq = 1;
            self.arm_toast_dismiss(1, cx);
        }
        // 关窗钩子挡不住强杀（cargo watch 重启），这里兜一层
        self.sync_geometry(window);

        // 快捷键走 App 的拦截阶段：录制时焦点在「改」按钮上，冒泡阶段的
        // `on_key_down` 收不到按键（见 `shortcuts::MainWindow::on_key`）。
        // 只在本窗口生效，且只有确认真的是快捷键时才阻断后续派发。
        if self.keystroke_sub.is_none() {
            let entity = cx.entity();
            let window_id = window.window_handle().window_id();
            self.keystroke_sub = Some(cx.intercept_keystrokes(
                move |event: &KeystrokeEvent, window, cx| {
                    if window.window_handle().window_id() != window_id {
                        return;
                    }
                    let handled =
                        cx.update_entity(&entity, |this, cx| this.on_key(&event.keystroke, cx));
                    if handled {
                        cx.stop_propagation();
                    }
                },
            ));
        }
    }

    /// 主内容：侧栏 + 当前页面 + 浮动提示。
    fn render_content(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
        p: &Palette,
        page: Page,
        page_scroll: ScrollHandle,
        message: String,
    ) -> impl IntoElement {
        let has_message = !message.is_empty();
        div()
            .flex_1()
            .min_h(px(0.))
            .flex()
            .flex_row()
            .child(self.render_sidebar(cx))
            .child(
                div()
                    // min_w(0) 是关键：否则长内容会把 flex 子项撑宽，挤掉同排元素
                    .flex_1()
                    .min_w(px(0.))
                    .h_full()
                    .relative()
                    .flex()
                    .flex_col()
                    .overflow_hidden()
                    .child(self.render_page_body(window, cx, page, page_scroll))
                    .when(has_message, |this| this.child(render_toast(p, message, cx))),
            )
    }

    /// 页面正文。设置页特判：它自带滚动，不能套淡入包装。
    fn render_page_body(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
        page: Page,
        page_scroll: ScrollHandle,
    ) -> AnyElement {
        if page == Page::Settings {
            // 设置页自己管滚动：左导航钉住，只有右侧内容滚，
            // 所以这里不套淡入包装——多一层就会挡住高度，
            // 右侧滚动容器拿不到可用高度，等于不滚。
            return div()
                .flex_1()
                .min_h(px(0.))
                .px_8()
                .py_6()
                .flex()
                .child(self.render_settings(cx))
                .into_any_element();
        }
        // 用统一原语：frame 的 overflow_hidden 让视口真正受限，内容 min_h_full
        // 短时填满、长时撑开；滚动条 overlay 由原语挂在 frame 上（见 scroll.rs）。
        vlite_ui::scroll::scrollable_y(
            div().flex_1().min_h(px(0.)),
            "page-scroll",
            &page_scroll,
            // 内边距放在内容上而非 frame：滚到底时底部留白跟着内容走（DESIGN.md 第 4 节）。
            // 切页淡入的 id 带页面索引，换页即换 key，动画重新播放（第 12 节）。
            div().px_8().pt_2().pb_8().child(
                div()
                    .child(self.render_page_switch(window, cx, page))
                    .with_animation(
                        ("page", page.index()),
                        Animation::new(motion::BASE).with_easing(motion::ease_out_cubic),
                        |el, delta| el.opacity(delta),
                    ),
            ),
        )
        .into_any_element()
    }

    /// 按页面分发正文。
    fn render_page_switch(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
        page: Page,
    ) -> AnyElement {
        match page {
            Page::Dashboard => self.render_dashboard(window, cx).into_any_element(),
            Page::Tool(id) => self.render_tool_page(id, window, cx).into_any_element(),
            // 上面的分支已经拦掉设置页，这里只为穷举
            Page::Settings => div().into_any_element(),
        }
    }
}

/// 主窗口右下角的浮动提示。
///
/// 替代原先常驻的 32px 底部消息条：没有消息时不再白占一行高度，
/// 有消息时浮在内容之上，点一下即可关掉。
fn render_toast(p: &Palette, message: String, cx: &mut Context<MainWindow>) -> impl IntoElement {
    motion::fade_slide_up(
        "host-toast",
        div()
            .id("host-toast")
            .occlude()
            .absolute()
            .right(px(24.))
            .bottom(px(24.))
            .max_w(px(480.))
            .flex()
            .items_center()
            .gap_3()
            .px_4()
            .py_3()
            .rounded(p.radius_card)
            .border_1()
            .border_color(p.border)
            .bg(p.surface)
            // 浮层才加阴影（DESIGN.md 第 5 节）：提示条浮在正文之上
            .shadow_md()
            .text_sm()
            .text_color(p.text)
            .cursor_pointer()
            .on_click(cx.listener(|this, _, _, cx| {
                this.message = None;
                cx.notify();
            }))
            .child(
                div()
                    .w(px(6.))
                    .h(px(6.))
                    .rounded_full()
                    .bg(p.brand)
                    .flex_shrink_0(),
            )
            // 文本必须自己吃剩余宽度并允许收缩，否则长路径会把提示条撑出窗口：
            // flex 子项的默认 min-width 是内容宽度，单行文本不会换行。
            .child(div().flex_1().min_w(px(0.)).line_clamp(4).child(message)),
        motion::FAST,
    )
}

#[cfg(test)]
mod tests {
    // 只引 Page/pages：`use super::*` 会把 gpui_kit 导出的 `test` 宏一起带进来，
    // 与内置的 #[test] 属性宏冲突（递归展开报错）。
    use super::{Page, SettingsSection, pages};

    /// 页面 key 必须能原样往返：它是配置持久化的唯一凭据。
    #[test]
    fn page_key_roundtrip() {
        for page in pages() {
            assert_eq!(Page::from_key(&page.key()), page);
        }
    }

    /// 坏配置不能让程序打不开：认不出的 key 一律回仪表盘。
    #[test]
    fn unknown_key_falls_back_to_dashboard() {
        assert_eq!(Page::from_key(""), Page::Dashboard);
        assert_eq!(Page::from_key("nonsense"), Page::Dashboard);
        // 显示名不是 key，不能拿来恢复
        assert_eq!(Page::from_key("设置"), Page::Dashboard);
    }

    /// 工具页按启用工具动态生成：仪表盘 → 全部工具页 → 设置。
    /// 文件关联不再是独立页面，而是工具页里的一个 tab。
    #[test]
    fn tool_pages_follow_enabled_tools() {
        let all = pages();
        let tool_count = crate::tool_registry::all_descriptors().len();
        assert_eq!(all.first(), Some(&Page::Dashboard));
        assert_eq!(all.last(), Some(&Page::Settings));
        assert_eq!(all.len(), tool_count + 2);

        #[cfg(feature = "tool-viewer")]
        {
            assert_eq!(Page::from_key("images"), Page::Tool("images"));
            // 旧集成页 key 落到工具页，tab 由 MainWindow::new 处理
            assert_eq!(Page::from_key("integration:images"), Page::Tool("images"));
        }
        #[cfg(feature = "tool-video")]
        {
            assert_eq!(Page::from_key("video"), Page::Tool("video"));
            assert_eq!(Page::from_key("integration:video"), Page::Tool("video"));
        }
        #[cfg(not(feature = "tool-viewer"))]
        assert_eq!(Page::from_key("images"), Page::Dashboard);
        #[cfg(not(feature = "tool-video"))]
        assert_eq!(Page::from_key("video"), Page::Dashboard);
    }

    /// 旧版单一「系统集成」页的 key 要能落到第一个工具页。
    #[test]
    fn legacy_integration_key_still_opens_a_tool_page() {
        #[cfg(any(feature = "tool-viewer", feature = "tool-video"))]
        assert!(matches!(Page::from_key("integration"), Page::Tool(_)));
        #[cfg(not(any(feature = "tool-viewer", feature = "tool-video")))]
        assert_eq!(Page::from_key("integration"), Page::Dashboard);
    }

    /// 设置分区同样由 descriptor 派生：通用 + 主界面 + 每个工具一块。
    #[test]
    fn settings_sections_follow_enabled_tools() {
        let sections = SettingsSection::all();
        assert_eq!(
            &sections[..2],
            &[SettingsSection::General, SettingsSection::Host]
        );
        let tools: Vec<SettingsSection> = sections[2..].to_vec();
        let expected: Vec<SettingsSection> = crate::tool_registry::all_descriptors()
            .iter()
            .map(|d| SettingsSection::Tool(d.id))
            .collect();
        assert_eq!(tools, expected);
        // 标签来自 descriptor 的显示名，不是宿主写死的中文
        for d in crate::tool_registry::all_descriptors() {
            assert_eq!(SettingsSection::Tool(d.id).label(), d.name);
        }
    }
}
