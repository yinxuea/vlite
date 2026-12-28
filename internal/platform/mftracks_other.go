//go:build !windows

package platform

import "errors"

// AudioTrack 是非 Windows 构建的音轨占位类型。
type AudioTrack struct {
	Index    uint32
	TrackID  uint32
	Language string
	Name     string
	Selected bool
}

func AudioTracks(uintptr) []AudioTrack { return nil }

func SelectAudioTrack(uintptr, uint32) error { return errors.New("仅 Windows 支持音轨选择") }

// SubtitleTrack 是非 Windows 构建的内嵌字幕轨占位类型。
type SubtitleTrack = AudioTrack

func SubtitleTracks(uintptr) []SubtitleTrack { return nil }

func SelectSubtitleTrack(uintptr, uint32, bool) error {
	return errors.New("仅 Windows 支持内嵌字幕轨选择")
}
