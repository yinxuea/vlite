package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	keyFileName = "key.bin"
	keySize     = 32
	encMagic    = "VLENC1\x00"
)

// IsEncrypted 判断数据是否为本包加密格式（用于兼容旧明文图片缓存）。
func IsEncrypted(data []byte) bool {
	return len(data) >= len(encMagic) && string(data[:len(encMagic)]) == encMagic
}

// encryptData 用 AES-256-GCM 加密任意字节：magic || nonce || ciphertext+tag。
func encryptData(key, plain []byte) ([]byte, error) {
	if len(key) != keySize {
		return nil, errors.New("storage: invalid key size")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(encMagic)+len(nonce)+len(plain)+gcm.Overhead())
	out = append(out, encMagic...)
	out = append(out, nonce...)
	out = gcm.Seal(out, nonce, plain, nil)
	return out, nil
}

func decryptData(key, data []byte) ([]byte, error) {
	if len(key) != keySize {
		return nil, errors.New("storage: invalid key size")
	}
	if len(data) < len(encMagic) || string(data[:len(encMagic)]) != encMagic {
		return nil, errors.New("storage: encrypted payload has bad header")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	rest := data[len(encMagic):]
	if len(rest) < gcm.NonceSize() {
		return nil, errors.New("storage: encrypted payload too short")
	}
	nonce, ciphertext := rest[:gcm.NonceSize()], rest[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ciphertext, nil)
}

// loadOrCreateKey 读取或创建数据加密主密钥。
// 默认由 Windows DPAPI（当前用户）保护后写入 dataDir/key.bin；
// VLITE_ENCRYPTION_KEY（base64 32 字节）可显式注入，便于测试与迁移。
func loadOrCreateKey(dataDir string) ([]byte, error) {
	if env := os.Getenv("VLITE_ENCRYPTION_KEY"); env != "" {
		key, err := base64.StdEncoding.DecodeString(env)
		if err != nil || len(key) != keySize {
			return nil, fmt.Errorf("VLITE_ENCRYPTION_KEY 必须是 base64 编码的 32 字节密钥")
		}
		return key, nil
	}
	path := filepath.Join(dataDir, keyFileName)
	if data, err := os.ReadFile(path); err == nil {
		key, err := unprotectKey(data)
		if err != nil {
			return nil, fmt.Errorf("解密数据密钥失败（请确认以同一 Windows 用户运行）: %w", err)
		}
		if len(key) != keySize {
			return nil, errors.New("storage: key file has invalid size")
		}
		return key, nil
	}
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	blob, err := protectKey(key)
	if err != nil {
		return nil, fmt.Errorf("保护数据密钥失败: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}
