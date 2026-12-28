// Package viewer 的图片文件探测与校验：格式嗅探、文件头尺寸、EXIF 方向、
// 元信息与失败文案。对应 Rust tool-viewer/src/image.rs 与 viewer/meta.rs。
package domain

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Format 是嗅探出的图片格式。
type Format string

const (
	FormatPNG  Format = "PNG"
	FormatJPEG Format = "JPEG"
	FormatGIF  Format = "GIF"
	FormatBMP  Format = "BMP"
	FormatWebP Format = "WebP"
	FormatTIFF Format = "TIFF"
	FormatICO  Format = "ICO"
	FormatAVIF Format = "AVIF"
)

// ValidateFile 检查文件是否存在、非空、魔数可识别（对应 Rust validate_current）。
func ValidateFile(path string) error {
	if path == "" {
		return errors.New("没有可显示的图片")
	}
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("无法读取文件：%s", filepath.Base(path))
	}
	if st.IsDir() {
		return errors.New("不是图片文件")
	}
	if st.Size() == 0 {
		return errors.New("文件是空的（0 字节）")
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("无法读取文件：%s", filepath.Base(path))
	}
	defer f.Close()
	head := make([]byte, 16)
	n, _ := f.Read(head)
	if SniffFormat(head[:n]) == "" {
		return errors.New("内容不是可识别的图片格式（文件可能已损坏）")
	}
	return nil
}

// SniffFormat 按魔数识别格式（不依赖扩展名）。
func SniffFormat(head []byte) Format {
	switch {
	case len(head) >= 8 && string(head[:8]) == "\x89PNG\r\n\x1a\n":
		return FormatPNG
	case len(head) >= 3 && head[0] == 0xFF && head[1] == 0xD8 && head[2] == 0xFF:
		return FormatJPEG
	case len(head) >= 6 && (string(head[:6]) == "GIF87a" || string(head[:6]) == "GIF89a"):
		return FormatGIF
	case len(head) >= 2 && string(head[:2]) == "BM":
		return FormatBMP
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return FormatWebP
	case len(head) >= 4 && (string(head[:4]) == "II*\x00" || string(head[:4]) == "MM\x00*"):
		return FormatTIFF
	case len(head) >= 4 && head[0] == 0 && head[1] == 0 && head[2] == 1 && head[3] == 0:
		return FormatICO
	case isAVIFHeader(head):
		return FormatAVIF
	}
	return ""
}

// FormatLabel 返回展示用格式名；未知返回 "图片"。
func FormatLabel(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "图片"
	}
	defer f.Close()
	head := make([]byte, 16)
	n, _ := f.Read(head)
	if fm := SniffFormat(head[:n]); fm != "" {
		return string(fm)
	}
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(path), "."))
	if ext == "" {
		return "图片"
	}
	return ext
}

// ReadHead 读取文件头（最多 512KB，足够覆盖 EXIF 与尺寸头）。
func ReadHead(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, 512*1024)
	n, err := f.Read(buf)
	if err != nil && n == 0 {
		return nil, err
	}
	return buf[:n], nil
}

// ImageSize 从文件头解析显示尺寸（已按 EXIF 方向校正宽高交换）。
// 只读头部不解码像素；解析不了返回 ok=false。
func ImageSize(path string) (w, h int, ok bool) {
	head, err := ReadHead(path)
	if err != nil {
		return 0, 0, false
	}
	format := SniffFormat(head)
	if format == "" {
		return 0, 0, false
	}
	sw, sh, ok := sizeOfFormat(format, head)
	if !ok || sw <= 0 || sh <= 0 {
		return 0, 0, false
	}
	if SwapAxes(ExifOrientationFromHead(head, format)) {
		sw, sh = sh, sw
	}
	return sw, sh, true
}

func sizeOfFormat(format Format, head []byte) (int, int, bool) {
	switch format {
	case FormatPNG:
		if len(head) < 24 {
			return 0, 0, false
		}
		return int(binary.BigEndian.Uint32(head[16:20])), int(binary.BigEndian.Uint32(head[20:24])), true
	case FormatGIF:
		if len(head) < 10 {
			return 0, 0, false
		}
		return int(binary.LittleEndian.Uint16(head[6:8])), int(binary.LittleEndian.Uint16(head[8:10])), true
	case FormatBMP:
		if len(head) < 26 {
			return 0, 0, false
		}
		w := int(int32(binary.LittleEndian.Uint32(head[18:22])))
		h := int(int32(binary.LittleEndian.Uint32(head[22:26])))
		if w < 0 {
			w = -w
		}
		if h < 0 {
			h = -h
		}
		return w, h, true
	case FormatJPEG:
		return jpegSize(head)
	case FormatWebP:
		return webpSize(head)
	case FormatTIFF:
		return tiffSize(head)
	case FormatICO:
		return icoSize(head)
	case FormatAVIF:
		return avifSize(head)
	}
	return 0, 0, false
}

// isAVIFHeader 检查 ISOBMFF ftyp 的 major / compatible brand 是否含 avif/avis。
func isAVIFHeader(head []byte) bool {
	if len(head) < 12 || string(head[4:8]) != "ftyp" {
		return false
	}
	size := int(binary.BigEndian.Uint32(head[0:4]))
	if size == 1 { // largesize（64 位），文件头内直接认 major brand
		size = len(head)
	}
	if size < 16 || size > len(head) {
		size = len(head)
	}
	brand := string(head[8:12])
	if brand == "avif" || brand == "avis" {
		return true
	}
	for i := 16; i+4 <= size; i += 4 {
		b := string(head[i : i+4])
		if b == "avif" || b == "avis" {
			return true
		}
	}
	return false
}

// avifSize 在头部递归找 ispe 盒读取底图宽高（AVIF 的 ispe 通常在文件前 512KB）。
func avifSize(head []byte) (int, int, bool) {
	w, h := 0, 0
	walkBoxes(head, 0, len(head), 0, func(boxType string, payload []byte) bool {
		if boxType == "ispe" && len(payload) >= 12 {
			w = int(binary.BigEndian.Uint32(payload[4:8]))
			h = int(binary.BigEndian.Uint32(payload[8:12]))
			if w > 0 && h > 0 {
				return false
			}
		}
		return true
	})
	return w, h, w > 0 && h > 0
}

// walkBoxes 遍历 ISOBMFF 盒，limit 防止损坏文件的 size 造成越界或死循环。
func walkBoxes(buf []byte, start, end, depth int, visit func(boxType string, payload []byte) bool) {
	if depth > 6 || start < 0 || end > len(buf) || end-start < 8 {
		return
	}
	for off := start; off+8 <= end; {
		size := int(binary.BigEndian.Uint32(buf[off : off+4]))
		boxType := string(buf[off+4 : off+8])
		header := 8
		if size == 1 {
			if off+16 > end {
				return
			}
			size = int(binary.BigEndian.Uint64(buf[off+8 : off+16]))
			header = 16
		} else if size == 0 {
			size = end - off
		}
		if size < header || off+size > end {
			return
		}
		payload := buf[off+header : off+size]
		if !visit(boxType, payload) {
			return
		}
		switch boxType {
		case "meta":
			// meta 盒有 4 字节 version/flags 后才是子盒。
			if len(payload) >= 4 {
				walkBoxes(payload, 4, len(payload), depth+1, visit)
			}
		case "iprp", "ipco", "moov", "trak", "mdia", "minf", "stbl":
			walkBoxes(payload, 0, len(payload), depth+1, visit)
		}
		off += size
	}
}

func jpegSize(head []byte) (int, int, bool) {
	i := 2
	for i+4 <= len(head) {
		if head[i] != 0xFF {
			i++
			continue
		}
		m := head[i+1]
		if m == 0xFF {
			i++
			continue
		}
		if m >= 0xD0 && m <= 0xD9 || m == 0x01 {
			i += 2
			continue
		}
		l := int(binary.BigEndian.Uint16(head[i+2 : i+4]))
		if l < 2 {
			return 0, 0, false
		}
		if m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC {
			if i+9 > len(head) {
				return 0, 0, false
			}
			h := int(binary.BigEndian.Uint16(head[i+5 : i+7]))
			w := int(binary.BigEndian.Uint16(head[i+7 : i+9]))
			return w, h, true
		}
		if m == 0xDA {
			return 0, 0, false
		}
		i += 2 + l
	}
	return 0, 0, false
}

func webpSize(head []byte) (int, int, bool) {
	if len(head) < 30 {
		return 0, 0, false
	}
	chunk := string(head[12:16])
	switch chunk {
	case "VP8 ":
		if len(head) < 30 {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(head[26:28]) & 0x3FFF)
		h := int(binary.LittleEndian.Uint16(head[28:30]) & 0x3FFF)
		return w, h, true
	case "VP8L":
		if len(head) < 25 {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(head[21:25])
		w := int(bits&0x3FFF) + 1
		h := int((bits>>14)&0x3FFF) + 1
		return w, h, true
	case "VP8X":
		if len(head) < 30 {
			return 0, 0, false
		}
		w := 1 + int(head[24]) | int(head[25])<<8 | int(head[26])<<16
		h := 1 + int(head[27]) | int(head[28])<<8 | int(head[29])<<16
		return w, h, true
	}
	return 0, 0, false
}

func tiffSize(head []byte) (int, int, bool) {
	le := string(head[:2]) == "II"
	u16 := func(b []byte) int {
		if le {
			return int(binary.LittleEndian.Uint16(b))
		}
		return int(binary.BigEndian.Uint16(b))
	}
	u32 := func(b []byte) int {
		if le {
			return int(binary.LittleEndian.Uint32(b))
		}
		return int(binary.BigEndian.Uint32(b))
	}
	if len(head) < 8 {
		return 0, 0, false
	}
	off := u32(head[4:8])
	if off < 0 || off+2 > len(head) {
		return 0, 0, false
	}
	n := u16(head[off : off+2])
	w, h := 0, 0
	for i := 0; i < n; i++ {
		e := off + 2 + i*12
		if e+12 > len(head) {
			break
		}
		tag := u16(head[e : e+2])
		typ := u16(head[e+2 : e+4])
		count := u32(head[e+4 : e+8])
		if typ == 3 && count >= 1 {
			v := u16(head[e+8 : e+10])
			if tag == 256 {
				w = v
			} else if tag == 257 {
				h = v
			}
		} else if typ == 4 && count >= 1 {
			v := u32(head[e+8 : e+12])
			if tag == 256 {
				w = v
			} else if tag == 257 {
				h = v
			}
		}
	}
	if w > 0 && h > 0 {
		return w, h, true
	}
	return 0, 0, false
}

// ExifOrientation 读取图片的 EXIF 方向（1..8），读不到返回 1。
func ExifOrientation(path string) int {
	head, err := ReadHead(path)
	if err != nil {
		return 1
	}
	format := SniffFormat(head)
	if format == "" {
		return 1
	}
	return ExifOrientationFromHead(head, format)
}

// ExifOrientationFromHead 按容器解析 EXIF 方向（JPEG APP1 / PNG eXIf / TIFF IFD0）。
func ExifOrientationFromHead(head []byte, format Format) int {
	var raw int
	switch format {
	case FormatJPEG:
		if tiff := jpegExifTIFF(head); tiff != nil {
			raw = tiffOrientation(tiff)
		}
	case FormatPNG:
		if tiff := pngExifTIFF(head); tiff != nil {
			raw = tiffOrientation(tiff)
		}
	case FormatTIFF:
		raw = tiffOrientation(head)
	}
	if raw >= 1 && raw <= 8 {
		return raw
	}
	return 1
}

func jpegExifTIFF(head []byte) []byte {
	i := 2
	for i+4 <= len(head) {
		if head[i] != 0xFF {
			i++
			continue
		}
		m := head[i+1]
		if m == 0xFF {
			i++
			continue
		}
		if m >= 0xD0 && m <= 0xD9 || m == 0x01 {
			i += 2
			continue
		}
		l := int(binary.BigEndian.Uint16(head[i+2 : i+4]))
		if l < 2 {
			return nil
		}
		end := i + 2 + l
		if end > len(head) {
			end = len(head)
		}
		seg := head[i+4 : end]
		if m == 0xE1 && len(seg) >= 6 && string(seg[:6]) == "Exif\x00\x00" {
			return seg[6:]
		}
		if m == 0xDA {
			return nil
		}
		i += 2 + l
	}
	return nil
}

func pngExifTIFF(head []byte) []byte {
	i := 8
	for i+8 <= len(head) {
		l := int(binary.BigEndian.Uint32(head[i : i+4]))
		typ := string(head[i+4 : i+8])
		start := i + 8
		end := start + l
		if end > len(head) {
			end = len(head)
		}
		if typ == "eXIf" {
			return head[start:end]
		}
		if typ == "IEND" {
			return nil
		}
		i = end + 4
	}
	return nil
}

func tiffOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 0
	}
	var le bool
	switch string(tiff[:2]) {
	case "II":
		le = true
	case "MM":
		le = false
	default:
		return 0
	}
	u16 := func(b []byte) int {
		if le {
			return int(binary.LittleEndian.Uint16(b))
		}
		return int(binary.BigEndian.Uint16(b))
	}
	u32 := func(b []byte) int {
		if le {
			return int(binary.LittleEndian.Uint32(b))
		}
		return int(binary.BigEndian.Uint32(b))
	}
	off := u32(tiff[4:8])
	if off < 0 || off+2 > len(tiff) {
		return 0
	}
	n := u16(tiff[off : off+2])
	for i := 0; i < n; i++ {
		e := off + 2 + i*12
		if e+12 > len(tiff) {
			break
		}
		if u16(tiff[e:e+2]) == 0x0112 {
			return u16(tiff[e+8 : e+10])
		}
	}
	return 0
}

// ImageMeta 是一张图片的元信息（对应 Rust ImageMeta）。
type ImageMeta struct {
	Width, Height int
	Bytes         int64
	Format        string
	Modified      string
	Orientation   int
}

// CollectMeta 采集元信息（尺寸由解码结果传入；EXIF 方向读文件头）。
func CollectMeta(path string, width, height int) (ImageMeta, bool) {
	if path == "" || width <= 0 || height <= 0 {
		return ImageMeta{}, false
	}
	m := ImageMeta{
		Width: width, Height: height,
		Format:      FormatLabel(path),
		Orientation: ExifOrientation(path),
	}
	if st, err := os.Stat(path); err == nil {
		m.Bytes = st.Size()
		m.Modified = st.ModTime().Format("2006-01-02 15:04")
	}
	return m, true
}

// Dimensions 返回 "1600 × 2400"。
func (m ImageMeta) Dimensions() string { return fmt.Sprintf("%d × %d", m.Width, m.Height) }

// Megapixels 返回 "12.0 MP"。
func (m ImageMeta) Megapixels() string {
	return fmt.Sprintf("%.1f MP", float64(m.Width)*float64(m.Height)/1_000_000)
}

// SizeText 返回人类可读大小。
func (m ImageMeta) SizeText() string { return humanSize(m.Bytes) }

// OrientationText 返回 EXIF 方向说明。
func OrientationText(o int) string {
	switch o {
	case 2:
		return "水平镜像"
	case 3:
		return "旋转 180°"
	case 4:
		return "垂直镜像"
	case 5:
		return "转置（镜像 + 旋转）"
	case 6:
		return "顺时针 90°（竖拍）"
	case 7:
		return "反转置（镜像 + 旋转）"
	case 8:
		return "逆时针 90°（竖拍）"
	default:
		return "正常"
	}
}
