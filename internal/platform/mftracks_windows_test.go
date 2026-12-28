//go:build windows

package platform

import (
	"testing"
	"unsafe"
)

// PROPVARIANT 布局与 Media Engine 方法序号必须与 Windows SDK 对齐，
// 否则在真机上会读到错误类型的联合字段或调到错误的 vtable 槽位。
func TestMFTracksComAbi(t *testing.T) {
	if got := unsafe.Sizeof(propVariant{}); got != 24 {
		t.Fatalf("PROPVARIANT size = %d, want 24", got)
	}
	if got := unsafe.Offsetof(propVariant{}.ptr); got != 8 {
		t.Fatalf("PROPVARIANT union offset = %d, want 8", got)
	}
	// VT_UI4 的值内联在偏移 8 处，而非指针解引用；真机读 TrackID 依赖此布局。
	var pv propVariant
	pv.vt = vtUI4
	*(*uint32)(unsafe.Pointer(&pv.ptr)) = 0x12345678
	if got := pv.uint32Val(); got != 0x12345678 {
		t.Errorf("内联 VT_UI4 = %#x, want 0x12345678", got)
	}
	if exGetNumberOfStreams != 54 || exGetStreamAttribute != 55 ||
		exGetStreamSelection != 56 || exSetStreamSelection != 57 || exApplyStreamSelections != 58 {
		t.Error("IMFMediaEngineEx vtable 序号与 SDK 不一致")
	}
	if mfMediaTypeAudio.D1 != 0x73647561 || mfMediaTypeSubtitle.D1 != 0xa6d13581 || mfMTMajorType.D1 != 0x48eba18e {
		t.Error("MF GUID 常量错误")
	}
	if err := SelectSubtitleTrack(0, 0, true); err == nil {
		t.Error("SelectSubtitleTrack(0,0) 应返回错误")
	}
	if got := AudioTracks(0); got != nil {
		t.Errorf("AudioTracks(0) = %v, want nil", got)
	}
	if err := SelectAudioTrack(0, 0); err == nil {
		t.Error("SelectAudioTrack(0,0) 应返回错误")
	}
}
