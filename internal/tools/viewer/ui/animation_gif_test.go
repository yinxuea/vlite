package viewerui

import (
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 真实 GIF 夹具：第二帧是偏移子矩形，StartAnimation 必须投递合成后的 4×4 整帧。
func TestStartAnimationGIFComposesSubframes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub.gif")
	pal := color.Palette{color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}}
	f0 := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	for i := range f0.Pix {
		f0.Pix[i] = 0
	}
	f1 := image.NewPaletted(image.Rect(1, 1, 3, 3), pal)
	for i := range f1.Pix {
		f1.Pix[i] = 1
	}
	g := &gif.GIF{
		Image:    []*image.Paletted{f0, f1},
		Delay:    []int{0, 5},
		Disposal: []byte{gif.DisposalNone, gif.DisposalNone},
		Config:   image.Config{ColorModel: pal, Width: 4, Height: 4},
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(f, g); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	frames := make(chan *domain.RGBAStore, 4)
	anim := StartAnimation(path, func(fn func()) { fn() }, func(store *domain.RGBAStore, w, h int) {
		select {
		case frames <- store:
		default:
		}
	})
	if anim == nil {
		t.Fatal("StartAnimation returned nil for GIF")
	}
	defer anim.Stop()

	var got []*domain.RGBAStore
	deadline := time.After(3 * time.Second)
	for len(got) < 2 {
		select {
		case s := <-frames:
			got = append(got, s)
		case <-deadline:
			t.Fatalf("timeout waiting GIF frames, got %d", len(got))
		}
	}
	for i, s := range got {
		if w, h := s.Bounds(); w != 4 || h != 4 {
			t.Fatalf("frame %d store = %dx%d, want 4x4", i, w, h)
		}
	}
	if p, ok := got[0].Sample(0, 0); !ok || p.Hex() != "#FF0000" {
		t.Errorf("frame0(0,0) = %+v ok=%v, want red", p, ok)
	}
	if p, ok := got[1].Sample(0, 0); !ok || p.Hex() != "#FF0000" {
		t.Errorf("frame1(0,0) = %+v ok=%v, want red background", p, ok)
	}
	if p, ok := got[1].Sample(1, 1); !ok || p.Hex() != "#0000FF" {
		t.Errorf("frame1(1,1) = %+v ok=%v, want blue subframe", p, ok)
	}
	if p, ok := got[1].Sample(2, 2); !ok || p.Hex() != "#0000FF" {
		t.Errorf("frame1(2,2) = %+v ok=%v, want blue subframe", p, ok)
	}
}
