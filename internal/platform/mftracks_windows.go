//go:build windows

// Package platform 的原生音轨访问：通过 MyGo VideoPlayer.NativePlayer()
// 拿到的 IMFMediaEngine 查询 IMFMediaEngineEx，枚举并选择音频流。
// 纯 Windows COM 调用，不做命令行拼接；相关 GUID 与 vtable 序号对齐 Windows SDK mfmediaengine.h。
package platform

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/yinxuea/vlite-go/internal/platform/comutil"
)

// AudioTrack 是媒体引擎里的一条音频流（索引用于 SelectAudioTrack）。
type AudioTrack struct {
	Index    uint32
	TrackID  uint32
	Language string
	Name     string
	Selected bool
}

// SubtitleTrack 是媒体引擎里的一条内嵌字幕/字幕流（索引用于 SelectSubtitleTrack）。
type SubtitleTrack struct {
	Index    uint32
	TrackID  uint32
	Language string
	Name     string
	Selected bool
}

const (
	comRelease = 2

	// IMFMediaEngineEx 方法在 vtable 中的位置（继承 IMFMediaEngine 的 45 个方法）。
	exGetNumberOfStreams    = 54
	exGetStreamAttribute    = 55
	exGetStreamSelection    = 56
	exSetStreamSelection    = 57
	exApplyStreamSelections = 58

	vtUI4    = 19 // VT_UI4
	vtLPWSTR = 31 // VT_LPWSTR
	vtCLSID  = 72 // VT_CLSID
)

var (
	iidMFMediaEngineEx = comutil.GUID{
		D1: 0x83015ead, D2: 0xb1e6, D3: 0x40d0,
		D4: [8]byte{0xa9, 0x8a, 0x37, 0x14, 0x5f, 0xfe, 0x1a, 0xd1},
	}
	mfMTMajorType = comutil.GUID{
		D1: 0x48eba18e, D2: 0xf8c9, D3: 0x4687,
		D4: [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f},
	}
	mfMediaTypeAudio = comutil.GUID{
		D1: 0x73647561, D2: 0x0000, D3: 0x0010,
		D4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71},
	}
	mfMediaTypeSubtitle = comutil.GUID{
		D1: 0xa6d13581, D2: 0xed50, D3: 0x4e65,
		D4: [8]byte{0xae, 0x08, 0x26, 0x06, 0x55, 0x76, 0xaa, 0xcc},
	}
	mfSDLanguage = comutil.GUID{
		D1: 0x00af2180, D2: 0xbdc2, D3: 0x423c,
		D4: [8]byte{0xab, 0xca, 0xf5, 0x03, 0x59, 0x3b, 0xc1, 0x21},
	}
	mfSDStreamName = comutil.GUID{
		D1: 0x4f1b099d, D2: 0xd314, D3: 0x41e5,
		D4: [8]byte{0xa7, 0x81, 0x7f, 0xef, 0xaa, 0x4c, 0x50, 0x1f},
	}
	mfMediaEngineTrackID = comutil.GUID{
		D1: 0x65bea312, D2: 0x4043, D3: 0x4815,
		D4: [8]byte{0x8e, 0xab, 0x44, 0xdc, 0xe2, 0xef, 0x8f, 0x2a},
	}

	pPropVariantClear = windows.NewLazySystemDLL("ole32.dll").NewProc("PropVariantClear")
)

// propVariant 与 Windows PROPVARIANT 在 amd64 上的内存布局一致（24 字节）。
// union 起始于偏移 8：VT_UI4/VT_UINT 的 ulVal 直接内联在低 4 字节，
// VT_LPWSTR/VT_CLSID 则是指针。千万不要对 VT_UI4 的字段做解引用。
type propVariant struct {
	vt, r1, r2, r3 uint16
	ptr            unsafe.Pointer
	_              uintptr
}

// uint32Val 读取内联的 VT_UI4 值（amd64 小端，偏移 8 的低 4 字节）。
func (p *propVariant) uint32Val() uint32 {
	return *(*uint32)(unsafe.Pointer(&p.ptr))
}

func clearPropVariant(p *propVariant) {
	if p != nil && p.vt != 0 {
		_, _, _ = pPropVariantClear.Call(uintptr(unsafe.Pointer(p)))
	}
}

func queryMediaEngineEx(native uintptr) (uintptr, bool) {
	if native == 0 {
		return 0, false
	}
	var ex uintptr
	hr := comutil.Call(native, 0,
		uintptr(unsafe.Pointer(&iidMFMediaEngineEx)),
		uintptr(unsafe.Pointer(&ex)),
	)
	if comutil.Failed(hr) || ex == 0 {
		return 0, false
	}
	return ex, true
}

func streamAttrGUID(ex uintptr, index uint32, attr *comutil.GUID) (comutil.GUID, bool) {
	var p propVariant
	defer clearPropVariant(&p)
	hr := comutil.Call(ex, exGetStreamAttribute, uintptr(index),
		uintptr(unsafe.Pointer(attr)), uintptr(unsafe.Pointer(&p)))
	if comutil.Failed(hr) || p.vt != vtCLSID || p.ptr == nil {
		return comutil.GUID{}, false
	}
	return *(*comutil.GUID)(p.ptr), true
}

func streamAttrString(ex uintptr, index uint32, attr *comutil.GUID) string {
	var p propVariant
	defer clearPropVariant(&p)
	hr := comutil.Call(ex, exGetStreamAttribute, uintptr(index),
		uintptr(unsafe.Pointer(attr)), uintptr(unsafe.Pointer(&p)))
	if comutil.Failed(hr) || p.vt != vtLPWSTR || p.ptr == nil {
		return ""
	}
	return windows.UTF16PtrToString((*uint16)(p.ptr))
}

func streamAttrUint32(ex uintptr, index uint32, attr *comutil.GUID) uint32 {
	var p propVariant
	defer clearPropVariant(&p)
	hr := comutil.Call(ex, exGetStreamAttribute, uintptr(index),
		uintptr(unsafe.Pointer(attr)), uintptr(unsafe.Pointer(&p)))
	if comutil.Failed(hr) || p.vt != vtUI4 {
		return 0
	}
	return p.uint32Val()
}

// AudioTracks 枚举当前媒体里的音频流；无音频流或引擎不支持时返回 nil。
func AudioTracks(native uintptr) []AudioTrack {
	raw := streamTracks(native, &mfMediaTypeAudio)
	if raw == nil {
		return nil
	}
	out := make([]AudioTrack, len(raw))
	for i, t := range raw {
		out[i] = AudioTrack(t)
	}
	return out
}

// SubtitleTracks 枚举当前媒体里的内嵌字幕流（系统渲染，不在截图烧录范围内）。
func SubtitleTracks(native uintptr) []SubtitleTrack {
	raw := streamTracks(native, &mfMediaTypeSubtitle)
	if raw == nil {
		return nil
	}
	out := make([]SubtitleTrack, len(raw))
	for i, t := range raw {
		out[i] = SubtitleTrack(t)
	}
	return out
}

// streamTracks 按主要媒体类型枚举流；字段一致的 AudioTrack/SubtitleTrack 共用底层结构。
func streamTracks(native uintptr, majorWant *comutil.GUID) []AudioTrack {
	ex, ok := queryMediaEngineEx(native)
	if !ok {
		return nil
	}
	defer comutil.Call(ex, comRelease)

	var count uint32
	hr := comutil.Call(ex, exGetNumberOfStreams, uintptr(unsafe.Pointer(&count)))
	if comutil.Failed(hr) || count == 0 || count > 64 {
		return nil
	}
	var tracks []AudioTrack
	for i := uint32(0); i < count; i++ {
		major, ok := streamAttrGUID(ex, i, &mfMTMajorType)
		if !ok || major != *majorWant {
			continue
		}
		var sel int32
		hr := comutil.Call(ex, exGetStreamSelection, uintptr(i), uintptr(unsafe.Pointer(&sel)))
		tracks = append(tracks, AudioTrack{
			Index:    i,
			TrackID:  streamAttrUint32(ex, i, &mfMediaEngineTrackID),
			Language: streamAttrString(ex, i, &mfSDLanguage),
			Name:     streamAttrString(ex, i, &mfSDStreamName),
			Selected: !comutil.Failed(hr) && sel != 0,
		})
	}
	return tracks
}

// SelectAudioTrack 把指定音频流设为唯一选中流并应用（其余音频流取消选择）。
// 建议在暂停时调用：Media Engine 的 ApplyStreamSelections 对播放中切换不保证即时生效。
func SelectAudioTrack(native uintptr, index uint32) error {
	ex, ok := queryMediaEngineEx(native)
	if !ok {
		return errors.New("当前播放器不支持音轨选择")
	}
	defer comutil.Call(ex, comRelease)

	var count uint32
	hr := comutil.Call(ex, exGetNumberOfStreams, uintptr(unsafe.Pointer(&count)))
	if comutil.Failed(hr) || index >= count {
		return fmt.Errorf("音轨索引 %d 无效（共 %d 条流）", index, count)
	}
	major, ok := streamAttrGUID(ex, index, &mfMTMajorType)
	if !ok || major != mfMediaTypeAudio {
		return fmt.Errorf("流 %d 不是音频轨", index)
	}
	for i := uint32(0); i < count; i++ {
		m, ok := streamAttrGUID(ex, i, &mfMTMajorType)
		if !ok || m != mfMediaTypeAudio {
			continue
		}
		var sel int32
		if i == index {
			sel = 1
		}
		if hr := comutil.Call(ex, exSetStreamSelection, uintptr(i), uintptr(sel)); comutil.Failed(hr) {
			return fmt.Errorf("设置音轨 %d 失败：%#x", i, uint32(hr))
		}
	}
	if hr := comutil.Call(ex, exApplyStreamSelections); comutil.Failed(hr) {
		return fmt.Errorf("应用音轨选择失败：%#x", uint32(hr))
	}
	return nil
}

// SelectSubtitleTrack 开启/关闭某条内嵌字幕流（不影响音频流和其他字幕流）。
func SelectSubtitleTrack(native uintptr, index uint32, selected bool) error {
	ex, ok := queryMediaEngineEx(native)
	if !ok {
		return errors.New("当前播放器不支持内嵌字幕轨选择")
	}
	defer comutil.Call(ex, comRelease)

	var count uint32
	hr := comutil.Call(ex, exGetNumberOfStreams, uintptr(unsafe.Pointer(&count)))
	if comutil.Failed(hr) || index >= count {
		return fmt.Errorf("字幕轨索引 %d 无效（共 %d 条流）", index, count)
	}
	major, ok := streamAttrGUID(ex, index, &mfMTMajorType)
	if !ok || major != mfMediaTypeSubtitle {
		return fmt.Errorf("流 %d 不是内嵌字幕轨", index)
	}
	var sel uintptr
	if selected {
		sel = 1
	}
	if hr := comutil.Call(ex, exSetStreamSelection, uintptr(index), sel); comutil.Failed(hr) {
		return fmt.Errorf("设置内嵌字幕轨 %d 失败：%#x", index, uint32(hr))
	}
	if hr := comutil.Call(ex, exApplyStreamSelections); comutil.Failed(hr) {
		return fmt.Errorf("应用内嵌字幕轨选择失败：%#x", uint32(hr))
	}
	return nil
}
