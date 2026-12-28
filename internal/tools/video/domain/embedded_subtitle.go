// 内嵌字幕轨提取：从 MKV（Matroska S_TEXT/UTF8、S_TEXT/ASS、S_TEXT/SSA）与
// MP4（tx3g / mov_text）容器中直接解析字幕文本与时间戳，交由外挂字幕同一套
// 富文本渲染与截图烧录链路显示。纯 stdlib 逻辑，不依赖 MyGo / Win32 / FFmpeg。
//
// Windows Media Foundation 的 IMFTimedText 对常见本地 MKV/MP4 不暴露文本轨，
// 因此这里按容器字节解析，保证「内嵌字幕轨」是真实可用的功能而非空菜单。
package domain

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// MaxEmbeddedSubtitleFile 是提取内嵌字幕时允许读取的最大文件体积（256 MiB）。
// 超过则跳过，避免超大视频被整文件读入内存。
const MaxEmbeddedSubtitleFile = 256 << 20

// EmbeddedSubtitleTrack 是容器里的一条内嵌字幕轨（含可直接显示的 cues）。
type EmbeddedSubtitleTrack struct {
	Index    int
	Codec    string
	Language string
	Name     string
	Cues     []SubtitleCue
}

// Label 生成菜单文案，优先轨道名称，其次语言与编码。
func (t EmbeddedSubtitleTrack) Label() string {
	label := "内嵌 "
	name := strings.TrimSpace(t.Name)
	if name == "" {
		name = strings.TrimPrefix(t.Codec, "S_TEXT/")
	}
	if name == "" {
		name = "字幕轨"
	}
	label += name
	if lang := LanguageLabel(t.Language); lang != "" && lang != "未知语言" && !strings.Contains(name, lang) {
		label += "（" + lang + "）"
	}
	return label + " · " + itoa(t.Index+1)
}

// ExtractEmbeddedSubtitles 按扩展名分派，解析失败或超大文件返回 nil（不影响播放）。
func ExtractEmbeddedSubtitles(path string) []EmbeddedSubtitleTrack {
	ext := strings.ToLower(filepath.Ext(path))
	var tracks []EmbeddedSubtitleTrack
	switch ext {
	case ".mkv", ".mka", ".webm":
		tracks, _ = ExtractMKVSubtitles(path)
	case ".mp4", ".m4v", ".mov":
		tracks, _ = ExtractMP4Subtitles(path)
	default:
		return nil
	}
	for i := range tracks {
		sort.SliceStable(tracks[i].Cues, func(a, b int) bool { return tracks[i].Cues[a].Start < tracks[i].Cues[b].Start })
	}
	return tracks
}

func readBoundedFile(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil || st.Size() <= 0 || st.Size() > MaxEmbeddedSubtitleFile {
		return nil, errors.New("文件过大或不可读")
	}
	return os.ReadFile(path)
}

// readVINT 读取 EBML 可变长度整数；width 包含首个标记字节，unknown 表示全 1（未知长度）。
func readVINT(b []byte, off int) (val uint64, width int, unknown bool, ok bool) {
	if off < 0 || off >= len(b) {
		return 0, 0, false, false
	}
	first := b[off]
	if first == 0 {
		return 0, 0, false, false
	}
	width = 1
	mask := byte(0x80)
	for first&mask == 0 {
		width++
		mask >>= 1
		if width > 8 {
			return 0, 0, false, false
		}
	}
	if off+width > len(b) {
		return 0, 0, false, false
	}
	val = uint64(first & (mask - 1))
	for i := 1; i < width; i++ {
		val = (val << 8) | uint64(b[off+i])
	}
	allOnes := val == (uint64(1)<<(7*width))-1
	return val, width, allOnes, true
}

// readEBMLID 读取元素 ID（保留首字节的标记位，转成 32 位整数）。
func readEBMLID(b []byte, off int) (id uint32, width int, ok bool) {
	if off < 0 || off >= len(b) {
		return 0, 0, false
	}
	first := b[off]
	if first == 0 {
		return 0, 0, false
	}
	width = 1
	mask := byte(0x80)
	for first&mask == 0 {
		width++
		mask >>= 1
		if width > 4 {
			return 0, 0, false
		}
	}
	if off+width > len(b) {
		return 0, 0, false
	}
	var v uint32
	for i := 0; i < width; i++ {
		v = (v << 8) | uint32(b[off+i])
	}
	return v, width, true
}

type ebmlElem struct {
	id                    uint32
	sizeOff, dataOff, end int
	unknown               bool
}

// nextEBML 从 off 读取一个元素头；未知长度的元素 end 设为 buf 末尾。
func nextEBML(b []byte, off, limit int) (ebmlElem, bool) {
	if off < 0 || off >= limit {
		return ebmlElem{}, false
	}
	id, idW, ok := readEBMLID(b, off)
	if !ok {
		return ebmlElem{}, false
	}
	sizeOff := off + idW
	size, sizeW, unknown, ok := readVINT(b, sizeOff)
	if !ok {
		return ebmlElem{}, false
	}
	dataOff := sizeOff + sizeW
	end := limit
	if !unknown {
		if size > uint64(limit-dataOff) {
			end = limit // 损坏长度：夹到边界，避免越界
		} else {
			end = dataOff + int(size)
		}
	}
	return ebmlElem{id: id, sizeOff: sizeOff, dataOff: dataOff, end: end, unknown: unknown}, true
}

// findEBML 在 [start,end) 内按深度查找第一个匹配 id 的元素。
func findEBML(b []byte, start, end int, want uint32) (ebmlElem, bool) {
	for off := start; off < end; {
		el, ok := nextEBML(b, off, end)
		if !ok || el.end <= off {
			break
		}
		if el.id == want {
			return el, true
		}
		off = el.end
	}
	return ebmlElem{}, false
}

func ebmlUint(b []byte, el ebmlElem) uint64 {
	var v uint64
	for i := el.dataOff; i < el.end && i-el.dataOff < 8; i++ {
		v = (v << 8) | uint64(b[i])
	}
	return v
}

func ebmlString(b []byte, el ebmlElem) string {
	return strings.TrimSpace(string(b[el.dataOff:el.end]))
}

// ExtractMKVSubtitles 解析 Matroska 的 TrackEntry 与 Cluster 字幕块。
func ExtractMKVSubtitles(path string) ([]EmbeddedSubtitleTrack, error) {
	data, err := readBoundedFile(path)
	if err != nil {
		return nil, err
	}
	seg, ok := findEBML(data, 0, len(data), 0x18538067) // Segment
	if !ok {
		return nil, errors.New("not matroska")
	}
	tracksEl, ok := findEBML(data, seg.dataOff, seg.end, 0x1654AE6B) // Tracks
	if !ok {
		return nil, nil
	}
	byNum := map[uint64]*mkvTrackEntry{}
	var tracks []EmbeddedSubtitleTrack
	for off := tracksEl.dataOff; off < tracksEl.end; {
		entry, ok := nextEBML(data, off, tracksEl.end)
		if !ok || entry.end <= off {
			break
		}
		off = entry.end
		if entry.id != 0xAE { // TrackEntry
			continue
		}
		num, typ, codec, lang, name, priv := uint64(0), uint64(0), "", "", "", []byte(nil)
		for p := entry.dataOff; p < entry.end; {
			f, ok := nextEBML(data, p, entry.end)
			if !ok || f.end <= p {
				break
			}
			switch f.id {
			case 0xD7: // TrackNumber
				num = ebmlUint(data, f)
			case 0x83: // TrackType; 17 = subtitle
				typ = ebmlUint(data, f)
			case 0x86: // CodecID
				codec = ebmlString(data, f)
			case 0x22B59C: // Language
				lang = ebmlString(data, f)
			case 0x536E: // Name
				name = ebmlString(data, f)
			case 0x63A2: // CodecPrivate
				priv = append([]byte(nil), data[f.dataOff:f.end]...)
			}
			p = f.end
		}
		if typ != 17 || num == 0 {
			continue
		}
		idx := len(tracks)
		tracks = append(tracks, EmbeddedSubtitleTrack{Index: idx, Codec: codec, Language: lang, Name: name})
		byNum[num] = &mkvTrackEntry{num: num, codec: codec, lang: lang, name: name, private: priv, out: idx}
	}
	if len(byNum) == 0 {
		return nil, nil
	}

	// 扫描所有 Cluster 的字幕块：SimpleBlock (0xA3) 与 BlockGroup(0xA0) → Block(0xA1)。
	for off := seg.dataOff; off < seg.end; {
		cl, ok := nextEBML(data, off, seg.end)
		if !ok || cl.end <= off {
			break
		}
		off = cl.end
		if cl.id != 0x1F43B675 { // Cluster
			continue
		}
		var clusterTS uint64
		if ts, ok := findEBML(data, cl.dataOff, cl.end, 0xE7); ok {
			clusterTS = ebmlUint(data, ts)
		}
		for p := cl.dataOff; p < cl.end; {
			el, ok := nextEBML(data, p, cl.end)
			if !ok || el.end <= p {
				break
			}
			p = el.end
			switch el.id {
			case 0xA3: // SimpleBlock
				addMKVBlock(data, el.dataOff, el.end, clusterTS, byNum, &tracks)
			case 0xA0: // BlockGroup
				var dur uint64
				if d, ok := findEBML(data, el.dataOff, el.end, 0x9B); ok {
					dur = ebmlUint(data, d)
				}
				if blk, ok := findEBML(data, el.dataOff, el.end, 0xA1); ok {
					addMKVBlock(data, blk.dataOff, blk.end, clusterTS, byNum, &tracks, dur)
				}
			}
		}
	}
	// ASS 轨用 CodecPrivate 里的样式表 + 每块 Dialogue 行走统一 ParseASS。
	for _, mt := range byNum {
		if !strings.HasPrefix(strings.ToUpper(mt.codec), "S_TEXT/ASS") &&
			!strings.HasPrefix(strings.ToUpper(mt.codec), "S_TEXT/SSA") {
			continue
		}
		tr := &tracks[mt.out]
		if len(tr.Cues) == 0 {
			continue
		}
		var sb strings.Builder
		sb.Write(mt.private)
		if !strings.Contains(sb.String(), "[Events]") {
			sb.WriteString("\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")
		}
		for _, c := range tr.Cues {
			sb.WriteString("Dialogue: ")
			sb.WriteString(c.Text)
			sb.WriteByte('\n')
		}
		tr.Cues = ParseASS([]byte(sb.String()))
	}
	for i := range tracks {
		// 未显式给 BlockDuration 的 S_TEXT/UTF8 轨，用下一条起点或 3 秒作结束时间。
		if strings.HasPrefix(strings.ToUpper(tracks[i].Codec), "S_TEXT/UTF8") ||
			strings.HasPrefix(strings.ToUpper(tracks[i].Codec), "S_TEXT/ASCII") {
			cues := tracks[i].Cues
			for j := range cues {
				if cues[j].End <= cues[j].Start {
					end := cues[j].Start + 3*time.Second
					if j+1 < len(cues) && cues[j+1].Start > cues[j].Start && cues[j+1].Start < end {
						end = cues[j+1].Start
					}
					cues[j].End = end
				}
			}
		}
	}
	return tracks, nil
}

type mkvTrackEntry struct {
	num     uint64
	codec   string
	lang    string
	name    string
	private []byte
	out     int
}

func addMKVBlock(data []byte, start, end int, clusterTS uint64, byNum map[uint64]*mkvTrackEntry, tracks *[]EmbeddedSubtitleTrack, blockDur ...uint64) {
	num, width, _, ok := readVINT(data, start)
	if !ok || start+width+3 > end {
		return
	}
	mt, ok := byNum[num]
	if !ok {
		return
	}
	rel := int16(binary.BigEndian.Uint16(data[start+width : start+width+2]))
	payload := data[start+width+3 : end]
	ms := int64(clusterTS) + int64(rel)
	if ms < 0 {
		ms = 0
	}
	startAt := time.Duration(ms) * time.Millisecond
	endAt := startAt
	if len(blockDur) > 0 && blockDur[0] > 0 {
		endAt = startAt + time.Duration(blockDur[0])*time.Millisecond
	}
	text := strings.TrimSpace(string(payload))
	if text == "" {
		return
	}
	// ASS 块负载本身是 "Layer,Start,End,Style,...,Text"；末尾不带空行时先存原文，稍后统一 ParseASS。
	(*tracks)[mt.out].Cues = append((*tracks)[mt.out].Cues, SubtitleCue{Start: startAt, End: endAt, Text: text})
}

// ExtractMP4Subtitles 解析 MP4 里的 tx3g (mov_text) 字幕轨。
func ExtractMP4Subtitles(path string) ([]EmbeddedSubtitleTrack, error) {
	data, err := readBoundedFile(path)
	if err != nil {
		return nil, err
	}
	moov, ok := findSubMP4Box(data, 0, len(data), "moov")
	if !ok {
		return nil, errors.New("not mp4")
	}
	var tracks []EmbeddedSubtitleTrack
	for off := moov.dataOff; off < moov.end; {
		trak, ok := findSubMP4Box(data, off, moov.end, "trak")
		if !ok {
			break
		}
		off = trak.end
		hdlr, ok := findSubMP4Box(data, trak.dataOff, trak.end, "hdlr")
		if !ok || len(hdlr.payload) < 12 || string(hdlr.payload[8:12]) != "sbtl" {
			continue
		}
		mdia, ok := findSubMP4Box(data, trak.dataOff, trak.end, "mdia")
		if !ok {
			continue
		}
		mdhd, ok := findSubMP4Box(data, mdia.dataOff, mdia.end, "mdhd")
		if !ok || len(mdhd.payload) < 20 {
			continue
		}
		version := mdhd.payload[0]
		timescale := uint64(0)
		if version == 0 {
			timescale = uint64(binary.BigEndian.Uint32(mdhd.payload[12:16]))
		} else if len(mdhd.payload) >= 28 {
			timescale = uint64(binary.BigEndian.Uint32(mdhd.payload[20:24]))
		}
		if timescale == 0 {
			continue
		}
		minf, ok := findSubMP4Box(data, mdia.dataOff, mdia.end, "minf")
		if !ok {
			continue
		}
		stbl, ok := findSubMP4Box(data, minf.dataOff, minf.end, "stbl")
		if !ok {
			continue
		}
		stsd, ok := findSubMP4Box(data, stbl.dataOff, stbl.end, "stsd")
		if !ok || !bytes.Contains(stsd.payload[:min(len(stsd.payload), 64)], []byte("tx3g")) {
			continue
		}
		cues := parseMP4Tx3g(data, stbl, timescale)
		if len(cues) == 0 {
			continue
		}
		name := ""
		if p := len(hdlr.payload); p > 24 {
			n := int(binary.BigEndian.Uint32(hdlr.payload[16:20]))
			if n > 0 && 24+n <= p {
				name = strings.TrimSpace(string(hdlr.payload[24 : 24+n]))
			}
		}
		tracks = append(tracks, EmbeddedSubtitleTrack{
			Index: len(tracks), Codec: "tx3g", Name: name, Cues: cues,
		})
	}
	return tracks, nil
}

type subMP4Box struct {
	name    string
	dataOff int
	end     int
	payload []byte
}

func findSubMP4Box(data []byte, start, limit int, want string) (subMP4Box, bool) {
	for off := start; off+8 <= limit; {
		size := uint64(binary.BigEndian.Uint32(data[off : off+4]))
		name := string(data[off+4 : off+8])
		header := 8
		if size == 1 {
			if off+16 > limit {
				break
			}
			size = binary.BigEndian.Uint64(data[off+8 : off+16])
			header = 16
		} else if size == 0 {
			size = uint64(limit - off)
		}
		if size < uint64(header) || off+int(size) > limit || size > uint64(limit) {
			break
		}
		end := off + int(size)
		if name == want {
			return subMP4Box{name: name, dataOff: off + header, end: end, payload: data[off+header : end]}, true
		}
		switch name {
		case "moov", "trak", "mdia", "minf", "stbl", "edts":
			if sub, ok := findSubMP4Box(data, off+header, end, want); ok {
				return sub, true
			}
		}
		off = end
	}
	return subMP4Box{}, false
}

// parseMP4Tx3g 从 stts/stsz/stco/stsc 还原每个 tx3g 样本的时间与文本。
// 注意这些表都是 ISOBMFF FullBox：前 4 字节为 version/flags。
func parseMP4Tx3g(data []byte, stbl subMP4Box, timescale uint64) []SubtitleCue {
	stts, ok1 := findSubMP4Box(data, stbl.dataOff, stbl.end, "stts")
	stsz, ok2 := findSubMP4Box(data, stbl.dataOff, stbl.end, "stsz")
	stco, ok3 := findSubMP4Box(data, stbl.dataOff, stbl.end, "stco")
	stsc, ok4 := findSubMP4Box(data, stbl.dataOff, stbl.end, "stsc")
	if !ok1 || !ok2 || !ok3 || !ok4 || len(stts.payload) < 8 || len(stsz.payload) < 12 || len(stco.payload) < 8 || len(stsc.payload) < 12 {
		return nil
	}
	// stsz: version/flags(4) + sample_size(4) + sample_count(4) + [entry_size * count]
	uniform := binary.BigEndian.Uint32(stsz.payload[4:8])
	count := int(binary.BigEndian.Uint32(stsz.payload[8:12]))
	if count <= 0 || count > 100000 {
		return nil
	}
	sizes := make([]uint32, count)
	if uniform == 0 {
		if len(stsz.payload) < 12+4*count {
			return nil
		}
		for i := range sizes {
			sizes[i] = binary.BigEndian.Uint32(stsz.payload[12+4*i : 16+4*i])
		}
	} else {
		for i := range sizes {
			sizes[i] = uniform
		}
	}
	// stco: version/flags(4) + entry_count(4) + [chunk_offset * count]
	chunkCount := int(binary.BigEndian.Uint32(stco.payload[4:8]))
	if chunkCount <= 0 || len(stco.payload) < 8+4*chunkCount {
		return nil
	}
	chunks := make([]uint64, chunkCount)
	for i := range chunks {
		chunks[i] = uint64(binary.BigEndian.Uint32(stco.payload[8+4*i : 12+4*i]))
	}
	// stsc: version/flags(4) + entry_count(4) + [(first_chunk, samples_per_chunk, sample_desc) * count]
	scCount := int(binary.BigEndian.Uint32(stsc.payload[4:8]))
	if scCount <= 0 || len(stsc.payload) < 8+12*scCount {
		return nil
	}
	sampleOffsets := make([]uint64, 0, count)
	scIdx := 0
	for c := 1; c <= chunkCount && len(sampleOffsets) < count; c++ {
		for scIdx+1 < scCount && c >= int(binary.BigEndian.Uint32(stsc.payload[8+12*(scIdx+1):])) {
			scIdx++
		}
		perChunk := int(binary.BigEndian.Uint32(stsc.payload[8+12*scIdx+4 : 8+12*scIdx+8]))
		if perChunk <= 0 {
			return nil
		}
		off := chunks[c-1]
		for s := 0; s < perChunk && len(sampleOffsets) < count; s++ {
			sampleOffsets = append(sampleOffsets, off)
			off += uint64(sizes[len(sampleOffsets)-1])
		}
	}
	// stts: version/flags(4) + entry_count(4) + [(sample_count, sample_delta) * count]
	sttsCount := int(binary.BigEndian.Uint32(stts.payload[4:8]))
	if sttsCount <= 0 || len(stts.payload) < 8+8*sttsCount {
		return nil
	}
	var cues []SubtitleCue
	var nextTime uint64
	idx := 0
	for e := 0; e < sttsCount && idx < count; e++ {
		n := int(binary.BigEndian.Uint32(stts.payload[8+8*e : 12+8*e]))
		delta := uint64(binary.BigEndian.Uint32(stts.payload[12+8*e : 16+8*e]))
		for k := 0; k < n && idx < count; k++ {
			start := time.Duration(float64(nextTime) / float64(timescale) * float64(time.Second))
			nextTime += delta
			end := time.Duration(float64(nextTime) / float64(timescale) * float64(time.Second))
			if int(sampleOffsets[idx])+int(sizes[idx]) <= len(data) && sizes[idx] >= 2 {
				p := data[sampleOffsets[idx] : sampleOffsets[idx]+uint64(sizes[idx])]
				textLen := int(binary.BigEndian.Uint16(p[0:2]))
				if textLen > 0 && 2+textLen <= len(p) {
					txt := strings.TrimSpace(strings.ReplaceAll(string(p[2:2+textLen]), "\r", ""))
					if txt != "" {
						cues = append(cues, SubtitleCue{Start: start, End: end, Text: txt})
					}
				}
			}
			idx++
		}
	}
	return cues
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}
