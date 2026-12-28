//go:build !windows

package storage

// 非 Windows 平台仅用于编译/测试：密钥原样保存，生产目标是 Windows。
func protectKey(key []byte) ([]byte, error)    { return append([]byte(nil), key...), nil }
func unprotectKey(blob []byte) ([]byte, error) { return append([]byte(nil), blob...), nil }
