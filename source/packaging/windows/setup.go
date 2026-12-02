// ARTEX Windows distribution bootstrap. No credentials are built into this file.
package main

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const label = "io.artex.share.id"

type setupState struct {
	Version   int    `json:"version"`
	ID        string `json:"id"`
	Container string `json:"container"`
	Volume    string `json:"volume"`
	Port      int    `json:"port"`
}

type databaseConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	DBName   string `json:"dbname"`
	SSLMode  string `json:"sslmode"`
}

type appConfig struct {
	Database databaseConfig `json:"database"`
	SkillDir string         `json:"skill_dir"`
}

func main() {
	port := flag.Int("port", 15432, "Local PostgreSQL port on first setup")
	flag.Parse()
	if err := run(*port); err != nil {
		fmt.Fprintln(os.Stderr, "[artex]", err)
		os.Exit(1)
	}
}

func run(port int) error {
	if port < 1 || port > 65535 {
		return errors.New("порт PostgreSQL должен быть от 1 до 65535")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.Chdir(filepath.Dir(exe)); err != nil {
		return err
	}
	if err := ensureNmap(); err != nil {
		return err
	}
	if err := ensureGobuster(); err != nil {
		return err
	}
	if os.Getenv("ARTEX_PG_DSN") != "" || os.Getenv("ARTEX_CONFIG") != "" {
		fmt.Println("[artex] Используется подключение к базе из переменных окружения.")
		return nil
	}
	_, configErr := os.Stat("config.json")
	_, stateErr := os.Stat(".artex-setup.json")
	if configErr == nil && os.IsNotExist(stateErr) {
		fmt.Println("[artex] Используется существующий config.json.")
		return nil
	}
	if configErr != nil && !os.IsNotExist(configErr) {
		return configErr
	}
	if stateErr != nil && !os.IsNotExist(stateErr) {
		return stateErr
	}
	if stateErr == nil && os.IsNotExist(configErr) {
		return errors.New("config.json отсутствует, но локальная база уже была настроена. Восстановите config.json из своей резервной копии")
	}
	var state setupState
	var cfg appConfig
	firstSetup := os.IsNotExist(stateErr)
	if !firstSetup {
		if err := readJSON(".artex-setup.json", &state); err != nil {
			return err
		}
		if state.Version != 1 || !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(state.ID) ||
			state.Container != "artex-share-pg-"+state.ID || state.Volume != "artex-share-pgdata-"+state.ID ||
			state.Port < 1 || state.Port > 65535 {
			return errors.New("неверный формат .artex-setup.json")
		}
		if err := readJSON("config.json", &cfg); err != nil {
			return err
		}
		if cfg.Database.Host != "127.0.0.1" || cfg.Database.Port != state.Port || cfg.Database.Password == "" ||
			cfg.Database.User != "artex" || cfg.Database.DBName != "artex" {
			return errors.New("config.json не соответствует локальной базе из .artex-setup.json")
		}
		if databaseReady(cfg.Database) {
			fmt.Printf("[artex] PostgreSQL уже готов: 127.0.0.1:%d.\n", state.Port)
			return nil
		}
	}
	cli, err := ensureDocker()
	if err != nil {
		return err
	}
	if firstSetup {
		listener, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			return fmt.Errorf("порт %d занят. До первого запуска выполните setup.exe -port 15433 или выберите другой свободный порт", port)
		}
		listener.Close()
		id, err := randomHex(6)
		if err != nil {
			return err
		}
		password, err := randomHex(32)
		if err != nil {
			return err
		}
		state = setupState{1, id, "artex-share-pg-" + id, "artex-share-pgdata-" + id, port}
		cfg = appConfig{databaseConfig{"127.0.0.1", port, "artex", password, "artex", "disable"}, "skills"}
		if err := saveJSON("config.json", cfg); err != nil {
			return err
		}
		if err := saveJSON(".artex-setup.json", state); err != nil {
			return err
		}
		fmt.Println("[artex] Создана отдельная конфигурация со случайным паролем базы.")
	}
	containerID, inspectErr := cli.run("inspect", "--type", "container", "--format", `{{index .Config.Labels "`+label+`"}}`, state.Container)
	if inspectErr == nil {
		if strings.TrimSpace(containerID) != state.ID {
			return errors.New("контейнер с этим именем принадлежит другой установке; запуск отменён")
		}
		if _, err := cli.run("start", state.Container); err != nil {
			return fmt.Errorf("не удалось запустить локальную базу: %w", err)
		}
	} else {
		volumeID, volumeErr := cli.run("volume", "inspect", "--format", `{{index .Labels "`+label+`"}}`, state.Volume)
		if volumeErr == nil && strings.TrimSpace(volumeID) != state.ID {
			return errors.New("том с этим именем принадлежит другой установке; запуск отменён")
		}
		if volumeErr != nil {
			if _, err := cli.run("volume", "create", "--label", label+"="+state.ID, state.Volume); err != nil {
				return fmt.Errorf("не удалось создать том базы: %w", err)
			}
		}
		fmt.Println("[artex] Подготовка PostgreSQL. При первом запуске Docker скачает образ postgres:16-alpine.")
		cmd := cli.command(context.Background(), "run", "--detach", "--name", state.Container,
			"--label", label+"="+state.ID, "--restart", "unless-stopped",
			"--publish", "127.0.0.1:"+strconv.Itoa(state.Port)+":5432",
			"--env", "POSTGRES_USER=artex", "--env", "POSTGRES_DB=artex", "--env", "POSTGRES_PASSWORD",
			"--mount", "type=volume,src="+state.Volume+",dst=/var/lib/postgresql/data",
			"postgres:16-alpine")
		cmd.Env = withEnv(os.Environ(), "POSTGRES_PASSWORD", cfg.Database.Password)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("создание PostgreSQL завершилось ошибкой: %w. Исправьте ошибку Docker и снова запустите start.bat", err)
		}
	}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := cli.run("exec", state.Container, "pg_isready", "-h", "127.0.0.1", "-U", "artex", "-d", "artex"); err == nil {
			connection, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(state.Port), time.Second)
			if err == nil {
				connection.Close()
				fmt.Printf("[artex] PostgreSQL готов: 127.0.0.1:%d.\n", state.Port)
				return nil
			}
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("PostgreSQL не запустился за 90 секунд. Проверьте контейнер %s в Docker Desktop", state.Container)
}

func databaseReady(cfg databaseConfig) bool {
	sslMode := cfg.SSLMode
	if sslMode == "" {
		sslMode = "disable"
	}
	dsn := url.URL{
		Scheme:   "postgresql",
		Host:     net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Path:     "/" + cfg.DBName,
		User:     url.UserPassword(cfg.User, cfg.Password),
		RawQuery: url.Values{"sslmode": {sslMode}}.Encode(),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn.String())
	if err != nil {
		return false
	}
	defer conn.Close(ctx)
	return conn.Ping(ctx) == nil
}

const (
	gobusterSetupVersion = "3.8.2"
	gobusterSetupURL     = "https://github.com/OJ/gobuster/releases/download/v3.8.2/gobuster_Windows_x86_64.zip"
	gobusterSetupSHA256  = "677abe8e56c5455804225ad2264dc6e9981e99673ef3ccd6a2fa2af8a2e92aba"
)

func ensureGobuster() error {
	if findInstalledGobuster() != "" {
		return nil
	}
	fmt.Printf("[artex] Gobuster не найден. Загрузка официального portable-выпуска %s.\n", gobusterSetupVersion)
	client := &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) >= 10 {
				return errors.New("небезопасное перенаправление при загрузке Gobuster")
			}
			return nil
		},
	}
	archive, cleanup, err := downloadVerifiedFile(client, gobusterSetupURL, gobusterSetupSHA256, "gobuster_Windows_x86_64.zip")
	if err != nil {
		return fmt.Errorf("загрузка Gobuster: %w", err)
	}
	defer cleanup()
	destination := filepath.Join("tools", "gobuster")
	if err := installGobusterArchive(archive, destination); err != nil {
		return fmt.Errorf("распаковка Gobuster: %w", err)
	}
	path := findInstalledGobuster()
	if path == "" {
		return errors.New("Gobuster не обнаружен после распаковки")
	}
	fmt.Printf("[artex] Gobuster готов: %s\n", path)
	return nil
}

func findInstalledGobuster() string {
	if configured := strings.TrimSpace(os.Getenv("ARTEX_GOBUSTER_PATH")); configured != "" {
		if path, err := exec.LookPath(configured); err == nil {
			return path
		}
		return ""
	}
	if path, err := exec.LookPath("gobuster"); err == nil {
		return path
	}
	path := filepath.Join("tools", "gobuster", "gobuster.exe")
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return path
	}
	return ""
}

func installGobusterArchive(archivePath, destination string) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".gobuster-stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	found := map[string]bool{}
	for _, entry := range reader.File {
		name := entry.Name
		if name != "gobuster.exe" && name != "LICENSE" && name != "README.md" {
			continue
		}
		if entry.FileInfo().IsDir() || entry.UncompressedSize64 > 32<<20 {
			return fmt.Errorf("недопустимый файл %s в архиве", name)
		}
		source, err := entry.Open()
		if err != nil {
			return err
		}
		target, err := os.OpenFile(filepath.Join(stage, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			source.Close()
			return err
		}
		written, copyErr := io.Copy(target, io.LimitReader(source, 32<<20+1))
		closeErr := target.Close()
		sourceErr := source.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if sourceErr != nil {
			return sourceErr
		}
		if written > 32<<20 {
			return fmt.Errorf("файл %s превышает допустимый размер", name)
		}
		found[name] = true
	}
	for _, name := range []string{"gobuster.exe", "LICENSE", "README.md"} {
		if !found[name] {
			return fmt.Errorf("в архиве отсутствует %s", name)
		}
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return err
	}
	for _, name := range []string{"gobuster.exe", "LICENSE", "README.md"} {
		target := filepath.Join(destination, name)
		_ = os.Remove(target)
		if err := os.Rename(filepath.Join(stage, name), target); err != nil {
			return err
		}
	}
	return nil
}

const (
	nmapSetupVersion     = "7.993"
	nmapSetupURL         = "https://nmap.org/dist/nmap-7.993-setup.exe"
	nmapSetupSHA256      = "22e5928d1738a1b94ffd3643014f52cb87d467dbec4cff9e5f721fe0b3782f1b"
	setupMaxDownloadSize = 128 << 20
)

func ensureNmap() error {
	if findInstalledNmap() != "" {
		return nil
	}
	fmt.Printf("[artex] Nmap не найден. Загрузка официального установщика Nmap %s с nmap.org.\n", nmapSetupVersion)
	client := &http.Client{
		Timeout: 10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			host := strings.ToLower(req.URL.Hostname())
			if req.URL.Scheme != "https" || (host != "nmap.org" && host != "www.nmap.org") || len(via) >= 5 {
				return errors.New("небезопасное перенаправление при загрузке Nmap")
			}
			return nil
		},
	}
	installer, cleanup, err := downloadNmapInstaller(client, nmapSetupURL, nmapSetupSHA256)
	if err != nil {
		return fmt.Errorf("загрузка Nmap: %w", err)
	}
	defer cleanup()
	fmt.Println("[artex] SHA-256 установщика Nmap проверен. Запуск установки: подтвердите UAC и завершите мастер. Оставьте Npcap включённым для SYN/UDP-сканирования и определения ОС.")
	cmd := newNmapInstallerCommand(installer)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("установщик Nmap завершился ошибкой: %w. Установите Nmap вручную с https://nmap.org/download.html и повторите запуск", err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if path := findInstalledNmap(); path != "" {
			fmt.Printf("[artex] Nmap готов: %s\n", path)
			return nil
		}
		time.Sleep(time.Second)
	}
	return errors.New("Nmap не обнаружен после установки. Завершите мастер Nmap/Npcap, оставьте каталог установки по умолчанию и снова запустите start.bat")
}

func newNmapInstallerCommand(installer string) *exec.Cmd {
	workDir := filepath.Dir(installer)
	quotedInstaller := powershellLiteral(installer)
	quotedWorkDir := powershellLiteral(workDir)
	script := "$ErrorActionPreference = 'Stop'\n" +
		"$env:TEMP = " + quotedWorkDir + "\n" +
		"$env:TMP = " + quotedWorkDir + "\n" +
		"$env:TMPDIR = " + quotedWorkDir + "\n" +
		"try {\n" +
		"  $p = Start-Process -FilePath " + quotedInstaller + " -ArgumentList '/ZENMAP=NO' -WorkingDirectory " + quotedWorkDir + " -Verb RunAs -Wait -PassThru\n" +
		"  if ($p.ExitCode -eq 3010) { exit 0 }\n" +
		"  exit $p.ExitCode\n" +
		"} catch {\n" +
		"  [Console]::Error.WriteLine($_.Exception.Message)\n" +
		"  exit 1\n" +
		"}"
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Dir = workDir
	cmd.Env = withEnv(withEnv(withEnv(os.Environ(), "TEMP", workDir), "TMP", workDir), "TMPDIR", workDir)
	return cmd
}

func powershellLiteral(raw string) string {
	return "'" + strings.ReplaceAll(raw, "'", "''") + "'"
}

func findInstalledNmap() string {
	if configured := strings.TrimSpace(os.Getenv("ARTEX_NMAP_PATH")); configured != "" {
		path, err := exec.LookPath(configured)
		if err == nil {
			return path
		}
		return ""
	}
	if path, err := exec.LookPath("nmap"); err == nil {
		return path
	}
	for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
		if root == "" {
			continue
		}
		path := filepath.Join(root, "Nmap", "nmap.exe")
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}
	return ""
}

func downloadNmapInstaller(client *http.Client, rawURL, expectedSHA256 string) (string, func(), error) {
	return downloadVerifiedFile(client, rawURL, expectedSHA256, "nmap-"+nmapSetupVersion+"-setup.exe")
}

func downloadVerifiedFile(client *http.Client, rawURL, expectedSHA256, fileName string) (path string, cleanup func(), err error) {
	if fileName == "" || filepath.Base(fileName) != fileName {
		return "", nil, errors.New("недопустимое имя загружаемого файла")
	}
	cacheRoot, err := filepath.Abs("tools")
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return "", nil, fmt.Errorf("создание каталога загрузок ARTEX: %w", err)
	}
	dir, err := os.MkdirTemp(cacheRoot, ".download-")
	if err != nil {
		return "", nil, fmt.Errorf("создание временного каталога в папке ARTEX: %w", err)
	}
	remove := func() { _ = os.RemoveAll(dir) }
	cleanup = remove
	defer func() {
		if err != nil {
			remove()
			path, cleanup = "", nil
		}
	}()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	path = filepath.Join(dir, fileName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", nil, err
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(resp.Body, setupMaxDownloadSize+1))
	closeErr := file.Close()
	if copyErr != nil {
		return "", nil, copyErr
	}
	if closeErr != nil {
		return "", nil, closeErr
	}
	if written > setupMaxDownloadSize {
		return "", nil, errors.New("загружаемый файл превышает допустимый размер")
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if !strings.EqualFold(actual, strings.TrimSpace(expectedSHA256)) {
		return "", nil, fmt.Errorf("SHA-256 не совпал: получено %s, ожидалось %s", actual, expectedSHA256)
	}
	return path, cleanup, nil
}

const desktopLinuxPipe = "npipe:////./pipe/dockerDesktopLinuxEngine"

type dockerCLI struct{ executable, host string }

func findDockerExecutable() string {
	if runtime.GOOS != "windows" {
		path, _ := exec.LookPath("docker")
		return path
	}
	if path, err := exec.LookPath("docker.exe"); err == nil {
		return path
	}
	for _, candidate := range []struct{ env, directory string }{
		{"LOCALAPPDATA", `Programs\DockerDesktop`},
		{"ProgramFiles", `Docker\Docker`},
	} {
		if root := os.Getenv(candidate.env); root != "" {
			path := filepath.Join(root, candidate.directory, "resources", "bin", "docker.exe")
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

func ensureDocker() (dockerCLI, error) {
	cli := dockerCLI{executable: findDockerExecutable()}
	if cli.executable == "" {
		return dockerCLI{}, errors.New("установите Docker Desktop для Windows, включите Linux containers и снова запустите start.bat")
	}
	candidates := []dockerCLI{cli}
	if runtime.GOOS == "windows" {
		// Use the local Linux engine for the database when Docker Desktop is ready.
		candidates = append([]dockerCLI{{executable: cli.executable, host: desktopLinuxPipe}}, candidates...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var lastErr error
	for started := false; ctx.Err() == nil; started = true {
		for _, candidate := range candidates {
			probe, stop := context.WithTimeout(ctx, 3*time.Second)
			kind, err := candidate.output(probe, "version", "--format", "{{.Server.Os}}")
			stop()
			if err == nil {
				if strings.TrimSpace(kind) == "linux" {
					return candidate, nil
				}
				return dockerCLI{}, errors.New("для PostgreSQL нужен Docker Desktop в режиме Linux containers")
			}
			if ctx.Err() == nil {
				lastErr = err
			}
		}
		if !started {
			fmt.Println("[artex] Запускаю Docker Desktop. Ожидаю готовности Linux-контейнеров (до 90 секунд).")
			cmd := cli.command(ctx, "desktop", "start")
			if err := cmd.Start(); err == nil {
				go cmd.Wait()
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	return dockerCLI{}, fmt.Errorf("Docker Desktop не ответил за 90 секунд: %w", lastErr)
}

func (cli dockerCLI) command(ctx context.Context, args ...string) *exec.Cmd {
	if cli.host != "" {
		args = append([]string{"--host", cli.host}, args...)
	}
	return exec.CommandContext(ctx, cli.executable, args...)
}

func (cli dockerCLI) run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return cli.output(ctx, args...)
}

func (cli dockerCLI) output(ctx context.Context, args ...string) (string, error) {
	out, err := cli.command(ctx, args...).CombinedOutput()
	if err != nil {
		if detail := strings.TrimSpace(string(out)); detail != "" {
			return "", fmt.Errorf("docker %s: %w: %s", args[0], err, detail)
		}
		if ctx.Err() != nil {
			return "", fmt.Errorf("docker %s: %w", args[0], ctx.Err())
		}
		return "", fmt.Errorf("docker %s: %w", args[0], err)
	}
	return string(out), nil
}

func randomHex(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func saveJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", append(data, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, value) != nil {
		return fmt.Errorf("файл %s содержит некорректный JSON", path)
	}
	return nil
}

func withEnv(env []string, name, value string) []string {
	result := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(strings.ToUpper(entry), strings.ToUpper(name)+"=") {
			result = append(result, entry)
		}
	}
	return append(result, name+"="+value)
}
