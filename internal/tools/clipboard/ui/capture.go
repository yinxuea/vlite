package clipboardui

import (
	"time"

	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
)

// EntryFromItem 把标准化剪贴板内容按偏好转成历史条目；图片会写入缓存目录。
// 纯领域逻辑 + 图片落盘，与窗口和后台监听共用，避免两处捕获规则漂移。
func EntryFromItem(item ClipboardItem, prefs domain.Prefs, dataDir string) (*domain.Entry, bool) {
	now := time.Now()
	switch {
	case len(item.Files) > 0:
		files := append([]string(nil), item.Files...)
		fp := domain.Fingerprint(domain.KindFiles, "", files, nil)
		return &domain.Entry{
			ID:          domain.NewID(now, fp),
			Kind:        domain.KindFiles,
			Files:       files,
			Text:        joinLines(files),
			Fingerprint: fp,
			At:          now,
		}, true
	case len(item.PNG) > 0:
		if !prefs.CaptureImages || len(item.PNG) > prefs.MaxImageBytes {
			return nil, false
		}
		name, w, h, err := store.SaveImage(dataDir, item.PNG)
		if err != nil {
			return nil, false
		}
		fp := domain.Fingerprint(domain.KindImage, "", nil, item.PNG)
		return &domain.Entry{
			ID:          domain.NewID(now, fp),
			Kind:        domain.KindImage,
			ImageFile:   name,
			ImageW:      w,
			ImageH:      h,
			Text:        "图片",
			Fingerprint: fp,
			At:          now,
		}, true
	default:
		text := item.Text
		if text == "" {
			text = item.HTML
		}
		if text == "" {
			return nil, false
		}
		runes := []rune(text)
		if len(runes) > prefs.MaxTextChars {
			text = string(runes[:prefs.MaxTextChars])
		}
		kind := domain.ClassifyText(text)
		fp := domain.Fingerprint(kind, text, nil, nil)
		html := item.HTML
		if len(html) > 0 {
			// 富文本 HTML 只作为渲染来源保存，限制体积避免配置膨胀；
			// 文本仍以纯文本为准，去重指纹也只看文本。
			limit := prefs.MaxTextChars * 4
			if runes := []rune(html); len(runes) > limit {
				html = string(runes[:limit])
			}
		}
		return &domain.Entry{
			ID:          domain.NewID(now, fp),
			Kind:        kind,
			Text:        text,
			HTML:        html,
			Fingerprint: fp,
			At:          now,
		}, true
	}
}

// AppendCaptured 按偏好把一次剪贴板快照加入历史（含敏感过滤、去重与图片清理）。
// 不负责持久化：由调用方（窗口 Controller 或后台 Daemon）保存 payload。
func AppendCaptured(p *store.Payload, item ClipboardItem, dataDir string) (bool, *domain.Entry) {
	if item.Empty() {
		return false, nil
	}
	if p.Prefs.IgnoreSensitive && (domain.IsSensitive(item.Text) || domain.IsSensitive(item.HTML)) {
		return false, nil
	}
	e, ok := EntryFromItem(item, p.Prefs, dataDir)
	if !ok {
		return false, nil
	}
	added := p.History.Add(e, p.Prefs.MaxItems)
	if added && e.ImageFile != "" {
		PruneImages(dataDir, p.History)
	}
	return added, e
}
