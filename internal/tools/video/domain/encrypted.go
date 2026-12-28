package domain

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
)

// ErrEncryptedMedia 表示媒体使用了 CENC/DRM 加密，系统媒体框架缺少密钥无法解码。
var ErrEncryptedMedia = errors.New("media is encrypted (CENC/DRM protected)")

// maxMoovBytes 限制读取 moov 盒的大小，避免异常文件把整个大文件读进内存。
const maxMoovBytes = 64 << 20

// IsEncryptedMedia 判断 MP4/MOV 容器是否带加密轨道标记。
// 只解析顶层盒并检查 moov 里的 stsd 采样入口（encv/enca）与 CENC 的 tenc 盒，
// 不扫描 mdat 媒体数据，避免把偶然字节误判为加密。
func IsEncryptedMedia(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false
	}
	size := st.Size()

	var off int64
	for i := 0; i < 4096 && off+8 <= size; i++ {
		var hdr [8]byte
		if _, err := f.ReadAt(hdr[:], off); err != nil {
			return false
		}
		boxSize := int64(binary.BigEndian.Uint32(hdr[:4]))
		typ := string(hdr[4:8])
		headerLen := int64(8)
		if boxSize == 1 {
			var ext [8]byte
			if _, err := f.ReadAt(ext[:], off+8); err != nil {
				return false
			}
			boxSize = int64(binary.BigEndian.Uint64(ext[:]))
			headerLen = 16
		} else if boxSize == 0 {
			boxSize = size - off
		}
		if boxSize < headerLen || boxSize > size-off {
			return false
		}
		if typ == "moov" {
			bodyLen := boxSize - headerLen
			if bodyLen <= 0 || bodyLen > maxMoovBytes {
				return false
			}
			data := make([]byte, bodyLen)
			if _, err := f.ReadAt(data, off+headerLen); err != nil {
				return false
			}
			return moovLooksEncrypted(data)
		}
		off += boxSize
	}
	return false
}

func moovLooksEncrypted(moov []byte) bool {
	// encv / enca 是 ISO BMFF 加密视频/音频采样入口；tenc 是 CENC 轨道加密参数盒。
	if bytes.Contains(moov, []byte("encv")) || bytes.Contains(moov, []byte("enca")) {
		return true
	}
	return bytes.Contains(moov, []byte("tenc"))
}
