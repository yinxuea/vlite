// Package viewer 的图片信息与底栏密度：尺寸、文件大小、格式、修改时间。
// 对应 Rust viewer/info.rs + viewer/meta.rs；纯逻辑可单测。
package domain

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ImageInfo 是信息面板显示的一条记录。
type ImageInfo struct {
	Label string
	Value string
}

// Density 是底栏信息的显示密度（对应 Rust Density）。
type Density int

const (
	DensityFull Density = iota
	DensityCompact
	DensityMinimal
)

// DensityFor 按视口宽度与是否显示地址段决定密度（断点 520 / 420）。
func DensityFor(viewportW float64, withPath bool) Density {
	avail := viewportW
	if withPath {
		avail -= 300
	}
	if avail < 0 {
		avail = 0
	}
	switch {
	case avail >= 520:
		return DensityFull
	case avail >= 420:
		return DensityCompact
	default:
		return DensityMinimal
	}
}

// MetaText 按密度返回尺寸信息文本。
func MetaText(meta ImageMeta, ok bool, d Density) string {
	if !ok {
		return "无法读取图片信息"
	}
	switch d {
	case DensityFull:
		return fmt.Sprintf("%s · %s · %s", meta.Dimensions(), meta.Format, meta.SizeText())
	case DensityCompact:
		return fmt.Sprintf("%s · %s", meta.Dimensions(), meta.Format)
	default:
		return meta.Dimensions()
	}
}

// IsPortrait 图片是否竖着显示（宽小于高）。
func IsPortrait(meta ImageMeta, ok bool) bool {
	return ok && meta.Width > 0 && meta.Height > 0 && meta.Width < meta.Height
}

// DirWithSep 目录路径末尾补反斜杠（盘根已有则不补）。
func DirWithSep(dir string) string {
	text := strings.ReplaceAll(dir, "/", `\`)
	if strings.HasSuffix(text, `\`) {
		return text
	}
	return text + `\`
}

// CollectInfo 从已知解码尺寸与文件路径采集信息行（保留旧接口）。
func CollectInfo(path string, width, height uint32, statErr error) []ImageInfo {
	rows := []ImageInfo{
		{"文件名", filepath.Base(path)},
		{"尺寸", fmt.Sprintf("%d × %d", width, height)},
		{"格式", strings.ToUpper(strings.TrimPrefix(filepath.Ext(path), "."))},
	}
	if statErr == nil {
		if st, err := os.Stat(path); err == nil {
			rows = append(rows,
				ImageInfo{"大小", humanSize(st.Size())},
				ImageInfo{"修改时间", st.ModTime().Format("2006-01-02 15:04")},
			)
			rows = append(rows, ImageInfo{"路径", filepath.Dir(path)})
		}
	}
	return rows
}

// DetailRows 生成图片信息面板的完整信息行（对应 Rust detail_rows + meta_rows）。
func DetailRows(path string, meta ImageMeta, metaOK bool, index, total int) []ImageInfo {
	var rows []ImageInfo
	rows = append(rows, ImageInfo{"文件名", filepath.Base(path)})
	if path != "" {
		rows = append(rows, ImageInfo{"位置", filepath.Clean(path)})
	}
	if metaOK {
		rows = append(rows,
			ImageInfo{"尺寸", meta.Dimensions()},
			ImageInfo{"像素", meta.Megapixels()},
			ImageInfo{"格式", meta.Format + " · " + meta.SizeText()},
		)
		if meta.Modified != "" {
			rows = append(rows, ImageInfo{"修改时间", meta.Modified})
		} else {
			rows = append(rows, ImageInfo{"修改时间", "读不到"})
		}
		rows = append(rows, ImageInfo{"方向", OrientationText(meta.Orientation)})
		// EXIF 拍摄参数（JPEG / PNG eXIf / TIFF）；读不到时不添加任何行。
		if path != "" {
			rows = append(rows, ReadExif(path).Rows()...)
		}
	} else {
		rows = append(rows, ImageInfo{"尺寸", "无法读取图片信息"})
	}
	pos := 0
	if total > 0 {
		pos = index + 1
	}
	rows = append(rows, ImageInfo{"顺序", fmt.Sprintf("第 %d 张，共 %d 张", pos, total)})
	return rows
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	// 与 Rust ImageMeta::size_text 一致：KB 用整数，MB 及以上用一位小数。
	if exp == 0 {
		return fmt.Sprintf("%d KB", (n+div/2)/div)
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// FormatBytes 导出给测试与 UI 复用。
func FormatBytes(n int64) string { return humanSize(n) }

// FormatTime 导出给测试与 UI 复用。
func FormatTime(t time.Time) string { return t.Format("2006-01-02 15:04") }
