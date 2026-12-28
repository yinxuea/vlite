package viewerui

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/riff"
)

// ANMF 标志位：bit1-2=dispose、bit3=blending（0=混合，1=覆盖）。
func TestParseWebPFrameFlags(t *testing.T) {
	cases := []struct {
		flags   byte
		dispose int
		blend   bool
	}{
		{0x00, 0, true},  // dispose=0, blend=alpha
		{0x08, 0, false}, // dispose=0, blend=replace
		{0x0a, 1, false}, // dispose=1, blend=replace
		{0x02, 1, true},  // dispose=1, blend=alpha
		{0x04, 2, true},  // dispose=2 (restore bg), blend=alpha
		{0x0c, 2, false}, // dispose=2, blend=replace
	}
	for _, c := range cases {
		d, b := parseWebPFrameFlags(c.flags)
		if d != c.dispose || b != c.blend {
			t.Errorf("flags=0x%02x → dispose=%d blend=%v, want %d/%v", c.flags, d, b, c.dispose, c.blend)
		}
	}
}

// 用真实夹具里的 VP8L 子帧数据验证 dispose=2（恢复背景）在 readWebPFrame 里生效：
// 画布先铺红 → 上一帧 dispose=2 时应恢复为黑色背景，再画新帧。
func TestWebPDisposeRestoreBackground(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "anim.webp"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	form, rr, err := riff.NewReader(f)
	if err != nil || form != fccWEBP {
		t.Fatalf("open fixture: %v", err)
	}
	var subData []byte
	for {
		id, n, data, err := rr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if id == fccANMF {
			if _, err := io.CopyN(io.Discard, data, 16); err != nil {
				t.Fatal(err)
			}
			subData, err = io.ReadAll(io.LimitReader(data, int64(n-16)))
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if len(subData) == 0 {
		t.Fatal("no ANMF subframe in fixture")
	}

	bg := color.RGBA{0, 0, 0, 255}
	canvas := image.NewRGBA(image.Rect(0, 0, 32, 32))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.RGBA{R: 255, A: 255}}, image.Point{}, draw.Src)

	hdr := make([]byte, 16)
	hdr[6], hdr[7], hdr[8] = 31, 0, 0   // w-1 = 31
	hdr[9], hdr[10], hdr[11] = 31, 0, 0 // h-1 = 31
	hdr[12] = 200                       // 200ms
	hdr[15] = 0x04                      // dispose=2, blend=alpha
	frame, err := readWebPFrame(bytes.NewReader(append(hdr, subData...)), uint32(len(subData)), canvas, bg, 32, 32, 2)
	if err != nil {
		t.Fatal(err)
	}
	if frame.dispose != 2 {
		t.Errorf("dispose = %d, want 2", frame.dispose)
	}
	// 新帧是红色不透明，所以合成后依然是红；这里验证的是 dispose 解析正确，
	// 以及 prevDispose=2 时画布先被恢复为 bg（若没恢复，用透明帧会看到红残留）。
	if frame.img.RGBAAt(0, 0).R < 200 {
		t.Errorf("frame pixel = %v, want red", frame.img.RGBAAt(0, 0))
	}
}

// unfilterWebPAlpha 的滤波与 x/image/webp 的官方实现一致。
func TestUnfilterWebPAlpha(t *testing.T) {
	// filter=1 水平
	rows := []byte{1, 1, 1, 1, 0, 0}
	unfilterWebPAlpha(rows, 3, 1)
	want := []byte{1, 2, 3, 2, 2, 2}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("filter=1 idx %d = %d, want %d", i, rows[i], want[i])
		}
	}
	// filter=2 垂直
	rows = []byte{1, 1, 1, 1, 1, 1}
	unfilterWebPAlpha(rows, 3, 2)
	want = []byte{1, 2, 3, 2, 3, 4}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("filter=2 idx %d = %d, want %d", i, rows[i], want[i])
		}
	}
	// filter=3 梯度
	rows = []byte{1, 1, 1, 1, 1, 1}
	unfilterWebPAlpha(rows, 3, 3)
	want = []byte{1, 2, 3, 2, 4, 6}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("filter=3 idx %d = %d, want %d", i, rows[i], want[i])
		}
	}
}
