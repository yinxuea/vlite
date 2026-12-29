package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestDownloadFileOK(t *testing.T) {
	content := bytes.Repeat([]byte("vlite-update-"), 4096)
	sum := sha256Hex(content)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/asset.zip" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "nested", "asset.zip")
	var calls int32
	var lastDone int64
	err := DownloadFile(context.Background(), srv.Client(), srv.URL+"/asset.zip", dest, "sha256:"+strings.ToUpper(sum), int64(len(content)), func(done, total int64) {
		atomic.AddInt32(&calls, 1)
		if total != int64(len(content)) {
			t.Errorf("total = %d, want %d", total, len(content))
		}
		lastDone = done
	})
	if err != nil {
		t.Fatalf("DownloadFile error: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("downloaded content mismatch")
	}
	if lastDone != int64(len(content)) {
		t.Errorf("last progress = %d, want %d", lastDone, len(content))
	}
	if calls == 0 {
		t.Error("progress callback was never called")
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Errorf("part file should be removed, err=%v", err)
	}
}

func TestDownloadFileVerifiesHashAndCleansUp(t *testing.T) {
	content := []byte("not the expected bytes")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "asset.zip")
	err := DownloadFile(context.Background(), srv.Client(), srv.URL, dest, sha256Hex([]byte("other")), int64(len(content)), nil)
	if err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("err = %v, want SHA-256 mismatch", err)
	}
	for _, p := range []string{dest, dest + ".part"} {
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			t.Errorf("%s should not exist after failed download", p)
		}
	}
}

func TestDownloadFileRejectsBadInput(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "asset.zip")
	good := sha256Hex([]byte("x"))
	if err := DownloadFile(context.Background(), nil, "https://example.invalid/a", dest, "", 0, nil); err == nil {
		t.Error("empty digest should be rejected")
	}
	if err := DownloadFile(context.Background(), nil, "http://example.invalid/a", dest, good, 0, nil); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Errorf("http URL should be rejected, err=%v", err)
	}
	if err := DownloadFile(context.Background(), nil, "https://example.invalid/a", dest, good, MaxDownloadBytes+1, nil); err == nil {
		t.Error("oversized expected size should be rejected")
	}
	if err := DownloadFile(context.Background(), nil, "file:///C:/a.zip", dest, good, 0, nil); err == nil {
		t.Error("non-https URL should be rejected")
	}
}

func TestDownloadFileSizeMismatch(t *testing.T) {
	content := []byte("12345")
	sum := sha256Hex(content)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "asset.zip")
	err := DownloadFile(context.Background(), srv.Client(), srv.URL, dest, sum, 4, nil)
	if err == nil {
		t.Fatal("size mismatch should fail")
	}
	if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
		t.Error("dest should not exist after size mismatch")
	}
}

func TestDownloadFileHTTPError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "asset.zip")
	err := DownloadFile(context.Background(), srv.Client(), srv.URL, dest, sha256Hex(nil), 0, nil)
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v, want HTTP 404", err)
	}
}
