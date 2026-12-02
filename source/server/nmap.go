package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	nmapToolName          = "nmap_scan"
	nmapDefaultTimeout    = 600 * time.Second
	nmapMaxTimeout        = time.Hour
	nmapMaxCapturedOutput = 512 * 1024
)

var (
	nmapDefaultAgents  = []string{"worker", "pentest"}
	nmapTargetPattern  = regexp.MustCompile(`^[A-Za-z0-9_.:/,%+-]+$`)
	nmapScriptPattern  = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	nmapPrefixPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	nmapCommandContext = exec.CommandContext
)

type nmapScanInput struct {
	Targets        []string `json:"targets"`
	TargetsFile    string   `json:"targets_file"`
	Ports          string   `json:"ports"`
	AllPorts       bool     `json:"all_ports"`
	TopPorts       int      `json:"top_ports"`
	ScanType       string   `json:"scan_type"`
	ServiceVersion bool     `json:"service_version"`
	OSDetection    bool     `json:"os_detection"`
	DefaultScripts bool     `json:"default_scripts"`
	Scripts        []string `json:"scripts"`
	Aggressive     bool     `json:"aggressive"`
	Timing         *int     `json:"timing"`
	TimeoutSeconds int      `json:"timeout_seconds"`
	OutputPrefix   string   `json:"output_prefix"`
}

func nmapToolSpec() (string, string, map[string]any) {
	return nmapToolName,
		`Запусти Nmap по целям, разрешённым областью задачи. Аргументы передаются процессу напрямую, без shell.
targets: IP, CIDR, домены или список целей; targets_file: файл внутри рабочего каталога (аналог -iL). Нужен хотя бы один источник целей.
ports: "80,443" или "1-1000"; all_ports: все 65535 (-p-); top_ports: N самых распространённых. Эти три варианта взаимоисключающие; без них Nmap использует свой стандартный набор портов.
scan_type: syn (-sS, нужны права администратора/root), connect (-sT) или udp (-sU). Пусто — стандартный выбор Nmap.
service_version (-sV), os_detection (-O), default_scripts (-sC), scripts: имена NSE вроде vuln и http-enum, aggressive (-A), timing: 0–5 (по умолчанию 4).
Результаты всегда сохраняются через -oA в рабочий каталог nmap/: .nmap, .xml и .gnmap. output_prefix — необязательное имя без пути. Возвращается JSON с выводом и путями к файлам.
timeout_seconds: по умолчанию 600, максимум 3600. Полный запуск: targets + all_ports + service_version + default_scripts + timing=4. UDP, -A и скрипты vuln могут быть медленными и заметными в сети.
Нужен установленный Nmap в PATH, стандартном каталоге Windows или путь в ARTEX_NMAP_PATH.`,
		objSchema(map[string]any{
			"targets": map[string]any{
				"type": "array", "items": map[string]any{"type": "string"},
				"description": "Цели: 192.168.1.1, 192.168.1.0/24, example.com, IPv6. Не используй вне разрешённой области.",
			},
			"targets_file":    strParam("Файл целей для -iL, относительно рабочего каталога или абсолютный путь внутри него"),
			"ports":           strParam("Порты: 80,443 или 1-1000. Не сочетай с all_ports/top_ports"),
			"all_ports":       map[string]any{"type": "boolean", "description": "Сканировать все 65535 портов (-p-)"},
			"top_ports":       map[string]any{"type": "integer", "minimum": 1, "maximum": 65535, "description": "Сканировать N популярных портов (--top-ports)"},
			"scan_type":       map[string]any{"type": "string", "enum": []string{"", "syn", "connect", "udp"}, "description": "syn=-sS, connect=-sT, udp=-sU; пусто=автоматически"},
			"service_version": map[string]any{"type": "boolean", "description": "Определять сервисы и версии (-sV)"},
			"os_detection":    map[string]any{"type": "boolean", "description": "Определять ОС (-O); обычно нужны права администратора/root"},
			"default_scripts": map[string]any{"type": "boolean", "description": "Стандартные скрипты NSE (-sC)"},
			"scripts": map[string]any{
				"type": "array", "items": map[string]any{"type": "string"},
				"description": "Скрипты или категории NSE, например vuln и http-enum; без путей и аргументов скриптов",
			},
			"aggressive":      map[string]any{"type": "boolean", "description": "Агрессивный режим -A: версии, ОС, стандартные скрипты и трассировка"},
			"timing":          map[string]any{"type": "integer", "minimum": 0, "maximum": 5, "default": 4, "description": "Шаблон скорости -T0…-T5; 2 аккуратнее, 4 быстрее"},
			"timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 3600, "default": 600, "description": "Ограничение времени сканирования"},
			"output_prefix":   strParam("Имя результатов -oA без каталога; пусто=автоматическое scan-<время>"),
		})
}

func (s *Server) nmapTools() []actool.CoreTool {
	name, desc, schema := nmapToolSpec()
	return []actool.CoreTool{actool.Build(actool.Spec{
		Name: name, Description: desc, Schema: schema,
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			return runNmapScan(ctx, input, tc, detectNmapExecutable())
		},
	})}
}

func (s *Server) seedNmapTool() {
	if s.m == nil || s.m.pg == nil {
		return
	}
	name, desc, schema := nmapToolSpec()
	raw, err := json.Marshal(schema)
	if err != nil {
		log.Printf("[nmap] seed schema: %v", err)
		return
	}
	agents, _ := json.Marshal(nmapDefaultAgents)
	if err := s.m.pg.SeedTool(name, desc, raw, agents); err != nil {
		log.Printf("[nmap] seed %s: %v", name, err)
	}
	if stored, ok, err := s.m.pg.GetSetting("intercept_enabled_tools"); ok && err == nil {
		var enabled []string
		if json.Unmarshal([]byte(stored), &enabled) == nil && !contains(enabled, nmapToolName) {
			updated, _ := json.Marshal(append(enabled, nmapToolName))
			if err := s.m.pg.SetSetting("intercept_enabled_tools", string(updated)); err != nil {
				log.Printf("[nmap] enable interception: %v", err)
			} else if s.m.interceptor != nil {
				s.m.interceptor.Invalidate()
			}
		}
	}
}

func detectNmapExecutable() string {
	if configured := strings.TrimSpace(os.Getenv("ARTEX_NMAP_PATH")); configured != "" {
		if path, err := exec.LookPath(configured); err == nil {
			return path
		}
		return ""
	}
	if path, err := exec.LookPath("nmap"); err == nil {
		return path
	}
	if runtime.GOOS == "windows" {
		for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
			if root == "" {
				continue
			}
			path := filepath.Join(root, "Nmap", "nmap.exe")
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return path
			}
		}
	}
	return ""
}

func runNmapScan(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext, executable string) (actool.Result, error) {
	var input nmapScanInput
	if err := json.Unmarshal(raw, &input); err != nil {
		return actool.Errorf("nmap_scan: некорректный JSON: " + err.Error()), nil
	}
	workDir := ""
	if tc != nil {
		workDir = strings.TrimSpace(tc.WorkingDir)
	}
	if workDir == "" {
		var err error
		workDir, err = os.Getwd()
		if err != nil {
			return actool.Errorf("nmap_scan: не удалось определить рабочий каталог: " + err.Error()), nil
		}
	}
	workDir, err := filepath.Abs(workDir)
	if err != nil {
		return actool.Errorf("nmap_scan: рабочий каталог: " + err.Error()), nil
	}
	targetsFile, err := resolveNmapTargetsFile(workDir, input.TargetsFile)
	if err != nil {
		return actool.Errorf("nmap_scan: " + err.Error()), nil
	}
	prefix := strings.TrimSpace(input.OutputPrefix)
	if prefix == "" {
		prefix = "scan-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	if !nmapPrefixPattern.MatchString(prefix) {
		return actool.Errorf("nmap_scan: output_prefix должен содержать только латинские буквы, цифры, точку, _ и - (максимум 64 символа)"), nil
	}
	outputDir := filepath.Join(workDir, "nmap")
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return actool.Errorf("nmap_scan: не удалось создать каталог результатов: " + err.Error()), nil
	}
	outputBase := filepath.Join(outputDir, prefix)
	args, err := buildNmapArgs(input, targetsFile, outputBase)
	if err != nil {
		return actool.Errorf("nmap_scan: " + err.Error()), nil
	}
	if executable == "" {
		return actool.Errorf("nmap_scan: Nmap не найден. Установите Nmap и добавьте его в PATH или задайте ARTEX_NMAP_PATH с полным путём к nmap.exe."), nil
	}
	timeout := nmapDefaultTimeout
	if input.TimeoutSeconds < 0 || input.TimeoutSeconds > int(nmapMaxTimeout/time.Second) {
		return actool.Errorf("nmap_scan: timeout_seconds должен быть от 1 до 3600"), nil
	}
	if input.TimeoutSeconds > 0 {
		timeout = time.Duration(input.TimeoutSeconds) * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := nmapCommandContext(runCtx, executable, args...)
	cmd.Dir = workDir
	if tc != nil && len(tc.Env) > 0 {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = append(cmd.Env, tc.Env...)
	}
	output := &nmapLimitedBuffer{limit: nmapMaxCapturedOutput}
	cmd.Stdout = output
	cmd.Stderr = output
	runErr := cmd.Run()
	files := map[string]string{
		"normal":   filepath.ToSlash(filepath.Join("nmap", prefix+".nmap")),
		"xml":      filepath.ToSlash(filepath.Join("nmap", prefix+".xml")),
		"grepable": filepath.ToSlash(filepath.Join("nmap", prefix+".gnmap")),
	}
	payload := map[string]any{
		"ok":       runErr == nil,
		"command":  "nmap " + strings.Join(args, " "),
		"output":   output.String(),
		"files":    files,
		"work_dir": workDir,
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

func buildNmapArgs(input nmapScanInput, targetsFile, outputBase string) ([]string, error) {
	if len(input.Targets) == 0 && targetsFile == "" {
		return nil, fmt.Errorf("укажите targets или targets_file")
	}
	for _, target := range input.Targets {
		target = strings.TrimSpace(target)
		if target == "" || strings.HasPrefix(target, "-") || !nmapTargetPattern.MatchString(target) {
			return nil, fmt.Errorf("недопустимая цель %q", target)
		}
	}
	selectedPorts := 0
	if strings.TrimSpace(input.Ports) != "" {
		selectedPorts++
	}
	if input.AllPorts {
		selectedPorts++
	}
	if input.TopPorts != 0 {
		selectedPorts++
	}
	if selectedPorts > 1 {
		return nil, fmt.Errorf("ports, all_ports и top_ports взаимоисключающие")
	}
	if input.TopPorts < 0 || input.TopPorts > 65535 {
		return nil, fmt.Errorf("top_ports должен быть от 1 до 65535")
	}
	args := make([]string, 0, 24)
	switch strings.ToLower(strings.TrimSpace(input.ScanType)) {
	case "":
	case "syn":
		args = append(args, "-sS")
	case "connect":
		args = append(args, "-sT")
	case "udp":
		args = append(args, "-sU")
	default:
		return nil, fmt.Errorf("scan_type должен быть syn, connect или udp")
	}
	if input.Aggressive {
		args = append(args, "-A")
	} else {
		if input.ServiceVersion {
			args = append(args, "-sV")
		}
		if input.OSDetection {
			args = append(args, "-O")
		}
		if input.DefaultScripts {
			args = append(args, "-sC")
		}
	}
	if len(input.Scripts) > 0 {
		scripts := make([]string, 0, len(input.Scripts))
		for _, script := range input.Scripts {
			script = strings.TrimSpace(script)
			if !nmapScriptPattern.MatchString(script) {
				return nil, fmt.Errorf("недопустимый NSE-скрипт %q", script)
			}
			scripts = append(scripts, script)
		}
		args = append(args, "--script", strings.Join(scripts, ","))
	}
	if input.AllPorts {
		args = append(args, "-p-")
	} else if input.TopPorts > 0 {
		args = append(args, "--top-ports", strconv.Itoa(input.TopPorts))
	} else if ports := strings.TrimSpace(input.Ports); ports != "" {
		if !validNmapPorts(ports) {
			return nil, fmt.Errorf("ports должен быть списком 80,443 или диапазоном 1-1000")
		}
		args = append(args, "-p", ports)
	}
	timing := 4
	if input.Timing != nil {
		timing = *input.Timing
	}
	if timing < 0 || timing > 5 {
		return nil, fmt.Errorf("timing должен быть от 0 до 5")
	}
	args = append(args, "-T"+strconv.Itoa(timing))
	if targetsFile != "" {
		args = append(args, "-iL", targetsFile)
	}
	args = append(args, "-oA", outputBase)
	for _, target := range input.Targets {
		args = append(args, strings.TrimSpace(target))
	}
	return args, nil
}

func validNmapPorts(raw string) bool {
	if raw == "-" {
		return true
	}
	for _, item := range strings.Split(raw, ",") {
		bounds := strings.Split(item, "-")
		if len(bounds) > 2 {
			return false
		}
		previous := 0
		for _, bound := range bounds {
			port, err := strconv.Atoi(bound)
			if err != nil || port < 1 || port > 65535 || (previous > 0 && port < previous) {
				return false
			}
			previous = port
		}
	}
	return raw != ""
}

func resolveNmapTargetsFile(workDir, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	path := raw
	if !filepath.IsAbs(path) {
		path = filepath.Join(workDir, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(workDir, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("targets_file должен находиться внутри рабочего каталога")
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("targets_file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("targets_file должен быть обычным файлом")
	}
	return abs, nil
}

type nmapLimitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *nmapLimitedBuffer) Write(p []byte) (int, error) {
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

func (b *nmapLimitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	text := b.buf.String()
	if b.truncated {
		text += "\n... [вывод процесса сокращён; полные результаты находятся в файлах -oA] ..."
	}
	return text
}
