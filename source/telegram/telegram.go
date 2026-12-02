// Package telegram is the control channel to Telegram used by the pentest agents:
// the Bot API (your own bot, webhook/command/update recon) and the Web App
// initData signature scheme (Mini App authorization testing).
//
// Scope: only APIs the operator owns or is explicitly testing — a bot token, or a
// Mini App backend reached over HTTP (that part lives in the Playwright/HTTP
// skills, not here). No MTProto user-account automation: driving a personal
// account programmatically breaks Telegram's ToS and risks a ban, so interactive
// talk with a target bot is done through the official web client or by a human.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is the production Bot API endpoint. Tests override it.
const DefaultBaseURL = "https://api.telegram.org"

// maxResponseBytes caps one Bot API response; Telegram never sends more than this
// for the methods a pentest uses, and an unbounded read would be a free OOM.
const maxResponseBytes = 8 << 20

// Client is a thin Bot API client: one token, generic method calls.
type Client struct {
	token   string
	baseURL string
	hc      *http.Client
}

// NewClient builds a client for a bot token. proxy accepts an http/https/socks5
// URL (empty = direct); baseURL is overridable for tests and local mirrors.
func NewClient(token, proxy, baseURL string) (*Client, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("telegram: пустой bot token")
	}
	if baseURL = strings.TrimSpace(baseURL); baseURL == "" {
		baseURL = DefaultBaseURL
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if p := strings.TrimSpace(proxy); p != "" {
		u, err := url.Parse(p)
		if err != nil {
			return nil, fmt.Errorf("telegram: некорректный прокси %q: %w", p, err)
		}
		switch u.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return nil, fmt.Errorf("telegram: неподдерживаемая схема прокси %q (нужен http, https или socks5)", u.Scheme)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &Client{
		token:   token,
		baseURL: strings.TrimRight(baseURL, "/"),
		hc:      &http.Client{Transport: tr, Timeout: 60 * time.Second},
	}, nil
}

// APIError is a Bot API refusal: Telegram answers 200 with ok=false for most
// logical errors, and non-200 for transport-level ones.
type APIError struct {
	Code        int    `json:"error_code"`
	Description string `json:"description"`
	Method      string `json:"-"`
}

func (e *APIError) Error() string {
	if e.Method != "" {
		return fmt.Sprintf("telegram %s: %d %s", e.Method, e.Code, e.Description)
	}
	return fmt.Sprintf("telegram: %d %s", e.Code, e.Description)
}

// Call invokes one Bot API method and returns its "result" as raw JSON. params
// may be nil for parameterless methods. The token never appears in the returned
// error (the URL is redacted) so a caller may log errors safely.
func (c *Client) Call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	method = strings.TrimSpace(method)
	if method == "" {
		return nil, errors.New("telegram: пустой метод")
	}
	if !validMethodName(method) {
		return nil, fmt.Errorf("telegram: недопустимое имя метода %q", method)
	}
	var body io.Reader
	if len(params) > 0 {
		b, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("telegram: параметры не сериализуются: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/bot"+c.token+"/"+method, body)
	if err != nil {
		return nil, fmt.Errorf("telegram: запрос %s: %w", method, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("telegram %s: %s", method, redactTransportError(err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("telegram %s: чтение ответа: %w", method, err)
	}
	var envelope struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, &APIError{Code: resp.StatusCode, Description: "не JSON-ответ: " + truncate(string(raw), 200), Method: method}
	}
	if !envelope.OK {
		code := envelope.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return nil, &APIError{Code: code, Description: envelope.Description, Method: method}
	}
	if len(envelope.Result) == 0 {
		return json.RawMessage("{}"), nil
	}
	return envelope.Result, nil
}

// Bot is the getMe result subset the UI shows.
type Bot struct {
	ID                      int64  `json:"id"`
	IsBot                   bool   `json:"is_bot"`
	FirstName               string `json:"first_name"`
	Username                string `json:"username"`
	CanJoinGroups           bool   `json:"can_join_groups"`
	CanReadAllGroupMessages bool   `json:"can_read_all_group_messages"`
	SupportsInlineQueries   bool   `json:"supports_inline_queries"`
}

// GetMe verifies the token and returns the bot identity. It is the connection
// test: a wrong or revoked token fails here first.
func (c *Client) GetMe(ctx context.Context) (*Bot, error) {
	res, err := c.Call(ctx, "getMe", nil)
	if err != nil {
		return nil, err
	}
	var b Bot
	if err := json.Unmarshal(res, &b); err != nil {
		return nil, fmt.Errorf("telegram getMe: разбор ответа: %w", err)
	}
	return &b, nil
}

// validMethodName keeps the method a Bot API path segment: letters/digits only.
// Without this check a caller could smuggle path characters into the request URL.
func validMethodName(m string) bool {
	if len(m) > 64 {
		return false
	}
	for _, r := range m {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// redactTransportError strips the bot token out of net/http errors, which embed
// the full request URL ("Post https://api.telegram.org/bot123:ABC/getMe: ...").
func redactTransportError(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, "/bot"); i >= 0 {
		rest := msg[i+len("/bot"):]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			msg = msg[:i] + "/bot<redacted>" + rest[j:]
		}
	}
	return msg
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
