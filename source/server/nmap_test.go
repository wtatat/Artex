package server

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func TestBuildNmapArgs(t *testing.T) {
	timing := 2
	input := nmapScanInput{
		Targets:        []string{"192.168.1.1", "example.com"},
		Ports:          "80,443",
		ScanType:       "syn",
		ServiceVersion: true,
		OSDetection:    true,
		DefaultScripts: true,
		Scripts:        []string{"vuln", "http-enum"},
		Timing:         &timing,
	}
	got, err := buildNmapArgs(input, `C:\work\targets.txt`, `C:\work\nmap\scan`)
	if err != nil {
		t.Fatalf("buildNmapArgs: %v", err)
	}
	want := []string{
		"-sS", "-sV", "-O", "-sC", "--script", "vuln,http-enum", "-p", "80,443", "-T2",
		"-iL", `C:\work\targets.txt`, "-oA", `C:\work\nmap\scan`, "192.168.1.1", "example.com",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args:\n got %#v\nwant %#v", got, want)
	}
}

func TestBuildNmapArgsAggressiveAllPorts(t *testing.T) {
	input := nmapScanInput{
		Targets:        []string{"192.168.1.0/24"},
		AllPorts:       true,
		Aggressive:     true,
		ServiceVersion: true,
		OSDetection:    true,
		DefaultScripts: true,
	}
	got, err := buildNmapArgs(input, "", "/tmp/scan")
	if err != nil {
		t.Fatalf("buildNmapArgs: %v", err)
	}
	want := []string{"-A", "-p-", "-T4", "-oA", "/tmp/scan", "192.168.1.0/24"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args = %#v, want %#v", got, want)
	}
}

func TestBuildNmapArgsValidation(t *testing.T) {
	base := nmapScanInput{Targets: []string{"127.0.0.1"}}
	for name, mutate := range map[string]func(*nmapScanInput){
		"missing target":   func(in *nmapScanInput) { in.Targets = nil },
		"option as target": func(in *nmapScanInput) { in.Targets = []string{"-Pn"} },
		"bad ports":        func(in *nmapScanInput) { in.Ports = "80,http" },
		"conflicting ports": func(in *nmapScanInput) {
			in.Ports = "80"
			in.AllPorts = true
		},
		"bad scan type": func(in *nmapScanInput) { in.ScanType = "ack" },
		"bad timing": func(in *nmapScanInput) {
			value := 6
			in.Timing = &value
		},
		"bad script":    func(in *nmapScanInput) { in.Scripts = []string{"http-enum;id"} },
		"bad top ports": func(in *nmapScanInput) { in.TopPorts = 65536 },
	} {
		input := base
		mutate(&input)
		if _, err := buildNmapArgs(input, "", "/tmp/scan"); err == nil {
			t.Errorf("%s should fail", name)
		}
	}
}

func TestValidNmapPorts(t *testing.T) {
	for _, valid := range []string{"-", "80", "80,443", "1-1000", "20-25,80"} {
		if !validNmapPorts(valid) {
			t.Errorf("%q should be valid", valid)
		}
	}
	for _, invalid := range []string{"", "0", "65536", "100-20", "80,", "80-", "1-2-3", "http"} {
		if validNmapPorts(invalid) {
			t.Errorf("%q should be invalid", invalid)
		}
	}
}

func TestNmapToolExecution(t *testing.T) {
	original := nmapCommandContext
	defer func() { nmapCommandContext = original }()
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.json")
	nmapCommandContext = func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		helperArgs := append([]string{"-test.run=TestNmapHelperProcess", "--"}, args...)
		cmd := exec.CommandContext(ctx, os.Args[0], helperArgs...)
		cmd.Env = append(os.Environ(), "GO_WANT_NMAP_HELPER=1", "NMAP_HELPER_ARGS_FILE="+argsFile)
		return cmd
	}
	timing := 4
	input, _ := json.Marshal(nmapScanInput{
		Targets:        []string{"127.0.0.1"},
		Ports:          "80,443",
		ServiceVersion: true,
		DefaultScripts: true,
		Timing:         &timing,
		TimeoutSeconds: 5,
		OutputPrefix:   "fixture",
	})
	t.Setenv("ARTEX_NMAP_PATH", os.Args[0])
	tool := (&Server{}).nmapTools()[0]
	if tool.Name() != nmapToolName {
		t.Fatalf("tool name = %q", tool.Name())
	}
	result, err := tool.Call(context.Background(), input, &actool.ToolContext{
		WorkingDir: dir,
		Env:        []string{"NMAP_HELPER_SESSION=ok"},
	})
	if err != nil {
		t.Fatalf("nmap_scan call: %v", err)
	}
	if result.IsError {
		t.Fatalf("tool returned error: %s", result.Flatten())
	}
	if !strings.Contains(result.Flatten(), `"ok":true`) || !strings.Contains(result.Flatten(), "Starting Nmap fixture") {
		t.Fatalf("unexpected result: %s", result.Flatten())
	}
	for _, extension := range []string{".nmap", ".xml", ".gnmap"} {
		if _, err := os.Stat(filepath.Join(dir, "nmap", "fixture"+extension)); err != nil {
			t.Errorf("missing %s result: %v", extension, err)
		}
	}
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read helper args: %v", err)
	}
	var args []string
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		t.Fatalf("decode helper args: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, expected := range []string{"-sV", "-sC", "-p 80,443", "-T4", "-oA", "127.0.0.1"} {
		if !strings.Contains(joined, expected) {
			t.Errorf("args do not contain %q: %s", expected, joined)
		}
	}
}

func TestNmapHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_NMAP_HELPER") != "1" {
		return
	}
	separator := 0
	for i, arg := range os.Args {
		if arg == "--" {
			separator = i
			break
		}
	}
	args := os.Args[separator+1:]
	raw, _ := json.Marshal(args)
	if err := os.WriteFile(os.Getenv("NMAP_HELPER_ARGS_FILE"), raw, 0o600); err != nil {
		os.Exit(2)
	}
	if os.Getenv("NMAP_HELPER_SESSION") != "ok" {
		os.Exit(3)
	}
	for i, arg := range args {
		if arg == "-oA" && i+1 < len(args) {
			for _, extension := range []string{".nmap", ".xml", ".gnmap"} {
				_ = os.WriteFile(args[i+1]+extension, []byte("fixture"+extension), 0o600)
			}
		}
	}
	_, _ = os.Stdout.WriteString("Starting Nmap fixture\n")
	os.Exit(0)
}
