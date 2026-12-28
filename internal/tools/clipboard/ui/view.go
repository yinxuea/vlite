package clipboardui

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

// View 返回剪贴板窗口的 Fluent 视图函数。
func (c *Controller) View() func() {
	return func() {
		applyTheme(ui.Current())
		c.registerShortcuts()
		// 打开即选中最近一条可见记录，右侧详情直接可用；无记录时保留空态引导。
		if c.SelectedID.Peek() == "" {
			if vis := c.Visible(); len(vis) > 0 {
				c.AnchorID = vis[0].ID
				c.SelectedID.Set(vis[0].ID)
			}
		}
		bar := ui.Current().TitleBar()
		ui.Column().Style(rootStyle).OnFileDrop(c.HandleFileDrop).Children(func() {
			// 32px 自绘标题栏：只留拖动区与系统按钮让位，按 bar.Right 让位。
			b := bar.Get()
			right := float32(32)
			if b.Right > 0 {
				right = b.Right
			}
			ui.Row().Style(s.Of(titleRow, s.Padding(0, right+10, 0, 10))).DragWindow().Children(func() {
				ui.Spacer()
			})
			c.toolbar()
			ui.Row().Style(bodyStyle).Children(func() {
				c.listPane()
				c.detailPane()
			})
			c.statusBar()
			c.Toasts.View(40)()
		})
	}
}

// chordToKeys 把等价键串翻译成 MyGo 的 (修饰键, 主键)，与查看器/视频一致。
func chordToKeys(chord string) (mods ui.Modifiers, key ui.Key, ok bool) {
	ks, err := ui.ParseKeyShortcut(chord)
	if err != nil || ks.IsZero() {
		return 0, ui.KeyUnknown, false
	}
	return ks.Mods, ks.Key, true
}

func (c *Controller) registerShortcuts() {
	for _, def := range domain.SHORTCUTS {
		action := def.Action
		for _, chord := range domain.SplitKeys(c.Keys.KeysWith(action)) {
			mods, key, ok := chordToKeys(chord)
			if !ok {
				continue
			}
			ui.Shortcut(mods, key, func() { c.dispatchFromShortcut(action) })
		}
	}
}

func (c *Controller) toolbar() {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.NoShrink(true), s.Background(cSurface),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(cLine))).Children(func() {
		ui.Row().Style(s.Of(toolbarStyle, s.BorderWidth(0))).Children(func() {
			input := ui.TextInput(c.Search).Placeholder("搜索剪贴板历史…").Search().Style(searchInputStyle)
			input.OnFocus(func(on bool) { c.SearchFocused = on })
			input.OnChange(func() {
				c.Page.Set(0)
				c.syncSelectionToVisible()
			})
			// Ctrl+F 真正把焦点交回搜索框（原来只是空分支）。
			c.FocusSearchFn = func() { input.Focus() }
			filterNames := []string{"全部", "文本", "链接", "文件", "图片", "固定"}
			ui.Row().Style(s.Of(s.Gap(2), s.Padding(2), s.Radius(6), s.Background(cBg), s.BorderWidth(1), s.BorderColor(cLine), s.Align(s.Center))).Children(func() {
				for i, name := range filterNames {
					idx := i
					ui.Button(name).Label("筛选："+name).Style(filterBtnStyle,
						// 必须用 Get() 建立依赖：Peek() 不会触发 s.When 重新求值。
						s.When(func() bool { return c.Filter.Get() == idx }, filterBtnActive)).
						OnClick(func() {
							if c.Filter.Peek() == idx {
								c.Filter.Set(0)
							} else {
								c.Filter.Set(idx)
							}
							c.Page.Set(0)
							c.syncSelectionToVisible()
						})
				}
			})
			ui.Spacer()
			ui.Button(func() string {
				if c.TopMost.Get() {
					return "已置顶"
				}
				return "置顶"
			}).Label("窗口置顶开关").Style(s.Of(toolBtnStyle,
				s.When(func() bool { return c.TopMost.Get() }, toolBtnActive))).
				Tooltip("窗口始终置顶（Ctrl+T）").OnClick(func() { c.dispatch("toggle-top") })
			ui.Button(func() string {
				if c.Paused.Get() {
					return "恢复捕获"
				}
				return "暂停捕获"
			}).Label("暂停或恢复自动捕获").Style(s.Of(toolBtnStyle,
				s.When(func() bool { return c.Paused.Get() }, toolBtnActive))).
				Tooltip("Ctrl+Shift+P").OnClick(func() { c.dispatch("pause") })
			ui.Button("立即读取").Label("立即读取").Style(toolBtnStyle).
				Tooltip("刷新当前系统剪贴板（F5）").OnClick(func() { c.dispatch("capture") })
			ui.Button(func() string {
				_ = c.Version.Get()
				if n := c.ClearLeft(); n > 0 {
					return "确认清空 " + strconv.Itoa(n) + "s"
				}
				return "清空历史"
			}).Label("清空历史").Style(s.Of(toolBtnStyle,
				s.When(func() bool { return c.ClearArmed.Get() }, dangerBtnStyle))).
				Tooltip("清空全部历史（可撤销）").OnClick(func() { c.dispatch("clear") })
		})
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Padding(0, 12, 6, 12), s.Gap(8), s.Align(s.Center))).Children(func() {
			ui.Button(func() string {
				switch c.TimeRange.Get() {
				case domain.TimeToday:
					return "时间：今天"
				case domain.TimeWeek:
					return "时间：近 7 天"
				default:
					return "时间：全部"
				}
			}).Label("时间范围").Style(smallToolBtn,
				s.When(func() bool { return c.TimeRange.Get() != domain.TimeAll }, smallToolBtnActive)).
				Tooltip("切换时间范围：全部 / 今天 / 近 7 天").
				OnClick(func() {
					c.TimeRange.Set((c.TimeRange.Peek() + 1) % 3)
					c.Page.Set(0)
					c.syncSelectionToVisible()
				})
			ui.Button(func() string {
				if c.SortMode.Get() == domain.SortFrequent {
					return "排序：常用优先"
				}
				return "排序：时间优先"
			}).Label("排序模式").Style(smallToolBtn,
				s.When(func() bool { return c.SortMode.Get() == domain.SortFrequent }, smallToolBtnActive)).
				Tooltip("时间优先 / 按复制次数常用优先").
				OnClick(func() {
					if c.SortMode.Peek() == domain.SortFrequent {
						c.SortMode.Set(domain.SortRecent)
					} else {
						c.SortMode.Set(domain.SortFrequent)
					}
					c.Page.Set(0)
					c.syncSelectionToVisible()
				})
			ui.Button("快选小窗").Label("打开快选小窗").Style(smallToolBtn).
				Tooltip("呼出置顶快选小窗（Alt+V / Ctrl+Shift+V）").
				OnClick(func() { c.dispatch("quick-pick") })
			ui.Spacer()
			ui.Text("双击复制 · Ctrl / Shift 多选 · 右键更多操作").Style(metaText)
		})
	})
}

func (c *Controller) listPane() {
	ui.Column().Style(listPaneStyle).Children(func() {
		ui.ScrollView().Style(s.Of(s.Grow(1), s.MinHeight(0))).
			ContextMenu(c.listAreaContextMenu).Children(func() {
			ui.Column().Style(listColumn).Children(func() {
				ui.Dynamic(func() {
					_ = c.Version.Get()
					_ = c.Search.Get()
					_ = c.Filter.Get()
					_ = c.TimeRange.Get()
					_ = c.SortMode.Get()
					_ = c.SelectedID.Get()
					_ = c.Page.Get()
					vis := c.Visible()
					if len(vis) == 0 {
						c.emptyList()
						return
					}
					ui.For(func() []*domain.Entry { return vis },
						func(e *domain.Entry) uint64 {
							n := uint64(1)
							for _, r := range e.ID {
								n = n*31 + uint64(r)
							}
							return n
						},
						func(e *domain.Entry) { c.listRow(e) })
				})
			})
		})
	})
}

func (c *Controller) emptyList() {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Padding(28, 12), s.Gap(8), s.Align(s.Center))).Children(func() {
		if c.Search.Peek() != "" || c.Filter.Peek() != 0 || c.TimeRange.Peek() != domain.TimeAll {
			ui.Text("没有符合筛选条件的记录").Style(s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(cText)))
			ui.Button("重置筛选").Label("重置筛选").Style(toolBtnStyle).OnClick(func() {
				c.Search.Set("")
				c.Filter.Set(0)
				c.TimeRange.Set(domain.TimeAll)
				c.syncSelectionToVisible()
			})
			return
		}
		ui.Text("暂无剪贴板记录").Style(s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(cText)))
		ui.Text("在任意程序里复制内容，或把文件拖进窗口；也可点击下方按钮读取当前剪贴板。").Style(emptyDesc)
		ui.PrimaryButton("立即读取").Label("立即读取").OnClick(func() { c.dispatch("capture") })
	})
}

func (c *Controller) listRow(e *domain.Entry) {
	selected := c.SelectedID.Peek() == e.ID
	multi := c.SelectedIDs[e.ID]
	sub := domain.KindLabel(e.Kind) + " · " + formatTime(e.At)
	if e.UseCount > 0 {
		sub += " · 复制 " + strconv.Itoa(e.UseCount) + " 次"
	}
	row := ui.Row().Style(s.Of(rowStyle, s.When(selected || multi, rowSelected))).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 0 {
				c.PointerSelect(e.ID, ev.Clicks, ev.Mods)
			}
		}).
		ContextMenu(func(m *ui.Menu) { c.itemContextMenu(m, e) }).
		Tooltip(e.Preview(120) + "（双击复制，右键更多操作）")
	// 左侧 3px 指示条：选中态不只靠淡淡的底色，一眼可见。
	row.Children(func() {
		ui.Box().Style(s.Of(rowIndicator, s.When(selected || multi, rowIndicatorOn)))
		if e.Pinned {
			ui.Icon(iconPin).Style(s.Of(icon16, s.TextColor(cAccent)))
		} else {
			ui.Icon(kindIcon(string(e.Kind))).Style(icon16)
		}
	})
	row.Children(func() {
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
			ui.Text(e.Preview(80)).Style(rowText)
			ui.Text(sub).Style(metaText)
		})
		pinTip := "固定（P）"
		if e.Pinned {
			pinTip = "取消固定（P）"
		}
		ui.Button("").Label("固定或取消固定").Style(iconBtnStyle).Group().
			Tooltip(pinTip).
			OnClick(func() {
				c.Select(e.ID)
				c.dispatch("pin")
			}).Children(func() {
			ui.Icon(iconPin).Style(s.Of(icon16,
				s.GroupHover(s.TextColor(cText)),
				s.When(e.Pinned, s.TextColor(cAccent), s.GroupHover(s.TextColor(cAccent)))))
		})
		ui.Button("").Label("删除此条").Style(iconDangerBtnStyle).Group().
			Tooltip("删除（Del，可撤销）").
			OnClick(func() {
				c.Select(e.ID)
				c.dispatch("delete")
			}).Children(func() {
			ui.Icon(iconTrash).Style(s.Of(icon16, s.GroupHover(s.TextColor(cDanger))))
		})
	})
}

// itemContextMenu 是条目原生右键菜单：动作随条目类型变化，避免无效菜单项。
func (c *Controller) itemContextMenu(m *ui.Menu, e *domain.Entry) {
	multi := len(c.SelectedIDs) > 1 && c.SelectedIDs[e.ID]
	if multi {
		m.Item("复制选中的 " + strconv.Itoa(len(c.SelectedIDs)) + " 条").Trailing("Ctrl+C").OnClick(func() { c.dispatch("copy-selected") })
		m.Item("固定选中项").OnClick(func() { c.dispatch("pin") })
		m.Item("删除选中项").Trailing("Del").Danger().OnClick(func() { c.dispatch("delete") })
		m.Separator()
		m.Item("清除选择").OnClick(func() { c.clearSelection() })
		return
	}
	m.Item("复制回剪贴板").Trailing("双击 / Enter").OnClick(func() { c.CopyEntry(e) })
	if e.Kind != domain.KindImage {
		m.Item("以纯文本复制").OnClick(func() { c.dispatch("copy-plain-text") })
	}
	if e.Editable() {
		m.Item("编辑内容").Trailing("F2").OnClick(func() { c.Select(e.ID); c.dispatch("edit") })
	}
	m.Separator()
	if e.Pinned {
		m.Item("取消固定").Trailing("P").OnClick(func() { c.dispatch("pin") })
	} else {
		m.Item("固定此条").Trailing("P").OnClick(func() { c.dispatch("pin") })
	}
	switch e.Kind {
	case domain.KindLink:
		m.Item("用默认浏览器打开").Trailing("Ctrl+O").Disabled(c.OpenURLFn == nil).OnClick(func() { c.dispatch("open-item") })
	case domain.KindFiles:
		m.Item("在资源管理器中显示").Trailing("Ctrl+O").Disabled(c.RevealFn == nil).OnClick(func() { c.dispatch("reveal-file") })
	case domain.KindImage:
		m.Item("另存为 PNG…").Disabled(c.SaveImageFn == nil).OnClick(func() { c.dispatch("save-image") })
	}
	m.Separator()
	m.Item("删除此条").Trailing("Del").Danger().OnClick(func() { c.dispatch("delete") })
}

// listAreaContextMenu 是列表空白区右键菜单。
func (c *Controller) listAreaContextMenu(m *ui.Menu) {
	m.Item("立即读取剪贴板").Trailing("F5").OnClick(func() { c.dispatch("capture") })
	m.Item("全选当前列表").Trailing("Ctrl+A").OnClick(func() { c.dispatch("select-all") })
	m.Separator()
	if c.Paused.Peek() {
		m.Item("恢复自动捕获").Trailing("Ctrl+Shift+P").OnClick(func() { c.dispatch("pause") })
	} else {
		m.Item("暂停自动捕获").Trailing("Ctrl+Shift+P").OnClick(func() { c.dispatch("pause") })
	}
	m.Item("窗口置顶").Trailing("Ctrl+T").Checked(c.TopMost.Peek()).OnClick(func() { c.dispatch("toggle-top") })
	m.Separator()
	m.Item("清空历史（可撤销）").Trailing("Ctrl+Shift+C").Danger().OnClick(func() { c.dispatch("clear") })
}

func (c *Controller) detailPane() {
	ui.Column().Style(detailPaneStyle).Children(func() {
		ui.Dynamic(func() {
			_ = c.Version.Get()
			_ = c.SelectedID.Get()
			_ = c.EditingID.Get()
			items := c.SelectedEntries()
			if len(items) == 0 {
				c.detailEmpty()
				return
			}
			if len(items) > 1 {
				c.detailMulti(items)
				return
			}
			c.detailHeader(items[0])
			c.detailBody(items[0])
		})
	})
}

func (c *Controller) detailEmpty() {
	ui.Column().Style(detailEmpty).Children(func() {
		ui.Icon(iconCopy).Style(icon20)
		ui.Text("选择一条历史查看详情").Style(emptyTitle)
		ui.Text("双击条目直接复制；文本、链接与文件路径可按 F2 编辑；Markdown、HTML、RTF、JSON、CSV、日志、YAML、TOML、INI、XML、SQL、字幕、代码与 Office 文档会自动渲染。").Style(emptyDesc)
	})
}

func (c *Controller) detailMulti(items []*domain.Entry) {
	ui.Row().Style(detailHeadStyle).Children(func() {
		ui.Icon(iconCopy).Style(s.Of(icon20, s.TextColor(cAccent)))
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0))).Children(func() {
			ui.Text("已选择 " + strconv.Itoa(len(items)) + " 条").Style(detailTitle)
		})
		ui.PrimaryButton("复制选中项").Label("复制选中项").OnClick(func() { c.dispatch("copy-selected") })
		ui.Button(func() string {
			if c.allSelectedPinned() {
				return "全部取消固定"
			}
			return "全部固定"
		}).Label("批量固定开关").Style(toolBtnStyle).OnClick(func() { c.dispatch("pin") })
		ui.Button("删除选中").Label("删除选中").Style(toolBtnStyle).OnClick(func() { c.dispatch("delete") })
	})
	ui.Column().Style(detailBodyStyle).Children(func() {
		ui.Text("多选时「复制选中项」会把多条文本用空行合并；若选中的都是文件条目，则一次复制全部文件路径。").Style(statusText)
	})
}

func (c *Controller) detailHeader(e *domain.Entry) {
	editing := c.EditingID.Peek() == e.ID
	title := domain.KindLabel(e.Kind)
	if editing {
		title += " · 编辑中"
	}
	if e.Pinned {
		title += " · 已固定"
	}
	if e.UseCount > 0 {
		title += " · 已复制 " + strconv.Itoa(e.UseCount) + " 次"
	}
	meta := formatTime(e.At) + " · " + strconv.Itoa(len([]rune(e.Text))) + " 字符"
	ui.Row().Style(detailHeadStyle).Children(func() {
		ui.Icon(kindIcon(string(e.Kind))).Style(s.Of(icon20, s.TextColor(cAccent)))
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
			ui.Text(title).Style(detailTitle)
			ui.Text(meta).Style(metaText)
		})
		if editing {
			ui.PrimaryButton("保存").Label("保存修改").OnClick(func() { c.SaveEdit() })
			ui.Button("取消").Label("取消修改").Style(toolBtnStyle).OnClick(func() { c.CancelEdit() })
			return
		}
		if e.Pinned {
			ui.Button("取消固定").Label("取消固定").Style(toolBtnStyle).
				OnClick(func() { c.Select(e.ID); c.dispatch("pin") })
		} else {
			ui.Button("固定").Label("固定").Style(toolBtnStyle).
				OnClick(func() { c.Select(e.ID); c.dispatch("pin") })
		}
		switch e.Kind {
		case domain.KindLink:
			ui.Button("打开链接").Label("打开链接").Style(toolBtnStyle).
				Disabled(c.OpenURLFn == nil).
				OnClick(func() { c.Select(e.ID); c.dispatch("open-item") })
		case domain.KindFiles:
			if len(e.Files) > 0 {
				ui.Button("在文件夹中显示").Label("在文件夹中显示").Style(toolBtnStyle).
					OnClick(func() { c.Select(e.ID); c.dispatch("reveal-file") })
			}
		case domain.KindImage:
			ui.Button("另存为 PNG…").Label("另存为 PNG").Style(toolBtnStyle).
				Disabled(c.SaveImageFn == nil).
				OnClick(func() { c.Select(e.ID); c.dispatch("save-image") })
		}
		if e.Editable() {
			ui.Button("编辑").Label("编辑内容").Style(toolBtnStyle).
				Tooltip("F2：编辑文本 / 链接 / 文件路径列表").
				OnClick(func() { c.Select(e.ID); c.StartEdit() })
		}
		ui.PrimaryButton("复制到剪贴板").Label("复制到剪贴板").
			OnClick(func() { c.CopyEntry(e) })
		ui.Button("删除").Label("删除").Style(toolBtnStyle).
			OnClick(func() { c.Select(e.ID); c.dispatch("delete") })
	})
}

func (c *Controller) detailBody(e *domain.Entry) {
	ui.ScrollView().Style(detailBodyStyle).ContextMenu(func(m *ui.Menu) { c.itemContextMenu(m, e) }).Children(func() {
		if c.EditingID.Peek() == e.ID {
			c.editBody(e)
			return
		}
		switch e.Kind {
		case domain.KindImage:
			if bmp := c.Bitmap(e); bmp != nil {
				ui.Image(bmp).Fit(ui.Contain).Style(s.Of(s.MaxWidth(720), s.MaxHeight(460), s.Radius(4)))
				ui.Text(strconv.Itoa(e.ImageW) + " × " + strconv.Itoa(e.ImageH) + " · PNG").Style(statusText)
			} else {
				ui.Text("图片缓存不可用（文件可能已被清理）").Style(statusText)
			}
		case domain.KindFiles:
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(10))).Children(func() {
				ui.Column().Style(s.Of(s.Gap(6))).Children(func() {
					ui.Text("共 " + strconv.Itoa(len(e.Files)) + " 个文件或文件夹").Style(statusText)
					for _, f := range e.Files {
						path := f
						ui.Row().Style(s.Of(rowStyle, s.Padding(8, 10))).
							Tooltip(path).
							OnClick(func() {
								if c.RevealFn != nil {
									c.post(func() { c.RevealFn(path) })
								}
							}).Children(func() {
							ui.Icon(iconFolder).Style(icon16)
							ui.Text(path).Style(s.Of(s.FontSize(13), s.TextColor(cText), s.SingleLine(true), s.Grow(1), s.MinWidth(0)))
						})
					}
				})
				if doc, ok := c.entryDocument(e); ok && doc.FilePath != "" {
					ui.Divider()
					c.documentSection(e, doc, "预览："+docFileName(doc.FilePath))
				}
			})
		default:
			if doc, ok := c.entryDocument(e); ok {
				c.documentSection(e, doc, "")
			} else {
				ui.Text(e.Text).Style(detailTextStyle)
			}
		}
	})
}

// editBody 是详情页的编辑态：多行文本框 + 保存/取消。
func (c *Controller) editBody(e *domain.Entry) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(10))).Children(func() {
		ui.Row().Style(docHeadStyle).Children(func() {
			ui.Text("编辑内容").Style(s.Of(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(cText)))
			if e.Kind == domain.KindFiles {
				ui.Text("每行一个文件或文件夹路径").Style(metaText)
			} else {
				ui.Text("Ctrl+Enter 保存 · Esc 取消").Style(metaText)
			}
			if e.HTML != "" {
				ui.Text("保存后按纯文本更新并清除富文本格式").Style(metaText)
			}
			ui.Spacer()
			ui.PrimaryButton("保存").Label("保存修改").OnClick(func() { c.SaveEdit() })
			ui.Button("取消").Label("取消修改").Style(toolBtnStyle).OnClick(func() { c.CancelEdit() })
		})
		var area ui.Element
		ui.TextArea(c.EditText).
			OnTextKey(func(k ui.TextKey) bool {
				switch {
				case k.Key == ui.KeyEscape && k.Mods == 0:
					c.CancelEdit()
					return true
				case k.Key == ui.KeyEnter && k.Mods&ui.Ctrl != 0:
					c.SaveEdit()
					return true
				case k.Key == ui.KeyS && k.Mods&ui.Ctrl != 0:
					c.SaveEdit()
					return true
				}
				return false
			}).
			Label("编辑剪贴板内容").Style(editAreaStyle).
			OnFocus(func(on bool) { c.EditFocused = on }).
			Ref(&area)
		ui.Effect(func() {
			if c.EditingID.Get() == e.ID {
				area.Focus()
			}
		})
	})
}

type docViewKey struct {
	ID         string
	Kind       domain.DocKind
	Render     string
	SourceMode bool
	FilePath   string
}

// documentSection 渲染文档类型标签、渲染/源码切换与文档主体。
func (c *Controller) documentSection(e *domain.Entry, doc documentPreview, title string) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
		ui.Row().Style(docHeadStyle).Children(func() {
			label := doc.Kind.Label()
			if title != "" {
				label = title + " · " + label
			}
			ui.Text(label).Style(docBadgeStyle)
			ui.Spacer()
			if doc.Kind.Renderable() {
				if c.ShowSource.Peek() {
					ui.Button("渲染预览").Label("切换到渲染预览").Style(smallToolBtn).OnClick(func() { c.ToggleSource() })
				} else {
					ui.Button("查看源码").Label("查看源码").Style(smallToolBtn).OnClick(func() { c.ToggleSource() })
				}
			}
		})
		ui.DynamicOn(func() docViewKey {
			return docViewKey{
				ID: e.ID, Kind: doc.Kind, Render: doc.Render,
				SourceMode: c.ShowSource.Get(), FilePath: doc.FilePath,
			}
		}, func(k docViewKey) {
			if k.SourceMode || !k.Kind.Renderable() {
				if k.Kind == domain.DocPlain {
					ui.Text(doc.Source).Style(detailTextStyle)
					return
				}
				ui.Column().Style(s.Of(s.Width(s.Fill), s.Padding(10), s.Radius(6), s.Background(cBg), s.BorderWidth(1), s.BorderColor(cLine))).Children(func() {
					ui.Text(doc.Source).Style(s.Of(s.FontSize(13), s.TextColor(cText), s.Font("monospace")))
				})
				return
			}
			c.renderDocument(doc)
		})
	})
}

func (c *Controller) statusBar() {
	ui.Row().Style(statusBarStyle).Children(func() {
		ui.Dynamic(func() {
			_ = c.Version.Get()
			_ = c.Paused.Get()
			_ = c.Search.Get()
			_ = c.Filter.Get()
			_ = c.TimeRange.Get()
			_ = c.SortMode.Get()
			_ = c.Page.Get()
			pinned := 0
			for _, e := range c.Payload.History.Entries {
				if e != nil && e.Pinned {
					pinned++
				}
			}
			paused := c.Paused.Peek() || !c.Payload.Prefs.AutoCapture
			left := "共 " + strconv.Itoa(c.TotalCount()) + " 条 · 固定 " + strconv.Itoa(pinned) +
				" 条 · 上限 " + strconv.Itoa(c.Payload.Prefs.MaxItems)
			if pages := c.PageCount(); pages > 1 {
				left += " · 第 " + strconv.Itoa(c.Page.Peek()+1) + "/" + strconv.Itoa(pages) + " 页"
			}
			if n := len(c.SelectedIDs); n > 1 {
				left += " · 已选 " + strconv.Itoa(n) + " 条"
			}
			if idx := c.Filter.Peek(); idx > 0 && idx < len(FilterKinds) {
				left += " · " + filterLabels()[idx]
			}
			switch c.TimeRange.Peek() {
			case domain.TimeToday:
				left += " · 今天"
			case domain.TimeWeek:
				left += " · 近 7 天"
			}
			if c.SortMode.Peek() == domain.SortFrequent {
				left += " · 常用优先"
			}
			ui.Row().Style(s.Of(s.Gap(6), s.Align(s.Center))).Children(func() {
				ui.Text(left).Style(statusText)
				if paused {
					ui.Text("已暂停").Style(statusWarn)
				} else {
					ui.Text("正在监听").Style(statusText)
				}
			})
		})
		ui.Dynamic(func() {
			_ = c.Version.Get()
			_ = c.Page.Get()
			pages := c.PageCount()
			if pages <= 1 {
				return
			}
			cur := c.Page.Peek()
			ui.Row().Style(s.Of(s.Gap(6), s.Align(s.Center))).Children(func() {
				ui.Button("上一页").Label("上一页").Style(smallToolBtn).
					Disabled(cur <= 0).OnClick(func() { c.SetPage(cur - 1) })
				ui.Text("第 " + strconv.Itoa(cur+1) + " / " + strconv.Itoa(pages) + " 页").Style(statusText)
				ui.Button("下一页").Label("下一页").Style(smallToolBtn).
					Disabled(cur >= pages-1).OnClick(func() { c.SetPage(cur + 1) })
			})
		})
		ui.Spacer()
		ui.Text("双击复制 · Ctrl/Shift 多选 · P 固定 · F2 编辑 · Del 删除 · Ctrl+F 搜索 · Ctrl+Z 撤销").Style(metaText)
	})
}

// formatTime 显示时分秒；非当天附加月日。
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	if time.Since(t) < 12*time.Hour && t.Day() == time.Now().Day() {
		return t.Format("15:04:05")
	}
	return t.Format("01-02 15:04")
}

// 供测试核对筛选标签文本。
func filterLabels() []string {
	out := make([]string, 0, len(FilterKinds))
	for _, k := range FilterKinds {
		if k == "" {
			out = append(out, "全部")
		} else if k == domain.KindPinned {
			out = append(out, "固定")
		} else {
			out = append(out, domain.KindLabel(k))
		}
	}
	return out
}
