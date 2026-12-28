package domain

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type exifEntry struct {
	tag, typ uint16
	count    uint32
	val      []byte
}

// buildExifTIFF 构造带 IFD0、ExifIFD 与可选 GPS IFD 的 TIFF 字节流（支持大小端）。
func buildExifTIFF(le bool, ifd0, exif []exifEntry, gps ...[]exifEntry) []byte {
	put16 := func(b []byte, v uint16) {
		if le {
			binary.LittleEndian.PutUint16(b, v)
		} else {
			binary.BigEndian.PutUint16(b, v)
		}
	}
	put32 := func(b []byte, v uint32) {
		if le {
			binary.LittleEndian.PutUint32(b, v)
		} else {
			binary.BigEndian.PutUint32(b, v)
		}
	}
	var gpsEntries []exifEntry
	if len(gps) > 0 {
		gpsEntries = gps[0]
	}
	ifd0Off := 8
	exifOff := ifd0Off + 2 + len(ifd0)*12 + 4
	gpsOff := exifOff + 2 + len(exif)*12 + 4
	dataOff := gpsOff + 2 + len(gpsEntries)*12 + 4
	buf := make([]byte, dataOff)
	copy(buf[:2], "II")
	if !le {
		copy(buf[:2], "MM")
	}
	put16(buf[2:], 42)
	put32(buf[4:], uint32(ifd0Off))

	var data []byte
	writeIFD := func(off int, entries []exifEntry) {
		put16(buf[off:], uint16(len(entries)))
		for i, e := range entries {
			p := off + 2 + i*12
			put16(buf[p:], e.tag)
			put16(buf[p+2:], e.typ)
			put32(buf[p+4:], e.count)
			if len(e.val) <= 4 {
				copy(buf[p+8:p+12], e.val)
			} else {
				put32(buf[p+8:p+12], uint32(dataOff+len(data)))
				data = append(data, e.val...)
			}
		}
	}
	// ExifIFD/GPSIFD 指针必须放在 IFD0，先写 IFD 再回填真实偏移。
	pointerIdx := map[uint16]int{}
	for i, e := range ifd0 {
		if e.tag == 0x8769 || e.tag == 0x8825 {
			pointerIdx[e.tag] = i
		}
	}
	writeIFD(ifd0Off, ifd0)
	writeIFD(exifOff, exif)
	if len(gpsEntries) > 0 {
		writeIFD(gpsOff, gpsEntries)
	}
	for tag, off := range map[uint16]int{0x8769: exifOff, 0x8825: gpsOff} {
		if i, ok := pointerIdx[tag]; ok {
			p := ifd0Off + 2 + i*12 + 8
			put32(buf[p:], uint32(off))
		}
	}
	return append(buf, data...)
}

func sampleExifEntries(le bool) (ifd0, exif []exifEntry) {
	word := func(v uint16) []byte {
		b := make([]byte, 2)
		if le {
			binary.LittleEndian.PutUint16(b, v)
		} else {
			binary.BigEndian.PutUint16(b, v)
		}
		return b
	}
	dword := func(v uint32) []byte {
		b := make([]byte, 4)
		if le {
			binary.LittleEndian.PutUint32(b, v)
		} else {
			binary.BigEndian.PutUint32(b, v)
		}
		return b
	}
	rational := func(n, d uint32) []byte { return append(dword(n), dword(d)...) }
	ifd0 = []exifEntry{
		{0x010F, 2, 6, []byte("Canon\x00")},
		{0x0110, 2, 7, []byte("EOS R6\x00")},
		{0x0112, 3, 1, word(6)},
		{0x8769, 4, 1, dword(0)},
	}
	exif = []exifEntry{
		{0x829A, 5, 1, rational(1, 250)},
		{0x829D, 5, 1, rational(28, 10)},
		{0x8827, 3, 1, word(400)},
		{0x9003, 2, 20, []byte("2026:12:25 18:30:05\x00")},
		{0x920A, 5, 1, rational(50, 1)},
		{0x9209, 3, 1, word(0)},
		{0xA403, 3, 1, word(0)},
		{0xA434, 2, 14, []byte("RF 50mm f/1.8\x00")},
	}
	return ifd0, exif
}

// 大小端 TIFF 均解析出相机、镜头、曝光参数与拍摄时间。
func TestParseExifTIFFBothEndians(t *testing.T) {
	for _, le := range []bool{true, false} {
		ifd0, exif := sampleExifEntries(le)
		got := ParseExifTIFF(buildExifTIFF(le, ifd0, exif))
		if got.Make != "Canon" || got.Model != "EOS R6" || got.LensModel != "RF 50mm f/1.8" {
			t.Errorf("le=%v camera/lens = %+v", le, got)
		}
		if got.ExposureTime != "1/250 秒" || got.FNumber != "f/2.8" || got.ISO != 400 ||
			got.FocalLength != "50 mm" || got.DateTimeOriginal != "2026:12:25 18:30:05" {
			t.Errorf("le=%v params = %+v", le, got)
		}
		if got.Orientation != 6 || got.WhiteBalance != "自动" || got.Flash != "未闪光" {
			t.Errorf("le=%v orientation/wb/flash = %+v", le, got)
		}
		rows := got.Rows()
		want := map[string]string{
			"相机": "Canon EOS R6", "镜头": "RF 50mm f/1.8", "拍摄时间": "2026-12-25 18:30:05",
			"曝光": "1/250 秒", "光圈": "f/2.8", "ISO": "400", "焦距": "50 mm",
			"白平衡": "自动", "闪光": "未闪光",
		}
		if len(rows) != len(want) {
			t.Fatalf("le=%v rows = %+v, want %d rows", le, rows, len(want))
		}
		for _, r := range rows {
			if want[r.Label] != r.Value {
				t.Errorf("le=%v row %q = %q, want %q", le, r.Label, r.Value, want[r.Label])
			}
		}
	}
}

// JPEG APP1 与 PNG eXIf 两种容器的 EXIF 读取与 DetailRows 集成。
func TestReadExifFromContainers(t *testing.T) {
	ifd0, exif := sampleExifEntries(true)
	tiff := buildExifTIFF(true, ifd0, exif)
	dir := t.TempDir()

	// JPEG：SOI + APP1("Exif\0\0" + TIFF) + EOI
	app1 := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, byte((len(app1) + 2) >> 8), byte(len(app1) + 2)}
	jpg := append([]byte{0xFF, 0xD8}, append(seg, app1...)...)
	jpg = append(jpg, 0xFF, 0xD9)
	jpgPath := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(jpgPath, jpg, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadExif(jpgPath); got.Model != "EOS R6" || got.ISO != 400 {
		t.Fatalf("JPEG EXIF = %+v", got)
	}
	rows := DetailRows(jpgPath, ImageMeta{Width: 6000, Height: 4000, Orientation: 6, Format: "JPEG", Bytes: 12345}, true, 0, 1)
	joined := make([]string, 0, len(rows))
	for _, r := range rows {
		joined = append(joined, r.Label+"="+r.Value)
	}
	text := strings.Join(joined, "\n")
	for _, want := range []string{"相机=Canon EOS R6", "曝光=1/250 秒", "ISO=400", "拍摄时间=2026-12-25 18:30:05"} {
		if !strings.Contains(text, want) {
			t.Errorf("DetailRows missing %q:\n%s", want, text)
		}
	}

	// PNG：IHDR(尺寸) + eXIf 块
	pngPath := filepath.Join(dir, "photo.png")
	chunk := func(typ string, body []byte) []byte {
		out := make([]byte, 4)
		binary.BigEndian.PutUint32(out, uint32(len(body)))
		out = append(out, typ...)
		out = append(out, body...)
		crc := uint32(0xFFFFFFFF)
		for _, b := range append(append([]byte(nil), typ...), body...) {
			crc ^= uint32(b)
			for range 8 {
				if crc&1 != 0 {
					crc = crc>>1 ^ 0xEDB88320
				} else {
					crc >>= 1
				}
			}
		}
		out = append(out, byte((^crc)>>24), byte((^crc)>>16), byte((^crc)>>8), byte(^crc))
		return out
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, 100)
	binary.BigEndian.PutUint32(ihdr[4:], 80)
	pngData := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	pngData = append(pngData, chunk("IHDR", ihdr)...)
	pngData = append(pngData, chunk("eXIf", tiff)...)
	pngData = append(pngData, chunk("IEND", nil)...)
	if err := os.WriteFile(pngPath, pngData, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadExif(pngPath); got.LensModel != "RF 50mm f/1.8" || got.FNumber != "f/2.8" {
		t.Fatalf("PNG EXIF = %+v", got)
	}
}

// 损坏/截断的 EXIF 与无 EXIF 文件不 panic、不添加伪造信息。
func TestReadExifMalformedAndMissing(t *testing.T) {
	for _, data := range [][]byte{
		nil, {0xFF, 0xD8, 0xFF}, []byte("II\x2a\x00\x08\x00\x00\x00\xff\xff"),
		[]byte("not an image at all"),
	} {
		p := filepath.Join(t.TempDir(), "broken.jpg")
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := (ReadExif(p)); len(got.Rows()) != 0 {
			t.Errorf("malformed EXIF produced rows: %+v", got.Rows())
		}
	}
	if got := ReadExif(filepath.Join(t.TempDir(), "missing.jpg")); len(got.Rows()) != 0 {
		t.Errorf("missing file produced rows: %+v", got.Rows())
	}
}

// GPS IFD 与扩展拍摄参数（曝光程序/测光/色彩空间/等效焦距）的大小端解析。
func TestParseExifGPSAndExtraTags(t *testing.T) {
	for _, le := range []bool{true, false} {
		word := func(v uint16) []byte {
			b := make([]byte, 2)
			if le {
				binary.LittleEndian.PutUint16(b, v)
			} else {
				binary.BigEndian.PutUint16(b, v)
			}
			return b
		}
		dword := func(v uint32) []byte {
			b := make([]byte, 4)
			if le {
				binary.LittleEndian.PutUint32(b, v)
			} else {
				binary.BigEndian.PutUint32(b, v)
			}
			return b
		}
		rat := func(n, d uint32) []byte { return append(dword(n), dword(d)...) }
		ifd0 := []exifEntry{
			{0x8769, 4, 1, dword(0)},
			{0x8825, 4, 1, dword(0)},
		}
		exif := []exifEntry{
			{0x8822, 3, 1, word(4)},  // 手动曝光
			{0x9207, 3, 1, word(5)},  // 评价测光
			{0xA001, 3, 1, word(1)},  // sRGB
			{0xA405, 3, 1, word(24)}, // 等效 24mm
		}
		gps := []exifEntry{
			{0x0001, 2, 2, []byte("N\x00")},
			{0x0002, 5, 3, append(append(rat(39, 1), rat(54, 1)...), rat(123, 10)...)},
			{0x0003, 2, 2, []byte("E\x00")},
			{0x0004, 5, 3, append(append(rat(116, 1), rat(23, 1)...), rat(298, 10)...)},
			{0x0005, 1, 1, []byte{0}},
			{0x0006, 5, 1, rat(125, 10)},
			{0x0007, 5, 3, append(append(rat(6, 1), rat(30, 1)...), rat(15, 1)...)},
			{0x001D, 2, 11, []byte("2026:12:25\x00")},
		}
		got := ParseExifTIFF(buildExifTIFF(le, ifd0, exif, gps))
		if got.ExposureProgram != "手动" || got.MeteringMode != "评价测光" ||
			got.ColorSpace != "sRGB" || got.Focal35mm != "24 mm" {
			t.Errorf("le=%v extra fields = %+v", le, got)
		}
		if got.GPSLatitude != `N 39°54'12.3" (39.9034°)` ||
			got.GPSLongitude != `E 116°23'29.8" (116.3916°)` ||
			got.GPSAltitude != "12.5 m" || got.GPSDateTime != "2026-12-25 06:30:15" {
			t.Errorf("le=%v GPS = %+v", le, got)
		}
		rows := got.Rows()
		found := map[string]bool{}
		for _, r := range rows {
			found[r.Label] = true
		}
		for _, want := range []string{"曝光程序", "测光", "色彩空间", "等效焦距", "GPS 坐标", "GPS 海拔", "GPS 时间"} {
			if !found[want] {
				t.Errorf("le=%v Rows() missing %q: %+v", le, want, rows)
			}
		}
	}
}
