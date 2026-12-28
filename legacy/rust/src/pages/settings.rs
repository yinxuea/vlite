//! 设置页：**按功能分区**，一个功能一块，各管各的选项与快捷键。
//!
//! 为什么分区：快捷键按作用域分家之后（主界面 / 各工具 / 以后的工具），
//! 全铺在一页要滚两屏，找个选项得先读完整页。左侧分区导航让每块只装
//! 自己那一套，也顺带把"这个设置影响谁"写在卡片说明里。
//!
//! 快捷键表不是手抄的：主界面读 `crate::shortcuts::host_shortcuts()`，工具读
//! descriptor 里声明的表。设置项同理——宿主只按 descriptor 的 `settings` /
//! `resets` 渲染，不认识任何具体工具字段；抄一份的话，改了键位或开关忘了改
//! 文档，用户看到的就是错的。

use gpui_kit::component::radio::Radio;
use gpui_kit::component::switch::Switch;
use gpui_kit::prelude::*;
use gpui_kit::*;

use vlite_core::config::ThemeKind;
use vlite_tool_api::shortcuts::{ShortcutDef, pretty};
use vlite_tool_api::{
    ToolDescriptor, ToolReset, ToolSetting, ToolSettingControl, ToolSettingValue,
};
use vlite_ui::Palette;
use vlite_ui::primitives::{card, card_col, card_title, divider, hint};

use crate::app::{MainWindow, SettingsSection};
use crate::shortcuts as host_keys;
use crate::tool_registry;

/// 左侧分区导航宽度：紧凑一档，够放"图片查看器"五个字又不占内容的地方。
const NAV_WIDTH: f32 = 132.;

impl MainWindow {
    pub(crate) fn render_settings(&mut self, cx: &mut Context<Self>) -> impl IntoElement {
        let p = Palette::new(&*cx);
        let section = self.settings_section;
        // 先拷句柄：下面链上还要 `&mut self` 渲染内容
        let scroll = self.settings_scroll.clone();

        let content = match section {
            SettingsSection::General => self.render_settings_general(p, cx).into_any_element(),
            SettingsSection::Host => self.render_settings_host(p, cx).into_any_element(),
            SettingsSection::Tool(id) => self.render_settings_tool(id, p, cx).into_any_element(),
        };

        div()
            // 吃满宽度；高度不声明，靠父级 stretch 撑满——声明 `h_full`
            // 反而会在高度不确定时塌成 0
            .flex_1()
            .min_w(px(0.))
            .min_h(px(0.))
            .flex()
            .gap_6()
            .child(self.render_settings_nav(p, cx))
            // 用统一原语：frame 占满右列并受限（flex_1 + min_w/h(0)），
            // 只有这一列滚，左导航是兄弟节点钉在原地。
            .child(vlite_ui::scroll::scrollable_y(
                div().flex_1().min_w(px(0.)).min_h(px(0.)),
                "settings-scroll",
                &scroll,
                div().flex().flex_col().gap_6().child(content),
            ))
    }

    /// 左侧分区导航。选中态与主侧栏同一套语言：品牌淡底 + 品牌文字。
    fn render_settings_nav(&mut self, p: Palette, cx: &mut Context<Self>) -> Div {
        let mut col = div()
            .w(px(NAV_WIDTH))
            .flex_shrink_0()
            .flex()
            .flex_col()
            .gap_1();

        // 用 `into_iter` 拿值而不是 `.iter()` 拿引用：引用活不过 `listener`
        // 要求的 'static，而且这里本来就只需要值。
        for (i, picked) in SettingsSection::all().into_iter().enumerate() {
            let active = picked == self.settings_section;
            // 悬停色先拷出来：`hover` 的回调要求 'static，闭包里不能再借 `&Palette`
            let hover_bg = p.surface_alt;
            let hover_ink = p.text;
            col = col.child(
                div()
                    .id(("settings-nav", i))
                    .px_3()
                    .py_2()
                    .rounded(p.radius_control)
                    .text_sm()
                    .cursor_pointer()
                    .bg(if active { p.brand_soft } else { p.bg })
                    .text_color(if active { p.brand } else { p.text_muted })
                    .when(active, |this| this.font_weight(FontWeight::MEDIUM))
                    .when(!active, move |this| {
                        this.hover(move |s| s.bg(hover_bg).text_color(hover_ink))
                    })
                    .on_click(
                        cx.listener(move |this, _, _, cx| this.set_settings_section(picked, cx)),
                    )
                    .child(picked.label()),
            );
        }

        col
    }

    /// 通用：外观、启动与全局维护信息。全局项，不归任何工具。
    fn render_settings_general(&mut self, p: Palette, cx: &mut Context<Self>) -> Div {
        div()
            .flex()
            .flex_col()
            .gap_6()
            .child(self.render_theme_card(&p, cx))
            .child(self.render_startup_card(&p, cx))
            .child(self.maintenance_card(&p, cx))
    }

    /// 外观卡片：全局主题二选一。
    fn render_theme_card(&self, p: &Palette, cx: &mut Context<Self>) -> Div {
        let theme = self.config.theme;
        card_col(p)
            .child(card_title(p, "外观"))
            .child(hint(
                p,
                "主题是全局的：切换后主界面与所有已打开的查看器一起变。",
            ))
            .child(
                div()
                    .flex()
                    .items_center()
                    .justify_between()
                    .child(div().text_sm().text_color(p.text).child("界面主题"))
                    // 两个互斥选项用 Radio，不用 Switch：
                    // 开关表达"开/关"，主题是"二选一"，
                    // 开关关掉之后到底是浅色还是深色会变得不可知。
                    //
                    // Radio 只在"点未选中的那个"时回调，且回调值恒为 true
                    // （gpui-base/src/radio.rs: 回调挂在 `!checked` 分支上）。
                    // 所以这里不判断回调值，直接按被点的那个选项设置。
                    .child(
                        div()
                            .flex()
                            .gap_4()
                            .child(
                                Radio::new("theme-light")
                                    .label("浅色")
                                    .checked(theme == ThemeKind::Light)
                                    .accessibility_label("浅色主题")
                                    .on_click(cx.listener(|this, _next: &bool, _, cx| {
                                        this.set_theme(ThemeKind::Light, cx);
                                    })),
                            )
                            .child(
                                Radio::new("theme-dark")
                                    .label("深色")
                                    .checked(theme == ThemeKind::Dark)
                                    .accessibility_label("深色主题")
                                    .on_click(cx.listener(|this, _next: &bool, _, cx| {
                                        this.set_theme(ThemeKind::Dark, cx);
                                    })),
                            ),
                    ),
            )
    }

    /// 启动卡片：检查关联 + 自动接管。
    fn render_startup_card(&self, p: &Palette, cx: &mut Context<Self>) -> Div {
        card_col(p)
            .child(card_title(p, "启动"))
            .child(
                div()
                    .flex()
                    .items_center()
                    .justify_between()
                    .child(
                        div()
                            .text_sm()
                            .text_color(p.text)
                            .child("启动时检查文件关联"),
                    )
                    .child(
                        Switch::new("check-toggle")
                            .checked(self.config.check_associations)
                            .accessibility_label("启动时检查文件关联")
                            .on_click(cx.listener(|this, next: &bool, _, cx| {
                                this.config.check_associations = *next;
                                this.persist_config();
                                cx.notify();
                            })),
                    ),
            )
            .child(self.aggressive_row(p, cx))
    }

    /// 「自动接管默认程序」行：带代价说明。
    fn aggressive_row(&self, p: &Palette, cx: &mut Context<Self>) -> Div {
        div()
            .flex()
            .items_center()
            .justify_between()
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_1()
                    .child(div().text_sm().text_color(p.text).child("自动接管默认程序"))
                    // 非官方路径，必须让用户知道代价（DEV.md 4.2）
                    .child(hint(
                        p,
                        "用 UserChoice 直接写入，可能与系统策略冲突，失败会自动回退到设置页。",
                    )),
            )
            .child(
                Switch::new("aggressive-default-toggle")
                    .checked(self.config.aggressive_default)
                    .accessibility_label("自动接管默认程序")
                    .on_click(cx.listener(|this, next: &bool, _, cx| {
                        this.config.aggressive_default = *next;
                        this.persist_config();
                        cx.notify();
                    })),
            )
    }

    /// 主界面：只管主窗口自己的键位。
    fn render_settings_host(&mut self, p: Palette, cx: &mut Context<Self>) -> Div {
        // 页面切换键位随启用工具动态生成，先拷成局部表再进 builder
        let defs = host_keys::host_shortcuts();
        div().flex().flex_col().gap_6().child(
            card_col(&p)
                .child(card_title(&p, "主界面快捷键"))
                .child(hint(
                    &p,
                    "这一套只在主窗口里生效。图片查看器有它自己的键位，两处互不影响——\
                         同一个 T 在查看器里是缩略图条，在这里可以什么都不是。",
                ))
                .child(divider(&p))
                .child(self.render_shortcut_rows(host_keys::SCOPE, &defs, p, cx))
                .child(hint(&p, "点「改」后按下新键即生效；同一个功能内不能重复。")),
        )
    }

    /// 某个工具的设置分区：设置项 + 可重置状态 + 快捷键表，全部来自 descriptor。
    fn render_settings_tool(
        &mut self,
        tool_id: &'static str,
        p: Palette,
        cx: &mut Context<Self>,
    ) -> Div {
        let Some(tool) = tool_registry::find(tool_id) else {
            return card(&p)
                .flex()
                .flex_col()
                .gap_2()
                .child(card_title(&p, "工具未启用"))
                .child(hint(&p, "当前构建没有包含该工具，所以没有可配置项。"));
        };

        let mut col = div().flex().flex_col().gap_6();
        if !tool.settings.is_empty() {
            col = col.child(self.tool_settings_card(&p, cx, &tool));
        }
        if !tool.resets.is_empty() {
            col = col.child(self.tool_resets_card(&p, cx, &tool));
        }
        if !tool.shortcuts.is_empty() {
            col = col.child(self.tool_shortcuts_card(&p, cx, &tool));
        }
        col
    }

    /// 工具设置项卡片：按 descriptor 声明的顺序逐行渲染开关。
    fn tool_settings_card(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        tool: &ToolDescriptor,
    ) -> Div {
        let mut col = card(p)
            .flex()
            .flex_col()
            .gap_2()
            .child(card_title(p, format!("{} 行为", tool.name)));
        for setting in tool.settings {
            col = col.child(self.setting_row(p, cx, tool.id, setting));
        }
        col
    }

    /// 工具可重置状态卡片：显示当前记忆值 + 一键恢复默认。
    fn tool_resets_card(&self, p: &Palette, cx: &mut Context<Self>, tool: &ToolDescriptor) -> Div {
        let mut col = card_col(p).child(card_title(p, "维护"));
        for reset in tool.resets {
            col = col.child(self.reset_row(p, cx, reset));
        }
        col
    }

    /// 一条可重置状态：标签 / 当前值 / 重置按钮。
    fn reset_row(&self, p: &Palette, cx: &mut Context<Self>, reset: &ToolReset) -> Div {
        let key = reset.key;
        let reset_fn = reset.reset;
        self.maintenance_row(
            p,
            reset.label,
            (reset.value)(&self.config),
            maintenance_action(cx, p, key, "重置", move |this, cx| {
                reset_fn(&mut this.config);
                this.persist_config();
                cx.notify();
            }),
        )
    }

    /// 工具快捷键卡片：作用域、说明与键位表都来自 descriptor。
    fn tool_shortcuts_card(
        &mut self,
        p: &Palette,
        cx: &mut Context<Self>,
        tool: &ToolDescriptor,
    ) -> Div {
        let scope = tool.scope;
        let shortcuts = tool.shortcuts;
        let note = tool.shortcut_note;
        card_col(p)
            .child(card_title(p, format!("{} 快捷键", tool.name)))
            .child(hint(p, note))
            .child(divider(p))
            .child(self.render_shortcut_rows(scope, shortcuts, *p, cx))
            .child(hint(p, "点「改」后按下新键即生效；同一个功能内不能重复。"))
    }

    /// 一行设置项：左侧「标题 + 说明」，右侧按控件类型渲染。
    ///
    /// 说明与标题**同一行**，不另起一行。原先每项都是"标题一行 + 说明一行"，
    /// 五个开关叠起来光这张卡就占 280px，快捷键表直接被挤到折叠线以下，
    /// 进来得先滚一屏才看得到要改的东西。
    ///
    /// 说明用 `min_w(0)` + `truncate()` 兜底：窗口变窄时先省略说明，
    /// 标题始终完整——标题说的是"这一项是什么"，说明只是补充。
    fn setting_row(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        tool_id: &'static str,
        setting: &ToolSetting,
    ) -> Div {
        let control = self.setting_control(p, cx, tool_id, setting);
        div()
            .flex()
            .items_center()
            .justify_between()
            .gap_4()
            .py_1()
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_3()
                    .min_w(px(0.))
                    .child(
                        div()
                            .text_sm()
                            .text_color(p.text)
                            // 标题不参与收缩：说明被省略可以，标题被切掉就不知道是什么了
                            .flex_shrink_0()
                            .child(setting.label),
                    )
                    .child(hint(p, setting.note).min_w(px(0.)).truncate()),
            )
            .child(control)
    }

    /// 按 descriptor 声明的控件类型渲染右侧控件。
    fn setting_control(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        tool_id: &'static str,
        setting: &ToolSetting,
    ) -> AnyElement {
        match setting.control {
            ToolSettingControl::Toggle { .. } => {
                let checked = matches!(setting.value(&self.config), ToolSettingValue::Toggle(true));
                let key = setting.key;
                Switch::new(key)
                    .checked(checked)
                    .accessibility_label(setting.label)
                    .on_click(cx.listener(move |this, next: &bool, _, cx| {
                        this.set_tool_setting(tool_id, key, ToolSettingValue::Toggle(*next), cx)
                    }))
                    .into_any_element()
            }
            ToolSettingControl::Number { .. } => {
                self.number_setting_control(p, cx, tool_id, setting)
            }
            ToolSettingControl::Choice { choices, .. } => {
                self.choice_setting_control(cx, tool_id, setting, choices)
            }
        }
    }

    /// 数值设置：`− 当前值 +` 步进器，值夹在 descriptor 声明的上下限内。
    fn number_setting_control(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        tool_id: &'static str,
        setting: &ToolSetting,
    ) -> AnyElement {
        let ToolSettingControl::Number {
            min,
            max,
            step,
            unit,
            ..
        } = setting.control
        else {
            return div().into_any_element();
        };
        let current = match setting.value(&self.config) {
            ToolSettingValue::Number(v) => v,
            _ => min,
        };
        let key = setting.key;
        let lower = (current - step).clamp(min, max);
        let upper = (current + step).clamp(min, max);
        let text = format_setting_number(current, step, unit);
        div()
            .flex()
            .items_center()
            .gap_2()
            .child(stepper_button(
                p,
                cx,
                (key, 0_usize),
                "−",
                move |this, cx| {
                    this.set_tool_setting(tool_id, key, ToolSettingValue::Number(lower), cx)
                },
            ))
            .child(
                div()
                    .text_sm()
                    .text_color(p.text)
                    .flex_shrink_0()
                    .child(text),
            )
            .child(stepper_button(
                p,
                cx,
                (key, 1_usize),
                "+",
                move |this, cx| {
                    this.set_tool_setting(tool_id, key, ToolSettingValue::Number(upper), cx)
                },
            ))
            .into_any_element()
    }

    /// 互斥选项：Radio 只表达"多选一"，不用 Switch。
    fn choice_setting_control(
        &self,
        cx: &mut Context<Self>,
        tool_id: &'static str,
        setting: &ToolSetting,
        choices: &'static [vlite_tool_api::ToolChoice],
    ) -> AnyElement {
        let current = match setting.value(&self.config) {
            ToolSettingValue::Choice(id) => id,
            _ => "",
        };
        let key = setting.key;
        let mut row = div().flex().items_center().gap_4();
        for (i, choice) in choices.iter().enumerate() {
            let choice_id = choice.id;
            let label = choice.label;
            row = row.child(
                Radio::new((key, i))
                    .label(label)
                    .checked(current == choice_id)
                    .accessibility_label(label)
                    .on_click(cx.listener(move |this, _next: &bool, _, cx| {
                        this.set_tool_setting(tool_id, key, ToolSettingValue::Choice(choice_id), cx)
                    })),
            );
        }
        row.into_any_element()
    }

    /// 全局维护信息卡片：配置与日志的具体路径。
    /// 这些都是"重启仍生效"的持久化状态，放在设置里让用户看得见。
    fn maintenance_card(&self, p: &Palette, cx: &mut Context<Self>) -> Div {
        let config_path = vlite_core::config_path();
        let log_path = vlite_core::log::log_path();
        // 位置随 exe 走，所以同一份程序换个地方放，路径就跟着变。
        // 落进系统目录只有一种原因：exe 所在目录不可写（比如装在
        // Program Files）。这一行就是把"为什么不在我放的地方"当场答掉。
        let where_hint = if vlite_core::data_dir_is_portable() {
            "配置与日志就放在 exe 同级目录，整个文件夹拷走即可带走设置。"
        } else {
            "exe 所在目录不可写（例如装在 Program Files），已回退到系统目录。"
        };
        let config_for = config_path.clone();
        let log_for = log_path.clone();
        card_col(p)
            .child(card_title(p, "维护"))
            .child(hint(p, where_hint))
            .child(self.maintenance_row(
                p,
                "配置文件",
                config_path.to_string_lossy().to_string(),
                maintenance_action(cx, p, "maintenance-config", "打开", move |_, _| {
                    let _ = vlite_platform::shell::reveal(&config_for);
                }),
            ))
            .child(self.maintenance_row(
                p,
                "运行日志",
                log_path.to_string_lossy().to_string(),
                maintenance_action(cx, p, "maintenance-log", "打开", move |_, _| {
                    let _ = vlite_platform::shell::reveal(&log_for);
                }),
            ))
    }

    /// 维护信息的一行：标签 / 值 / 行内动作。
    fn maintenance_row(
        &self,
        p: &Palette,
        label: &'static str,
        value: String,
        action: AnyElement,
    ) -> Div {
        div()
            .flex()
            .items_center()
            .gap_3()
            .child(
                div()
                    .text_sm()
                    .text_color(p.text)
                    .flex_shrink_0()
                    .child(label),
            )
            .child(
                div()
                    .text_xs()
                    .text_color(p.text_muted)
                    .min_w(px(0.))
                    .truncate()
                    .child(value),
            )
            .child(action)
    }

    /// 一个作用域的快捷键表：每行「动作 · 当前键位 · 改 · 重置」。
    ///
    /// 录制条画在表格顶部而不是弹窗：用户刚点的行就在眼前，
    /// 不需要再找一遍"我要改的是哪一条"。
    fn render_shortcut_rows(
        &mut self,
        scope: &'static str,
        defs: &[ShortcutDef],
        p: Palette,
        cx: &mut Context<Self>,
    ) -> Div {
        // 行内操作文字先拷出来：`hover` 回调要求 'static，闭包里不能再借 `&Palette`。
        // 用 `link` 而不是 `accent`：后者是悬停**底色**，亮色主题下是近白色，
        // 当文字用等于隐形。
        let link = p.link;
        let alt = p.surface_alt;
        let danger = p.danger;

        let mut col = div().flex().flex_col().gap_1();
        if let Some(recording) = self.capture.filter(|c| c.scope == scope) {
            col = col.child(recording_banner(&p, recording.label));
        }

        for (i, def) in defs.iter().enumerate() {
            col = col.child(self.shortcut_row(&p, cx, scope, def, i, link, alt, danger));
        }

        if self.config.has_scope_overrides(scope) {
            col = col.child(reset_scope_button(&p, cx, scope));
        }

        col
    }

    /// 一行快捷键：动作名 + 行内控件。
    #[allow(clippy::too_many_arguments)]
    fn shortcut_row(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        scope: &'static str,
        def: &ShortcutDef,
        i: usize,
        link: Hsla,
        alt: Hsla,
        danger: Hsla,
    ) -> Div {
        // 字段都是 &'static str：拷出来才能进 listener 闭包（def 本身可能来自临时表）
        let action = def.action;
        let label = def.label;
        // 生效键位：有覆盖就是覆盖值。显示与匹配读的是同一份数据，
        // 所以不会出现"这里写着 J、按 J 没反应"。
        let over = self.config.override_for(scope, action).map(str::to_string);
        let overridden = over.is_some();
        let keys = pretty(def.keys_with(over.as_deref()));
        let recording = self
            .capture
            .map(|c| c.scope == scope && c.action == action)
            .unwrap_or(false);
        let keys_text = if recording {
            "按新键…".to_string()
        } else {
            keys
        };

        div()
            .flex()
            .items_center()
            .justify_between()
            .gap_4()
            .px_3()
            .py_2()
            .rounded(p.radius_control)
            .bg(p.bg)
            .text_sm()
            .child(
                div()
                    .min_w(px(0.))
                    .truncate()
                    .text_color(p.text)
                    .child(label),
            )
            .child(self.shortcut_controls(
                p, cx, scope, action, label, i, recording, overridden, keys_text, link, alt, danger,
            ))
    }

    /// 行内的三段控件：按键槽 / 改 /（覆盖时）重置。
    #[allow(clippy::too_many_arguments)]
    fn shortcut_controls(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        scope: &'static str,
        action: &'static str,
        label: &'static str,
        i: usize,
        recording: bool,
        overridden: bool,
        keys_text: String,
        link: Hsla,
        alt: Hsla,
        danger: Hsla,
    ) -> Div {
        div()
            .flex()
            .items_center()
            .gap_2()
            .flex_shrink_0()
            .child(self.key_chip(p, keys_text, recording))
            .child(self.edit_button(p, cx, scope, action, label, i, recording, link, alt))
            .when(overridden, |this| {
                this.child(self.reset_row_button(p, cx, scope, action, i, link, alt, danger))
            })
    }

    /// 按键槽。
    fn key_chip(&self, p: &Palette, keys_text: String, recording: bool) -> Div {
        div()
            .px_2()
            .py_1()
            .rounded(p.radius_control)
            .border_1()
            // 录制态用品牌淡底 + 品牌描边表示这个槽在等输入
            .border_color(if recording { p.brand_border } else { p.border })
            .bg(if recording { p.brand_soft } else { p.surface })
            .text_xs()
            .text_color(if recording { p.brand } else { p.text })
            .child(keys_text)
    }

    /// 「改 / 取消」按钮。
    #[allow(clippy::too_many_arguments)]
    fn edit_button(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        scope: &'static str,
        action: &'static str,
        label: &'static str,
        i: usize,
        recording: bool,
        link: Hsla,
        alt: Hsla,
    ) -> impl IntoElement {
        let edit_label = if recording { "取消" } else { "改" };
        div()
            .id(("sc-edit", i))
            .px_2()
            .py_1()
            .rounded(p.radius_control)
            .text_xs()
            .cursor_pointer()
            .text_color(link)
            // 同色文字缺少"可点感"：悬停给一层浅底，
            // 靠底色而不是字色变化来提示可点
            .hover(move |s| s.bg(alt))
            .on_click(cx.listener(move |this, _, window, cx| {
                // 点自己那行的「取消」才取消；
                // 点别的行就直接改录那一条，不用先取消再点一次
                let same = this
                    .capture
                    .map(|c| c.scope == scope && c.action == action)
                    .unwrap_or(false);
                if same {
                    this.cancel_capture(cx);
                } else {
                    this.begin_capture(scope, action, label, window, cx);
                }
            }))
            .child(edit_label)
    }

    /// 「重置」按钮：只在有覆盖的行出现。
    #[allow(clippy::too_many_arguments)]
    fn reset_row_button(
        &self,
        p: &Palette,
        cx: &mut Context<Self>,
        scope: &'static str,
        action: &'static str,
        i: usize,
        link: Hsla,
        alt: Hsla,
        danger: Hsla,
    ) -> impl IntoElement {
        div()
            .id(("sc-reset", i))
            .px_2()
            .py_1()
            .rounded(p.radius_control)
            .text_xs()
            .cursor_pointer()
            .text_color(link)
            .hover(move |s| s.text_color(danger).bg(alt))
            .on_click(cx.listener(move |this, _, _, cx| this.reset_shortcut(scope, action, cx)))
            .child("重置")
    }
}

/// 录制提示条：告诉用户当前在录哪一条、怎么退出。
fn recording_banner(p: &Palette, label: &str) -> impl IntoElement {
    div()
        .px_3()
        .py_2()
        .rounded(p.radius_control)
        .bg(p.surface_alt)
        .text_xs()
        // 提示文字用正文色：浅底 + 深字两侧都够对比。
        // 原来写的是 `accent`，在亮色主题里那是一个近白的底色值
        .text_color(p.text)
        .child(format!("正在录制「{label}」：按下新键即生效，Esc 取消。"))
}

/// 「恢复该功能全部默认键位」按钮。
fn reset_scope_button(
    p: &Palette,
    cx: &mut Context<MainWindow>,
    scope: &'static str,
) -> impl IntoElement {
    let link = p.link;
    let alt = p.surface_alt;
    let danger = p.danger;
    div()
        // 作用域内只有这一个"全重置"，序号 0 就够区分（键前缀已含用途）
        .id(("sc-reset-all", 0_usize))
        .self_start()
        .mt_2()
        .px_2()
        .py_1()
        .rounded(p.radius_control)
        .text_xs()
        .cursor_pointer()
        .text_color(link)
        .hover(move |s| s.text_color(danger).bg(alt))
        .on_click(cx.listener(move |this, _, _, cx| this.reset_shortcuts(scope, cx)))
        .child("恢复该功能的全部默认键位")
}

/// 维护卡片的行内动作文字按钮。
fn maintenance_action(
    cx: &mut Context<MainWindow>,
    p: &Palette,
    id: &'static str,
    label: &'static str,
    handler: impl Fn(&mut MainWindow, &mut Context<MainWindow>) + 'static,
) -> AnyElement {
    let hover_bg = p.surface_alt;
    div()
        .px_2()
        .py_1()
        .rounded(p.radius_control)
        .text_xs()
        .text_color(p.link)
        .cursor_pointer()
        .hover(move |s| s.bg(hover_bg))
        .id(id)
        .on_click(cx.listener(move |this, _, _, cx| handler(this, cx)))
        .child(label)
        .into_any_element()
}

/// 数值设置项的展示文案：整步长不显示小数，带单位时用空格隔开。
fn format_setting_number(value: f32, step: f32, unit: &str) -> String {
    let number = if step >= 1.0 {
        format!("{value:.0}")
    } else {
        format!("{value:.1}")
    };
    if unit.is_empty() {
        number
    } else {
        format!("{number} {unit}")
    }
}

/// 步进器两侧的小按钮（与维护卡行内动作同一套样式）。
fn stepper_button(
    p: &Palette,
    cx: &mut Context<MainWindow>,
    id: (&'static str, usize),
    label: &'static str,
    handler: impl Fn(&mut MainWindow, &mut Context<MainWindow>) + 'static,
) -> impl IntoElement {
    let link = p.link;
    let alt = p.surface_alt;
    div()
        .id(id)
        .px_2()
        .py_1()
        .rounded(p.radius_control)
        .text_xs()
        .text_color(link)
        .cursor_pointer()
        .hover(move |s| s.bg(alt))
        .on_click(cx.listener(move |this, _, _, cx| handler(this, cx)))
        .child(label)
}
