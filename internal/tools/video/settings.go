// 视频播放器自己的设置行：由工具切片自描述，底座按通用契约渲染，
// 不认识视频播放器。读写都走 domain.VideoPrefs（存在 tool_data["video"]）。
package video

import (
	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// Settings 返回视频播放器当前的设置行；每次进入工具页重新求值。
func Settings(cfg core.ConfigWithLegacy) []tools.SettingDef {
	p := domain.GetPrefs(cfg)
	return []tools.SettingDef{
		{
			Key: "play_mode", Label: "播放模式",
			Desc: domain.PlayModeDesc(p.PlayMode),
			Kind: "action", ActionLabel: domain.PlayModeLabel(p.PlayMode),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.PlayMode = domain.NextPlayMode(p.PlayMode)
				})
			},
		},
		{
			Key: "playlist_sort", Label: "播放列表排序",
			Desc: domain.PlaylistSortDesc(p.PlaylistSort),
			Kind: "action", ActionLabel: domain.PlaylistSortLabel(p.PlaylistSort),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.PlaylistSort = domain.NextPlaylistSort(p.PlaylistSort)
				})
			},
		},
		{
			Key: "subtitle_size", Label: "字幕字号",
			Desc: "当前：" + domain.SubtitleSizeLabel(p.SubtitleSize) + "（切换字幕字号，按 Shift+S 也可切换）。",
			Kind: "action", ActionLabel: domain.SubtitleSizeLabel(p.SubtitleSize),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.SubtitleSize = domain.NextSubtitleSize(p.SubtitleSize)
				})
			},
		},
		{
			Key: "subtitle_style", Label: "字幕样式",
			Desc: domain.SubtitleStyleDesc(p.SubtitleStyle),
			Kind: "action", ActionLabel: domain.SubtitleStyleLabel(p.SubtitleStyle),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.SubtitleStyle = domain.NextSubtitleStyle(p.SubtitleStyle)
				})
			},
		},
		{
			Key: "subtitle_color", Label: "字幕颜色",
			Desc: domain.SubtitleColorDesc(p.SubtitleColor),
			Kind: "action", ActionLabel: domain.SubtitleColorLabel(p.SubtitleColor),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.SubtitleColor = domain.NextSubtitleColor(p.SubtitleColor)
				})
			},
		},
		{
			Key: "subtitle_position", Label: "字幕位置",
			Desc: domain.SubtitlePositionDesc(p.SubtitlePosition),
			Kind: "action", ActionLabel: domain.SubtitlePositionLabel(p.SubtitlePosition),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.SubtitlePosition = domain.NextSubtitlePosition(p.SubtitlePosition)
				})
			},
		},
		{
			Key: "subtitle_outline", Label: "字幕描边",
			Desc: domain.SubtitleOutlineDesc(p.SubtitleOutline),
			Kind: "action", ActionLabel: domain.SubtitleOutlineLabel(p.SubtitleOutline),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.SubtitleOutline = domain.NextSubtitleOutline(p.SubtitleOutline)
				})
			},
		},
		{
			Key: "capture_name_template", Label: "截图命名",
			Desc: domain.CaptureNameDesc(p.CaptureNameTemplate),
			Kind: "action", ActionLabel: domain.CaptureNameLabel(p.CaptureNameTemplate),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.CaptureNameTemplate = domain.NextCaptureNameTemplate(p.CaptureNameTemplate)
				})
			},
		},
		{
			Key: "reset_playlist_order", Label: "播放列表自定义排序",
			Desc: "清除播放列表侧栏中用上移/下移按钮手动调整过的顺序，恢复按排序模式排列。",
			Kind: "action", ActionLabel: "重置",
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.PlaylistOrder = map[string][]string{}
				})
			},
		},
		{
			Key: "reset_playlist_width", Label: "播放列表宽度",
			Desc: "拖动播放列表右边缘可自定义宽度（180–420 像素）。点击恢复默认宽度 240 像素。",
			Kind: "action", ActionLabel: "恢复默认",
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.PlaylistWidth = domain.PlaylistWidthDefault
				})
			},
		},
		{
			Key: "capture_dir", Label: "截图保存位置",
			Desc: domain.CaptureDirDesc(p.CaptureDir),
			Kind: "action", ActionLabel: domain.CaptureDirLabel(p.CaptureDir),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.CaptureDir = domain.NextCaptureDir(p.CaptureDir)
				})
			},
		},
		{
			Key: "capture_format", Label: "截图格式",
			Desc: domain.CaptureFormatDesc(p.CaptureFormat),
			Kind: "action", ActionLabel: domain.CaptureFormatLabel(p.CaptureFormat),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.CaptureFormat = domain.NextCaptureFormat(p.CaptureFormat)
				})
			},
		},
		{
			Key: "auto_subtitle", Label: "自动加载字幕",
			Desc: "打开视频时自动加载同目录的同名字幕（.srt / .ass / .ssa）。",
			Kind: "toggle", Bool: p.AutoSubtitle,
			OnBool: func(cfg *core.ConfigWithLegacy, v bool) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) { p.AutoSubtitle = v })
			},
		},
		{
			Key: "burn_subtitle", Label: "截图包含字幕",
			Desc: "截图与复制当前画面时，把当前显示的字幕叠加到画面底部。",
			Kind: "toggle", Bool: p.BurnSubtitle,
			OnBool: func(cfg *core.ConfigWithLegacy, v bool) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) { p.BurnSubtitle = v })
			},
		},
		{
			Key: "clear_bookmarks", Label: "时间书签",
			Desc: "清空所有视频里按 K 添加的时间书签，不影响续播记录。",
			Kind: "action", ActionLabel: "清空",
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.Bookmarks = map[string][]domain.Bookmark{}
				})
			},
		},
		{
			Key: "reset_size", Label: "窗口尺寸",
			Desc: "清掉记住的窗口位置与尺寸，下次开窗重新按默认摆放。",
			Kind: "action", ActionLabel: "重置",
			ResetWindowGeometry: true,
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) { p.Size = nil; p.Pos = nil })
			},
		},
		{
			Key: "backend_limits", Label: "后端能力说明",
			Desc: "倍速由 Windows 媒体引擎按 HTML5 playbackRate 语义实现并保持音高（实际音质取决于系统解码器）；MKV/MP4 内嵌字幕文本由本程序解析，与外挂字幕共用样式、时间偏移与截图烧录；ASS 矢量绘图与定位动画不渲染，少数由引擎直接暴露的流级字幕轨由系统渲染且不进截图烧录。",
			Kind: "note",
		},
		{
			Key: "clear_progress", Label: "续播记录",
			Desc: "清空所有视频的续播位置记录，下次打开视频从头开始播放。",
			Kind: "action", ActionLabel: "清空",
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.VideoPrefs) {
					p.Progress = map[string]domain.VideoProgress{}
				})
			},
		},
	}
}
