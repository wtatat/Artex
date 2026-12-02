package telegram

// Mini App authorization data ("initData") — the signature scheme that decides
// whether a Web App backend trusts the Telegram client.
//
// The whole scheme is HMAC-SHA256 with a key derived from the BOT TOKEN, which is
// exactly why it is testable here: the operator owns the bot, so the tool can mint
// a genuinely valid initData, plus the malformed variants a real backend must
// reject. Findings come from a backend accepting the bad ones — not from breaking
// Telegram itself.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// InitDataUser is the "user" field of initData (Telegram's WebAppUser shape).
type InitDataUser struct {
	ID              int64  `json:"id"`
	FirstName       string `json:"first_name,omitempty"`
	LastName        string `json:"last_name,omitempty"`
	Username        string `json:"username,omitempty"`
	LanguageCode    string `json:"language_code,omitempty"`
	IsPremium       bool   `json:"is_premium,omitempty"`
	AllowsWriteToPm bool   `json:"allows_write_to_pm,omitempty"`
}

// InitDataOptions describes the payload to sign.
type InitDataOptions struct {
	User     InitDataUser
	AuthDate time.Time
	// QueryID is any opaque id; a random one is generated when empty.
	QueryID string
	// Extra adds arbitrary fields (start_param, chat_type, …) to the signed set.
	Extra map[string]string
}

// SignInitData returns the hex HMAC-SHA256 of the canonical data-check-string.
// Exported for tests and for the tool's "explain" path.
func SignInitData(botToken string, fields url.Values) string {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for i, k := range keys {
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(fields.Get(k))
	}
	secret := hmacSHA256([]byte("WebAppData"), []byte(botToken))
	return hex.EncodeToString(hmacSHA256(secret, []byte(sb.String())))
}

func hmacSHA256(key, msg []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(msg)
	return m.Sum(nil)
}

// BuildInitData signs a fresh initData string for the given bot.
func BuildInitData(botToken string, opt InitDataOptions) (string, error) {
	if strings.TrimSpace(botToken) == "" {
		return "", errors.New("telegram: пустой bot token — без него initData не подписать")
	}
	if opt.User.ID <= 0 {
		return "", errors.New("telegram: user.id обязателен (иначе backend не примет данные)")
	}
	userJSON, err := json.Marshal(opt.User)
	if err != nil {
		return "", fmt.Errorf("telegram: user не сериализуется: %w", err)
	}
	authDate := opt.AuthDate
	if authDate.IsZero() {
		authDate = time.Now()
	}
	fields := url.Values{}
	fields.Set("auth_date", strconv.FormatInt(authDate.Unix(), 10))
	fields.Set("user", string(userJSON))
	fields.Set("query_id", strings.TrimSpace(opt.QueryID))
	if fields.Get("query_id") == "" {
		fields.Set("query_id", randomQueryID())
	}
	for k, v := range opt.Extra {
		if k == "hash" || strings.TrimSpace(k) == "" {
			continue
		}
		fields.Set(k, v)
	}
	fields.Set("hash", SignInitData(botToken, fields))
	return fields.Encode(), nil
}

// ParsedInitData is the decoded + verified view of an initData string.
type ParsedInitData struct {
	// SignatureValid means the hash matches the bot token.
	SignatureValid bool
	// Expired reports auth_date older than the caller's window.
	Expired  bool
	AuthDate time.Time
	QueryID  string
	User     *InitDataUser
	Fields   map[string]string
	// Reason explains the first problem found, in Russian, for the tool output.
	Reason string
}

// ValidateInitData verifies an initData string against the bot token. maxAge <= 0
// disables the freshness check; the default the tools use is 24h.
func ValidateInitData(botToken, raw string, maxAge time.Duration) *ParsedInitData {
	out := &ParsedInitData{Fields: map[string]string{}}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		out.Reason = "пустая строка"
		return out
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		out.Reason = "не разбирается как query string: " + err.Error()
		return out
	}
	for k := range values {
		out.Fields[k] = values.Get(k)
	}
	out.QueryID = values.Get("query_id")
	if u := values.Get("user"); u != "" {
		var user InitDataUser
		if err := json.Unmarshal([]byte(u), &user); err == nil {
			out.User = &user
		}
	}
	if ad := values.Get("auth_date"); ad != "" {
		if n, err := strconv.ParseInt(ad, 10, 64); err == nil {
			out.AuthDate = time.Unix(n, 0)
		}
	}
	want := SignInitData(botToken, values)
	got := strings.ToLower(strings.TrimSpace(values.Get("hash")))
	if got == "" {
		out.Reason = "нет поля hash — backend, который это принимает, не проверяет подпись"
		return out
	}
	out.SignatureValid = hmac.Equal([]byte(want), []byte(got))
	if !out.SignatureValid {
		out.Reason = "подпись не совпадает с этим bot token"
		return out
	}
	if maxAge > 0 && !out.AuthDate.IsZero() {
		out.Expired = time.Since(out.AuthDate) > maxAge
		if out.Expired {
			out.Reason = "подпись верна, но auth_date старше " + maxAge.String() + " — проверяет ли backend свежесть?"
		}
	}
	return out
}

// Variant is one probe derived from a valid initData.
type Variant struct {
	Name     string `json:"name"`
	Why      string `json:"why"`
	InitData string `json:"init_data"`
}

// MintVariants builds a valid initData and the malformed variants a Web App
// backend is supposed to reject. Each entry names the weakness it probes, so the
// agent knows what a 200 response means.
func MintVariants(botToken string, opt InitDataOptions) ([]Variant, error) {
	valid, err := BuildInitData(botToken, opt)
	if err != nil {
		return nil, err
	}
	values, _ := url.ParseQuery(valid)
	hash := values.Get("hash")
	tampered, _ := url.ParseQuery(valid)
	var u InitDataUser
	_ = json.Unmarshal([]byte(values.Get("user")), &u)
	u.ID++
	bumped, _ := json.Marshal(u)
	tampered.Set("user", string(bumped))
	tampered.Set("hash", hash) // signature no longer matches the payload
	noHash, _ := url.ParseQuery(valid)
	noHash.Del("hash")

	expired, err := BuildInitData(botToken, InitDataOptions{
		User:     opt.User,
		QueryID:  opt.QueryID,
		Extra:    opt.Extra,
		AuthDate: time.Now().Add(-48 * time.Hour),
	})
	if err != nil {
		return nil, err
	}
	wrongBot, err := BuildInitData("000000000:TEST-WRONG-BOT-TOKEN-AAAAAAAAAAAAAAAAAAA", opt)
	if err != nil {
		return nil, err
	}

	return []Variant{
		{Name: "valid", Why: "Подписан правильным токеном: контрольный запрос — backend должен ответить 200 и привязать действие к этому user.id", InitData: valid},
		{Name: "expired", Why: "Верная подпись, auth_date на 48 часов в прошлом: если проходит — freshness не проверяется (повтор/fixation)", InitData: expired},
		{Name: "tampered_user", Why: "user.id изменён после подписи: если проходит — подпись не проверяется вообще, любая идентичность подделывается", InitData: tampered.Encode()},
		{Name: "wrong_bot", Why: "Подписан другим (тестовым) токеном: если проходит — backend не сверяет, что данные выпущены ЭТИМ ботом", InitData: wrongBot},
		{Name: "no_hash", Why: "Поля есть, hash удалён: если проходит — auth-слой можно обойти удалением одного поля", InitData: noHash.Encode()},
		{Name: "empty", Why: "Пустая строка: проверка «нет данных — значит гость/админ/без лимитов» — типовая ошибка авторизации", InitData: ""},
	}, nil
}

// randomQueryID mimics Telegram's opaque query id with a random base64url blob.
func randomQueryID() string {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "AA" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return "AA" + base64.RawURLEncoding.EncodeToString(buf)
}
