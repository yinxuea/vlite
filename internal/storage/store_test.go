package storage

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/yinxuea/vlite-go/internal/core"
)

func TestOpenEncryptsSettingsAndRoundTripsConfig(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := os.Stat(filepath.Join(dir, DBFileName)); err != nil {
		t.Fatalf("database file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, keyFileName)); err != nil {
		t.Fatalf("key file missing: %v", err)
	}
	cfg := core.DefaultConfig()
	cfg.Theme = core.ThemeLight
	cfg.ToolData["clipboard"] = []byte(`{"prefs":{"auto_capture":true}}`)
	if err := s.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	// 原始数据库里不应出现明文配置内容。
	raw, err := os.ReadFile(filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("auto_capture")) {
		t.Fatal("settings should be encrypted at rest")
	}
	back, err := s.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if back.Theme != core.ThemeLight || string(back.ToolData["clipboard"]) != `{"prefs":{"auto_capture":true}}` {
		t.Fatalf("round trip config = %+v", back)
	}
}

func TestOpenImportsLegacyJSONAndRemovesPlaintext(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	legacy := core.DefaultConfig()
	legacy.Theme = core.ThemeLight
	legacy.RecentFiles = []string{`C:\pic.png`}
	if err := legacy.SaveTo(cfgPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "geometry.json"), []byte(`{"vlite-shell":{"x":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatal("legacy config.json should be removed after import")
	}
	if _, err := os.Stat(filepath.Join(dir, "geometry.json")); !os.IsNotExist(err) {
		t.Fatal("legacy geometry.json should be removed after import")
	}
	back, err := s.LoadConfig()
	if err != nil || back.Theme != core.ThemeLight || len(back.RecentFiles) != 1 {
		t.Fatalf("imported config = %+v err=%v", back, err)
	}
	geo, err := s.GetSetting(GeometryKey)
	if err != nil || string(geo) != `{"vlite-shell":{"x":1}}` {
		t.Fatalf("imported geometry = %q err=%v", geo, err)
	}
}

func TestCryptoRejectsTamperingAndWrongKey(t *testing.T) {
	key := make([]byte, keySize)
	for i := range key {
		key[i] = byte(i + 1)
	}
	enc, err := encryptData(key, []byte("secret clipboard text"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(enc, []byte("secret")) {
		t.Fatal("ciphertext leaks plaintext")
	}
	plain, err := decryptData(key, enc)
	if err != nil || string(plain) != "secret clipboard text" {
		t.Fatalf("decrypt = %q err=%v", plain, err)
	}
	tampered := append([]byte(nil), enc...)
	tampered[len(tampered)-1] ^= 0xFF
	if _, err := decryptData(key, tampered); err == nil {
		t.Fatal("tampered ciphertext must fail authentication")
	}
	other := append([]byte(nil), key...)
	other[0] ^= 0xFF
	if _, err := decryptData(other, enc); err == nil {
		t.Fatal("wrong key must fail")
	}
}

func TestEnvKeyOverride(t *testing.T) {
	dir := t.TempDir()
	key := make([]byte, keySize)
	for i := range key {
		key[i] = byte(255 - i)
	}
	t.Setenv("VLITE_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(key))
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !bytes.Equal(s.key, key) {
		t.Fatal("env key not used")
	}
}
