package domain

import "testing"

func TestAudioAndSubtitleTrackLabels(t *testing.T) {
	cases := []struct {
		name, lang string
		index      int
		want       string
	}{
		{"", "eng", 0, "英语 · 1"},
		{"", "zho", 1, "中文 · 2"},
		{"Audio Track 1", "", 2, "Audio Track 1 · 3"},
		{"日语原声", "jpn", 0, "日语原声 · 1"},
		{"Commentary", "eng", 1, "Commentary（英语） · 2"},
		{"", "", 0, "默认音轨 · 1"},
		{"", "fr-FR", 0, "法语 · 1"},
	}
	for _, tc := range cases {
		if got := AudioTrackLabel(tc.name, tc.lang, tc.index); got != tc.want {
			t.Errorf("AudioTrackLabel(%q,%q,%d) = %q, want %q", tc.name, tc.lang, tc.index, got, tc.want)
		}
	}
	if got := SubtitleTrackLabel(`C:\Movies\Avatar.zh.srt`); got != "Avatar.zh" {
		t.Errorf("SubtitleTrackLabel = %q", got)
	}
}
