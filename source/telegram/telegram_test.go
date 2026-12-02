package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The expected hash below was produced by an INDEPENDENT implementation (Python
// hmac/hashlib) for the same token/fields, so this test pins the canonical
// data-check-string and the WebAppData key derivation, not just Go's agreement
// with itself. A mistake here would silently make every minted initData invalid.
const (
	vectorToken  = "123456789:AAHtest-token-for-vector-000000000"
	vectorHash   = "109ca0d44713f3bc90cf10f16a6e79714c6b45f003adbc64e2d5f4c66e01d327"
	vectorUser   = `{"id":42,"first_name":"Test","username":"tester"}`
	vectorFields = "auth_date=1700000000\nquery_id=AAHtestquery\n" + "user=" + vectorUser
)

func TestSignInitDataMatchesIndependentVector(t *testing.T) {
	fields := url.Values{}
	fields.Set("auth_date", "1700000000")
	fields.Set("query_id", "AAHtestquery")
	fields.Set("user", vectorUser)
	if got := SignInitData(vectorToken, fields); got != vectorHash {
		t.Fatalf("SignInitData = %s, want %s (data-check-string %q)", got, vectorHash, vectorFields)
	}
	// Field order must not matter: the canonical string is sorted by key.
	shuffled := url.Values{}
	shuffled.Set("user", vectorUser)
	shuffled.Set("query_id", "AAHtestquery")
	shuffled.Set("auth_date", "1700000000")
	if got := SignInitData(vectorToken, shuffled); got != vectorHash {
		t.Fatalf("order changed the signature: %s", got)
	}
}

func TestBuildAndValidateRoundTrip(t *testing.T) {
	opt := InitDataOptions{
		User:     InitDataUser{ID: 42, FirstName: "Test", Username: "tester"},
		AuthDate: time.Unix(1700000000, 0),
		QueryID:  "AAHtestquery",
	}
	raw, err := BuildInitData(vectorToken, opt)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(raw, "hash="+vectorHash) {
		t.Fatalf("built initData does not carry the pinned hash: %s", raw)
	}
	// Freshness is checked separately below; the pinned vector is from 2023, so the
	// round-trip test validates the signature without the age window.
	parsed := ValidateInitData(vectorToken, raw, 0)
	if !parsed.SignatureValid || parsed.Reason != "" {
		t.Fatalf("valid initData rejected: %+v", parsed)
	}
	if parsed.User == nil || parsed.User.ID != 42 || parsed.User.Username != "tester" {
		t.Fatalf("user not parsed: %+v", parsed.User)
	}
	if parsed.Expired {
		t.Fatalf("fresh-looking signature reported as expired")
	}
}

func TestValidateRejectsTampering(t *testing.T) {
	raw, err := BuildInitData(vectorToken, InitDataOptions{User: InitDataUser{ID: 7, FirstName: "A"}})
	if err != nil {
		t.Fatal(err)
	}
	values, _ := url.ParseQuery(raw)

	// Wrong token: the backend must compare against ITS bot's token.
	if got := ValidateInitData("999999:OTHER-TOKEN", raw, 0); got.SignatureValid {
		t.Fatal("initData signed by another bot accepted")
	}

	// Changed payload, original hash.
	tampered, _ := url.ParseQuery(raw)
	u := InitDataUser{ID: 8, FirstName: "A"}
	b, _ := json.Marshal(u)
	tampered.Set("user", string(b))
	if got := ValidateInitData(vectorToken, tampered.Encode(), 0); got.SignatureValid {
		t.Fatal("tampered user accepted")
	}

	// Missing hash.
	noHash, _ := url.ParseQuery(raw)
	noHash.Del("hash")
	got := ValidateInitData(vectorToken, noHash.Encode(), 0)
	if got.SignatureValid || !strings.Contains(got.Reason, "hash") {
		t.Fatalf("missing hash not reported: %+v", got)
	}

	// Empty input.
	if got := ValidateInitData(vectorToken, "   ", 0); got.SignatureValid {
		t.Fatal("empty initData accepted")
	}
	_ = values
}

func TestValidateFlagsExpiredButSigned(t *testing.T) {
	raw, err := BuildInitData(vectorToken, InitDataOptions{
		User:     InitDataUser{ID: 7},
		AuthDate: time.Now().Add(-48 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := ValidateInitData(vectorToken, raw, 24*time.Hour)
	if !got.SignatureValid {
		t.Fatalf("signature should still be valid: %+v", got)
	}
	if !got.Expired || !strings.Contains(got.Reason, "auth_date") {
		t.Fatalf("staleness not flagged: %+v", got)
	}
	// With the freshness check disabled the same data is fully valid.
	if relaxed := ValidateInitData(vectorToken, raw, 0); relaxed.Expired {
		t.Fatal("maxAge=0 must not flag expiry")
	}
}

func TestMintVariants(t *testing.T) {
	variants, err := MintVariants(vectorToken, InitDataOptions{User: InitDataUser{ID: 42, FirstName: "Test"}})
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if len(variants) != 6 {
		t.Fatalf("got %d variants, want 6", len(variants))
	}
	byName := map[string]Variant{}
	for _, v := range variants {
		byName[v.Name] = v
		if v.Why == "" {
			t.Errorf("variant %q has no explanation", v.Name)
		}
	}
	if got := ValidateInitData(vectorToken, byName["valid"].InitData, 24*time.Hour); !got.SignatureValid || got.Expired {
		t.Fatalf("valid variant does not validate: %+v", got)
	}
	if got := ValidateInitData(vectorToken, byName["expired"].InitData, 24*time.Hour); !got.SignatureValid || !got.Expired {
		t.Fatalf("expired variant should be signed-but-stale: %+v", got)
	}
	for _, name := range []string{"tampered_user", "wrong_bot", "no_hash", "empty"} {
		if got := ValidateInitData(vectorToken, byName[name].InitData, 0); got.SignatureValid {
			t.Errorf("variant %q must NOT pass validation", name)
		}
	}
}

func TestBuildInitDataRequiresUser(t *testing.T) {
	if _, err := BuildInitData(vectorToken, InitDataOptions{}); err == nil {
		t.Fatal("missing user id must fail")
	}
	if _, err := BuildInitData("", InitDataOptions{User: InitDataUser{ID: 1}}); err == nil {
		t.Fatal("missing token must fail")
	}
}

func TestClientCallAndErrors(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":555,"is_bot":true,"first_name":"Test Bot","username":"test_bot"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
	}))
	defer srv.Close()

	client, err := NewClient(vectorToken, "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := client.GetMe(context.Background())
	if err != nil {
		t.Fatalf("getMe: %v", err)
	}
	if bot.Username != "test_bot" || bot.ID != 555 {
		t.Fatalf("getMe parsed %+v", bot)
	}
	if !strings.HasSuffix(gotPath, "/bot"+vectorToken+"/getMe") {
		t.Fatalf("request path %q does not carry the token", gotPath)
	}

	if _, err := client.Call(context.Background(), "sendMessage", map[string]any{"chat_id": 1, "text": "hi"}); err == nil {
		t.Fatal("expected an API error")
	} else {
		var apiErr *APIError
		if !asAPIError(err, &apiErr) {
			t.Fatalf("error is not *APIError: %T", err)
		}
		if apiErr.Code != 400 || !strings.Contains(apiErr.Description, "chat not found") {
			t.Fatalf("APIError = %+v", apiErr)
		}
	}
	if !strings.Contains(gotBody, `"text":"hi"`) {
		t.Fatalf("params not sent as JSON: %s", gotBody)
	}
}

// asAPIError is a tiny helper so the test does not import errors just for one check.
func asAPIError(err error, target **APIError) bool {
	for err != nil {
		if e, ok := err.(*APIError); ok {
			*target = e
			return true
		}
		unwrapper, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = unwrapper.Unwrap()
	}
	return false
}

func TestClientRejectsPathInjection(t *testing.T) {
	client, err := NewClient(vectorToken, "", "https://example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"getMe/../token", "getMe?x=1", "get Me", ""} {
		if _, err := client.Call(context.Background(), bad, nil); err == nil {
			t.Errorf("method %q accepted", bad)
		}
	}
}

func TestTransportErrorRedactsToken(t *testing.T) {
	// Port 1 refuses instantly; the raw net/http error embeds the full URL.
	client, err := NewClient(vectorToken, "", "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetMe(context.Background())
	if err == nil {
		t.Fatal("expected a transport error")
	}
	if strings.Contains(err.Error(), vectorToken) {
		t.Fatalf("token leaked into the error: %v", err)
	}
	if !strings.Contains(err.Error(), "bot<redacted>") {
		t.Fatalf("error was not redacted: %v", err)
	}
}

func TestNewClientValidatesProxy(t *testing.T) {
	if _, err := NewClient(vectorToken, "ftp://proxy.example:21", ""); err == nil {
		t.Fatal("unsupported proxy scheme accepted")
	}
	if _, err := NewClient(vectorToken, "socks5://user:pass@127.0.0.1:1080", ""); err != nil {
		t.Fatalf("socks5 proxy rejected: %v", err)
	}
}
