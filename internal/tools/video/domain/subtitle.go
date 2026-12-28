// Package domain 的外挂字幕解析与自动发现：纯逻辑，不 import MyGo。
// 支持 SubRip (.srt) 与 SUBstation Alpha (.ass/.ssa) 的文本部分，
// 不含 ASS 绘图/定位/样式覆盖渲染；MyGo 视频后端没有字幕轨 API，由 VLite 侧自绘。
package domain

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// SubtitleSpan 是 ASS 覆盖标签切分出的带样式文本片段。
// 空字段表示继承当前字幕样式预设；Color 为 "#RRGGBB"。
type SubtitleSpan struct {
	Text     string
	Color    string
	Bold     bool
	Italic   bool
	FontSize int // 像素，0 表示跟随预设字号
	Alpha    int // 0=不透明，255=全透明
	Outline  int // 描边像素，0=跟随预设
}

// SubtitleAppearance 是一条字幕的整行样式（来自 [V4+ Styles] 或行内覆盖标签）。
type SubtitleAppearance struct {
	Color    string
	Bold     bool
	Italic   bool
	FontSize int
	Align    int // ASS 对齐码 1..9（7/8/9 为顶部，1/2/3 为底部）
	Outline  int
	PosX     float64 // \pos 归一化到 [0,1]
	PosY     float64
	HasPos   bool
}

// SubtitleCue 是一条带时间区间的字幕文本。
type SubtitleCue struct {
	Start      time.Duration
	End        time.Duration
	Text       string         // 纯文本（与旧版一致，供截图烧录/字幕搜索使用）
	Style      string         // ASS 引用的样式名
	Spans      []SubtitleSpan // 非空时含 ASS 行内样式片段
	Appearance SubtitleAppearance
}

// assStyle 是 [V4+ Styles] 中的一条样式定义（只取自绘需要的子集）。
type assStyle struct {
	PrimaryColour string
	Bold          bool
	Italic        bool
	Fontsize      int
	Alignment     int
	Outline       int
}

var subtitleExtensions = map[string]bool{".srt": true, ".ass": true, ".ssa": true}

// IsSubtitle 判断路径是否为支持的外挂字幕格式（大小写不敏感）。
func IsSubtitle(path string) bool {
	return subtitleExtensions[strings.ToLower(filepath.Ext(path))]
}

// DecodeSubtitleBytes 处理 UTF-8 / UTF-16LE / UTF-16BE 的 BOM 与换行差异。
func DecodeSubtitleBytes(data []byte) string {
	switch {
	case len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF:
		data = data[3:]
	case len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE:
		return decodeUTF16(data[2:], true)
	case len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF:
		return decodeUTF16(data[2:], false)
	}
	s := string(data)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func decodeUTF16(b []byte, little bool) string {
	n := len(b) / 2
	u := make([]uint16, n)
	for i := range n {
		if little {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		} else {
			u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
		}
	}
	return string(utf16.Decode(u))
}

// parseTimestamp 解析 SRT 的 HH:MM:SS,mmm 与 ASS 的 H:MM:SS.cc（1–3 位小数）。
func parseTimestamp(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0, false
	}
	h, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || h < 0 {
		return 0, false
	}
	m, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || m < 0 || m >= 60 {
		return 0, false
	}
	secStr := strings.TrimSpace(parts[2])
	sec := 0
	ms := 0
	if i := strings.IndexAny(secStr, ",."); i >= 0 {
		sec, err = strconv.Atoi(secStr[:i])
		if err != nil || sec < 0 || sec >= 60 {
			return 0, false
		}
		frac := secStr[i+1:]
		if len(frac) == 0 || len(frac) > 3 {
			return 0, false
		}
		for len(frac) < 3 {
			frac += "0"
		}
		ms, err = strconv.Atoi(frac)
		if err != nil || ms < 0 || ms > 999 {
			return 0, false
		}
	} else {
		sec, err = strconv.Atoi(secStr)
		if err != nil || sec < 0 || sec >= 60 {
			return 0, false
		}
	}
	return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute +
		time.Duration(sec)*time.Second + time.Duration(ms)*time.Millisecond, true
}

// ParseSRT 解析 SubRip 字幕；忽略序号行、空块与无效时间行，结果按开始时间排序。
func ParseSRT(data []byte) []SubtitleCue {
	text := DecodeSubtitleBytes(data)
	blocks := strings.Split(text, "\n\n")
	var cues []SubtitleCue
	for _, block := range blocks {
		lines := strings.Split(block, "\n")
		ti := -1
		for i, line := range lines {
			if strings.Contains(line, "-->") {
				ti = i
				break
			}
		}
		if ti < 0 {
			continue
		}
		times := strings.SplitN(lines[ti], "-->", 2)
		fields := strings.Fields(times[1])
		if len(fields) == 0 {
			continue
		}
		start, ok1 := parseTimestamp(times[0])
		end, ok2 := parseTimestamp(fields[0])
		if !ok1 || !ok2 || end <= start {
			// 有些文件的结束时间允许等于开始时间（瞬时帧），这里仍要求正区间。
			continue
		}
		body := strings.Join(lines[ti+1:], "\n")
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}
		cues = append(cues, SubtitleCue{Start: start, End: end, Text: body})
	}
	sort.SliceStable(cues, func(i, j int) bool { return cues[i].Start < cues[j].Start })
	return cues
}

// ParseASS 解析 ASS/SSA 的 [V4+ Styles] 样式与 [Events] Dialogue 行：
// 按 Format 列序取 Start/End/Style/Text，支持常用 {…} 覆盖标签子集
// （颜色/字号/粗斜体/对齐/描边/透明度/位置），不支持矢量绘图与定位动画。
func ParseASS(data []byte) []SubtitleCue {
	text := DecodeSubtitleBytes(data)
	lines := strings.Split(text, "\n")
	section := ""
	inEvents := false
	format := []string{"Layer", "Start", "End", "Style", "Name", "MarginL", "MarginR", "MarginV", "Effect", "Text"}
	styleFormat := []string{"Name", "Fontname", "Fontsize", "PrimaryColour", "SecondaryColour", "OutlineColour", "BackColour", "Bold", "Italic", "Underline", "StrikeOut", "ScaleX", "ScaleY", "Spacing", "Angle", "BorderStyle", "Outline", "Shadow", "Alignment", "MarginL", "MarginR", "MarginV", "Encoding"}
	styles := map[string]assStyle{}
	playResX, playResY := 1920, 1080
	var cues []SubtitleCue
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(line)
			inEvents = section == "[events]"
			continue
		}
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "playresx:") {
			if v, err := strconv.Atoi(strings.TrimSpace(line[len("playresx:"):])); err == nil && v > 0 {
				playResX = v
			}
			continue
		}
		if strings.HasPrefix(lower, "playresy:") {
			if v, err := strconv.Atoi(strings.TrimSpace(line[len("playresy:"):])); err == nil && v > 0 {
				playResY = v
			}
			continue
		}
		if !inEvents {
			if section == "[v4+ styles]" || section == "[v4 styles]" {
				switch {
				case strings.HasPrefix(lower, "format:"):
					cols := splitCSV(line[len("format:"):])
					if hasField(cols, "Name") {
						styleFormat = cols
					}
				case strings.HasPrefix(lower, "style:"):
					st := parseASSStyleLine(line[len("style:"):], styleFormat)
					if st.Name != "" {
						styles[strings.ToLower(st.Name)] = st.style
					}
				}
			}
			continue
		}
		if strings.HasPrefix(lower, "format:") {
			cols := splitCSV(line[len("format:"):])
			if hasField(cols, "Start") && hasField(cols, "End") && hasField(cols, "Text") {
				format = cols
			}
			continue
		}
		if !strings.HasPrefix(lower, "dialogue:") {
			continue
		}
		parts := strings.SplitN(line[len("dialogue:"):], ",", len(format))
		if len(parts) < len(format) {
			continue
		}
		si, ei, ti := indexOf(format, "Start"), indexOf(format, "End"), indexOf(format, "Text")
		styI := indexOf(format, "Style")
		if si < 0 || ei < 0 || ti < 0 {
			continue
		}
		start, ok1 := parseTimestamp(parts[si])
		end, ok2 := parseTimestamp(parts[ei])
		styleName := ""
		if styI >= 0 && styI < len(parts) {
			styleName = strings.TrimSpace(parts[styI])
		}
		// SplitN 上限为列数，Text 在末列时其后的逗号会完整保留在最后一段。
		plain, spans, app := parseASSBody(parts[ti], styles[strings.ToLower(styleName)], playResX, playResY)
		if !ok1 || !ok2 || end <= start || strings.TrimSpace(plain) == "" {
			continue
		}
		cues = append(cues, SubtitleCue{
			Start: start, End: end, Text: strings.TrimSpace(plain),
			Style: styleName, Spans: spans, Appearance: app,
		})
	}
	sort.SliceStable(cues, func(i, j int) bool { return cues[i].Start < cues[j].Start })
	return cues
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

type namedAssStyle struct {
	Name  string
	style assStyle
}

func parseASSStyleLine(line string, format []string) namedAssStyle {
	cols := splitCSV(line)
	var out namedAssStyle
	for i, col := range cols {
		if i >= len(format) {
			break
		}
		val := strings.TrimSpace(col)
		switch strings.ToLower(format[i]) {
		case "name":
			out.Name = val
		case "primarycolour":
			out.style.PrimaryColour = parseASSColor(val)
		case "bold":
			out.style.Bold = val == "-1" || val == "1"
		case "italic":
			out.style.Italic = val == "-1" || val == "1"
		case "fontsize":
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				out.style.Fontsize = n
			}
		case "alignment":
			if n, err := strconv.Atoi(val); err == nil && n >= 1 && n <= 9 {
				out.style.Alignment = n
			}
		case "outline":
			if f, err := strconv.ParseFloat(val, 64); err == nil && f >= 0 {
				out.style.Outline = int(math.Round(f))
			}
		}
	}
	return out
}

// parseASSColor 把 ASS &HAABBGGRR（或 &HBBGGRR&）转成 "#RRGGBB"。
func parseASSColor(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "&")
	s = strings.TrimPrefix(strings.ToUpper(s), "&H")
	if len(s) >= 8 {
		s = s[len(s)-6:] // 去掉前导 AA，得到 BBGGRR
	}
	if len(s) != 6 {
		return ""
	}
	if _, err := strconv.ParseUint(s, 16, 32); err != nil {
		return ""
	}
	return "#" + s[4:6] + s[2:4] + s[0:2] // ASS 用 BBGGRR，转成 #RRGGBB
}

func hasField(fields []string, want string) bool {
	for _, f := range fields {
		if strings.EqualFold(f, want) {
			return true
		}
	}
	return false
}

func indexOf(fields []string, want string) int {
	for i, f := range fields {
		if strings.EqualFold(f, want) {
			return i
		}
	}
	return -1
}

func cleanASSText(s string) string {
	return strings.TrimSpace(convertASSEscapes(s))
}

func convertASSEscapes(s string) string {
	s = strings.ReplaceAll(s, `\N`, "\n")
	s = strings.ReplaceAll(s, `\n`, "\n")
	return strings.ReplaceAll(s, `\h`, " ")
}

// assRunState 是解析 ASS 行内标签时的当前样式状态。
type assRunState struct {
	color           string
	bold, italic    bool
	fontSize, alpha int
	outline, align  int
	posX, posY      float64
	hasPos          bool
}

func stateFromStyle(st assStyle) assRunState {
	return assRunState{
		color: st.PrimaryColour, bold: st.Bold, italic: st.Italic,
		fontSize: st.Fontsize, outline: st.Outline, align: st.Alignment,
	}
}

// parseASSBody 把一条 Dialogue 文本拆成带样式的片段，同时返回纯文本与整行外观。
func parseASSBody(body string, st assStyle, resX, resY int) (string, []SubtitleSpan, SubtitleAppearance) {
	base := stateFromStyle(st)
	cur := base
	var spans []SubtitleSpan
	var plain strings.Builder
	appendText := func(raw string) {
		text := convertASSEscapes(raw)
		if text == "" {
			return
		}
		plain.WriteString(text)
		spans = append(spans, SubtitleSpan{
			Text: text, Color: cur.color, Bold: cur.bold, Italic: cur.italic,
			FontSize: cur.fontSize, Alpha: cur.alpha, Outline: cur.outline,
		})
	}
	rest := body
	for {
		i := strings.IndexByte(rest, '{')
		if i < 0 {
			appendText(rest)
			break
		}
		appendText(rest[:i])
		j := strings.IndexByte(rest[i:], '}')
		if j < 0 {
			break
		}
		for _, tag := range strings.Split(rest[i+1:i+j], `\`) {
			applyASSTag(tag, &cur, base, resX, resY)
		}
		rest = rest[i+j+1:]
	}
	app := SubtitleAppearance{
		Color: cur.color, Bold: cur.bold, Italic: cur.italic,
		FontSize: cur.fontSize, Align: cur.align, Outline: cur.outline,
		PosX: cur.posX, PosY: cur.posY, HasPos: cur.hasPos,
	}
	return strings.TrimSpace(plain.String()), spans, app
}

// applyASSTag 解析单条常用 ASS 覆盖标签，忽略绘图/动画/变换等不支持的标签。
func applyASSTag(tag string, cur *assRunState, base assRunState, resX, resY int) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return
	}
	keyEnd := 0
	if len(tag) >= 2 && tag[0] >= '1' && tag[0] <= '4' && (tag[1] == 'c' || tag[1] == 'a' || tag[1] == 'C' || tag[1] == 'A') {
		keyEnd = 2 // \1c / \1a 等带通道编号的颜色/透明度标签
	}
	for keyEnd < len(tag) && (tag[keyEnd] >= 'a' && tag[keyEnd] <= 'z' || tag[keyEnd] >= 'A' && tag[keyEnd] <= 'Z') {
		keyEnd++
	}
	key := strings.ToLower(tag[:keyEnd])
	val := strings.TrimSpace(tag[keyEnd:])
	switch key {
	case "c", "1c":
		if col := parseASSColor(val); col != "" {
			cur.color = col
		}
	case "alpha", "1a":
		v := strings.TrimSuffix(strings.TrimPrefix(strings.ToUpper(val), "&H"), "&")
		if n, err := strconv.ParseUint(v, 16, 8); err == nil {
			cur.alpha = int(n)
		}
	case "fs":
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			cur.fontSize = int(math.Min(96, math.Max(8, math.Round(f))))
		}
	case "b":
		cur.bold = val != "0"
	case "i":
		cur.italic = val != "0"
	case "an", "a":
		if n, err := strconv.Atoi(val); err == nil && n >= 1 && n <= 9 {
			cur.align = n
		}
	case "bord":
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			cur.outline = int(math.Min(8, math.Max(0, math.Round(f))))
		}
	case "pos", "move":
		p := strings.TrimSuffix(strings.TrimPrefix(val, "("), ")")
		xy := strings.Split(p, ",")
		if len(xy) >= 2 {
			x, err1 := strconv.ParseFloat(strings.TrimSpace(xy[0]), 64)
			y, err2 := strconv.ParseFloat(strings.TrimSpace(xy[1]), 64)
			if err1 == nil && err2 == nil && resX > 0 && resY > 0 {
				cur.posX = math.Min(1, math.Max(0, x/float64(resX)))
				cur.posY = math.Min(1, math.Max(0, y/float64(resY)))
				cur.hasPos = true
			}
		}
	case "r":
		*cur = base
	}
}

// SubtitleSpansAt 返回 at 时刻所有活动字幕的带样式片段，按开始时间换行拼接。
func SubtitleSpansAt(cues []SubtitleCue, at time.Duration) []SubtitleSpan {
	if len(cues) == 0 || at < 0 {
		return nil
	}
	active := activeCues(cues, at)
	if len(active) == 0 {
		return nil
	}
	var out []SubtitleSpan
	for i, cue := range active {
		if i > 0 {
			out = append(out, SubtitleSpan{Text: "\n"})
		}
		if len(cue.Spans) > 0 {
			out = append(out, cue.Spans...)
		} else if cue.Text != "" {
			out = append(out, SubtitleSpan{Text: cue.Text})
		}
	}
	return out
}

// SubtitleAppearanceAt 返回 at 时刻首条活动字幕的整行外观（用于对齐/位置/颜色）。
func SubtitleAppearanceAt(cues []SubtitleCue, at time.Duration) SubtitleAppearance {
	active := activeCues(cues, at)
	if len(active) == 0 {
		return SubtitleAppearance{}
	}
	return active[0].Appearance
}

// LoadSubtitle 按扩展名读取并解析字幕文件。
func LoadSubtitle(path string) ([]SubtitleCue, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".srt":
		return ParseSRT(data), nil
	case ".ass", ".ssa":
		return ParseASS(data), nil
	default:
		return nil, os.ErrInvalid
	}
}

// FindSubtitles 查找与视频同名字幕（含 .zh.srt / _en.ass 等语言后缀），
// 精确同 stem 优先，其次按扩展名与文件名排序。
func FindSubtitles(videoPath string) []string {
	dir := filepath.Dir(videoPath)
	base := filepath.Base(videoPath)
	stem := strings.ToLower(strings.TrimSuffix(base, filepath.Ext(base)))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type found struct {
		path  string
		exact bool
		ext   string
		name  string
	}
	var list []found
	for _, e := range entries {
		if e.IsDir() || !IsSubtitle(e.Name()) {
			continue
		}
		name := strings.ToLower(e.Name())
		subStem := strings.TrimSuffix(name, filepath.Ext(name))
		exact := subStem == stem
		if !exact && !strings.HasPrefix(subStem, stem+".") && !strings.HasPrefix(subStem, stem+"_") {
			continue
		}
		list = append(list, found{
			path: filepath.Join(dir, e.Name()), exact: exact,
			ext: strings.ToLower(filepath.Ext(name)), name: name,
		})
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.exact != b.exact {
			return a.exact
		}
		if a.ext != b.ext {
			return a.ext < b.ext
		}
		return a.name < b.name
	})
	out := make([]string, 0, len(list))
	for _, f := range list {
		out = append(out, f.path)
	}
	return out
}

// SubtitleAt 返回 at 时刻应显示的字幕文本；多条重叠时按开始时间换行拼接。
func SubtitleAt(cues []SubtitleCue, at time.Duration) string {
	active := activeCues(cues, at)
	if len(active) == 0 {
		return ""
	}
	if len(active) == 1 {
		return active[0].Text
	}
	lines := make([]string, 0, len(active))
	for _, c := range active {
		lines = append(lines, c.Text)
	}
	return strings.Join(lines, "\n")
}

// activeCues 返回 at 时刻尚未结束的字幕（按开始时间升序）。
func activeCues(cues []SubtitleCue, at time.Duration) []SubtitleCue {
	if len(cues) == 0 || at < 0 {
		return nil
	}
	// 找最后一个 Start <= at 的位置，向前扫描所有尚未结束的字幕。
	lo, hi := 0, len(cues)
	for lo < hi {
		mid := (lo + hi) / 2
		if cues[mid].Start <= at {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	var active []SubtitleCue
	for i := lo - 1; i >= 0; i-- {
		if cues[i].End <= at {
			break
		}
		active = append(active, cues[i])
	}
	for i, j := 0, len(active)-1; i < j; i, j = i+1, j-1 {
		active[i], active[j] = active[j], active[i]
	}
	return active
}
