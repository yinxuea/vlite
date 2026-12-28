//! 主窗口状态与业务方法：配置、关联、最近文件与窗口几何。
//!
//! `MainWindow` 的字段与路由键定义在 `app.rs`，这里以跨文件 `impl` 块承载
//! 状态变更逻辑；页面渲染见 `pages/`。

use std::path::PathBuf;

use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_core::config::{Config, ThemeKind};
use vlite_platform::registry;
use vlite_tool_api::ToolSettingValue;

use crate::{tool_registry, tools};

use super::{
    GEOM_SAVE_THROTTLE, MainWindow, Page, SettingsSection, ToolTab, compute_ours, own_prog_id,
    resolved_is_ours,
};

/// 提示条停留时长：到点自动消失。
///
/// 提示条是右下角浮层，不自动消失会一直盖住下面的行内操作（"接管 / 还原"）。
const TOAST_LIFETIME: std::time::Duration = std::time::Duration::from_secs(4);

impl MainWindow {
    /// 新建主窗口。
    ///
    /// `config` 由调用方传入而不是自己再读一遍：启动时已经读过一次了，
    /// 重复读既慢又可能读到不一致的内容（读和写之间配置被改过）。
    pub fn new(notice: Option<String>, config: Config) -> Self {
        let installed = registry::installed_tools();
        let tools = tools::all_entries(&installed);
        let status = registry::status();
        let status_ours = compute_ours(&status);
        let taken = status_ours.iter().filter(|o| **o).count();
        // 重启后回到上次停留的页面，配合窗口位置恢复实现"无缝重启"
        let page = Page::from_key(&config.last_page);
        // 旧配置里停在集成页时，落到对应工具页的集成 tab，而不是丢回入口 tab。
        // 两条 legacy key：`integration`（第一个工具）与 `integration:<id>`。
        let tool_tab =
            if config.last_page == "integration" || config.last_page.starts_with("integration:") {
                ToolTab::Integration
            } else {
                ToolTab::Entry
            };
        let missing_recent: Vec<bool> = config.recent_files.iter().map(|p| !p.exists()).collect();

        // 设置页那个"启动时检查文件关联"开关，之前只存不用，是个死控件。
        // 现在真的检查：有未接管的类型就提示一次（不抢，抢是首次启动的事）。
        let message = notice.or_else(|| {
            (config.check_associations && taken < status.len()).then(|| {
                format!(
                    "{} 个文件类型未由 VLite 打开，可在集成页一键接管。",
                    status.len() - taken
                )
            })
        });

        Self {
            page,
            tool_tab,
            config,
            tools,
            status,
            taken,
            status_ours,
            message,
            toast_seq: 0,
            confirm_uninstall: false,
            bounds_hooked: false,
            last_geom: None,
            last_geom_save: None,
            hover_card: None,
            hover_recent: None,
            missing_recent,
            confirm_clear_recent: false,
            settings_section: SettingsSection::General,
            capture: None,
            keystroke_sub: None,
            page_scroll: ScrollHandle::new(),
            settings_scroll: ScrollHandle::new(),
        }
    }

    /// 刷新工具列表与文件关联状态。
    ///
    /// **不要在这里重读 `Config`**：调用方常常是先改了内存里的配置
    /// （记下接管前的备份、清掉还原后的备份）再调刷新，从磁盘重读会把
    /// 这次修改直接抹掉——表现就是"接管后无法还原"、"还原后记录还在"。
    /// 需要重读配置的地方（进入设置页、打开工具后）显式调 `reload_config`。
    pub(crate) fn refresh(&mut self) {
        let installed = registry::installed_tools();
        self.tools = tools::all_entries(&installed);
        self.status = registry::status();
        self.status_ours = compute_ours(&self.status);
        self.taken = self.status_ours.iter().filter(|o| **o).count();
        self.recheck_recents();
    }

    /// 同步落盘配置。
    ///
    /// 只在"下一步马上要读磁盘上的这份配置"时用（如卸载前还原默认程序
    /// 要读备份表），普通交互仍走后台线程的 `persist_config`。
    fn persist_config_sync(&self) {
        if let Err(e) = self.config.save() {
            vlite_core::log::error(format!("保存配置失败：{e}"));
        }
    }

    /// 显示一条提示，并安排几秒后自动消失。
    ///
    /// 每次显示递增代次：旧定时器醒来发现代次变了就不碰新提示。
    pub(crate) fn show_message(&mut self, message: impl Into<String>, cx: &mut Context<Self>) {
        self.message = Some(message.into());
        self.toast_seq = self.toast_seq.wrapping_add(1);
        let seq = self.toast_seq;
        self.arm_toast_dismiss(seq, cx);
        cx.notify();
    }

    /// 给第 `seq` 代提示挂一个到点自动消失的定时器。
    pub(crate) fn arm_toast_dismiss(&mut self, seq: u64, cx: &mut Context<Self>) {
        cx.spawn(async move |entity, cx| {
            cx.background_executor()
                .spawn(async move {
                    std::thread::sleep(TOAST_LIFETIME);
                })
                .await;
            let _ = entity.update(cx, |this, cx| {
                if this.toast_seq == seq && this.message.is_some() {
                    this.message = None;
                    cx.notify();
                }
            });
        })
        .detach();
    }

    pub(crate) fn set_page(&mut self, page: Page, cx: &mut Context<Self>) {
        // 离页回顶：句柄是整个页面区共用的，停在设置页底部再切到主界面，
        // 新页面会从半腰开始显示，看起来像"少了上半截"。
        if page != self.page {
            self.page_scroll.set_offset(point(px(0.), px(0.)));
        }
        // 离开设置页等于放弃这次录制：录制态挂在主窗口上，不清掉的话
        // 下次回到设置页会莫名其妙处于"按一个键就改键位"的状态。
        if page != Page::Settings {
            self.capture = None;
        }
        // 进设置页前重新读一次配置：查看器窗口里的开关（缩略图条 / 路径栏 /
        // 循环翻页）与快捷键修改都会写盘，宿主内存里那份副本不会自己更新，
        // 不重读就会把旧状态画出来，用户会以为设置没保存。
        if page == Page::Settings {
            self.reload_config();
        }
        self.page = page;
        // 进工具页默认回入口 tab；集成 tab 只由「管理文件关联」深链显式选中。
        // 放在这里而不是各调用点：侧栏点击 / 快捷键切页都会走 set_page。
        self.tool_tab = ToolTab::Entry;
        self.message = None;
        // 切页时清掉悬停索引：旧下标对新页面没有意义
        self.hover_card = None;
        self.hover_recent = None;
        // 页面选择立即落盘：崩溃或强杀也不会丢掉"上次在哪一页"
        let key = page.key();
        if self.config.last_page != key {
            self.config.last_page = key;
            self.persist_config();
        }
        cx.notify();
    }

    /// 切换工具页内的 tab。tab 是窗口内的临时状态：不写配置、不改 `page`，
    /// 也不走 `set_page`（否则会被重置回入口 tab）。
    pub(crate) fn set_tool_tab(&mut self, tab: ToolTab, cx: &mut Context<Self>) {
        if self.tool_tab == tab {
            return;
        }
        // tab 内容高度差别很大，沿用上一个 tab 的滚动位置会停在半腰。
        self.page_scroll.set_offset(point(px(0.), px(0.)));
        self.tool_tab = tab;
        cx.notify();
    }

    /// 从侧栏状态卡 / hero「管理文件关联」直达工具页的集成 tab。
    pub(crate) fn open_tool_integration(&mut self, tool_id: &'static str, cx: &mut Context<Self>) {
        self.set_page(Page::Tool(tool_id), cx);
        self.set_tool_tab(ToolTab::Integration, cx);
    }

    /// 重新读配置与最近文件的存在性。
    pub(crate) fn reload_config(&mut self) {
        self.config = Config::load();
        self.recheck_recents();
    }

    /// 统一的配置落盘路径：后台线程写盘，失败只进日志。
    ///
    /// 同步 `save` 带 fsync，机械盘上偶发秒级（本机实测尾延迟 1.2s）；
    /// 设置开关、页面切换、最近文件都不值得让 UI 线程等磁盘。
    pub(crate) fn persist_config(&mut self) {
        vlite_core::config::save_detached(self.config.clone());
    }

    /// 设置页里某个工具设置项被改了（开关 / 数值 / 选项统一走这里）。
    ///
    /// 按工具 descriptor 声明的设置项定位并写回 `Config`：宿主不认识任何
    /// 具体字段，新增工具设置不需要改这里。认不出的工具 / 设置项直接返回，
    /// 不写盘也不提示——静默比写坏配置好。
    pub(crate) fn set_tool_setting(
        &mut self,
        tool_id: &'static str,
        key: &'static str,
        value: ToolSettingValue,
        cx: &mut Context<Self>,
    ) {
        let Some(tool) = tool_registry::find(tool_id) else {
            return;
        };
        let Some(setting) = tool.settings.iter().find(|s| s.key == key) else {
            return;
        };
        setting.set_value(&mut self.config, value);
        // 改动要立刻响应：后台落盘，失败只进日志（同步 fsync 在 HDD 上会冻结 UI）
        self.persist_config();
        cx.notify();
    }

    /// 切换设置页分区。切分区等于放弃正在录制的那一条。
    pub(crate) fn set_settings_section(
        &mut self,
        section: SettingsSection,
        cx: &mut Context<Self>,
    ) {
        if self.settings_section == section {
            return;
        }
        self.capture = None;
        self.settings_section = section;
        self.message = None;
        // 换分区回顶：不同分区的内容长度差很多，停在旧位置会看到半截表
        self.settings_scroll.set_offset(point(px(0.), px(0.)));
        cx.notify();
    }

    /// 切换界面主题：落盘 + 立即生效。
    ///
    /// 主题是**全局**状态（`cx.theme()` 读的是全局 `Theme`），所以一次切换
    /// 会影响所有已开着的窗口——包括独立窗口的查看器。`Theme::change`
    /// 内部会刷新全部窗口，这里不用自己遍历。
    pub(crate) fn set_theme(&mut self, theme: ThemeKind, cx: &mut Context<Self>) {
        if self.config.theme == theme {
            return;
        }
        self.config.theme = theme;
        self.persist_config();

        // Theme::change 需要 `&mut App`，而这里是 `&mut Context<Self>`。
        // Context 本身就能解引用成 App，这样不用绕 Entity::update。
        let app: &mut gpui_kit::App = &mut *cx;
        vlite_ui::theme::apply(theme, app);
        cx.notify();
    }

    /// 关闭窗口时把位置写回配置。由 `on_window_should_close` 调用。
    ///
    /// 只存位置：窗口尺寸固定（`main.rs::MAIN_WINDOW`），存了也没法用。
    /// 取 origin 要走 `window_bounds()` 而不是 `window.bounds()`——后者的
    /// x 对客户区、y 对外框，坐标系不一致，往返会让窗口每次启动上移。
    pub(crate) fn persist_bounds(&mut self, bounds: WindowBounds) {
        let inner = bounds.get_bounds();
        self.config.window_pos = Some((inner.origin.x.as_f32(), inner.origin.y.as_f32()));
        self.persist_config();
    }

    /// 拖动期间的节流落盘：走后台线程，fsync 不占 UI。
    ///
    /// 关窗仍走上面的同步版——进程马上要退，后台队列来不及落盘。
    fn persist_bounds_detached(&mut self, bounds: WindowBounds) {
        let inner = bounds.get_bounds();
        self.config.window_pos = Some((inner.origin.x.as_f32(), inner.origin.y.as_f32()));
        vlite_core::config::save_detached(self.config.clone());
    }

    /// 渲染时顺带同步窗口位置。
    ///
    /// 为什么不能只靠关闭钩子：`cargo watch` 重启是强杀进程，不会触发
    /// `on_window_should_close`，只靠它的话开发期拖过的窗口位置一重启就丢。
    /// 这里按位置变化落盘，并用 400ms 节流避免拖拽时每帧写盘。
    pub(crate) fn sync_geometry(&mut self, window: &Window) {
        let bounds = window.window_bounds();
        let inner = bounds.get_bounds();
        let geom = (inner.origin.x.as_f32(), inner.origin.y.as_f32());
        if self.last_geom == Some(geom) {
            return;
        }
        self.last_geom = Some(geom);

        let due = self
            .last_geom_save
            .is_none_or(|t| t.elapsed() >= GEOM_SAVE_THROTTLE);
        if due {
            self.last_geom_save = Some(std::time::Instant::now());
            self.persist_bounds_detached(bounds);
        }
    }

    /// 只注册当前工具的文件关联。
    ///
    /// 集成页已经按工具拆开，注册按钮也必须只写入这一个工具的 ProgID 与
    /// 扩展名，不能在图片集成页把视频的关联一起注册了。
    pub(crate) fn on_install_tool(&mut self, tool_id: &'static str, cx: &mut Context<Self>) {
        let Some(registration) = tools::registration_for(tool_id) else {
            self.show_message("这个工具在当前构建中未启用。", cx);
            return;
        };
        let list = vec![registration];
        match registry::install(&list) {
            Ok(()) => {
                // 先刷新一次拿到刚写入清单里的扩展名，再决定要不要接管
                self.refresh();
                if self.config.aggressive_default {
                    let exts = list[0].extensions.clone();
                    let total = exts.len();
                    if total == 0 {
                        self.show_message("已注册文件关联。该工具没有可接管的文件类型。", cx);
                        cx.notify();
                        return;
                    }
                    let taken = self.take_over_exts(&exts);
                    self.refresh();
                    let msg = if taken == total {
                        format!("已注册并接管全部 {total} 个文件类型，双击直接打开。")
                    } else {
                        format!(
                            "已注册文件关联，已接管 {taken}/{total} 项，其余可点「设为默认程序」确认。"
                        )
                    };
                    self.show_message(msg, cx);
                } else {
                    self.show_message("已注册文件关联。还需在系统设置页确认默认程序。", cx);
                }
            }
            Err(e) => {
                self.show_message(
                    format!("注册失败: {e}。请确认当前账户有写入注册表的权限。"),
                    cx,
                );
            }
        }
        cx.notify();
    }

    /// 只移除当前工具的注册；备份表也只清这一个工具的扩展名。
    pub(crate) fn on_uninstall_tool(&mut self, tool_id: &'static str, cx: &mut Context<Self>) {
        // 卸载要读磁盘上的备份表来还原原默认程序；后台写盘可能还没落地，
        // 先同步保存一次，免得还原依据丢了。
        self.persist_config_sync();
        let Some(registration) = tools::registration_for(tool_id) else {
            self.confirm_uninstall = false;
            return;
        };
        match registry::uninstall_tool(&registration.prog_id) {
            Ok(()) => {
                for ext in &registration.extensions {
                    self.config.assoc_backup.remove(ext);
                }
                self.persist_config();
                self.refresh();
                self.show_message("已移除本工具的注册，被接管的默认程序已还原。", cx);
            }
            Err(e) => self.show_message(format!("移除失败: {e}。可稍后重试。"), cx),
        }
        self.confirm_uninstall = false;
        cx.notify();
    }

    /// 打开系统默认应用设置页。
    ///
    /// 不能直接把扩展名改成默认：Windows 把用户选择锁在 `FileExts\<ext>\UserChoice`
    /// 并带校验哈希，程序改写会被判定为劫持。所以这里只做两件事——
    /// 能自动生效的（无人占用的扩展名）在注册时已经生效，剩下的把用户
    /// 送到设置页对应位置，让他点一次。详见 `registry` 模块文档。
    /// 设为默认程序。
    ///
    /// 两条路：
    /// 1. `aggressive_default` 开启 → 直接写 `UserChoice`（非官方，见 `vlite_platform::fta`）。
    /// 2. 关闭或失败 → 打开系统设置页，由用户点一次（官方唯一路径）。
    ///
    /// 不能假装成功：写入成功不等于系统采纳（哈希不匹配或 UCPD 回滚都会静默丢弃），
    /// 所以结果一律以 `AssocQueryString` 的实际解析为准，不信自己的返回值。
    pub(crate) fn on_defaults(&mut self, cx: &mut Context<Self>) {
        let total = self.status.len();
        if total == 0 {
            self.show_message("还没有注册文件关联，请先点「注册文件关联」。", cx);
            return;
        }

        if self.config.aggressive_default {
            let taken = self.take_over_associations();
            self.refresh();
            let msg = if taken == total {
                format!("已接管全部 {total} 个文件类型，双击直接打开。")
            } else {
                let _ = registry::open_defaults();
                format!("已接管 {taken}/{total} 项，其余被系统拒绝，请在设置页手动确认。")
            };
            self.show_message(msg, cx);
            return;
        }

        let taken = self.taken_count();
        if taken == total {
            self.show_message("所有关联的文件类型都已由 VLite 打开，无需再设置。", cx);
            return;
        }

        match registry::open_defaults() {
            Ok(()) => self.show_message(
                "已打开系统设置页。Windows 不允许程序代改默认程序，请在页面上点一次「设为默认」。",
                cx,
            ),
            Err(e) => self.show_message(format!("打开失败: {e}。可手动进入 设置 > 默认应用。"), cx),
        }
    }

    /// 只接管当前工具的文件类型。集成页按工具拆开后，「设为默认程序」
    /// 不应把其他工具的扩展名一起接管。
    pub(crate) fn on_defaults_tool(&mut self, tool_id: &'static str, cx: &mut Context<Self>) {
        let Some(registration) = tools::registration_for(tool_id) else {
            self.show_message("这个工具在当前构建中未启用。", cx);
            return;
        };
        let exts = registration.extensions;
        let total = exts.len();
        if total == 0 {
            self.show_message("该工具没有可接管的文件类型。", cx);
            return;
        }

        if self.config.aggressive_default {
            let taken = self.take_over_exts(&exts);
            self.refresh();
            let msg = if taken == total {
                format!("已接管本工具全部 {total} 个文件类型，双击直接打开。")
            } else {
                let _ = registry::open_defaults();
                format!("已接管 {taken}/{total} 项，其余被系统拒绝，请在设置页手动确认。")
            };
            self.show_message(msg, cx);
            return;
        }

        if exts.iter().all(|ext| resolved_is_ours(ext)) {
            self.show_message("本工具关联的文件类型都已由 VLite 打开，无需再设置。", cx);
            return;
        }

        match registry::open_defaults() {
            Ok(()) => self.show_message(
                "已打开系统设置页。Windows 不允许程序代改默认程序，请在页面上点一次「设为默认」。",
                cx,
            ),
            Err(e) => self.show_message(format!("打开失败: {e}。可手动进入 设置 > 默认应用。"), cx),
        }
    }

    /// 逐个扩展名尝试写入 UserChoice，返回成功接管数。
    ///
    /// 每一项写完后都问一次系统"现在谁打开这个扩展名"——只有解析到本程序才算成功。
    pub(crate) fn take_over_associations(&mut self) -> usize {
        let exts: Vec<String> = self.status.iter().map(|(ext, _)| ext.clone()).collect();
        self.take_over_exts(&exts)
    }

    /// 接管指定的扩展名（可以是全局清单，也可以只是某个工具的子集）。
    fn take_over_exts(&mut self, exts: &[String]) -> usize {
        let mut taken = 0;

        for ext in exts {
            let Some(prog_id) = own_prog_id(ext) else {
                continue;
            };

            // 已经解析到我们：无需重写，也避免反复刷新键时间
            if resolved_is_ours(ext) {
                taken += 1;
                continue;
            }

            // take_over 会返回被顶掉的原 ProgID，记下来才能"还原
            match vlite_platform::fta::take_over(ext, &prog_id) {
                Ok(previous) => {
                    if let Some(prev) = previous {
                        self.config.assoc_backup.insert(ext.clone(), prev);
                    }
                    if resolved_is_ours(ext) {
                        taken += 1;
                    } else {
                        vlite_core::log::warn(format!("接管 {ext} 后系统仍未采纳"));
                    }
                }
                Err(e) => vlite_core::log::warn(format!("接管 {ext} 失败：{e}")),
            }
        }

        // 备份表变了，必须落盘——否则重启后就没有还原依据。
        // 用同步写：接管完可能马上点"移除注册"，那时要读的就是这份备份。
        self.persist_config_sync();
        taken
    }

    /// 把某个扩展名还原成接管前的程序。
    ///
    /// 有备份记录就写回原 ProgID；没有记录（旧版本接管时没记、或系统本来
    /// 没设默认）就撤掉本应用在该扩展名上的登记，让 Windows 回落到系统默认。
    pub(crate) fn restore_association(&mut self, ext: &str, cx: &mut Context<Self>) {
        let Some(previous) = self.config.assoc_backup.get(ext).cloned() else {
            self.release_association(ext, cx);
            return;
        };

        match vlite_platform::fta::set_default(ext, &previous) {
            Ok(_) => {
                self.config.assoc_backup.remove(ext);
                self.refresh();
                self.persist_config_sync();
                self.show_message(format!("已将 {ext} 还原为 {previous}"), cx);
            }
            Err(e) => {
                self.show_message(format!("还原 {ext} 失败：{e}"), cx);
            }
        }
    }

    /// 没有备份记录时的还原：解除 VLite 在该扩展名上的全部登记。
    fn release_association(&mut self, ext: &str, cx: &mut Context<Self>) {
        match registry::release_extension(ext) {
            Ok(()) => {
                self.refresh();
                self.persist_config_sync();
                self.show_message(format!("已取消 {ext} 的接管，系统将使用默认程序"), cx);
            }
            Err(e) => self.show_message(format!("还原 {ext} 失败：{e}"), cx),
        }
    }

    /// 单个扩展名的接管（集成页行内操作）。
    pub(crate) fn take_over_one(&mut self, ext: &str, cx: &mut Context<Self>) {
        let Some(prog_id) = own_prog_id(ext) else {
            self.show_message(format!("{ext} 没有对应的内置工具"), cx);
            return;
        };

        match vlite_platform::fta::take_over(ext, &prog_id) {
            Ok(previous) => {
                if let Some(prev) = previous {
                    self.config.assoc_backup.insert(ext.to_string(), prev);
                }
                // 之前可能「还原」撤掉过扩展名级登记，接管时一并补回
                if let Err(e) = registry::reregister_extension(ext) {
                    vlite_core::log::warn(format!("补登记 {ext} 失败：{e}"));
                }
                self.refresh();
                // 刷新完立刻把备份写死，之后「还原」才有依据
                self.persist_config_sync();
                let msg = if resolved_is_ours(ext) {
                    format!("已接管 {ext}")
                } else {
                    format!("{ext} 写入后被系统拒绝（策略限制），可到设置页确认")
                };
                self.show_message(msg, cx);
            }
            Err(e) => self.show_message(format!("接管 {ext} 失败：{e}"), cx),
        }
    }

    pub(crate) fn on_open_tool(
        &mut self,
        page: Page,
        _window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        match page {
            Page::Tool(id) => {
                // 对话框与最近文件写入都在工具的 descriptor.open(None) 里；
                // 返回后同步内存中的配置，最近列表当次就能看到新打开的文件。
                let app: &mut gpui_kit::App = &mut *cx;
                tool_registry::open(id, None, app);
                self.config = Config::load();
                self.recheck_recents();
                cx.notify();
            }
            _ => self.set_page(page, cx),
        }
    }

    pub(crate) fn on_open_recent(&mut self, path: PathBuf, cx: &mut Context<Self>) {
        self.config.add_recent(path.clone());
        self.persist_config();
        self.recheck_recents();
        let app: &mut gpui_kit::App = &mut *cx;
        match tools::tool_for(&path) {
            Some(id) => tool_registry::open(id, Some(&path), app),
            None => {
                self.show_message(
                    format!("没有能打开该文件的工具：{}", path.to_string_lossy()),
                    cx,
                );
            }
        }
        cx.notify();
    }

    /// 重新计算"哪些最近文件已经不在了"。列表变动后必须调。
    pub(crate) fn recheck_recents(&mut self) {
        self.missing_recent = self
            .config
            .recent_files
            .iter()
            .map(|p| !p.exists())
            .collect();
    }

    /// 点击最近条目：文件还在就打开，不在了就提示——不静默失败。
    pub(crate) fn on_recent_clicked(&mut self, path: PathBuf, idx: usize, cx: &mut Context<Self>) {
        if self.missing_recent.get(idx).copied().unwrap_or(false) {
            self.show_message(
                format!(
                    "文件已不存在：{}（可用「移除」清理这条记录）",
                    path.to_string_lossy()
                ),
                cx,
            );
            return;
        }
        self.on_open_recent(path, cx);
    }

    pub(crate) fn remove_recent(&mut self, idx: usize, cx: &mut Context<Self>) {
        if idx < self.config.recent_files.len() {
            self.config.recent_files.remove(idx);
            self.persist_config();
            self.recheck_recents();
            // 悬停下标失效，否则会高亮到别的条目
            self.hover_recent = None;
        }
        cx.notify();
    }

    pub(crate) fn clear_recents(&mut self, cx: &mut Context<Self>) {
        self.config.recent_files.clear();
        self.recheck_recents();
        self.hover_recent = None;
        self.confirm_clear_recent = false;
        self.persist_config();
        self.show_message("已清空最近打开记录（文件本身未删除）。", cx);
    }

    /// 主窗口接收文件拖放：取第一个能打开的文件交给对应工具；没有则提示。
    pub(crate) fn on_drop_paths(&mut self, paths: &ExternalPaths, cx: &mut Context<Self>) {
        match paths.0.iter().find(|p| tools::openable(p)).cloned() {
            Some(path) => {
                self.on_open_recent(path, cx);
                self.message = None;
                cx.notify();
            }
            None => {
                self.show_message("拖入的内容里没有可打开的文件。", cx);
            }
        }
    }

    /// 已接管的文件类型数量
    pub(crate) fn taken_count(&self) -> usize {
        self.taken
    }
}
