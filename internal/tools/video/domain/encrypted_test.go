package domain

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mp4Box(typ string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(len(out)))
	copy(out[4:8], typ)
	copy(out[8:], payload)
	return out
}

func writeTempMP4(t *testing.T, parts ...[]byte) string {
	t.Helper()
	var data []byte
	for _, p := range parts {
		data = append(data, p...)
	}
	path := filepath.Join(t.TempDir(), "sample.mp4")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestIsEncryptedMediaDetectsCENC(t *testing.T) {
	// moov(stsd -> encv + tenc) 应判定为加密。
	moov := mp4Box("moov", append([]byte("stsd\x00\x00\x00\x01encv"), []byte("tenc")...))
	path := writeTempMP4(t, mp4Box("ftyp", []byte("isom\x00\x00\x02\x00")), moov)
	if !IsEncryptedMedia(path) {
		t.Fatal("encv/tenc moov 应识别为加密媒体")
	}
}

func TestIsEncryptedMediaIgnoresPlainAndMdat(t *testing.T) {
	// 普通 moov + 含偶然 "encv"/"tenc" 字节的 mdat 不应误判。
	moov := mp4Box("moov", []byte("mvhd\x00\x00\x00\x00avc1mp4a"))
	mdat := mp4Box("mdat", []byte("encvtenc"))
	path := writeTempMP4(t, mp4Box("ftyp", []byte("isom\x00\x00\x02\x00")), moov, mdat)
	if IsEncryptedMedia(path) {
		t.Fatal("明文文件不应被判定为加密")
	}
}

func TestIsEncryptedMediaMissingOrBroken(t *testing.T) {
	if IsEncryptedMedia(filepath.Join(t.TempDir(), "missing.mp4")) {
		t.Fatal("不存在的文件应返回 false")
	}
	path := writeTempMP4(t, []byte("not an mp4"))
	if IsEncryptedMedia(path) {
		t.Fatal("损坏文件应返回 false")
	}
}

func TestExplainOpenErrorEncrypted(t *testing.T) {
	for _, err := range []error{ErrEncryptedMedia, errors.New("video: cannot open file: 0xc00d3700")} {
		title, detail := ExplainOpenError(`C:\media\encrypted.mp4`, err)
		if !strings.Contains(title, "加密") {
			t.Fatalf("err=%v title=%q，应提示加密保护", err, title)
		}
		if !strings.Contains(detail, "DRM") && !strings.Contains(detail, "CENC") {
			t.Fatalf("err=%v detail=%q，应解释 DRM/CENC 原因", err, detail)
		}
	}
}
