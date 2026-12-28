// Package viewer 的 ICO 解码：对齐 Rust image.rs / scaled.rs 的 decode_ico。
// WIC 的 ICO 解码器不认 PNG 载荷条目（0x88982F60），而且只解第一帧——
// 多尺寸图标会拿到最小的一张。这里按目录项的位深 + 面积挑最佳帧，
// 支持 PNG 与 BMP DIB（1/4/8/24/32bpp）载荷，整帧解出后交给 UI 层缩放。
package domain

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// IsICO 按扩展名判断是否走 ICO 专用解码（嗅探在 image.go 的 SniffFormat）。
func IsICO(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".ico")
}

type icoEntry struct {
	width, height int
	bpp           int
	size          uint32
	offset        uint32
}

// parseICOEntries 解析 ICONDIR/ICONDIRENTRY；目录不合法返回 ok=false。
// 只校验目录头，不要求条目数据已完整读入（ImageSize 只看文件头）。
func parseICOEntries(data []byte) ([]icoEntry, bool) {
	if len(data) < 6 {
		return nil, false
	}
	if data[0] != 0 || data[1] != 0 || data[2] != 1 || data[3] != 0 {
		return nil, false
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if count <= 0 || len(data) < 6+count*16 {
		return nil, false
	}
	side := func(v byte) int {
		if v == 0 {
			return 256
		}
		return int(v)
	}
	entries := make([]icoEntry, 0, count)
	for i := 0; i < count; i++ {
		entry := data[6+i*16 : 6+i*16+16]
		entries = append(entries, icoEntry{
			width:  side(entry[0]),
			height: side(entry[1]),
			bpp:    int(binary.LittleEndian.Uint16(entry[6:8])),
			size:   binary.LittleEndian.Uint32(entry[8:12]),
			offset: binary.LittleEndian.Uint32(entry[12:16]),
		})
	}
	return entries, true
}

// bestICOEntries 按位深优先、面积次之降序排列（与 Rust ico_size 的 score=(bpp, w*h) 一致）。
func bestICOEntries(entries []icoEntry) []icoEntry {
	out := make([]icoEntry, len(entries))
	copy(out, entries)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].bpp != out[j].bpp {
			return out[i].bpp > out[j].bpp
		}
		ai, aj := out[i].width*out[i].height, out[j].width*out[j].height
		if ai != aj {
			return ai > aj
		}
		return out[i].width > out[j].width
	})
	return out
}

// icoSize 从目录头挑最佳帧的宽高：多尺寸图标不能读第一项（可能恰好是最小的）。
func icoSize(head []byte) (int, int, bool) {
	entries, ok := parseICOEntries(head)
	if !ok {
		return 0, 0, false
	}
	best := bestICOEntries(entries)[0]
	if best.width <= 0 || best.height <= 0 {
		return 0, 0, false
	}
	return best.width, best.height, true
}

// DecodeICO 解码 ICO 的最佳可解帧（按位深+面积排序后逐项尝试），返回 RGBA。
// PNG 载荷交给 stdlib image/png；BMP DIB 载荷自己解（含 AND 掩码透明）。
func DecodeICO(path string) (*image.RGBA, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	entries, ok := parseICOEntries(data)
	if !ok {
		return nil, errors.New("ICO 文件头无效")
	}
	var lastErr error
	for _, e := range bestICOEntries(entries) {
		if e.size == 0 {
			continue
		}
		start := uint64(e.offset)
		end := start + uint64(e.size)
		if end > uint64(len(data)) {
			lastErr = errors.New("ICO 帧数据超出文件范围")
			continue
		}
		img, err := decodeICOEntry(data[start:end], e.width, e.height)
		if err != nil {
			lastErr = err
			continue
		}
		if img != nil {
			return img, nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("没有可解码的图标帧")
	}
	return nil, fmt.Errorf("ICO 解码失败：%v", lastErr)
}

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

func decodeICOEntry(data []byte, entryW, entryH int) (*image.RGBA, error) {
	if len(data) >= len(pngSignature) && bytes.Equal(data[:len(pngSignature)], pngSignature) {
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("ICO PNG 载荷解码失败：%w", err)
		}
		b := img.Bounds()
		rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
		return rgba, nil
	}
	return decodeICODIB(data, entryW, entryH)
}

// decodeICODIB 解 ICO 里的 BMP DIB 载荷：BITMAPINFOHEADER + 调色板 + XOR 位图 + AND 掩码。
// ICO 的 biHeight 是实际高度的 2 倍（XOR 图像 + 掩码各一份），像素行自下而上（除非负高度）。
func decodeICODIB(data []byte, entryW, entryH int) (*image.RGBA, error) {
	if len(data) < 40 {
		return nil, errors.New("ICO BMP 头不完整")
	}
	infoSize := int(binary.LittleEndian.Uint32(data[0:4]))
	if infoSize < 40 || infoSize > len(data) {
		return nil, errors.New("ICO BMP 头无效")
	}
	width := int(int32(binary.LittleEndian.Uint32(data[4:8])))
	hRaw := int32(binary.LittleEndian.Uint32(data[8:12]))
	topDown := hRaw < 0
	if topDown {
		hRaw = -hRaw
	}
	height := int(hRaw) / 2
	if width <= 0 {
		width = entryW
	}
	if height <= 0 {
		height = entryH
	}
	if width <= 0 || height <= 0 {
		return nil, errors.New("ICO BMP 尺寸无效")
	}
	planes := binary.LittleEndian.Uint16(data[12:14])
	if planes != 0 && planes != 1 {
		return nil, errors.New("ICO BMP 平面数不受支持")
	}
	bpp := int(binary.LittleEndian.Uint16(data[14:16]))
	compression := binary.LittleEndian.Uint32(data[16:20])
	if compression != 0 {
		return nil, errors.New("ICO BMP 压缩方式不受支持")
	}

	var palette [][4]byte
	paletteSize := 0
	switch bpp {
	case 1, 2, 4, 8:
		colorUsed := int(binary.LittleEndian.Uint32(data[32:36]))
		if colorUsed == 0 {
			colorUsed = 1 << bpp
		}
		if colorUsed <= 0 || colorUsed > 1<<bpp {
			return nil, errors.New("ICO 调色板无效")
		}
		paletteSize = colorUsed * 4
		if infoSize+paletteSize > len(data) {
			return nil, errors.New("ICO 调色板不完整")
		}
		palette = make([][4]byte, colorUsed)
		for i := 0; i < colorUsed; i++ {
			base := infoSize + i*4
			palette[i] = [4]byte{data[base], data[base+1], data[base+2], data[base+3]}
		}
	case 24, 32:
	default:
		return nil, fmt.Errorf("ICO 位深 %d 不受支持", bpp)
	}

	xorOffset := infoSize + paletteSize
	rowSize := ((width*bpp + 31) / 32) * 4
	xorSize := rowSize * height
	if rowSize <= 0 || xorOffset+xorSize > len(data) {
		return nil, errors.New("ICO 位图数据不完整")
	}
	maskRow := ((width + 31) / 32) * 4
	maskOffset := xorOffset + xorSize
	haveMask := maskOffset+maskRow*height <= len(data)

	// 32bpp：有些图标 alpha 全 0、靠 AND 掩码透明；只有全无 alpha 时才用掩码。
	anyAlpha := false
	if bpp == 32 {
		for y := 0; y < height; y++ {
			srcY := y
			if !topDown {
				srcY = height - 1 - y
			}
			for x := 0; x < width; x++ {
				if data[xorOffset+srcY*rowSize+x*4+3] != 0 {
					anyAlpha = true
					break
				}
			}
			if anyAlpha {
				break
			}
		}
	}

	out := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		srcY := y
		if !topDown {
			srcY = height - 1 - y
		}
		for x := 0; x < width; x++ {
			transparent := false
			if haveMask {
				row := data[maskOffset+srcY*maskRow : maskOffset+(srcY+1)*maskRow]
				transparent = row[x/8]&(0x80>>uint(x%8)) != 0
			}
			var r, g, b, a uint8
			switch bpp {
			case 32:
				idx := xorOffset + srcY*rowSize + x*4
				b, g, r, a = data[idx], data[idx+1], data[idx+2], data[idx+3]
				if !anyAlpha {
					if transparent {
						a = 0
					} else {
						a = 255
					}
				}
			case 24:
				idx := xorOffset + srcY*rowSize + x*3
				b, g, r = data[idx], data[idx+1], data[idx+2]
				a = 255
				if transparent {
					a = 0
				}
			default:
				bit := x * bpp
				v := data[xorOffset+srcY*rowSize+bit/8]
				shift := 8 - bpp - (bit % 8)
				pi := int(v>>uint(shift)) & ((1 << bpp) - 1)
				if pi >= len(palette) {
					return nil, errors.New("ICO 调色板索引越界")
				}
				b, g, r = palette[pi][0], palette[pi][1], palette[pi][2]
				a = 255
				if transparent {
					a = 0
				}
			}
			if a == 0 {
				out.SetRGBA(x, y, color.RGBA{})
			} else {
				out.SetRGBA(x, y, premultiplyRGBA(r, g, b, a))
			}
		}
	}
	return out, nil
}

// premultiplyRGBA 把直通 RGBA 转成 image.RGBA 要求的预乘通道。
func premultiplyRGBA(r, g, b, a uint8) color.RGBA {
	if a == 255 {
		return color.RGBA{R: r, G: g, B: b, A: 255}
	}
	if a == 0 {
		return color.RGBA{}
	}
	pm := func(v uint8) uint8 {
		return uint8((uint16(v)*uint16(a) + 127) / 255)
	}
	return color.RGBA{R: pm(r), G: pm(g), B: pm(b), A: a}
}
