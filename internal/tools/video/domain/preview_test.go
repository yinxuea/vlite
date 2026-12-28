package domain

import (
	"math"
	"testing"
	"time"
)

func TestHoverPreview(t *testing.T) {
	cases := []struct {
		ratio, dur float64
		wantAt     time.Duration
		wantLabel  string
	}{
		{0, 120, 0, "0:00"},
		{0.25, 120, 30 * time.Second, "0:30"},
		{0.5, 3671, 1835*time.Second + 500*time.Millisecond, "30:35"},
		{1, 120, 120 * time.Second, "2:00"},
		{-1, 120, 0, "0:00"},
		{2, 120, 120 * time.Second, "2:00"},
		{0.5, 0, 0, "0:00"},
	}
	for _, tc := range cases {
		at, label := HoverPreview(tc.ratio, tc.dur)
		if at != tc.wantAt || label != tc.wantLabel {
			t.Errorf("HoverPreview(%v, %v) = (%v, %q), want (%v, %q)",
				tc.ratio, tc.dur, at, label, tc.wantAt, tc.wantLabel)
		}
	}
}

func TestHoverBubbleLeft(t *testing.T) {
	const margin = 0.05
	for _, tc := range []struct{ ratio, want float64 }{
		{0, 0.05}, {0.02, 0.05}, {0.5, 0.5}, {0.98, 0.95}, {1, 0.95},
	} {
		if got := HoverBubbleLeft(tc.ratio, margin); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("HoverBubbleLeft(%v) = %v, want %v", tc.ratio, got, tc.want)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{
		{-1, "0 B"}, {0, "0 B"}, {512, "512 B"}, {1024, "1.0 KB"},
		{1536, "1.5 KB"}, {5 * 1024 * 1024, "5.0 MB"},
		{2 * 1024 * 1024 * 1024, "2.0 GB"},
	} {
		if got := FormatBytes(tc.n); got != tc.want {
			t.Errorf("FormatBytes(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}
