package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/config"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	gobusterToolName          = "gobuster_scan"
	gobusterDefaultTimeout    = 600 * time.Second
	gobusterMaxTimeout        = time.Hour
	gobusterMaxCapturedOutput = 512 * 1024
)

var (
	gobusterDefaultAgents  = []string{"worker", "pentest"}
	gobusterPrefixPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	gobusterDomainPattern  = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	gobusterExtension      = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	gobusterCommandContext = exec.CommandContext
)

type gobusterScanInput struct {
	Mode           string `json:"mode"`
	URL            string `json:"url"`
	Domain         string `json:"domain"`
	Wordlist       string `json:"wordlist"`
	Extensions     string `json:"extensions"`
	Threads        int    `json:"threads"`
	InsecureTLS    bool   `json:"insecure_tls"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	OutputPrefix   string `json:"output_prefix"`
}

func gobusterToolSpec() (string, string, map[string]any) {
	return gobusterToolName,
		`Запусти Gobuster по целям, разрешённым областью задачи. Перебор создаёт много запросов и заметен в журналах; не используй вне scope. Аргументы передаются процессу напрямую, без shell.
mode=dir: директории и файлы, обязательны url (http/https) и wordlist. extensions="php,html,txt" добавляет -x. mode=vhost: виртуальные хосты, нужны url и wordlist. mode=dns: поддомены, нужны domain (например target.com) и wordlist.
wordlist может быть абсолютным путём (/usr/share/wordlists/dirb/common.txt, C:\wordlists\common.txt) или относительным к рабочему каталогу; файл проверяется перед запуском.
threads: 1–256, по умолчанию 20; 50 быстрее, но создаёт большую нагрузку. insecure_tls=true добавляет -k для dir/vhost и отключает проверку HTTPS-сертификата только внутри Gobuster.
Результат всегда сохраняется через -o в gobuster/<output_prefix>.txt рабочего каталога; пустой prefix создаёт уникальное имя. Возвращается JSON с выводом и путём к полному результату. timeout_seconds по умолчанию 600, максимум 3600.
Windows setup автоматически загружает официальный Gobuster в tools/gobuster; также поддерживаются PATH и ARTEX_GOBUSTER_PATH.`,
		objSchema(map[string]any{
			"mode":            map[string]any{"type": "string", "enum": []string{"", "dir", "dns", "vhost"}, "description": "Пусто=dir; dns=поддомены; vhost=виртуальные хосты"},
			"url":             strParam("Базовый http:// или https:// URL для dir/vhost, например http://target"),
			"domain":          strParam("Домен для mode=dns, например target.com"),
			"wordlist":        strParam("Существующий файл словаря: абсолютный путь или относительный к рабочему каталогу"),
			"extensions":      strParam("Только dir: расширения через запятую без точек, например php,html,txt"),
			"threads":         map[string]any{"type": "integer", "minimum": 1, "maximum": 256, "default": 20, "description": "Число потоков -t; типовое быстрое значение 50"},
			"insecure_tls":    map[string]any{"type": "boolean", "description": "Пропустить проверку TLS (-k), только dir/vhost"},
			"timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 3600, "default": 600},
			"output_prefix":   strParam("Имя файла результата без каталога и расширения; пусто=scan-<время>"),
		}, "wordlist")
}

func (s *Server) gobusterTools() []actool.CoreTool {
	name, desc, schema := gobusterToolSpec()
	return []actool.CoreTool{actool.Build(actool.Spec{
		Name: name, Description: desc, Schema: schema,
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			return runGobusterScan(ctx, input, tc, detectGobusterExecutable())
		},
	})}
}

func (s *Server) seedGobusterTool() {
	if s.m == nil || s.m.pg == nil {
		return
	}
	name, desc, schema := gobusterToolSpec()
	raw, err := json.Marshal(schema)
	if err != nil {
		log.Printf("[gobuster] seed schema: %v", err)
		return
	}
	agents, _ := json.Marshal(gobusterDefaultAgents)
	if err := s.m.pg.SeedTool(name, desc, raw, agents); err != nil {
		log.Printf("[gobuster] seed %s: %v", name, err)
	}
	if stored, ok, err := s.m.pg.GetSetting("intercept_enabled_tools"); ok && err == nil {
		var enabled []string
		if json.Unmarshal([]byte(stored), &enabled) == nil && !contains(enabled, gobusterToolName) {
			updated, _ := json.Marshal(append(enabled, gobusterToolName))
			if err := s.m.pg.SetSetting("intercept_enabled_tools", string(updated)); err != nil {
				log.Printf("[gobuster] enable interception: %v", err)
			} else if s.m.interceptor != nil {
				s.m.interceptor.Invalidate()
			}
		}
	}
}

func detectGobusterExecutable() string {
	if configured := strings.TrimSpace(os.Getenv("ARTEX_GOBUSTER_PATH")); configured != "" {
		if path, err := exec.LookPath(configured); err == nil {
			return path
		}
		return ""
	}
	if path, err := exec.LookPath("gobuster"); err == nil {
		return path
	}
	for _, name := range []string{"gobuster.exe", "gobuster"} {
		path := filepath.Join(config.BaseDir(), "tools", "gobuster", name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}
	return ""
}

func runGobusterScan(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext, executable string) (actool.Result, error) {
	var input gobusterScanInput
	if err := json.Unmarshal(raw, &input); err != nil {
		return actool.Errorf("gobuster_scan: некорректный JSON: " + err.Error()), nil
	}
	workDir := ""
	if tc != nil {
		workDir = strings.TrimSpace(tc.WorkingDir)
	}
	if workDir == "" {
		var err error
		workDir, err = os.Getwd()
		if err != nil {
			return actool.Errorf("gobuster_scan: не удалось определить рабочий каталог: " + err.Error()), nil
		}
	}
	workDir, err := filepath.Abs(workDir)
	if err != nil {
		return actool.Errorf("gobuster_scan: рабочий каталог: " + err.Error()), nil
	}
	wordlist, err := resolveGobusterWordlist(workDir, input.Wordlist)
	if err != nil {
		return actool.Errorf("gobuster_scan: " + err.Error()), nil
	}
	prefix := strings.TrimSpace(input.OutputPrefix)
	if prefix == "" {
		prefix = "scan-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	if !gobusterPrefixPattern.MatchString(prefix) {
		return actool.Errorf("gobuster_scan: output_prefix должен содержать только латинские буквы, цифры, точку, _ и - (максимум 64 символа)"), nil
	}
	outputDir := filepath.Join(workDir, "gobuster")
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return actool.Errorf("gobuster_scan: не удалось создать каталог результатов: " + err.Error()), nil
	}
	outputPath := filepath.Join(outputDir, prefix+".txt")
	args, err := buildGobusterArgs(input, wordlist, outputPath)
	if err != nil {
		return actool.Errorf("gobuster_scan: " + err.Error()), nil
	}
	if executable == "" {
		return actool.Errorf("gobuster_scan: Gobuster не найден. Запустите setup.exe для автоматической загрузки или задайте ARTEX_GOBUSTER_PATH."), nil
	}
	timeout := gobusterDefaultTimeout
	if input.TimeoutSeconds < 0 || input.TimeoutSeconds > int(gobusterMaxTimeout/time.Second) {
		return actool.Errorf("gobuster_scan: timeout_seconds должен быть от 1 до 3600"), nil
	}
	if input.TimeoutSeconds > 0 {
		timeout = time.Duration(input.TimeoutSeconds) * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := gobusterCommandContext(runCtx, executable, args...)
	cmd.Dir = workDir
	if tc != nil && len(tc.Env) > 0 {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = append(cmd.Env, tc.Env...)
	}
	output := &gobusterLimitedBuffer{limit: gobusterMaxCapturedOutput}
	cmd.Stdout = output
	cmd.Stderr = output
	runErr := cmd.Run()
	payload := map[string]any{
		"ok":          runErr == nil,
		"mode":        normalizeGobusterMode(input.Mode),
		"command":     "gobuster " + strings.Join(args, " "),
		"output":      output.String(),
		"output_file": filepath.ToSlash(filepath.Join("gobuster", prefix+".txt")),
		"work_dir":    workDir,
	}
	if runCtx.Err() == context.DeadlineExceeded {
		payload["error"] = "превышен лимит времени " + timeout.String()
	} else if runErr != nil {
		payload["error"] = runErr.Error()
	}
	encoded, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return actool.Result{}, marshalErr
	}
	if runErr != nil || runCtx.Err() != nil {
		return actool.Errorf(string(encoded)), nil
	}
	return actool.Text(string(encoded)), nil
}

func buildGobusterArgs(input gobusterScanInput, wordlist, outputPath string) ([]string, error) {
	mode := normalizeGobusterMode(input.Mode)
	if mode == "" {
		return nil, fmt.Errorf("mode должен быть dir, dns или vhost")
	}
	args := []string{mode}
	switch mode {
	case "dir", "vhost":
		rawURL := strings.TrimSpace(input.URL)
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, fmt.Errorf("url для %s должен быть абсолютным http:// или https:// URL", mode)
		}
		args = append(args, "-u", rawURL)
	case "dns":
		domain := strings.TrimSpace(input.Domain)
		if domain == "" || strings.HasPrefix(domain, "-") || !gobusterDomainPattern.MatchString(domain) {
			return nil, fmt.Errorf("domain для dns должен содержать только буквы, цифры, точки, _ и -")
		}
		args = append(args, "-d", domain)
	}
	args = append(args, "-w", wordlist)
	if mode == "dir" && strings.TrimSpace(input.Extensions) != "" {
		extensions := make([]string, 0)
		for _, extension := range strings.Split(input.Extensions, ",") {
			extension = strings.TrimPrefix(strings.TrimSpace(extension), ".")
			if !gobusterExtension.MatchString(extension) {
				return nil, fmt.Errorf("недопустимое расширение %q", extension)
			}
			extensions = append(extensions, extension)
		}
		args = append(args, "-x", strings.Join(extensions, ","))
	} else if mode != "dir" && strings.TrimSpace(input.Extensions) != "" {
		return nil, fmt.Errorf("extensions поддерживается только в mode=dir")
	}
	threads := input.Threads
	if threads == 0 {
		threads = 20
	}
	if threads < 1 || threads > 256 {
		return nil, fmt.Errorf("threads должен быть от 1 до 256")
	}
	args = append(args, "-t", strconv.Itoa(threads))
	if input.InsecureTLS {
		if mode == "dns" {
			return nil, fmt.Errorf("insecure_tls не применяется к mode=dns")
		}
		args = append(args, "-k")
	}
	args = append(args, "-o", outputPath)
	return args, nil
}

func normalizeGobusterMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "dir":
		return "dir"
	case "dns":
		return "dns"
	case "vhost":
		return "vhost"
	default:
		return ""
	}
}

func resolveGobusterWordlist(workDir, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("wordlist обязателен")
	}
	filePath := raw
	if !filepath.IsAbs(filePath) {
		filePath = filepath.Join(workDir, filePath)
	}
	absolute, err := filepath.Abs(filePath)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return "", fmt.Errorf("wordlist: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("wordlist должен быть обычным файлом")
	}
	return absolute, nil
}

type gobusterLimitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *gobusterLimitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			b.buf.Write(p[:remaining])
			b.truncated = true
		} else {
			b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *gobusterLimitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	text := b.buf.String()
	if b.truncated {
		text += "\n... [вывод процесса сокращён; полный результат находится в файле -o] ..."
	}
	return text
}
