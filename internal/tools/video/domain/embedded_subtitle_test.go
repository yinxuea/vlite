package domain

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func ebmlVINTSize(n int) []byte {
	if n < 0x7F {
		return []byte{byte(0x80 | n)}
	}
	if n < 0x3FFF {
		return []byte{byte(0x40 | n>>8), byte(n)}
	}
	return []byte{byte(0x20 | n>>16), byte(n >> 8), byte(n)}
}

func ebmlElemBytes(id uint32, data []byte) []byte {
	var idb []byte
	switch {
	case id <= 0xFF:
		idb = []byte{byte(id)}
	case id <= 0xFFFF:
		idb = []byte{byte(id >> 8), byte(id)}
	case id <= 0xFFFFFF:
		idb = []byte{byte(id >> 16), byte(id >> 8), byte(id)}
	default:
		idb = []byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)}
	}
	return append(append(idb, ebmlVINTSize(len(data))...), data...)
}

func ebmlUintBytes(id uint32, v uint64) []byte {
	var b [8]byte
	n := 0
	for v > 0 {
		n++
		b[8-n] = byte(v)
		v >>= 8
	}
	if n == 0 {
		n = 1
	}
	return ebmlElemBytes(id, b[8-n:])
}

func TestEBMLVINT(t *testing.T) {
	cases := []struct {
		raw     []byte
		want    uint64
		unknown bool
	}{
		{[]byte{0x81}, 1, false},
		{[]byte{0x40, 0x01}, 1, false},
		{[]byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, (1 << 56) - 1, true},
	}
	for _, c := range cases {
		v, w, unknown, ok := readVINT(c.raw, 0)
		if !ok || w != len(c.raw) || v != c.want || unknown != c.unknown {
			t.Errorf("readVINT(%x) = %d,%d,%v,%v; want %d,%d,%v,true", c.raw, v, w, unknown, ok, c.want, len(c.raw), c.unknown)
		}
	}
	if _, _, _, ok := readVINT([]byte{0x00}, 0); ok {
		t.Error("首字节 0 不是合法 VINT")
	}
}

func TestExtractMKVSubtitlesSynthetic(t *testing.T) {
	entry := append([]byte(nil), ebmlUintBytes(0xD7, 1)...)
	entry = append(entry, ebmlUintBytes(0x83, 17)...)
	entry = append(entry, ebmlElemBytes(0x86, []byte("S_TEXT/UTF8"))...)
	entry = append(entry, ebmlElemBytes(0x22B59C, []byte("zho"))...)
	entry = append(entry, ebmlElemBytes(0x536E, []byte("简体中文"))...)
	tracks := ebmlElemBytes(0xAE, entry)

	block := func(timecode int16, text string) []byte {
		b := make([]byte, 4)
		b[0] = 0x81 // track 1
		binary.BigEndian.PutUint16(b[1:3], uint16(timecode))
		b[3] = 0x80
		return append(b, text...)
	}
	cluster := append([]byte(nil), ebmlUintBytes(0xE7, 1000)...)
	cluster = append(cluster, ebmlElemBytes(0xA3, block(0, "第一行"))...)
	cluster = append(cluster, ebmlElemBytes(0xA3, block(1000, "第二行"))...)

	segment := append(ebmlElemBytes(0x1654AE6B, tracks), ebmlElemBytes(0x1F43B675, cluster)...)
	// Segment 使用未知长度 VINT（0x01FFFFFFFFFFFFFF），Matroska 常见写法。
	seg := append([]byte{0x18, 0x53, 0x80, 0x67, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, segment...)

	path := filepath.Join(t.TempDir(), "sub.mkv")
	if err := os.WriteFile(path, seg, 0o644); err != nil {
		t.Fatal(err)
	}
	tracksOut, err := ExtractMKVSubtitles(path)
	if err != nil {
		t.Fatalf("ExtractMKVSubtitles: %v", err)
	}
	if len(tracksOut) != 1 {
		t.Fatalf("tracks = %d, want 1", len(tracksOut))
	}
	tr := tracksOut[0]
	if tr.Name != "简体中文" || tr.Language != "zho" || tr.Codec != "S_TEXT/UTF8" {
		t.Errorf("track meta = %+v", tr)
	}
	if got := tr.Label(); got != "内嵌 简体中文 · 1" {
		t.Errorf("Label = %q", got)
	}
	if len(tr.Cues) != 2 {
		t.Fatalf("cues = %d, want 2: %+v", len(tr.Cues), tr.Cues)
	}
	if tr.Cues[0].Start != time.Second || tr.Cues[0].Text != "第一行" ||
		tr.Cues[1].Start != 2*time.Second || tr.Cues[1].Text != "第二行" {
		t.Errorf("cues = %+v", tr.Cues)
	}
	// 未给 BlockDuration：第一条应在下一条开始时结束，第二条默认 3 秒。
	if tr.Cues[0].End != 2*time.Second || tr.Cues[1].End != 5*time.Second {
		t.Errorf("cue ends = %v / %v", tr.Cues[0].End, tr.Cues[1].End)
	}
}

func mp4BoxBytes(name string, payload ...[]byte) []byte {
	var p []byte
	for _, b := range payload {
		p = append(p, b...)
	}
	out := make([]byte, 8, 8+len(p))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)+len(p)))
	copy(out[4:8], name)
	return append(out, p...)
}

func mp4FullBox(name string, payload ...[]byte) []byte {
	return mp4BoxBytes(name, append([][]byte{{0, 0, 0, 0}}, payload...)...)
}

func mp4U32(v uint32) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, v)
	return b
}

func TestExtractMP4SubtitlesSynthetic(t *testing.T) {
	// 单个 tx3g 样本："你好 VLite"
	text := []byte("你好 VLite")
	sample := append([]byte{byte(len(text) >> 8), byte(len(text))}, text...)

	stsd := mp4FullBox("stsd", mp4U32(1), mp4BoxBytes("tx3g", make([]byte, 78)))
	stts := mp4FullBox("stts", mp4U32(1), mp4U32(1), mp4U32(2_000_000))
	stsc := mp4FullBox("stsc", mp4U32(1), mp4U32(1), mp4U32(1), mp4U32(1))
	stsz := mp4FullBox("stsz", mp4U32(0), mp4U32(1), mp4U32(uint32(len(sample))))
	// 先量出 moov 长度，再回填 mdat 的 chunk offset。
	hdlr := mp4FullBox("hdlr", mp4U32(0), []byte("sbtl"), make([]byte, 12))
	mdhd := mp4FullBox("mdhd", make([]byte, 8), mp4U32(1_000_000), mp4U32(0), mp4U32(0), mp4U32(0))
	dummy := mp4BoxBytes("moov", mp4BoxBytes("trak", mp4BoxBytes("mdia", mdhd, hdlr,
		mp4BoxBytes("minf", mp4BoxBytes("stbl", stsd, stts, stsc, stsz, mp4FullBox("stco", mp4U32(1), mp4U32(0)))))))
	offset := uint32(len(dummy) + 8)
	stco := mp4FullBox("stco", mp4U32(1), mp4U32(offset))
	stbl := mp4BoxBytes("stbl", stsd, stts, stsc, stsz, stco)
	minf := mp4BoxBytes("minf", stbl)
	mdia := mp4BoxBytes("mdia", mdhd, hdlr, minf)
	trak := mp4BoxBytes("trak", mdia)
	moov := mp4BoxBytes("moov", trak)
	if offset != uint32(len(moov)+8) {
		t.Fatalf("offset mismatch")
	}
	path := filepath.Join(t.TempDir(), "sub.mp4")
	data := append(append([]byte(nil), moov...), mp4BoxBytes("mdat", sample)...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	tracksOut, err := ExtractMP4Subtitles(path)
	if err != nil {
		t.Fatalf("ExtractMP4Subtitles: %v", err)
	}
	if len(tracksOut) != 1 || len(tracksOut[0].Cues) != 1 {
		t.Fatalf("tracks = %+v", tracksOut)
	}
	c := tracksOut[0].Cues[0]
	if c.Start != 0 || c.End != 2*time.Second || c.Text != "你好 VLite" {
		t.Errorf("cue = %+v", c)
	}
}

func TestExtractEmbeddedSubtitlesMissing(t *testing.T) {
	if got := ExtractEmbeddedSubtitles(filepath.Join(t.TempDir(), "missing.mkv")); got != nil {
		t.Errorf("missing file = %+v, want nil", got)
	}
	txt := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(txt, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ExtractEmbeddedSubtitles(txt); got != nil {
		t.Errorf("unsupported ext = %+v, want nil", got)
	}
}
