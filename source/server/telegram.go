package server

// Telegram: подключённые боты и инструменты агентов для тестирования ботов и их
// Mini App (Web App).
//
// Что даёт эта подсистема:
//   - подключение бота по токену (Bot API): getMe-проверка, кэш @username;
//   - инструмент tg_api — любой метод Bot API (getMe, getWebhookInfo,
//     getMyCommands, getUpdates, sendMessage, set/deleteWebhook, getChat, …);
//   - инструмент tg_initdata — подпись и проверка initData Mini App: валидный
//     набор плюс заведомо битые варианты, на которых ловятся непроверяющие
//     backend'ы (нет подписи, чужой бот, просроченный auth_date, подменённый user).
//
// Чего здесь нет и почему: автоматизации пользовательского аккаунта по MTProto.
// Программное управление личным аккаунтом нарушает ToS Telegram и ведёт к бану,
// поэтому диалог с целевым ботом идёт через официальный веб-клиент в Playwright
// (профиль с сохранённым входом) или руками; см. навык telegram-bot-pentest.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/telegram"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	tgToolAPI      = "tg_api"
	tgToolInitData = "tg_initdata"
)

// tgDefaultAgents — кому инструменты привязываются при первом заполнении tools.
var tgDefaultAgents = []string{"worker", "mainagent", "auto", "pentest"}

// tgTestTimeout bounds the getMe check on save/test.
const tgTestTimeout = 20 * time.Second

// --- API ---

// tgConnectionDTO is the wire shape: the token never leaves the server.
type tgConnectionDTO struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	TokenHint   string `json:"token_hint,omitempty"`
	Proxy       string `json:"proxy"`
	Enabled     bool   `json:"enabled"`
	BotID       int64  `json:"bot_id,omitempty"`
	BotUsername string `json:"bot_username,omitempty"`
	BotName     string `json:"bot_name,omitempty"`
}

func tgDTO(c *db.TelegramConnection) tgConnectionDTO {
	if c == nil {
		return tgConnectionDTO{}
	}
	return tgConnectionDTO{
		ID:          c.ID,
		Name:        c.Name,
		TokenHint:   tgTokenHint(c.Token),
		Proxy:       c.Proxy,
		Enabled:     c.Enabled,
		BotID:       c.BotID,
		BotUsername: c.BotUsername,
		BotName:     c.BotName,
	}
}

// tgTokenHint shows only the tail: enough to tell two tokens apart, useless to an
// attacker reading over a shoulder or in a screenshot.
func tgTokenHint(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	if len(token) <= 4 {
		return "••••"
	}
	return "••••" + token[len(token)-4:]
}

func (s *Server) tgListConnections(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeJSON(w, 200, map[string]any{"connections": []tgConnectionDTO{}})
		return
	}
	rows, err := s.m.pg.ListTelegramConnections()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]tgConnectionDTO, 0, len(rows))
	for _, c := range rows {
		out = append(out, tgDTO(c))
	}
	writeJSON(w, 200, map[string]any{"connections": out})
}

func (s *Server) tgSaveConnection(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, 503, "база данных недоступна")
		return
	}
	var body struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		Token   string `json:"token"`
		Proxy   string `json:"proxy"`
		Enabled *bool  `json:"enabled"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if id := r.PathValue("id"); id != "" {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || n <= 0 {
			writeErr(w, 400, "некорректный id подключения")
			return
		}
		body.ID = n
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	} else if body.ID > 0 {
		// Partial update: keep the stored flag.
		if cur, err := s.m.pg.TelegramConnectionByID(body.ID); err == nil && cur != nil {
			enabled = cur.Enabled
		}
	}
	conn := &db.TelegramConnection{
		ID:      body.ID,
		Name:    strings.TrimSpace(body.Name),
		Token:   strings.TrimSpace(body.Token),
		Proxy:   strings.TrimSpace(body.Proxy),
		Enabled: enabled,
	}
	id, err := s.m.pg.SaveTelegramConnection(conn)
	if err != nil {
		// Validation problems are client errors; anything else is a 500.
		writeErr(w, 400, err.Error())
		return
	}
	saved, _ := s.m.pg.TelegramConnectionByID(id)
	// Validate the token immediately: a connection that cannot reach Telegram is
	// still saved (network may be down), but the UI learns about it right away.
	resp := map[string]any{"connection": tgDTO(saved)}
	if saved != nil && strings.TrimSpace(saved.Token) != "" {
		if bot, checkErr := s.tgCheckBot(saved); checkErr != nil {
			resp["bot_ok"] = false
			resp["bot_error"] = checkErr.Error()
		} else {
			resp["bot_ok"] = true
			resp["bot"] = bot
		}
	}
	writeJSON(w, 200, resp)
}

// tgCheckBot calls getMe for a stored connection and caches the identity.
func (s *Server) tgCheckBot(c *db.TelegramConnection) (*telegram.Bot, error) {
	client, err := telegram.NewClient(c.Token, c.Proxy, "")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), tgTestTimeout)
	defer cancel()
	bot, err := client.GetMe(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.m.pg.SetTelegramBotInfo(c.ID, bot.ID, bot.Username, bot.FirstName); err == nil {
		c.BotID, c.BotUsername, c.BotName = bot.ID, bot.Username, bot.FirstName
	}
	return bot, nil
}

func (s *Server) tgTestConnection(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, 503, "база данных недоступна")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "некорректный id подключения")
		return
	}
	conn, err := s.m.pg.TelegramConnectionByID(id)
	if err != nil || conn == nil {
		writeErr(w, 404, "подключение не найдено")
		return
	}
	start := time.Now()
	bot, err := s.tgCheckBot(conn)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "latency_ms": time.Since(start).Milliseconds()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":         true,
		"latency_ms": time.Since(start).Milliseconds(),
		"bot":        bot,
		"connection": tgDTO(conn),
	})
}

func (s *Server) tgDeleteConnection(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, 503, "база данных недоступна")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "некорректный id подключения")
		return
	}
	if err := s.m.pg.DeleteTelegramConnection(id); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": 1})
}

// --- tools ---

// tgTools is the runtime tool set handed to hostTools() (bound per agent by the
// tools table, like every other host tool).
func (s *Server) tgTools() []actool.CoreTool {
	if s.m == nil || s.m.pg == nil {
		return nil
	}
	// No connections → no tools: advertising tg_api without a bot would only
	// produce "подключение не найдено" calls.
	if rows, err := s.m.pg.ListTelegramConnections(); err != nil || len(rows) == 0 {
		return nil
	}
	return []actool.CoreTool{s.toolTGApi(), s.toolTGInitData()}
}

// seedTelegramTools fills the tools table once (first-insert only) so both tools
// are bindable and appear on the tools page.
func (s *Server) seedTelegramTools() {
	if s.m == nil || s.m.pg == nil {
		return
	}
	seed := func(name, desc string, schema map[string]any) {
		raw, err := json.Marshal(schema)
		if err != nil {
			log.Printf("[telegram] seed %s: схема не сериализуется: %v", name, err)
			return
		}
		agents, _ := json.Marshal(tgDefaultAgents)
		if err := s.m.pg.SeedTool(name, desc, raw, agents); err != nil {
			log.Printf("[telegram] seed %s: %v", name, err)
		}
	}
	name, desc, schema := tgAPISpec()
	seed(name, desc, schema)
	name, desc, schema = tgInitDataSpec()
	seed(name, desc, schema)

}

// tgAPISpec is the single source of truth for the tg_api tool metadata.
func tgAPISpec() (name, desc string, schema map[string]any) {
	return tgToolAPI,
		`Вызвать метод Telegram Bot API подключённым ботом — основной канал тестирования ботов и подготовки Mini App.
Возвращает JSON "result" ровно как Telegram. Ошибка API приходит текстом (код + описание), токен в неё не попадает.
Типовые проверки: getMe (кто бот), getWebhookInfo (открытый webhook, отсутствие secret_token, чужой URL), getMyCommands (команды с админ-функциями), getUpdates (кто и что пишет боту), getChat/getChatMember (границы видимости), sendMessage (эхо в чат), deleteWebhook/setWebhook (перехват апдейтов при утечке токена).
Осторожно: sendMessage/banChatMember и подобные меняют состояние реального бота — применяй только там, где это разрешено задачей.`,
		objSchema(map[string]any{
			"connection": strParam("id или имя подключения; пусто = единственное включённое подключение"),
			"method":     strParam("метод Bot API: getMe, getWebhookInfo, getMyCommands, getUpdates, sendMessage, setWebhook, deleteWebhook, getChat, getChatMember, getFile и т.д."),
			"params": map[string]any{
				"type":        "object",
				"description": "Параметры метода как JSON-объект (chat_id, text, offset, limit, url, secret_token …)",
			},
			"timeout_s": map[string]any{"type": "integer", "description": "Таймаут вызова в секундах (по умолчанию 30, максимум 120)"},
		}, "method")
}

func (s *Server) toolTGApi() actool.CoreTool {
	name, desc, schema := tgAPISpec()
	return wrTool(name, desc, schema, s.tgAPICall)
}

// tgResolveConnection resolves the "connection" argument: numeric id, exact name,
// or — when empty — the one enabled connection.
func (s *Server) tgResolveConnection(sel string) (*db.TelegramConnection, error) {
	if s.m == nil || s.m.pg == nil {
		return nil, fmt.Errorf("база данных недоступна")
	}
	sel = strings.TrimSpace(sel)
	if sel == "" {
		c, err := s.m.pg.FirstEnabledTelegramConnection()
		if err != nil {
			return nil, err
		}
		if c == nil {
			return nil, fmt.Errorf("подключений несколько или нет включённых — укажи connection (id или имя)")
		}
		return c, nil
	}
	if n, err := strconv.ParseInt(sel, 10, 64); err == nil && n > 0 {
		c, err := s.m.pg.TelegramConnectionByID(n)
		if err != nil {
			return nil, err
		}
		if c == nil {
			return nil, fmt.Errorf("подключение #%d не найдено", n)
		}
		return c, nil
	}
	c, err := s.m.pg.TelegramConnectionByName(sel)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, fmt.Errorf("подключение %q не найдено", sel)
	}
	return c, nil
}

func (s *Server) tgClientFor(sel string) (*telegram.Client, *db.TelegramConnection, error) {
	conn, err := s.tgResolveConnection(sel)
	if err != nil {
		return nil, nil, err
	}
	if !conn.Enabled {
		return nil, nil, fmt.Errorf("подключение %q отключено", conn.Name)
	}
	client, err := telegram.NewClient(conn.Token, conn.Proxy, "")
	if err != nil {
		return nil, nil, err
	}
	return client, conn, nil
}

func (s *Server) tgAPICall(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
	var in struct {
		Connection string         `json:"connection"`
		Method     string         `json:"method"`
		Params     map[string]any `json:"params"`
		TimeoutS   int            `json:"timeout_s"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return actool.Errorf("tg_api: некорректные параметры: " + err.Error()), nil
	}
	client, conn, err := s.tgClientFor(in.Connection)
	if err != nil {
		return actool.Errorf("tg_api: " + err.Error()), nil
	}
	timeout := 30 * time.Second
	if in.TimeoutS > 0 {
		timeout = time.Duration(in.TimeoutS) * time.Second
		if timeout > 120*time.Second {
			timeout = 120 * time.Second
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	res, err := client.Call(callCtx, in.Method, in.Params)
	if err != nil {
		log.Printf("[telegram] %s/%s: %v", conn.Name, in.Method, err)
		return actool.Errorf("tg_api: " + err.Error()), nil
	}
	log.Printf("[telegram] ok %s/%s %d байт за %s", conn.Name, in.Method, len(res), time.Since(start).Round(time.Millisecond))
	const cap = 200_000
	if len(res) > cap {
		return actool.Text(fmt.Sprintf("(ответ обрезан до %d КБ; полный — через пагинацию параметрами offset/limit)\n%s", cap/1024, res[:cap])), nil
	}
	return actool.Text(string(res)), nil
}

// tgInitDataSpec is the single source of truth for the tg_initdata tool metadata.
func tgInitDataSpec() (name, desc string, schema map[string]any) {
	return tgToolInitData,
		`Подписать или проверить initData Mini App (Web App) — данные, которыми Telegram подтверждает пользователя backend'у.
Режимы:
- build: собрать валидный initData для этого бота и указанного user_id (HMAC-SHA256 от bot token по схеме Telegram) и вернуть готовый фрагмент URL вида url#tgWebAppData=<...> для открытия Mini App в Playwright.
- variants: вернуть валидный набор и набор битых вариантов (просроченный auth_date, подменённый user, подпись чужим ботом, без hash, пустая строка) — ими проверяют, действительно ли backend проверяет подпись, свежесть и привязку к боту.
- validate: проверить присланную строку init_data и объяснить, что с ней не так.
Вывод — JSON. Не брутфорсь: один раз собери варианты и прогони их по API Mini App.`,
		objSchema(map[string]any{
			"connection":    strParam("id или имя подключения бота; пусто = единственное включённое"),
			"mode":          strParam("build | variants | validate (по умолчанию build)"),
			"user_id":       map[string]any{"type": "integer", "description": "Telegram user id тестового аккаунта (обязателен для build/variants)"},
			"first_name":    strParam("Имя пользователя в подписанных данных"),
			"last_name":     strParam("Фамилия"),
			"username":      strParam("Username без @"),
			"language_code": strParam("Код языка, например ru"),
			"auth_date":     map[string]any{"type": "integer", "description": "Unix-время выпуска; 0 = сейчас"},
			"query_id":      strParam("query_id; пусто = случайный"),
			"extra": map[string]any{
				"type":        "object",
				"description": "Дополнительные подписанные поля (start_param, chat_type и т.п.)",
			},
			"init_data": strParam("Для режима validate: проверяемая строка initData"),
			"max_age_h": map[string]any{"type": "integer", "description": "Для validate: допустимый возраст в часах (по умолчанию 24; 0 = не проверять)"},
		})
}

func (s *Server) toolTGInitData() actool.CoreTool {
	name, desc, schema := tgInitDataSpec()
	return wrTool(name, desc, schema, s.tgInitDataCall)
}

func (s *Server) tgInitDataCall(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
	var in struct {
		Connection   string            `json:"connection"`
		Mode         string            `json:"mode"`
		UserID       int64             `json:"user_id"`
		FirstName    string            `json:"first_name"`
		LastName     string            `json:"last_name"`
		Username     string            `json:"username"`
		LanguageCode string            `json:"language_code"`
		AuthDate     int64             `json:"auth_date"`
		QueryID      string            `json:"query_id"`
		Extra        map[string]string `json:"extra"`
		InitData     string            `json:"init_data"`
		MaxAgeH      int               `json:"max_age_h"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return actool.Errorf("tg_initdata: некорректные параметры: " + err.Error()), nil
	}
	conn, err := s.tgResolveConnection(in.Connection)
	if err != nil {
		return actool.Errorf("tg_initdata: " + err.Error()), nil
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = "build"
	}
	opt := telegram.InitDataOptions{
		User: telegram.InitDataUser{
			ID:           in.UserID,
			FirstName:    strings.TrimSpace(in.FirstName),
			LastName:     strings.TrimSpace(in.LastName),
			Username:     strings.TrimPrefix(strings.TrimSpace(in.Username), "@"),
			LanguageCode: strings.TrimSpace(in.LanguageCode),
		},
		QueryID: strings.TrimSpace(in.QueryID),
		Extra:   in.Extra,
	}
	if in.AuthDate > 0 {
		opt.AuthDate = time.Unix(in.AuthDate, 0)
	}
	switch mode {
	case "build":
		if in.UserID <= 0 {
			return actool.Errorf("tg_initdata: для build нужен user_id тестового аккаунта"), nil
		}
		initData, err := telegram.BuildInitData(conn.Token, opt)
		if err != nil {
			return actool.Errorf("tg_initdata: " + err.Error()), nil
		}
		return jsonResult(map[string]any{
			"ok":        true,
			"init_data": initData,
			"fragment":  "#tgWebAppData=" + url.QueryEscape(initData) + "&tgWebAppVersion=7.0&tgWebAppPlatform=tdesktop&tgWebAppThemeParams=%7B%7D",
			"hint":      "открой Mini App в Playwright с сохранённым профилем: <url>#tgWebAppData=... ; дальше проверяй API Mini App этим же значением в заголовке X-Telegram-Init-Data / теле запроса",
		})
	case "variants":
		if in.UserID <= 0 {
			return actool.Errorf("tg_initdata: для variants нужен user_id тестового аккаунта"), nil
		}
		variants, err := telegram.MintVariants(conn.Token, opt)
		if err != nil {
			return actool.Errorf("tg_initdata: " + err.Error()), nil
		}
		return jsonResult(map[string]any{
			"ok":       true,
			"variants": variants,
			"hint":     "прогони каждый вариант по одному и тому же защищённому эндпоинту Mini App; 200 на любом битом варианте — находка с воспроизводимым PoC",
		})
	case "validate":
		// 0 (поле не передано) = 24 часа; положительное = столько часов;
		// отрицательное = не проверять свежесть вовсе (нужно для разбора чужой строки).
		maxAge := 24 * time.Hour
		switch {
		case in.MaxAgeH < 0:
			maxAge = 0
		case in.MaxAgeH > 0:
			maxAge = time.Duration(in.MaxAgeH) * time.Hour
		}
		parsed := telegram.ValidateInitData(conn.Token, in.InitData, maxAge)
		out := map[string]any{
			"ok":              true,
			"signature_valid": parsed.SignatureValid,
			"expired":         parsed.Expired,
			"reason":          parsed.Reason,
			"query_id":        parsed.QueryID,
		}
		if parsed.User != nil {
			out["user"] = parsed.User
		}
		if !parsed.AuthDate.IsZero() {
			out["auth_date"] = parsed.AuthDate.UTC().Format(time.RFC3339)
		}
		return jsonResult(out)
	default:
		return actool.Errorf(fmt.Sprintf("tg_initdata: режим %q неизвестен (build | variants | validate)", in.Mode)), nil
	}
}
