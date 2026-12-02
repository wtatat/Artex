package main

import (
	"archive/zip"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func createGobusterTestArchive(t *testing.T, entries map[string]string) string {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "gobuster.zip")
	file, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for name, content := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return archive
}

func TestInstallGobusterArchive(t *testing.T) {
	root := t.TempDir()
	archive := createGobusterTestArchive(t, map[string]string{
		"gobuster.exe": "fixture-binary", "LICENSE": "Apache-2.0", "README.md": "fixture",
		"../escape.txt": "must not be extracted",
	})
	destination := filepath.Join(root, "tools", "gobuster")
	if err := installGobusterArchive(archive, destination); err != nil {
		t.Fatalf("installGobusterArchive: %v", err)
	}
	for name, expected := range map[string]string{"gobuster.exe": "fixture-binary", "LICENSE": "Apache-2.0", "README.md": "fixture"} {
		content, err := os.ReadFile(filepath.Join(destination, name))
		if err != nil || string(content) != expected {
			t.Errorf("%s = %q, %v", name, content, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("unexpected path was extracted: %v", err)
	}
}

func TestInstallGobusterArchiveRequiresExecutable(t *testing.T) {
	archive := createGobusterTestArchive(t, map[string]string{"LICENSE": "license", "README.md": "readme"})
	if err := installGobusterArchive(archive, filepath.Join(t.TempDir(), "gobuster")); err == nil {
		t.Fatal("archive without gobuster.exe should fail")
	}
}

func TestFindInstalledGobusterFromEnvironment(t *testing.T) {
	t.Setenv("ARTEX_GOBUSTER_PATH", os.Args[0])
	if got := findInstalledGobuster(); got == "" {
		t.Fatal("explicit ARTEX_GOBUSTER_PATH should be honored")
	}
}

func TestGobusterLiveDownload(t *testing.T) {
	if os.Getenv("ARTEX_GOBUSTER_LIVE") != "1" {
		t.Skip("set ARTEX_GOBUSTER_LIVE=1 to download the official release")
	}
	t.Chdir(t.TempDir())
	archive, cleanup, err := downloadVerifiedFile(http.DefaultClient, gobusterSetupURL, gobusterSetupSHA256, "gobuster_Windows_x86_64.zip")
	if err != nil {
		t.Fatalf("official download: %v", err)
	}
	defer cleanup()
	destination := filepath.Join(t.TempDir(), "gobuster")
	if err := installGobusterArchive(archive, destination); err != nil {
		t.Fatalf("official archive: %v", err)
	}
	output, err := exec.Command(filepath.Join(destination, "gobuster.exe"), "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("gobuster --version: %v: %s", err, output)
	}
	if !strings.Contains(string(output), gobusterSetupVersion) {
		t.Fatalf("unexpected version output: %s", output)
	}
}
