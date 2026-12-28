package domain

import "strings"

// ParseSubtitles 解析 SRT / WebVTT / ASS 字幕，最多返回 2000 条。
func ParseSubtitles(text string) []SubtitleCue {
	s := strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && strings.HasPrefix(strings.ToUpper(strings.TrimSpace(lines[0])), "WEBVTT") {
		return parseVTT(lines)
	}
	// ASS / SSA：Dialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,文本
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "Dialogue:") {
			return parseASS(lines)
		}
	}
	return parseSRT(lines)
}

func parseSRT(lines []string) []SubtitleCue {
	var out []SubtitleCue
	for i := 0; i < len(lines) && len(out) < 2000; i++ {
		line := strings.TrimSpace(lines[i])
		if !srtTimeRe.MatchString(line) {
			continue
		}
		parts := strings.SplitN(line, "-->", 2)
		if len(parts) != 2 {
			continue
		}
		cue := SubtitleCue{Start: strings.TrimSpace(parts[0]), End: strings.TrimSpace(parts[1])}
		var body []string
		for i+1 < len(lines) {
			next := strings.TrimSpace(lines[i+1])
			if next == "" {
				break
			}
			body = append(body, next)
			i++
		}
		cue.Text = strings.Join(body, "\n")
		if cue.Text != "" {
			out = append(out, cue)
		}
	}
	return out
}

func parseVTT(lines []string) []SubtitleCue {
	var out []SubtitleCue
	for i := 0; i < len(lines) && len(out) < 2000; i++ {
		line := strings.TrimSpace(lines[i])
		if !vttTimeRe.MatchString(line) {
			continue
		}
		parts := strings.SplitN(line, "-->", 2)
		if len(parts) != 2 {
			continue
		}
		end := strings.TrimSpace(parts[1])
		if f := strings.Fields(end); len(f) > 0 {
			end = f[0]
		}
		cue := SubtitleCue{Start: strings.TrimSpace(parts[0]), End: end}
		var body []string
		for i+1 < len(lines) {
			next := strings.TrimSpace(lines[i+1])
			if next == "" {
				break
			}
			body = append(body, next)
			i++
		}
		cue.Text = strings.Join(body, "\n")
		if cue.Text != "" {
			out = append(out, cue)
		}
	}
	return out
}

func parseASS(lines []string) []SubtitleCue {
	var out []SubtitleCue
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Dialogue:") || len(out) >= 2000 {
			continue
		}
		body := strings.TrimSpace(strings.TrimPrefix(line, "Dialogue:"))
		fields := strings.SplitN(body, ",", 10)
		if len(fields) < 10 {
			continue
		}
		text := fields[9]
		for {
			start := strings.Index(text, "{")
			end := strings.Index(text, "}")
			if start < 0 || end < start {
				break
			}
			text = text[:start] + text[end+1:]
		}
		text = strings.ReplaceAll(text, `\N`, "\n")
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		out = append(out, SubtitleCue{Start: fields[1], End: fields[2], Text: text})
	}
	return out
}
