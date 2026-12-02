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

func TestBuildGobusterArgsDir(t *testing.T) {
	input := gobusterScanInput{
		Mode: "dir", URL: "https://target", Extensions: ".php,html,txt", Threads: 50, InsecureTLS: true,
	}
	got, err := buildGobusterArgs(input, `C:\words\common.txt`, `C:\work\gobuster\scan.txt`)
	if err != nil {
		t.Fatalf("buildGobusterArgs: %v", err)
	}
	want := []string{
		"dir", "-u", "https://target", "-w", `C:\words\common.txt`, "-x", "php,html,txt",
		"-t", "50", "-k", "-o", `C:\work\gobuster\scan.txt`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args:\n got %#v\nwant %#v", got, want)
	}
}

func TestBuildGobusterArgsDNSAndVhost(t *testing.T) {
	dns, err := buildGobusterArgs(gobusterScanInput{Mode: "dns", Domain: "target.com"}, "/words.txt", "/out.txt")
	if err != nil {
		t.Fatalf("dns: %v", err)
	}
	wantDNS := []string{"dns", "-d", "target.com", "-w", "/words.txt", "-t", "20", "-o", "/out.txt"}
	if !reflect.DeepEqual(dns, wantDNS) {
		t.Fatalf("dns args = %#v, want %#v", dns, wantDNS)
	}
	vhost, err := buildGobusterArgs(gobusterScanInput{Mode: "vhost", URL: "http://target", Threads: 50}, "/words.txt", "/out.txt")
	if err != nil {
		t.Fatalf("vhost: %v", err)
	}
	if joined := strings.Join(vhost, " "); !strings.HasPrefix(joined, "vhost -u http://target -w /words.txt") || !strings.Contains(joined, "-t 50") {
		t.Fatalf("unexpected vhost args: %s", joined)
	}
}

func TestBuildGobusterArgsValidation(t *testing.T) {
	for name, input := range map[string]gobusterScanInput{
		"bad mode":       {Mode: "fuzz", URL: "http://target"},
		"bad URL":        {Mode: "dir", URL: "target"},
		"bad DNS domain": {Mode: "dns", Domain: "https://target.com"},
		"DNS extensions": {Mode: "dns", Domain: "target.com", Extensions: "php"},
		"DNS TLS":        {Mode: "dns", Domain: "target.com", InsecureTLS: true},
		"bad threads":    {Mode: "dir", URL: "http://target", Threads: 257},
		"bad extension":  {Mode: "dir", URL: "http://target", Extensions: "php;id"},
	} {
		if _, err := buildGobusterArgs(input, "/words.txt", "/out.txt"); err == nil {
			t.Errorf("%s should fail", name)
		}
	}
}

func TestGobusterToolExecution(t *testing.T) {
	original := gobusterCommandContext
	defer func() { gobusterCommandContext = original }()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "words.txt"), []byte("admin\nlogin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(dir, "args.json")
	gobusterCommandContext = func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		helperArgs := append([]string{"-test.run=TestGobusterHelperProcess", "--"}, args...)
		cmd := exec.CommandContext(ctx, os.Args[0], helperArgs...)
		cmd.Env = append(os.Environ(), "GO_WANT_GOBUSTER_HELPER=1", "GOBUSTER_HELPER_ARGS_FILE="+argsFile)
		return cmd
	}
	t.Setenv("ARTEX_GOBUSTER_PATH", os.Args[0])
	tool := (&Server{}).gobusterTools()[0]
	if tool.Name() != gobusterToolName {
		t.Fatalf("tool name = %q", tool.Name())
	}
	input, _ := json.Marshal(gobusterScanInput{
		Mode: "dir", URL: "http://target", Wordlist: "words.txt", Extensions: "php,txt",
		Threads: 50, TimeoutSeconds: 5, OutputPrefix: "fixture",
	})
	result, err := tool.Call(context.Background(), input, &actool.ToolContext{
		WorkingDir: dir, Env: []string{"GOBUSTER_HELPER_SESSION=ok"},
	})
	if err != nil {
		t.Fatalf("gobuster_scan call: %v", err)
	}
	if result.IsError {
		t.Fatalf("tool returned error: %s", result.Flatten())
	}
	if !strings.Contains(result.Flatten(), `"ok":true`) || !strings.Contains(result.Flatten(), "Gobuster fixture") {
		t.Fatalf("unexpected result: %s", result.Flatten())
	}
	output, err := os.ReadFile(filepath.Join(dir, "gobuster", "fixture.txt"))
	if err != nil || !strings.Contains(string(output), "/admin") {
		t.Fatalf("saved output = %q, %v", output, err)
	}
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, expected := range []string{"dir -u http://target", "-x php,txt", "-t 50", "-o", "words.txt"} {
		if !strings.Contains(joined, expected) {
			t.Errorf("args do not contain %q: %s", expected, joined)
		}
	}
}

func TestGobusterHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_GOBUSTER_HELPER") != "1" {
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
	if err := os.WriteFile(os.Getenv("GOBUSTER_HELPER_ARGS_FILE"), raw, 0o600); err != nil {
		os.Exit(2)
	}
	if os.Getenv("GOBUSTER_HELPER_SESSION") != "ok" {
		os.Exit(3)
	}
	for i, arg := range args {
		if arg == "-o" && i+1 < len(args) {
			_ = os.WriteFile(args[i+1], []byte("/admin (Status: 200)\n"), 0o600)
		}
	}
	_, _ = os.Stdout.WriteString("Gobuster fixture\n")
	os.Exit(0)
}
