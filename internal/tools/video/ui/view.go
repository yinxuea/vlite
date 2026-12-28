// Package ui 的视频窗口视图：Fluent 标题栏 + 画面 + WinUI 双行传输控件 + OSD + 菜单。
package ui

import (
	"fmt"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/fluent"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// ensureViewSignals 兜底初始化视图依赖的信号，便于无窗口单测直接构造 Controller。
func (c *Controller) ensureViewSignals() {
	if c.playerVer == nil {
		c.playerVer = ui.NewSignal(0)
	}
	if c.playlistWidth == nil {
		c.playlistWidth = ui.NewSignal(domain.PlaylistWidthDefault)
	}
	if c.playlistDrag == nil {
		c.playlistDrag = ui.NewSignal(false)
	}
	if c.playlistVer == nil {
		c.playlistVer = ui.NewSignal(0)
	}
}

// View 返回视频窗口的视图函数。
func (c *Controller) View() func() {
	return func() {
		c.ensureViewSignals()
		applyVideoTheme(ui.Current())
		c.registerShortcuts()
		bar := ui.Current().TitleBar()
		ui.Column().Style(pageStyle).OnFileDrop(c.handleFileDrop).OnScroll(c.onStageScroll).Children(func() {
			ui.Show(func() bool { return !c.fullscreenOn.Get() }, func() {
				c.titleBar(bar)
			})
			ui.Row().Style(stageStyle).Children(func() {
				c.playlistClip()
				ui.Show(c.bookmarkSideOn, func() {
					c.bookmarkSidebar()
				})
				ui.Box().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Position(s.Relative))).Children(func() {
					// 系统播放器就地显示画面；playerVer 变化时用 Dynamic 重建元素绑定新播放器。
					// 不能用 ui.Show(恒 true)：Show 只在布尔结果翻转时重建，换片会失效。
					ui.Dynamic(func() {
						c.playerVer.Get()
						ui.Box().Style(videoBoxStyle).Children(func() {
							ui.Video(c.Player).Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
						})
					})
					// 拖动进度条时显示后台解码的目标帧，松手即由真正的播放器画面接管。
					ui.Show(func() bool { return c.seeking && c.scrubFrame.Get() != nil }, func() {
						ui.Image(c.scrubFrame).Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
					})
					c.canvas()
					// 单行传输控件整条一起淡入淡出，进度条与按钮永不分离。
					ui.Show(c.controlsOn, func() {
						c.transportBar()
					})
					c.ensureToasts().View(88)()
					c.subtitleView()
					c.infoView()
					c.helpView()
				})
			})
		})
	}
}

// titleBar 是 32px 自绘标题栏：按 TitleBar().Right 让位系统窗口按钮，整行可拖动。
func (c *Controller) titleBar(bar ui.Reader[ui.TitleBar]) {
	ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
		b := bar.Get()
		h := float32(domain.TitleBarHeight)
		if b.Height > 0 {
			h = b.Height
		}
		return s.Of(titleBarStyle, s.Height(h), s.Padding(0, b.Right+12, 0, 12))
	})).Children(func() {
		ui.Button("").Label("播放列表").Style(s.Dynamic(func() s.Attr {
			if c.playlistOn.Get() {
				return ctrlBtnActiveStyle()
			}
			return ctrlBtnStyle()
		})).Tooltip(func() string {
			if c.mini {
				return "请先退出迷你模式"
			}
			if c.playlistOn.Get() {
				return "隐藏播放列表"
			}
			return "显示播放列表"
		}).OnClick(func() { c.dispatch("toggle-playlist") }).Children(func() {
			ui.Icon(iconList).Style(s.Of(s.Width(16), s.Height(16), s.TextColor(s.Palette.Text)))
		})
		ui.Icon(iconPlay).Style(s.Of(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent)))
		ui.Text(c.titleLbl).Style(titleTextStyle)
		ui.Spacer()
	})
}

// playlistClip 用宽度动画包裹播放列表侧栏：展开到记忆宽度，收起到 0 并裁剪。
// 拖拽右边缘调宽时临时关掉动画，让侧栏跟手；系统「减少动态效果」时直接到位。
func (c *Controller) playlistClip() {
	ui.Box().Label("播放列表侧栏").Style(s.Dynamic(func() s.Attr {
		w := float32(0)
		if c.playlistOn.Get() {
			w = float32(c.playlistWidth.Get())
		}
		motion := fluent.SideMotion
		if fluent.ReduceMotion() || c.playlistDrag.Get() {
			motion = fluent.NoMotion
		}
		return s.Of(playlistClipStyle, s.Width(w), ui.Animate(motion))
	})).Children(func() {
		c.playlistSidebar()
	})
}

// playlistSidebar 是同目录播放列表侧栏：当前文件高亮，点击条目在当前窗口换片；
// 右边缘提供 6px 可拖拽分隔条调整宽度（夹在 domain 的最小/最大值之间）。
func (c *Controller) playlistSidebar() {
	ui.Row().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Width(float32(c.playlistWidth.Get())), s.Height(s.Fill), s.NoShrink(true))
	})).Children(func() {
		ui.Column().Style(s.Dynamic(func() s.Attr {
			return s.Of(playlistSidebarStyle, s.Width(float32(c.playlistWidth.Get()-playlistSplitterWidth)))
		})).Children(func() {
			ui.Row().Style(playlistHeaderStyle).Children(func() {
				ui.Text("播放列表").Style(playlistTitleStyle)
				ui.Text(fmt.Sprintf("%d", len(c.siblings))).Style(playlistCountStyle).
					Tooltip(func() string {
						c.playlistVer.Get()
						idx := siblingIndex(c.siblings, c.Path)
						if idx < 0 {
							return fmt.Sprintf("共 %d 个视频", len(c.siblings))
						}
						return fmt.Sprintf("当前第 %d / %d 个视频", idx+1, len(c.siblings))
					})
				// 到顶/到底时按钮变淡并给出原因 tooltip；仍可点击以显示 OSD 解释。
				edgeStyle := func(atEdge bool) s.Attr {
					if atEdge {
						return s.Of(ctrlBtnStyle(), s.Opacity(0.4))
					}
					return ctrlBtnStyle()
				}
				ui.Button("").Label("上移当前视频").Style(s.Dynamic(func() s.Attr {
					c.playlistVer.Get()
					return edgeStyle(siblingIndex(c.siblings, c.Path) <= 0)
				})).Tooltip(func() string {
					c.playlistVer.Get()
					if siblingIndex(c.siblings, c.Path) <= 0 {
						return "已在列表顶部"
					}
					return "上移当前视频"
				}).OnClick(func() { c.reorderSibling(-1) }).Children(func() {
					ui.Icon(iconArrowUp).Style(s.Of(s.Width(14), s.Height(14), s.TextColor(s.Palette.Text)))
				})
				ui.Button("").Label("下移当前视频").Style(s.Dynamic(func() s.Attr {
					c.playlistVer.Get()
					return edgeStyle(siblingIndex(c.siblings, c.Path) >= len(c.siblings)-1)
				})).Tooltip(func() string {
					c.playlistVer.Get()
					if siblingIndex(c.siblings, c.Path) >= len(c.siblings)-1 {
						return "已在列表底部"
					}
					return "下移当前视频"
				}).OnClick(func() { c.reorderSibling(1) }).Children(func() {
					ui.Icon(iconArrowDown).Style(s.Of(s.Width(14), s.Height(14), s.TextColor(s.Palette.Text)))
				})
				ui.Button("").Label("收起播放列表").Style(ctrlBtnStyle()).
					OnClick(func() { c.dispatch("toggle-playlist") }).Children(func() {
					ui.Icon(iconChevronLeft).Style(s.Of(s.Width(14), s.Height(14), s.TextColor(s.Palette.Text)))
				})
			})
			ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1))).
				ContextMenu(c.playlistAreaContextMenu()).Children(func() {
				// 换片或调整顺序后重建条目，保证当前文件高亮与列表顺序同步。
				ui.Dynamic(func() {
					c.playlistVer.Get()
					ui.Column().Style(s.Of(s.Gap(2), s.Padding(4, 6))).Children(func() {
						var activeBtn ui.Element
						for _, p := range c.siblings {
							path := p
							active := samePlaybackPath(path, c.Path)
							tip := "播放：" + filepath.Base(path)
							if active {
								tip = "正在播放中：" + filepath.Base(path)
							}
							btn := ui.Button("").Label(filepath.Base(path)).Tooltip(tip).
								Style(s.Of(menuItemStyle(active), s.Width(s.Fill), s.Padding(0, 8), s.Justify(s.Start))).
								ContextMenu(c.playlistItemContextMenu(path)).
								OnClick(func() {
									// 点当前正在播放的文件：给出提示，不重新加载/换片。
									if samePlaybackPath(path, c.Path) {
										c.notice("正在播放中：" + filepath.Base(path))
										c.bumpActivity()
										return
									}
									if c.onOpenPath != nil {
										c.onOpenPath(path)
									}
								}).Children(func() {
								ui.Text(filepath.Base(path)).Style(s.Of(
									s.FontSize(12), s.TextColor(s.Palette.Text),
									s.SingleLine(true), s.Ellipsis("…"), s.Grow(1),
								))
								if active {
									// 当前播放项右侧显示小播放图标，点之前就能辨认。
									ui.Icon(iconPlay).Style(s.Of(
										s.Width(12), s.Height(12), s.NoShrink(true),
										s.TextColor(s.Palette.Accent),
									))
								}
							})
							if active {
								activeBtn = btn
							}
						}
						// 长列表换片或展开时，把当前高亮项自动滚入可视区。
						activeBtn.ScrollIntoView(ui.ScrollIntoViewOptions{})
					})
				})
			})
		})
		ui.Box().Label("调整播放列表宽度").Tooltip("拖动调整播放列表宽度（180–420 像素）").
			Style(s.Dynamic(func() s.Attr {
				if c.playlistDrag.Get() {
					return s.Of(playlistSplitterStyle, playlistSplitterActive)
				}
				return playlistSplitterStyle
			})).OnPointer(c.onPlaylistSplitterPointer)
	})
}

// bookmarkSidebar 是时间书签列表侧栏：点击跳转、点 × 删除，与进度条刻度同源。
func (c *Controller) bookmarkSidebar() {
	ui.Column().Style(s.Of(playlistSidebarStyle, s.Width(180))).Children(func() {
		ui.Row().Style(playlistHeaderStyle).Children(func() {
			ui.Text("时间书签").Style(playlistTitleStyle)
			ui.Text(fmt.Sprintf("%d", len(c.bookmarks))).Style(playlistCountStyle)
			ui.Button("").Label("收起书签列表").Style(ctrlBtnStyle()).
				OnClick(func() { c.toggleBookmarkSidebar() }).Children(func() {
				ui.Icon(iconChevronLeft).Style(s.Of(s.Width(14), s.Height(14), s.TextColor(s.Palette.Text)))
			})
		})
		ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1))).Children(func() {
			ui.Column().Style(s.Of(s.Gap(2), s.Padding(4, 6))).Children(func() {
				ui.For(func() []domain.Bookmark {
					c.bookmarkVer.Get()
					return c.bookmarks
				}, func(b domain.Bookmark) float64 { return b.Seconds }, func(b domain.Bookmark) {
					ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(2))).Children(func() {
						ui.Button("").Label("跳转到 " + b.Clock()).Style(s.Of(
							menuItemStyle(false), s.Grow(1), s.MinWidth(0), s.Padding(0, 8), s.Justify(s.Start),
						)).OnClick(func() { c.jumpToBookmark(b) }).Children(func() {
							label := b.Clock()
							if b.Label != "" {
								label += " " + b.Label
							}
							ui.Text(label).Style(s.Of(
								s.FontSize(12), s.TextColor(s.Palette.Text),
								s.SingleLine(true), s.Ellipsis("…"),
							))
						})
						ui.Button("").Label("移除书签 " + b.Clock()).Style(ctrlBtnStyle()).
							OnClick(func() { c.removeBookmark(b) }).Children(func() {
							ui.Icon(iconClose).Style(s.Of(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted)))
						})
					})
				})
			})
		})
	})
}

// canvas 是覆盖在画面上的透明事件层：单击播放/暂停、双击全屏、右键菜单。
func (c *Controller) canvas() {
	// 右键菜单交给 MyGo 原生 ContextMenu：直接用平台的窗口坐标在光标处弹出，
	// 不做自绘坐标换算（自绘版曾因画布/窗口坐标与尺寸落差而跑到左上角）。
	ui.Box().Style(s.Of(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		s.Background(s.Transparent),
	)).ContextMenu(c.buildContextMenu).OnPointer(func(e ui.PointerEvent) {
		switch e.Kind {
		case ui.PointerPress:
			switch e.Button {
			case 0:
				c.onCanvasPrimary()
			case 2: // 鼠标中键：重置字幕延迟
				c.resetSubtitleOffset()
			}
		case ui.PointerMove:
			c.bumpActivity()
		}
	})
}

// buildContextMenu 填充原生右键菜单：动态文案与快捷键提示，动作与 domain.MenuItems 同源。
func (c *Controller) buildContextMenu(m *ui.Menu) {
	playing := c.Player != nil && c.Player.Playing()
	canCapture := c.Player != nil && c.Path != ""
	for _, entry := range domain.MenuItems() {
		if entry.Hint == "" && entry.Action == "" {
			m.Separator()
			continue
		}
		action := entry.Action
		if action == domain.MenuBookmark {
			c.bookmarkSubmenu(m).Trailing(entry.Hint)
			continue
		}
		if action == domain.MenuRate {
			c.rateSubmenu(m).Trailing(entry.Hint)
			continue
		}
		if action == domain.MenuAudioTrack {
			c.audioTrackSubmenu(m)
			continue
		}
		if action == domain.MenuSubtitleTrack {
			c.subtitleTrackSubmenu(m)
			continue
		}
		label := domain.MenuLabel(action, playing, c.mutedOn.Get(), c.loopOn.Get(), c.fullscreenOn.Get(),
			c.onTop, c.mini, c.subtitleOffsetMs(), c.bookmarkAt(), domain.CaptureFormat(c.prefs.CaptureFormat))
		item := m.Item(label).Trailing(entry.Hint).OnClick(func() { c.runMenu(action) })
		if (action == domain.MenuCapture || action == domain.MenuCopyFrame) && !canCapture {
			item.Disabled(true).Tooltip("请先打开视频")
		}
	}
}

// transportBar 是单行传输控件（WinUI 3 MediaTransportControls IsCompact=true）：
// 主播放、时间、整宽时间轴、音量、全屏与 ⋯ 溢出菜单都在同一行，整条一起出现/隐藏。
func (c *Controller) transportBar() {
	ui.Row().Style(s.Dynamic(func() s.Attr { return transportStyle() })).
		OnHover(func(in bool) { c.barHovered = in; c.bumpActivity() }).
		OnScroll(func(e ui.ScrollEvent) bool {
			c.onStageScroll(e)
			return true
		}).Children(func() {
		c.playButton()
		c.seekBar()
		ui.Text(c.posLbl).Style(timeStyle())
		c.iconButton(c.volumeIcon(), "静音", "mute", c.mutedOn)
		// 360px 小窗里让出空间给进度条，音量仍可由右键菜单/快捷键或恢复原窗口后调节。
		ui.Show(func() bool { return !c.miniOn.Get() }, func() { c.volumeSlider() })
		c.iconButton(c.fullscreenIcon(), "全屏", "fullscreen", c.fullscreenOn)
		c.moreButton()
	})
}

// playButton 是 32px 圆形 Fluent 强调色主播放按钮。
func (c *Controller) playButton() {
	ui.Button("").Label("播放 / 暂停").Style(s.Dynamic(func() s.Attr { return playBtnStyle() })).
		OnClick(func() { c.dispatch("toggle-play") }).Children(func() {
		c.playIconView()
	})
}

// moreButton 是 WinUI CommandBar 的 ⋯ 溢出菜单：放低频动作，保持底栏只有一行。
func (c *Controller) moreButton() {
	ui.Button("").Label("更多").Style(s.Dynamic(func() s.Attr { return ctrlBtnStyle() })).
		PopoverMenuButton(c.buildOverflowMenu, ui.PopoverMenuButtonOptions{
			Placement: ui.Placement{Side: ui.SideTop, Align: s.End},
		}).Children(func() {
		ui.Icon(iconMore).Style(s.Of(s.Width(16), s.Height(16), s.TextColor(s.Palette.Text)))
	})
}

// buildOverflowMenu 填充 ⋯ 溢出菜单：倍速、连播、置顶、迷你模式、截图、字幕切换/延迟、快捷键、打开其他视频、在文件夹中显示、复制路径。
func (c *Controller) buildOverflowMenu(m *ui.Menu) {
	playing := c.Player != nil && c.Player.Playing()
	label := func(action domain.MenuAction) string {
		return domain.MenuLabel(action, playing, c.muted, c.loop, c.fullscreen, c.onTop, c.mini,
			c.subtitleOffsetMs(), c.bookmarkAt(), domain.CaptureFormat(c.prefs.CaptureFormat))
	}
	for _, rate := range domain.Rates {
		speed := domain.SpeedFromValue(rate)
		m.Item("倍速 " + speed.Label()).Checked(c.speed == speed).OnClick(func() { c.setSpeed(speed) })
	}
	m.Separator()
	m.Item(label(domain.MenuToggleLoop)).OnClick(func() { c.dispatch("toggle-loop") })
	m.Item(label(domain.MenuOnTop)).Trailing("T").OnClick(func() { c.dispatch("toggle-on-top") })
	m.Item(label(domain.MenuMini)).Trailing("Ctrl+M").OnClick(func() { c.dispatch("toggle-mini") })
	capItem := m.Item(label(domain.MenuCapture)).OnClick(func() { c.dispatch("capture") })
	copyItem := m.Item(label(domain.MenuCopyFrame)).OnClick(func() { c.dispatch("capture-clipboard") })
	if c.Player == nil || c.Path == "" {
		capItem.Disabled(true).Tooltip("请先打开视频")
		copyItem.Disabled(true).Tooltip("请先打开视频")
	}
	c.bookmarkSubmenu(m)
	m.Item("媒体信息").OnClick(func() { c.ShowMediaInfo() })
	if c.playlistOn.Get() {
		m.Item("隐藏播放列表").OnClick(func() { c.dispatch("toggle-playlist") })
	} else {
		m.Item("显示播放列表").OnClick(func() { c.dispatch("toggle-playlist") })
	}
	if c.subtitlePath != "" {
		if c.subtitleOn.Get() {
			m.Item("关闭字幕").OnClick(func() { c.dispatch("toggle-subtitle") })
		} else {
			m.Item("显示字幕").OnClick(func() { c.dispatch("toggle-subtitle") })
		}
	} else {
		m.Item("加载字幕…").OnClick(func() { c.dispatch("load-subtitle") })
	}
	c.audioTrackSubmenu(m)
	c.subtitleTrackSubmenu(m)
	m.Item("字幕字号").OnClick(func() { c.dispatch("subtitle-size") })
	m.Item("字幕样式（" + domain.SubtitleStyleLabel(c.subtitleStyle) + "）").Trailing("Shift+V").
		OnClick(func() { c.dispatch("subtitle-style-cycle") })
	m.Item(label(domain.MenuCycleSubtitle)).Trailing("N").OnClick(func() { c.dispatch("cycle-subtitle") })
	m.Item(label(domain.MenuOffsetBack)).Trailing("<").OnClick(func() { c.dispatch("subtitle-offset-back") })
	m.Item(label(domain.MenuOffsetForward)).Trailing(">").OnClick(func() { c.dispatch("subtitle-offset-forward") })
	m.Item(label(domain.MenuOffsetReset)).OnClick(func() { c.dispatch("subtitle-offset-reset") })
	m.Item(label(domain.MenuHelp)).OnClick(func() { c.dispatch("help") })
	m.Separator()
	m.Item(label(domain.MenuOpenFile)).OnClick(func() { c.dispatch("open-file") })
	m.Item(label(domain.MenuReveal)).OnClick(func() { c.dispatch("reveal") })
	m.Item(label(domain.MenuCopyPath)).OnClick(func() { c.dispatch("copy-path") })
}

// rateSubmenu 列出所有可选倍速（右键菜单「倍速…」入口）。
func (c *Controller) rateSubmenu(m *ui.Menu) *ui.MenuItem {
	return m.Submenu(domain.MenuLabel(domain.MenuRate, false, false, false, false, false), func(sub *ui.Menu) {
		for _, rate := range domain.Rates {
			speed := domain.SpeedFromValue(rate)
			sub.Item("倍速 " + speed.Label()).Radio(c.speed == speed).OnClick(func() { c.setSpeed(speed) })
		}
	})
}

// audioTrackSubmenu 列出媒体引擎识别到的原生音轨（当前选中项带单选标记）。
func (c *Controller) audioTrackSubmenu(m *ui.Menu) *ui.MenuItem {
	return m.Submenu("音轨", func(sub *ui.Menu) {
		c.RefreshAudioTracks()
		if len(c.audioTracks) == 0 {
			sub.Item("当前视频没有可切换的音轨").Disabled(true)
			return
		}
		for _, tr := range c.audioTracks {
			t := tr
			sub.Item(domain.AudioTrackLabel(t.Name, t.Language, int(t.Index))).
				Radio(t.Selected).OnClick(func() { c.SelectAudioTrack(t.Index) })
		}
	})
}

// subtitleTrackSubmenu 列出同目录外挂字幕与容器/媒体内嵌字幕轨，支持直接切换或关闭。
func (c *Controller) subtitleTrackSubmenu(m *ui.Menu) *ui.MenuItem {
	return m.Submenu("字幕轨道", func(sub *ui.Menu) {
		cands := c.subtitleCandidates
		if len(cands) == 0 && c.Path != "" {
			cands = domain.FindSubtitles(c.Path)
		}
		if c.subtitlePath != "" {
			sub.Item("关闭外挂字幕").Radio(!c.subtitleOn.Get()).OnClick(func() { c.dispatch("toggle-subtitle") })
		}
		for _, p := range cands {
			path := p
			sub.Item(domain.SubtitleTrackLabel(path)).
				Radio(c.subtitleOn.Get() && c.subtitlePath == path).
				OnClick(func() { c.LoadSubtitle(path) })
		}
		if len(cands) == 0 {
			sub.Item("同目录没有匹配字幕").Disabled(true)
		}
		// 首选直接从 MKV/MP4 容器提取内嵌字幕文本（可由自绘样式渲染并烧录到截图）。
		c.RefreshEmbeddedSubtitleTracks()
		if len(c.embeddedTracks) > 0 {
			sub.Separator()
			for i, tr := range c.embeddedTracks {
				idx := i
				sub.Item(tr.Label()).
					Radio(c.subtitleOn.Get() && c.embeddedTrackIndex == idx).
					OnClick(func() { c.LoadEmbeddedSubtitle(idx) })
			}
		} else {
			// 兜底：引擎若暴露了流级内嵌字幕轨，则允许开关（系统渲染）。
			c.RefreshEmbeddedSubtitleStreams()
			if len(c.subtitleTracks) > 0 {
				sub.Separator()
				for _, tr := range c.subtitleTracks {
					t := tr
					sub.Item(domain.EmbeddedSubtitleTrackLabel(t.Name, t.Language, int(t.Index))).
						Radio(t.Selected).
						OnClick(func() { c.SelectEmbeddedSubtitleTrack(t.Index, !t.Selected) })
				}
			}
		}
		sub.Separator()
		sub.Item("加载字幕文件…").Trailing("S").OnClick(func() { c.dispatch("load-subtitle") })
	})
}

// bookmarkSubmenu 把书签动作收进一级子菜单，避免右键/⋯ 菜单在小窗口里过高。
func (c *Controller) bookmarkSubmenu(m *ui.Menu) *ui.MenuItem {
	bm := c.bookmarkAt()
	toggle := "添加书签"
	if bm.Has {
		toggle = "移除书签 " + domain.Clock(bm.Seconds)
	}
	return m.Submenu("时间书签", func(sub *ui.Menu) {
		sub.Item(toggle).Trailing("K").OnClick(func() { c.dispatch("toggle-bookmark") })
		sub.Item("上一个书签").Trailing("Shift+←").OnClick(func() { c.dispatch("bookmark-prev") })
		sub.Item("下一个书签").Trailing("Shift+→").OnClick(func() { c.dispatch("bookmark-next") })
		sub.Item("清空本片书签").OnClick(func() { c.dispatch("clear-bookmarks") })
		if c.bookmarkSideOn != nil && c.bookmarkSideOn.Get() {
			sub.Item("隐藏书签列表").Trailing("Ctrl+B").OnClick(func() { c.dispatch("toggle-bookmarks") })
		} else {
			sub.Item("显示书签列表").Trailing("Ctrl+B").OnClick(func() { c.dispatch("toggle-bookmarks") })
		}
	})
}

// seekBar 是时间轴中段：命中区高 24px，轨道 4px，滑块 12px 随进度精确贴合轨道两端。
func (c *Controller) seekBar() {
	const knob = 12.0
	ui.Box().Style(s.Of(
		s.Grow(1), s.MinWidth(80), s.Height(24), s.Position(s.Relative),
		s.Align(s.Center),
	)).OnScroll(func(e ui.ScrollEvent) bool {
		steps := domain.WheelSteps(&c.wheelAcc, wheelLines(e))
		if steps == 0 {
			return true
		}
		if steps > 0 {
			for range int(steps) {
				c.dispatch("seek-forward")
			}
		} else {
			for range int(-steps) {
				c.dispatch("seek-back")
			}
		}
		c.bumpActivity()
		return true
	}).Children(func() {
		// 轨道上下各留 10px 透明命中区，滑块与 4px 可见轨道共用同一个垂直中心。
		track := ui.Box().Label("进度条轨道").Style(s.Of(
			s.Width(s.Fill), s.Height(24), s.Radius(2), s.Background(s.Transparent),
			s.Padding(10, 0), s.Align(s.Center),
		))
		track.OnPointer(func(e ui.PointerEvent) {
			// e.X 相对命中元素；用元素实测宽度换算比例，保证 HiDPI 下点击位置准确。
			w := track.LayoutBounds().W
			switch e.Kind {
			case ui.PointerMove:
				// MyGo 只在按住按键时才向 OnPointer 派发 PointerMove，因此这里必定是拖动；
				// 未按住的悬停移动由 OnPointerMove 驱动。e.Y 相对轨道顶部，上拉超过阈值进入 HUD。
				c.seekAtPointerY(e.X, e.Y, w, false)
				c.bumpActivity()
			case ui.PointerPress, ui.PointerRelease:
				if e.Button != 0 {
					return
				}
				c.seekAtPointer(e.X, w, e.Kind == ui.PointerRelease)
				c.bumpActivity()
			case ui.PointerCancel:
				c.cancelSeekPointer()
			}
		}).OnPointerMove(func(x, y float32) {
			// 未按住时的悬停移动：MyGo 只通过 OnPointerMove 派发，
			// OnPointer 的 PointerMove 只在按下拖动时出现。
			w := track.LayoutBounds().W
			c.updateHoverPreview(domain.SeekRatio(float64(x), float64(w)), float64(w))
		}).OnHover(func(in bool) {
			if !in {
				c.clearHoverPreview()
			}
		}).Children(func() {
			ui.Box().Style(s.Of(
				s.Width(s.Fill), s.Height(4), s.Radius(2), s.Background(s.Palette.SurfacePressed),
			)).Children(func() {
				ui.Box().Style(s.Dynamic(func() s.Attr {
					return s.Width(s.Percent(float32(c.seekFill.Get() * 100)))
				})).Style(s.Of(s.Height(s.Fill), s.Radius(2), s.Background(s.Palette.Accent)))
			})
		})
		// 滑块与轨道同宽、同百分比基准：Left(ratio*100%) - 6px 使中心精确落在进度点；
		// 轨道可见 4px 轨的垂直中心在命中区 Y+12，故滑块 Top(6)（高 12）与之重合。
		ui.Box().Label("进度滑块").Style(s.Dynamic(func() s.Attr {
			return s.Of(
				s.Position(s.Absolute), s.Left(s.Percent(float32(c.seekKnob.Get()*100))),
				s.MarginLeft(-knob/2), s.Top(6), s.Width(knob), s.Height(knob),
				s.Radius(knob/2), s.Background(s.Palette.Accent),
			)
		}))
		// AB 循环 A/B 点标记：仅区间完整设定时显示。
		ui.Show(c.abOn, func() {
			dur := 0.0
			if c.Player != nil {
				dur = c.Player.Duration().Seconds()
			}
			if dur > 0 {
				ui.Box().Style(abMarkerStyle(domain.SeekRatio(c.ab.A, dur)))
				ui.Box().Style(abMarkerStyle(domain.SeekRatio(c.ab.B, dur)))
			}
		})
		// 时间书签刻度：随书签增删改实时刷新，与 AB 标记的强调色区分。
		if c.bookmarkVer != nil {
			ui.For(func() []float64 {
				c.bookmarkVer.Get()
				return domain.BookmarkRatios(c.bookmarks, c.bookmarkDur)
			}, func(r float64) float64 { return r }, func(r float64) {
				ui.Box().Style(bookmarkMarkerStyle(r))
			})
		}
		// 预览浮层：悬停、点击与拖动时显示当前进度缩略图 + 时间码 + 上拉提示，
		// 淡入淡出并贴边夹回，不随控件条隐藏而残留。
		ui.Show(func() bool { return c.hoverLabel.Get() != "" }, func() {
			ui.Column().Style(s.Dynamic(func() s.Attr {
				c.hoverLabel.Get()
				return hoverPreviewStyle(c.hoverRatio.Get())
			})).Children(func() {
				ui.Show(func() bool { return c.hoverThumb.Get() != nil }, func() {
					ui.Box().Style(s.Of(
						s.Width(domain.HoverThumbWidth), s.Height(domain.HoverThumbHeight),
						s.Radius(4), s.Background(s.Palette.SurfacePressed),
						s.BorderWidth(1), s.BorderColor(s.Palette.Border),
					)).Children(func() {
						ui.Image(c.hoverThumb).Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
					})
				})
				ui.Box().Style(s.Of(
					s.Width(domain.HoverThumbWidth), s.Height(22),
					s.Align(s.Center), s.Justify(s.Center), s.Radius(4),
					s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
				)).Children(func() {
					ui.Text(c.hoverLabel).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.Text)))
				})
				// 明显的上拉可发现性提示：SVG 箭头 + 文案，跟随浮层淡入淡出。
				ui.Box().Style(pullTipStyle()).Children(func() {
					ui.Icon(iconChevronUp).Style(s.Of(s.Width(12), s.Height(12), s.TextColor(s.Palette.AccentText)))
					ui.Text("向上拖动 · 按秒微调").Style(s.Of(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(s.Palette.AccentText)))
				})
			})
		})
		// 拖动上拉 HUD：按住进度条向上拉超过 domain.HudPullThreshold 时出现，
		// 显示当前整秒的精确帧、时:分:秒时间码与前后 ±5 秒刻度尺（每秒一格）。
		ui.Show(c.hudOn, func() {
			ui.Column().Style(s.Dynamic(func() s.Attr {
				return hudStyle(c.hudRatio.Get())
			})).Children(func() {
				ui.Box().Style(s.Of(
					s.Width(domain.HudThumbWidth), s.Height(domain.HudThumbHeight),
					s.Radius(4), s.Background(s.Hex("#000000")),
					s.BorderWidth(1), s.BorderColor(s.Palette.Border),
				)).Children(func() {
					ui.Show(func() bool { return c.scrubFrame.Get() != nil }, func() {
						ui.Image(c.scrubFrame).Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
					})
				})
				ui.Text(c.hudSec).Style(s.Of(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text)))
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.End))).Children(func() {
					ui.For(c.hudTicks, func(t int) int { return t }, func(t int) {
						ui.Column().Style(s.Of(s.Grow(1), s.Gap(2), s.Align(s.Center))).Children(func() {
							ui.Box().Style(s.Dynamic(func() s.Attr {
								col := s.Palette.TextMuted
								if c.hudCurrent.Get() == t {
									col = s.Palette.Accent
								}
								return s.Of(s.Width(2), s.Height(6), s.Radius(1), s.Background(col),
									fluent.Motion(fluent.HoverMotion))
							}))
							ui.Text(func() string { return domain.HudTickLabel(t) }).Style(s.Dynamic(func() s.Attr {
								col := s.Palette.TextMuted
								if c.hudCurrent.Get() == t {
									col = s.Palette.Accent
								}
								return s.Of(s.FontSize(9), s.TextColor(col),
									fluent.Motion(fluent.HoverMotion))
							}))
						})
					})
				})
				ui.Text("左右按秒定位 · 松手跳转").Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.Text)))
			})
		})
	})
}

// iconButton 是 32px Fluent 扁平图标按钮（SVG + 无 emoji 字形）。
func (c *Controller) iconButton(icon any, label, action string, active *ui.Signal[bool]) {
	ui.Button("").Label(label).Style(s.Dynamic(func() s.Attr {
		if active != nil && active.Get() {
			return ctrlBtnActiveStyle()
		}
		return ctrlBtnStyle()
	})).OnClick(func() { c.dispatch(action) }).Children(func() {
		switch v := icon.(type) {
		case ui.Element:
			_ = v // 已构造好的响应式图标元素（如播放/暂停状态图标），构造时已挂到当前 Children
		case *ui.SVG:
			ui.Icon(v).Style(s.Of(s.Width(16), s.Height(16), s.TextColor(s.Palette.Text)))
		case func() *ui.SVG:
			ui.Icon(v).Style(s.Of(s.Width(16), s.Height(16), s.TextColor(s.Palette.Text)))
		}
	})
}

// volumeSlider 是可拖动的 72px 音量滑条，按住即改音量并刷新 OSD。
func (c *Controller) volumeSlider() {
	const width = 72.0
	const knob = 10.0
	ui.Box().Style(s.Of(s.Width(width), s.Height(30), s.Padding(0, 6), s.Align(s.Center), s.Justify(s.Center))).
		OnScroll(func(e ui.ScrollEvent) bool {
			c.volumeWheel(e)
			return true
		}).Children(func() {
		track := ui.Box().Label("音量轨道").Style(s.Of(s.Width(s.Fill), s.Height(4), s.Radius(2), s.Background(s.Palette.SurfacePressed)))
		track.OnPointer(func(e ui.PointerEvent) {
			w := track.LayoutBounds().W
			switch e.Kind {
			case ui.PointerPress, ui.PointerMove:
				if e.Button != 0 {
					return
				}
				c.setVolume(domain.ClampVolume(domain.SeekRatio(float64(e.X), float64(w))))
				c.bumpActivity()
			case ui.PointerRelease:
				c.bumpActivity()
			}
		}).Children(func() {
			ui.Box().Style(s.Of(
				s.Dynamic(func() s.Attr {
					return s.Width(s.Percent(float32(c.volumeVal.Get() * 100)))
				}),
				s.Height(s.Fill), s.Radius(2), s.Background(s.Palette.TextMuted),
			))
		})
		ui.Box().Style(s.Dynamic(func() s.Attr {
			return s.Of(
				s.Position(s.Absolute), s.Left(s.Percent(float32(c.volumeVal.Get()*100))),
				s.MarginLeft(-knob/2), s.Top(10), s.Width(knob), s.Height(knob),
				s.Radius(knob/2), s.Background(s.Palette.TextMuted),
			)
		}))
	})
}

// subtitleView 是字幕浮层：支持预设样式、自定义颜色/描边/位置与 ASS 覆盖标签富文本。
func (c *Controller) subtitleView() {
	ui.Show(func() bool { return c.subtitleOn.Get() && c.subtitleText.Get() != "" }, func() {
		ui.Box().Style(s.Dynamic(func() s.Attr {
			c.subtitleVer.Get()
			return subtitleBoxAttr(c.subtitleStyle, c.subtitlePosition, c.subtitleAppearance)
		})).Children(func() {
			ui.Dynamic(func() {
				c.subtitleVer.Get()
				spans := c.subtitleUISpans()
				if len(spans) > 0 {
					ui.Spans(spans).Style(s.Dynamic(func() s.Attr {
						return subtitleStyleAttr(c.subtitleStyle, c.subtitleFont.Get(), c.subtitleColor, c.subtitleOutline, c.subtitleAppearance)
					}))
					return
				}
				ui.Text(c.subtitleText).Style(s.Dynamic(func() s.Attr {
					return subtitleStyleAttr(c.subtitleStyle, c.subtitleFont.Get(), c.subtitleColor, c.subtitleOutline, c.subtitleAppearance)
				}))
			})
		})
	})
}

// infoView 是媒体信息浮层：分辨率、帧率、时长、文件大小与路径。
func (c *Controller) infoView() {
	ui.Show(c.infoOn, func() {
		ui.Box().Style(overlayBackdrop()).OnPointer(func(e ui.PointerEvent) {
			if e.Kind == ui.PointerPress {
				c.infoOn.Set(false)
			}
		})
		ui.Box().Style(overlayCenter()).Children(func() {
			ui.Column().Style(overlayPanel()).Children(func() {
				ui.Text("媒体信息").Style(panelTitle)
				ui.Divider()
				ui.Text(c.infoText).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Text), s.LineHeight(1.6)))
			})
		})
	})
}

// helpView 是快捷键帮助浮层。
func (c *Controller) helpView() {
	ui.Show(c.helpOn, func() {
		ui.Box().Style(overlayBackdrop()).OnPointer(func(e ui.PointerEvent) {
			if e.Kind == ui.PointerPress {
				c.helpOn.Set(false)
			}
		})
		ui.Box().Style(overlayCenter()).Children(func() {
			ui.Column().Style(overlayPanel()).Children(func() {
				ui.Text("快捷键").Style(panelTitle)
				ui.Divider()
				ui.ScrollView().Style(s.Of(s.MaxHeight(360))).Children(func() {
					ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
						for _, d := range domain.Shortcuts {
							ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10))).Children(func() {
								ui.Text(d.Keys).Style(keyChip)
								ui.Text(d.Label).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1)))
							})
						}
					})
				})
			})
		})
	})
}

// handleFileDrop 接收拖入的视频（当前窗口换片）或外挂字幕（直接加载）。
func (c *Controller) handleFileDrop(files []string) {
	for _, f := range files {
		if domain.IsVideo(f) {
			if samePlaybackPath(f, c.Path) {
				c.notice("正在播放中：" + filepath.Base(f))
				c.bumpActivity()
				return
			}
			if c.onOpenPath != nil {
				c.onOpenPath(f)
			}
			return
		}
	}
	for _, f := range files {
		if domain.IsSubtitle(f) {
			c.LoadSubtitle(f)
			return
		}
	}
	c.notice("拖入的内容里没有视频或字幕")
}

// wheelLines 把 MyGo ScrollEvent 换算成"行"：触控板像素按 48px ≈ 1 行。
func wheelLines(e ui.ScrollEvent) float64 {
	if e.Precise {
		return float64(-e.DY) / 48.0
	}
	return float64(-e.DY)
}

// playIconView 用直接读取播放器信号的 SVG 函数驱动图标：MyGo 的 Icon 绑定
// 只跟踪函数内读到的 Signal（不能用 Effect 写普通局部变量，那样不会重绘）。
func (c *Controller) playIconView() ui.Element {
	icon := func() *ui.SVG {
		if c.Player == nil {
			return iconPlay
		}
		if c.Player.IsPlaying() {
			return iconPause
		}
		if c.Player.Ended() {
			return iconReplay
		}
		return iconPlay
	}
	return ui.Icon(icon).Label("播放图标").Style(s.Of(
		s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center),
		s.TextColor(s.Palette.AccentText),
	))
}

func (c *Controller) loopIcon() func() *ui.SVG {
	return func() *ui.SVG {
		if c.loopOn.Get() {
			return iconLoop
		}
		return iconLoopOff
	}
}

func (c *Controller) fullscreenIcon() func() *ui.SVG {
	return func() *ui.SVG {
		if c.fullscreenOn.Get() {
			return iconRestore
		}
		return iconFull
	}
}

func (c *Controller) volumeIcon() func() *ui.SVG {
	return func() *ui.SVG {
		level := c.volumeVal.Get()
		if c.mutedOn.Get() || level <= 0 {
			return iconMuted
		}
		if level < 0.5 {
			return iconVolumeLow
		}
		return iconVolume
	}
}
