package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownloadNmapInstaller(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TEMP", filepath.Join(t.TempDir(), "missing-temp"))
	t.Setenv("TMP", filepath.Join(t.TempDir(), "missing-tmp"))
	body := []byte("signed-installer-fixture")
	digest := sha256.Sum256(body)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	path, cleanup, err := downloadNmapInstaller(srv.Client(), srv.URL, hex.EncodeToString(digest[:]))
	if err != nil {
		t.Fatalf("downloadNmapInstaller: %v", err)
	}
	if cleanup == nil {
		t.Fatal("expected cleanup function")
	}
	if !strings.Contains(filepath.ToSlash(path), "/tools/.download-") {
		t.Fatalf("download used system temp instead of ARTEX tools: %q", path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != string(body) {
		t.Fatalf("downloaded body = %q", got)
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cleanup did not remove installer: %v", err)
	}
}

func TestDownloadNmapInstallerRejectsBadHash(t *testing.T) {
	t.Chdir(t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("tampered"))
	}))
	defer srv.Close()
	path, cleanup, err := downloadNmapInstaller(srv.Client(), srv.URL, strings.Repeat("0", 64))
	if err == nil {
		t.Fatal("expected hash mismatch")
	}
	if path != "" || cleanup != nil {
		t.Fatalf("failed download should be cleaned up: path=%q", path)
	}
}

func TestFindInstalledNmapFromEnvironment(t *testing.T) {
	t.Setenv("ARTEX_NMAP_PATH", os.Args[0])
	if got := findInstalledNmap(); got == "" {
		t.Fatal("explicit ARTEX_NMAP_PATH should be honored")
	}
}
