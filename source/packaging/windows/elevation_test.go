package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestNmapInstallerCommandRequestsElevation(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "dir with spaces")
	installer := filepath.Join(workDir, "nmap-7.993-setup.exe")
	cmd := newNmapInstallerCommand(installer)
	if !strings.Contains(strings.ToLower(cmd.Args[0]), "powershell.exe") {
		t.Fatalf("unexpected executable: %q", cmd.Args[0])
	}
	if cmd.Dir != workDir {
		t.Fatalf("working directory = %q, want %q", cmd.Dir, workDir)
	}
	joined := strings.Join(cmd.Args, " ")
	for _, expected := range []string{
		"-Verb RunAs", "-Wait", "-PassThru", "-ArgumentList '/ZENMAP=NO'",
		"$env:TEMP", "$env:TMP", "$env:TMPDIR", "3010",
	} {
		if !strings.Contains(joined, expected) {
			t.Errorf("command does not contain %q: %s", expected, joined)
		}
	}
	for _, name := range []string{"TEMP", "TMP", "TMPDIR"} {
		if !containsEnv(cmd.Env, name+"="+workDir) {
			t.Errorf("missing environment %s=%q", name, workDir)
		}
	}
}

func TestPowershellLiteralEscapesQuotes(t *testing.T) {
	got := powershellLiteral(`C:\O'Brien\nmap.exe`)
	want := `'C:\O''Brien\nmap.exe'`
	if got != want {
		t.Fatalf("powershellLiteral = %q, want %q", got, want)
	}
}

func containsEnv(env []string, expected string) bool {
	for _, entry := range env {
		if entry == expected {
			return true
		}
	}
	return false
}
