// 图片 EXIF 详细信息解析：从 JPEG APP1 / PNG eXIf / TIFF IFD0 + ExifIFD 读取
// 相机、镜头、拍摄参数等。纯逻辑（输入为字节切片），不依赖 MyGo / WIC；
// 解析失败一律返回空字段，不影响图片查看与原有方向校正。
package domain

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ExifInfo 是图片信息面板可展示的 EXIF 字段；空串表示该字段不存在。
type ExifInfo struct {
	Make, Model, LensModel string
	DateTimeOriginal       string // 原始 "YYYY:MM:DD HH:MM:SS"
	ExposureTime, FNumber  string // "1/250 秒" / "f/2.8"
	FocalLength            string // "50 mm"
	ISO                    int
	WhiteBalance, Flash    string
	MeteringMode           string
	ExposureProgram        string
	ColorSpace             string
	Focal35mm              string
	GPSLatitude            string // "N 39°54'12.3\" (39.9034°)"
	GPSLongitude           string
	GPSAltitude            string // "12.5 m" / "-3.0 m"
	GPSDateTime            string // "2006-01-02 15:04:05"
	Orientation            int
}

// Rows 把非空字段转成信息面板行（相机合并厂商与型号，避免冗余）。
func (e ExifInfo) Rows() []ImageInfo {
	var rows []ImageInfo
	camera := strings.TrimSpace(strings.Join([]string{e.Make, e.Model}, " "))
	if camera != "" {
		rows = append(rows, ImageInfo{"相机", camera})
	}
	if e.LensModel != "" {
		rows = append(rows, ImageInfo{"镜头", e.LensModel})
	}
	if dt := formatExifTime(e.DateTimeOriginal); dt != "" {
		rows = append(rows, ImageInfo{"拍摄时间", dt})
	}
	if e.ExposureTime != "" {
		rows = append(rows, ImageInfo{"曝光", e.ExposureTime})
	}
	if e.FNumber != "" {
		rows = append(rows, ImageInfo{"光圈", e.FNumber})
	}
	if e.ISO > 0 {
		rows = append(rows, ImageInfo{"ISO", strconv.Itoa(e.ISO)})
	}
	if e.FocalLength != "" {
		rows = append(rows, ImageInfo{"焦距", e.FocalLength})
	}
	if e.WhiteBalance != "" {
		rows = append(rows, ImageInfo{"白平衡", e.WhiteBalance})
	}
	if e.Flash != "" {
		rows = append(rows, ImageInfo{"闪光", e.Flash})
	}
	if e.ExposureProgram != "" {
		rows = append(rows, ImageInfo{"曝光程序", e.ExposureProgram})
	}
	if e.MeteringMode != "" {
		rows = append(rows, ImageInfo{"测光", e.MeteringMode})
	}
	if e.ColorSpace != "" {
		rows = append(rows, ImageInfo{"色彩空间", e.ColorSpace})
	}
	if e.Focal35mm != "" {
		rows = append(rows, ImageInfo{"等效焦距", e.Focal35mm})
	}
	if e.GPSLatitude != "" && e.GPSLongitude != "" {
		rows = append(rows, ImageInfo{"GPS 坐标", e.GPSLatitude + "  " + e.GPSLongitude})
	}
	if e.GPSAltitude != "" {
		rows = append(rows, ImageInfo{"GPS 海拔", e.GPSAltitude})
	}
	if e.GPSDateTime != "" {
		rows = append(rows, ImageInfo{"GPS 时间", e.GPSDateTime})
	}
	return rows
}

func formatExifTime(s string) string {
	if len(s) < 19 {
		return ""
	}
	return s[:4] + "-" + s[5:7] + "-" + s[8:10] + " " + s[11:19]
}

// ReadExif 从图片文件头读取 EXIF 信息；文件不存在或不含 EXIF 时返回零值。
func ReadExif(path string) ExifInfo {
	head, err := ReadHead(path)
	if err != nil {
		return ExifInfo{}
	}
	var tiff []byte
	switch SniffFormat(head) {
	case FormatJPEG:
		tiff = jpegExifTIFF(head)
	case FormatPNG:
		tiff = pngExifTIFF(head)
	case FormatTIFF:
		tiff = head
	}
	return ParseExifTIFF(tiff)
}

// ParseExifTIFF 解析 TIFF 头与 IFD0 / ExifIFD 中的常用标签。
func ParseExifTIFF(tiff []byte) ExifInfo {
	var e ExifInfo
	if len(tiff) < 8 || string(tiff[:2]) != "II" && string(tiff[:2]) != "MM" {
		return e
	}
	le := string(tiff[:2]) == "II"
	r := tiffReader{data: tiff, le: le}
	if r.u16(2) != 42 {
		return e
	}
	ifd0 := r.ifd(int64(r.u32(4)))
	if v := tiffTagNumber(r, ifd0, 0x0112); v >= 0 {
		e.Orientation = int(v)
	}
	e.Make = tiffTagString(r, ifd0, 0x010F)
	e.Model = tiffTagString(r, ifd0, 0x0110)
	exifIFD := r.ifd(int64(tiffTagNumber(r, ifd0, 0x8769)))
	if len(exifIFD) == 0 {
		return e
	}
	e.ExposureTime = formatExposure(tiffTagRational(r, exifIFD, 0x829A))
	e.FNumber = formatAperture(tiffTagRational(r, exifIFD, 0x829D))
	if iso := tiffTagNumber(r, exifIFD, 0x8827); iso > 0 {
		e.ISO = int(iso)
	}
	e.DateTimeOriginal = tiffTagString(r, exifIFD, 0x9003)
	e.FocalLength = formatFocal(tiffTagRational(r, exifIFD, 0x920A))
	e.LensModel = tiffTagString(r, exifIFD, 0xA434)
	switch int(tiffTagNumber(r, exifIFD, 0xA403)) {
	case 0:
		e.WhiteBalance = "自动"
	case 1:
		e.WhiteBalance = "手动"
	}
	flash := int(tiffTagNumber(r, exifIFD, 0x9209))
	if flash >= 0 {
		if flash&1 != 0 {
			e.Flash = "闪光"
		} else {
			e.Flash = "未闪光"
		}
	}
	e.ExposureProgram = exposureProgramName(int(tiffTagNumber(r, exifIFD, 0x8822)))
	e.MeteringMode = meteringModeName(int(tiffTagNumber(r, exifIFD, 0x9207)))
	switch int(tiffTagNumber(r, exifIFD, 0xA001)) {
	case 1:
		e.ColorSpace = "sRGB"
	case 65535:
		e.ColorSpace = "未校准"
	}
	if f35 := int(tiffTagNumber(r, exifIFD, 0xA405)); f35 > 0 {
		e.Focal35mm = fmt.Sprintf("%d mm", f35)
	}
	// GPS IFD 由 IFD0 的 0x8825 指向，坐标/海拔/时间戳均为 RATIONAL。
	e.ReadGPS(r, r.ifd(int64(tiffTagNumber(r, ifd0, 0x8825))))
	return e
}

// ReadGPS 解析 GPS IFD 中的经纬度、海拔与时间；数据缺失或越界时保留空字段。
func (e *ExifInfo) ReadGPS(r tiffReader, gps []byte) {
	if len(gps) == 0 {
		return
	}
	latRef := strings.ToUpper(strings.TrimSpace(tiffTagString(r, gps, 0x0001)))
	lonRef := strings.ToUpper(strings.TrimSpace(tiffTagString(r, gps, 0x0003)))
	if lat := tiffTagRationals(r, gps, 0x0002, 3); len(lat) == 3 && (latRef == "N" || latRef == "S") {
		e.GPSLatitude = formatGPSCoord(latRef, lat)
	}
	if lon := tiffTagRationals(r, gps, 0x0004, 3); len(lon) == 3 && (lonRef == "E" || lonRef == "W") {
		e.GPSLongitude = formatGPSCoord(lonRef, lon)
	}
	if alt := tiffTagRational(r, gps, 0x0006); alt.ok && alt.den > 0 {
		sign := ""
		if int(tiffTagNumber(r, gps, 0x0005)) == 1 {
			sign = "-"
		}
		e.GPSAltitude = fmt.Sprintf("%s%.1f m", sign, math.Round(alt.num/alt.den*10)/10)
	}
	date := strings.TrimSpace(tiffTagString(r, gps, 0x001D))
	ts := tiffTagRationals(r, gps, 0x0007, 3)
	if len(date) >= 10 && len(ts) == 3 && ts[0].den > 0 && ts[1].den > 0 && ts[2].den > 0 {
		hh := int(ts[0].num / ts[0].den)
		mm := int(ts[1].num / ts[1].den)
		ss := int(ts[2].num / ts[2].den)
		if hh >= 0 && hh < 24 && mm >= 0 && mm < 60 && ss >= 0 && ss < 60 {
			e.GPSDateTime = date[:4] + "-" + date[5:7] + "-" + date[8:10] +
				fmt.Sprintf(" %02d:%02d:%02d", hh, mm, ss)
		}
	}
}

func formatGPSCoord(ref string, dms []tiffRational) string {
	for _, v := range dms {
		if !v.ok || v.den <= 0 || v.num < 0 {
			return ""
		}
	}
	deg := dms[0].num / dms[0].den
	min := dms[1].num / dms[1].den
	sec := dms[2].num / dms[2].den
	if min >= 60 || sec >= 60 {
		return ""
	}
	decimal := deg + min/60 + sec/3600
	return fmt.Sprintf("%s %.0f°%.0f'%.1f\" (%.4f°)", ref, deg, min, sec, decimal)
}

func exposureProgramName(v int) string {
	switch v {
	case 1:
		return "程序自动"
	case 2:
		return "光圈优先"
	case 3:
		return "快门优先"
	case 4:
		return "手动"
	case 5:
		return "场景模式"
	case 6:
		return "运动模式"
	case 7:
		return "人像模式"
	case 8:
		return "风景模式"
	}
	return ""
}

func meteringModeName(v int) string {
	switch v {
	case 1:
		return "平均测光"
	case 2:
		return "中央重点"
	case 3:
		return "点测光"
	case 4:
		return "多点测光"
	case 5:
		return "评价测光"
	case 6:
		return "局部测光"
	}
	return ""
}

// tiffReader 提供带越界保护的 TIFF 数值读取。
type tiffReader struct {
	data []byte
	le   bool
}

func (r tiffReader) u16(off int64) uint16 {
	if off < 0 || off+2 > int64(len(r.data)) {
		return 0
	}
	if r.le {
		return binary.LittleEndian.Uint16(r.data[off:])
	}
	return binary.BigEndian.Uint16(r.data[off:])
}

func (r tiffReader) u32(off int64) uint32 {
	if off < 0 || off+4 > int64(len(r.data)) {
		return 0
	}
	if r.le {
		return binary.LittleEndian.Uint32(r.data[off:])
	}
	return binary.BigEndian.Uint32(r.data[off:])
}

// ifd 返回指定偏移的 IFD 原始条目区（每项 12 字节）。
func (r tiffReader) ifd(off int64) []byte {
	if off <= 0 || off+2 > int64(len(r.data)) {
		return nil
	}
	n := int(r.u16(off))
	start := off + 2
	if n < 0 || start+int64(n)*12 > int64(len(r.data)) {
		return nil
	}
	return r.data[start : start+int64(n)*12]
}

// tiffEntry 返回 IFD 中某标签的 (类型, 数量, 值/偏移所在 4 字节)。
func (r tiffReader) entry(ifd []byte, tag uint16) (typ uint16, count uint32, raw []byte, ok bool) {
	for off := 0; off+12 <= len(ifd); off += 12 {
		if r.u16At(ifd, off) != tag {
			continue
		}
		return r.u16At(ifd, off+2), r.u32At(ifd, off+4), ifd[off+8 : off+12], true
	}
	return 0, 0, nil, false
}

func tiffTagString(r tiffReader, ifd []byte, tag uint16) string {
	typ, count, raw, ok := r.entry(ifd, tag)
	if !ok || typ != 2 {
		return ""
	}
	total := int64(count)
	buf := raw
	if total > 4 {
		off := int64(binary.LittleEndian.Uint32(raw))
		if !r.le {
			off = int64(binary.BigEndian.Uint32(raw))
		}
		if off < 0 || off+total > int64(len(r.data)) {
			return ""
		}
		buf = r.data[off : off+total]
	} else if total > int64(len(buf)) {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(string(buf[:total]), "\x00"))
}

func tiffTagNumber(r tiffReader, ifd []byte, tag uint16) float64 {
	typ, count, raw, ok := r.entry(ifd, tag)
	if !ok || count == 0 {
		return -1
	}
	switch typ {
	case 1: // BYTE
		return float64(raw[0])
	case 3: // SHORT
		return float64(r.u16At(raw, 0))
	case 4: // LONG
		return float64(r.u32At(raw, 0))
	case 6: // SBYTE
		return float64(int8(raw[0]))
	case 8: // SSHORT
		return float64(int16(r.u16At(raw, 0)))
	case 9: // SLONG
		return float64(int32(r.u32At(raw, 0)))
	}
	return -1
}

func (r tiffReader) u16At(b []byte, off int) uint16 {
	if off+2 > len(b) {
		return 0
	}
	if r.le {
		return binary.LittleEndian.Uint16(b[off:])
	}
	return binary.BigEndian.Uint16(b[off:])
}

func (r tiffReader) u32At(b []byte, off int) uint32 {
	if off+4 > len(b) {
		return 0
	}
	if r.le {
		return binary.LittleEndian.Uint32(b[off:])
	}
	return binary.BigEndian.Uint32(b[off:])
}

type tiffRational struct {
	num, den float64
	ok       bool
}

func tiffTagRational(r tiffReader, ifd []byte, tag uint16) tiffRational {
	typ, count, raw, ok := r.entry(ifd, tag)
	if !ok || typ != 5 || count == 0 {
		return tiffRational{}
	}
	// RATIONAL 固定 8 字节，永不内联，raw 里存的是外部数据偏移。
	off := int64(r.u32At(raw, 0))
	if off < 0 || off+8 > int64(len(r.data)) {
		return tiffRational{}
	}
	buf := r.data[off : off+8]
	return tiffRational{num: float64(r.u32At(buf, 0)), den: float64(r.u32At(buf, 4)), ok: true}
}

// tiffTagRationals 读取连续 n 个 RATIONAL（GPS 经纬度/时间戳共用同一外部偏移）。
func tiffTagRationals(r tiffReader, ifd []byte, tag uint16, n int) []tiffRational {
	typ, count, raw, ok := r.entry(ifd, tag)
	if !ok || typ != 5 || int(count) < n || n <= 0 {
		return nil
	}
	off := int64(r.u32At(raw, 0))
	if off < 0 || off+int64(n)*8 > int64(len(r.data)) {
		return nil
	}
	out := make([]tiffRational, 0, n)
	for i := 0; i < n; i++ {
		p := off + int64(i)*8
		out = append(out, tiffRational{num: float64(r.u32At(r.data[p:], 0)), den: float64(r.u32At(r.data[p:], 4)), ok: true})
	}
	return out
}

func formatExposure(v tiffRational) string {
	if !v.ok || v.num <= 0 || v.den <= 0 {
		return ""
	}
	if v.num == 1 {
		return fmt.Sprintf("1/%d 秒", int(v.den))
	}
	if v.num < v.den {
		return fmt.Sprintf("1/%d 秒", int(math.Round(v.den/v.num)))
	}
	return fmt.Sprintf("%.1f 秒", v.num/v.den)
}

func formatAperture(v tiffRational) string {
	if !v.ok || v.den <= 0 {
		return ""
	}
	return fmt.Sprintf("f/%.1f", v.num/v.den)
}

func formatFocal(v tiffRational) string {
	if !v.ok || v.den <= 0 {
		return ""
	}
	return fmt.Sprintf("%g mm", math.Round(v.num/v.den*10)/10)
}
