package server

// Распознавание капчи по изображению.
//
// Зачем отдельный инструмент, а не «агент сам посмотрит скриншот»: рабочий
// профиль задачи часто текстовый (DeepSeek и подобные модели), поэтому картинка
// из MCP/Playwright до модели вообще не доходит. captcha_solve прогоняет
// изображение через профиль с поддержкой изображений и возвращает строку —
// агент подставляет её в форму сам и проверяет результат.
//
// Инструмент ничего не вводит и не нажимает: он только читает картинку. Это
// оставляет решение за агентом (и человеком), а не превращает модель в
// «обходчик» защиты без контроля оператора.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg" // регистрирует JPEG-декодер для image.Decode (кроп)
	"image/png"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	// settingCaptchaSolver включает инструмент captcha_solve. Отсутствие настройки
	// = включено: фича бесполезна, пока не выбран мультимодальный профиль, а его
	// выбор и есть настоящий предохранитель.
	settingCaptchaSolver = "captcha_solver_enabled"
	// settingCaptchaProfile закрепляет профиль LLM для распознавания изображений.
	// 0/пусто = глобально активный профиль.
	settingCaptchaProfile = "captcha_vision_profile_id"

	// captchaToolName is the tool key (DB tools table + agent binding).
	captchaToolName = "captcha_solve"

	// captchaMaxImageBytes caps one image payload (before base64) so a stray
	// screenshot of a 4K desktop cannot blow up the request (or the log line).
	captchaMaxImageBytes = 8 << 20
	// captchaMaxBase64Bytes caps the base64 form specifically: a model that echoes
	// a couple of megabytes of base64 into a tool call is a bug, not a workflow.
	captchaMaxBase64Bytes = 4 << 20
	// captchaCallTimeout bounds one recognition round-trip.
	captchaCallTimeout = 90 * time.Second
	// captchaMaxTokens is the reply budget. Generous enough for a reasoning model
	// that spends tokens before the visible answer; the answer itself is tiny.
	captchaMaxTokens = 1024
)

// captchaDefaultAgents — агенты, которым инструмент привязывается при первом
// заполнении таблицы tools. Планировщику он не нужен: тот не работает с целями.
var captchaDefaultAgents = []string{"worker", "mainagent", "auto", "pentest"}

// captchaSystemPrompt is the OCR contract. It is deliberately narrow: the model
// must not explain, reformat or "correct" the code, and must report failure with
// two reserved tokens the host can translate into actionable advice.
const captchaSystemPrompt = `Ты — OCR-модуль для капч. Твоя единственная задача — точно переписать символы с изображения.
Правила:
- Верни одну строку: только сам текст с картинки, символы в исходном порядке и регистре.
- Никаких пояснений, кавычек, markdown, точек и префиксов вида "Ответ:".
- Похожие символы различай внимательно: 0/O, 1/l/I, 5/S, 8/B, 2/Z.
- Если на изображении нет текста — верни ровно NO_TEXT.
- Если текст неразборчив — верни ровно UNREADABLE.`

// captchaToolSpec is the single source of truth for the tool's name, description
// and schema: the DB seed and the runtime instance must never drift apart.
func captchaToolSpec() (name, desc string, schema map[string]any) {
	return captchaToolName,
		`Распознать текст на изображении (капча, код подтверждения, надпись) мультимодальной LLM.
Сначала проверь, видишь ли ты изображения сам: если модель поддерживает зрение, просто Read файл капчи — картинка придёт целиком, и никакой OCR не нужен. Этот инструмент нужен, когда модель текстовая (тогда Read отдаёт заглушку) или когда нужна кроп-вырезка без передачи полного скриншота.
Передавай image_path с путём к PNG/JPEG — это предпочтительный способ: файл не нужно гонять через контекст модели. image_base64 годится только для маленьких картинок.
crop {x,y,width,height} вырезает саму капчу из полного скриншота: меньше токенов и заметно точнее распознавание.
Возвращает JSON: text — распознанная строка, compact — то же без пробелов, ok=false и reason — если текст не найден или неразборчив.
Инструмент НЕ вводит ответ и НЕ нажимает кнопки — подставь text в форму сам и проверь, что капча принята.
При неудаче сделай более плотный снимок/кроп и повтори (не более 2–3 раз), затем передай шаг человеку.
Интерактивные челленджи (слайдер, «выберите все картинки», Cloudflare Turnstile, hCaptcha-кнопка) этим инструментом не решаются — там нужен человек и windows-computer-use.
Требует профиля LLM с поддержкой изображений: «Настройки системы» → «Распознавание капч».`,
		objSchema(map[string]any{
			"image_path":   strParam("Путь к файлу изображения (PNG/JPEG/WEBP). Абсолютный — надёжнее; относительный ищется в каталоге задачи, затем в каталоге data/."),
			"image_base64": strParam("Изображение в base64 (можно с префиксом data:image/...;base64,). Только для небольших картинок: до 4 МБ."),
			"media_type":   strParam("Подсказка типа: image/png, image/jpeg, image/webp. Необязательно — тип определяется по содержимому файла."),
			"hint":         strParam("Что именно на картинке: «4 цифры», «арифметика 3+4», «искажённые латинские буквы, регистр важен». Повышает точность."),
			"url":          strParam("Адрес страницы или эндпоинта с капчей. Только для журнала сервера (в лог попадает хост)."),
			"crop": map[string]any{
				"type":        "object",
				"description": "Прямоугольник капчи внутри изображения (в пикселях исходной картинки).",
				"properties": map[string]any{
					"x":      map[string]any{"type": "integer", "description": "Левый край, px"},
					"y":      map[string]any{"type": "integer", "description": "Верхний край, px"},
					"width":  map[string]any{"type": "integer", "description": "Ширина, px"},
					"height": map[string]any{"type": "integer", "description": "Высота, px"},
				},
				"required": []any{"x", "y", "width", "height"},
			},
		})
}

// captchaCrop is the crop rectangle of the tool argument.
type captchaCrop struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// captchaSolveInput is the tool argument shape.
type captchaSolveInput struct {
	ImagePath   string       `json:"image_path"`
	ImageBase64 string       `json:"image_base64"`
	MediaType   string       `json:"media_type"`
	Hint        string       `json:"hint"`
	URL         string       `json:"url"`
	Crop        *captchaCrop `json:"crop"`
}

// captchaTools returns the runtime captcha tool set — empty when the feature is
// switched off, so agents that are bound to captcha_solve simply stop seeing it
// (host tools are assembled per run, no restart needed).
func (s *Server) captchaTools() []actool.CoreTool {
	if !s.captchaSolverEnabled() {
		return nil
	}
	return []actool.CoreTool{s.toolCaptchaSolve()}
}

func (s *Server) captchaSolverEnabled() bool {
	if s.m == nil || s.m.pg == nil {
		return false
	}
	return s.m.pg.GetBool(settingCaptchaSolver, true)
}

// captchaVisionProfileID returns the pinned recognition profile (0 = active one).
func (s *Server) captchaVisionProfileID() int64 {
	if s.m == nil || s.m.pg == nil {
		return 0
	}
	v, ok, _ := s.m.pg.GetSetting(settingCaptchaProfile)
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// seedCaptchaTool fills the tools table once so the tool is bindable per agent
// like every other host tool (SeedTool is first-insert only: later edits made in
// the UI survive restarts).
func (s *Server) seedCaptchaTool() {
	if s.m == nil || s.m.pg == nil {
		return
	}
	name, desc, schema := captchaToolSpec()
	rawSchema, err := json.Marshal(schema)
	if err != nil {
		log.Printf("[captcha] seed %s: схема не сериализуется: %v", name, err)
		return
	}
	agents, _ := json.Marshal(captchaDefaultAgents)
	if err := s.m.pg.SeedTool(name, desc, rawSchema, agents); err != nil {
		log.Printf("[captcha] seed %s провалился: %v", name, err)
	}
}

func (s *Server) toolCaptchaSolve() actool.CoreTool {
	name, desc, schema := captchaToolSpec()
	return wrTool(name, desc, schema, s.solveCaptcha)
}

// solveCaptcha runs one recognition round and maps every failure mode onto a
// message the agent can act on (bad path, no vision profile, unreadable image).
func (s *Server) solveCaptcha(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
	var in captchaSolveInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return actool.Errorf("captcha_solve: некорректные параметры: " + err.Error()), nil
	}
	start := time.Now()

	data, source, err := s.captchaImageBytes(ctx, in)
	if err != nil {
		return actool.Errorf("captcha_solve: " + err.Error()), nil
	}
	if in.Crop != nil {
		cropped, cropErr := cropCaptchaImage(data, *in.Crop)
		if cropErr != nil {
			return actool.Errorf("captcha_solve: " + cropErr.Error()), nil
		}
		data = cropped
	}
	media := sniffImageMediaType(data)
	if media == "" {
		return actool.Errorf("captcha_solve: не удалось определить формат изображения. Поддерживаются PNG, JPEG и WEBP (полный скриншот сохраняй в PNG)"), nil
	}
	if in.MediaType != "" && strings.TrimSpace(in.MediaType) != media {
		// Sniffed type wins (the file on disk is the truth); note the mismatch in
		// the log only, never fail a request over a stale hint.
		log.Printf("[captcha] media_type из аргумента (%s) не совпал с содержимым (%s), использую содержимое", strings.TrimSpace(in.MediaType), media)
	}

	prov, label, err := s.captchaVisionProvider()
	if err != nil {
		return actool.Errorf("captcha_solve: " + err.Error()), nil
	}

	out, err := captchaRecognize(ctx, prov, label, data, media, in.Hint)
	if err != nil {
		log.Printf("[captcha] не удалось профиль=%s источник=%s: %v", label, source, err)
		return actool.Errorf("captcha_solve: " + err.Error()), nil
	}
	out["source"] = source
	out["elapsed_ms"] = time.Since(start).Milliseconds()
	if text, _ := out["text"].(string); text != "" {
		log.Printf("[captcha] ok профиль=%s url=%s источник=%s символов=%d за %s",
			label, captchaLogURL(in.URL), source, len([]rune(text)), time.Since(start).Round(time.Millisecond))
	}
	return jsonResult(out)
}

// captchaRecognize performs the single vision completion and shapes the tool
// payload. It is package-level (no Server, no DB) so the prompt contract and the
// answer handling stay testable with a fake provider.
func captchaRecognize(ctx context.Context, prov llm.Provider, label string, data []byte, media, hint string) (map[string]any, error) {
	req := llm.CompletionRequest{
		System: []string{captchaSystemPrompt},
		Messages: []llm.Message{{
			Role: llm.RoleUser,
			Content: []llm.ContentBlock{
				llm.TextBlock(captchaUserPrompt(hint)),
				llm.ImageBlock(media, base64.StdEncoding.EncodeToString(data)),
			},
		}},
		MaxTokens: captchaMaxTokens,
	}
	callCtx, cancel := context.WithTimeout(ctx, captchaCallTimeout)
	defer cancel()

	msg, stop, usage, err := prov.Complete(callCtx, req)
	if err != nil {
		return nil, fmt.Errorf("распознавание не удалось (%s): %s", label, captchaExplainError(err))
	}
	text := captchaCleanAnswer(msg.Text())
	if text == "" {
		reason := "модель вернула пустой ответ"
		if strings.EqualFold(strings.TrimSpace(stop), "length") || strings.EqualFold(strings.TrimSpace(stop), "max_tokens") {
			reason = "ответ обрезан по лимиту вывода (finish=" + stop + ") — вероятно, модель рассуждающая и потратила бюджет на reasoning; выбери для изображений нерассуждающую модель или уменьши crop"
		}
		return nil, errors.New(reason + ". Попробуй более плотный кроп или другой профиль распознавания")
	}
	if up := strings.ToUpper(text); up == "NO_TEXT" || up == "UNREADABLE" {
		reason := "на изображении не найдено текста"
		if up == "UNREADABLE" {
			reason = "текст на изображении неразборчив"
		}
		return nil, fmt.Errorf("%s (модель вернула %s). Сделай более плотный снимок/кроп капчи и повтори; если не помогает — передай шаг человеку", reason, up)
	}
	return map[string]any{
		"ok":            true,
		"text":          text,
		"compact":       compactCaptcha(text),
		"profile":       label,
		"media_type":    media,
		"image_bytes":   len(data),
		"next_step":     "подставь text в форму, отправь её и проверь, что капча принята; при отказе сделай новый снимок и повтори",
		"input_tokens":  usage.InputTokens,
		"output_tokens": usage.OutputTokens,
	}, nil
}

// captchaVisionProvider resolves the provider used for recognition: the pinned
// profile when set, otherwise the globally active one.
func (s *Server) captchaVisionProvider() (llm.Provider, string, error) {
	if s.m == nil || s.m.pg == nil {
		return nil, "", errors.New("база данных недоступна")
	}
	if id := s.captchaVisionProfileID(); id > 0 {
		prov, cfg, ok := s.providerForProfile(id)
		if !ok || prov == nil {
			return nil, "", fmt.Errorf("профиль LLM №%d для изображений недоступен: он удалён или в нём не задан API-ключ. Выбери другой профиль в «Настройки системы» → «Распознавание капч»", id)
		}
		name := fmt.Sprintf("профиль #%d", id)
		if p, err := s.m.pg.ProfileByID(id); err == nil && p != nil {
			name = fmt.Sprintf("«%s» (%s)", p.Name, cfg.Model)
		}
		return prov, name, nil
	}
	s.cfgMu.Lock()
	prov, on, profName := s.llmProv, s.llmOn, s.llmProf
	s.cfgMu.Unlock()
	if prov == nil || !on {
		return nil, "", errors.New("LLM не настроен. Добавь профиль с поддержкой изображений (например gpt-4o-mini, claude, qwen-vl) в «Система» → «LLM», активируй его либо выбери в «Настройки системы» → «Распознавание капч»")
	}
	if strings.TrimSpace(profName) == "" {
		profName = "активный профиль"
	}
	return prov, profName, nil
}

// captchaImageBytes loads the image from a path (preferred) or base64 field.
func (s *Server) captchaImageBytes(ctx context.Context, in captchaSolveInput) ([]byte, string, error) {
	if b64 := strings.TrimSpace(in.ImageBase64); b64 != "" {
		if len(b64) > captchaMaxBase64Bytes {
			return nil, "", fmt.Errorf("image_base64 слишком большой (%d байт). Сохрани скриншот в файл и передай image_path", len(b64))
		}
		if i := strings.Index(b64, "base64,"); i >= 0 && strings.HasPrefix(strings.ToLower(b64), "data:") {
			b64 = b64[i+len("base64,"):]
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
		if err != nil {
			return nil, "", fmt.Errorf("image_base64: не удалось декодировать base64: %v", err)
		}
		if len(data) == 0 {
			return nil, "", errors.New("image_base64 пустой")
		}
		if len(data) > captchaMaxImageBytes {
			return nil, "", fmt.Errorf("изображение больше %d МБ: уменьши или обрежь его через crop", captchaMaxImageBytes>>20)
		}
		return data, "image_base64", nil
	}
	path := strings.TrimSpace(in.ImagePath)
	if path == "" {
		return nil, "", errors.New("укажи image_path (предпочтительно) или image_base64")
	}
	resolved, err := s.resolveCaptchaPath(ctx, path)
	if err != nil {
		return nil, "", err
	}
	st, err := os.Stat(resolved)
	if err != nil {
		return nil, "", fmt.Errorf("файл изображения недоступен: %v", err)
	}
	if st.IsDir() {
		return nil, "", fmt.Errorf("%s — это каталог, нужен файл изображения", resolved)
	}
	if st.Size() > captchaMaxImageBytes {
		return nil, "", fmt.Errorf("файл %s весит %d МБ (лимит %d МБ): уменьши снимок или используй crop с меньшей областью", resolved, st.Size()>>20, captchaMaxImageBytes>>20)
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, "", fmt.Errorf("чтение %s: %v", resolved, err)
	}
	return data, resolved, nil
}

// resolveCaptchaPath turns the agent-supplied path into an absolute one. Relative
// paths are resolved against the task workspace first (that is the agent's own
// working directory), then against data/ and the process CWD.
func (s *Server) resolveCaptchaPath(ctx context.Context, p string) (string, error) {
	p = filepath.FromSlash(p)
	if filepath.IsAbs(p) {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
		return "", fmt.Errorf("файл не найден: %s", p)
	}
	var candidates []string
	if s.m != nil && s.m.dir != "" {
		if ri := agent.RunInfoFrom(ctx); ri.TaskID > 0 {
			candidates = append(candidates, filepath.Join(s.m.dir, "tasks", strconv.FormatInt(ri.TaskID, 10), p))
		}
		candidates = append(candidates, filepath.Join(s.m.dir, p))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, p))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("файл изображения не найден: %q. Проверены пути: %s. Укажи абсолютный путь", p, strings.Join(candidates, ", "))
}

// captchaUserPrompt builds the per-call instruction, folding in the operator hint.
func captchaUserPrompt(hint string) string {
	var b strings.Builder
	b.WriteString("Перепиши текст с изображения.")
	if h := strings.TrimSpace(hint); h != "" {
		b.WriteString("\nЧто известно об этой капче: ")
		b.WriteString(h)
	}
	b.WriteString("\nТолько ответ, без пояснений. Если текста нет — NO_TEXT, если неразборчиво — UNREADABLE.")
	return b.String()
}

// captchaCleanAnswer normalizes the model reply into the code itself: drops code
// fences, quotes and "Ответ:"-style prefixes, keeps the first non-empty line.
func captchaCleanAnswer(s string) string {
	s = strings.TrimSpace(s)
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		// A fenced reply puts the code on its own line between ``` markers. Skip
		// the marker itself (with or without a language tag) instead of stopping
		// on it, otherwise the answer would trim down to an empty string.
		if strings.HasPrefix(t, "```") {
			rest := strings.TrimSpace(strings.TrimLeft(t, "`"))
			if rest == "" {
				continue
			}
			t = rest
		}
		s = t
		break
	}
	s = strings.Trim(s, "`*_ \t\r\n")
	s = strings.Trim(s, "\"'«»“”„`")
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	for _, p := range []string{
		"ответ:", "ответ :", "код:", "код :", "капча:", "captcha:", "answer:", "code:", "text:",
	} {
		if strings.HasPrefix(lower, p) {
			s = strings.TrimSpace(s[len(p):])
			s = strings.Trim(s, "\"'«»“”„`")
			s = strings.TrimSpace(s)
			lower = strings.ToLower(s)
		}
	}
	return s
}

// compactCaptcha strips whitespace: captcha codes are contiguous, and agents
// often need the space-free form to fill an input field.
func compactCaptcha(s string) string {
	return strings.Join(strings.Fields(s), "")
}

// sniffImageMediaType detects the format from magic bytes. The extension and the
// caller's media_type are never trusted: a text file renamed .png would otherwise
// reach the model as a malformed image.
func sniffImageMediaType(b []byte) string {
	switch {
	case len(b) >= 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return "image/png"
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "image/jpeg"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// cropCaptchaImage cuts the rectangle out of a PNG/JPEG and re-encodes it as PNG.
// WEBP (and any format without a stdlib decoder) is rejected with a clear reason
// instead of silently passing the full screenshot through.
func cropCaptchaImage(raw []byte, c captchaCrop) ([]byte, error) {
	if c.Width <= 0 || c.Height <= 0 {
		return nil, errors.New("crop: width и height должны быть больше 0")
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("crop поддерживается только для PNG/JPEG (не удалось декодировать изображение: %v). Сделай скриншот в PNG или убери crop", err)
	}
	// decodeOrigin maps the crop space onto the source image's coordinate space:
	// image.Decode always yields bounds starting at (0,0), but be explicit.
	bounds := src.Bounds()
	// Intersect the requested rectangle with the image instead of blindly clamping
	// the origin: a rectangle entirely outside the image must be an error (the
	// agent almost certainly grabbed the wrong coordinates), not a 1×1 crop.
	x0, y0 := c.X, c.Y
	x1, y1 := c.X+c.Width, c.Y+c.Height
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > bounds.Dx() {
		x1 = bounds.Dx()
	}
	if y1 > bounds.Dy() {
		y1 = bounds.Dy()
	}
	if x0 >= x1 || y0 >= y1 {
		return nil, fmt.Errorf("crop: прямоугольник %dx%d при смещении %d,%d не пересекается с изображением %dx%d", c.Width, c.Height, c.X, c.Y, bounds.Dx(), bounds.Dy())
	}
	w, h := x1-x0, y1-y0
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), src, bounds.Min.Add(image.Pt(x0, y0)), draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, fmt.Errorf("crop: не удалось перекодировать в PNG: %v", err)
	}
	return buf.Bytes(), nil
}

// captchaExplainError appends the actionable diagnosis most vision failures need:
// a text-only model or a gateway that silently drops image parts.
func captchaExplainError(err error) string {
	msg := strings.TrimSpace(err.Error())
	lower := strings.ToLower(msg)
	visionHints := []string{
		"image", "vision", "modality", "unsupported", "invalid_content", "content type",
		"image_url", "multimodal", "not support",
	}
	for _, h := range visionHints {
		if strings.Contains(lower, h) {
			return msg + " — похоже, выбранный профиль не умеет работать с изображениями. Укажи мультимодальный профиль в «Настройки системы» → «Распознавание капч»"
		}
	}
	return msg
}

// captchaLogURL keeps only the host in the server log: query strings on captcha
// endpoints routinely carry tokens.
func captchaLogURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "-"
	}
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	r := []rune(raw)
	if len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return raw
}
