package db

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Shares the enc:v1 format and column-bound AES-256-GCM design with BaaRai/ARTEX.
const secretPrefix = "enc:v1:"
const secretEnvelope = "__artex_enc"
const secretKeyCheck = "secret_key_check_v1"

type secretColumn struct {
	table, name, key string
	json             bool
}

func (c secretColumn) label() string {
	if c.table == "settings" {
		return c.table + "." + c.key
	}
	return c.table + "." + c.name
}

var (
	colLLMKey      = secretColumn{table: "llm_profiles", name: "api_key"}
	colLLMProxy    = secretColumn{table: "llm_profiles", name: "proxy"}
	colMCPEnv      = secretColumn{table: "mcp_servers", name: "env", json: true}
	colNotifConfig = secretColumn{table: "notification_channels", name: "config", json: true}
	colBotToken    = secretColumn{table: "telegram_connections", name: "token"}
	colBotProxy    = secretColumn{table: "telegram_connections", name: "proxy"}
	colToolExec    = secretColumn{table: "tools", name: "exec", json: true}
	colEvReqHead   = secretColumn{table: "traffic_evidence_snapshots", name: "req_head"}
	colEvRespHead  = secretColumn{table: "traffic_evidence_snapshots", name: "resp_head"}
	secretSettings = []string{"brave_search_api_key", "tavily_search_api_key", "web_search_proxy", "global_proxy"}
	secretCipher   atomic.Pointer[secretBox]
)

func secretSetting(key string) secretColumn {
	return secretColumn{table: "settings", name: "value", key: key}
}

type secretBox struct{ cipher.AEAD }

func newSecretBox(key []byte) (*secretBox, error) {
	if len(key) != 32 {
		return nil, errors.New("ключ должен содержать 32 байта")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return &secretBox{aead}, err
}

func (b *secretBox) seal(c secretColumn, value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if c.json {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(value), &fields) == nil {
			if len(fields) == 0 {
				return value, nil
			}
			if _, ok := fields[secretEnvelope]; ok {
				return "", fmt.Errorf("%s: зарезервированный ключ JSON", c.label())
			}
		} else if !json.Valid([]byte(value)) {
			return "", fmt.Errorf("%s: недопустимый JSON", c.label())
		}
	}
	sealed := secretPrefix + base64.StdEncoding.EncodeToString(b.Seal(nil, nil, []byte(value), []byte(c.label())))
	if c.json {
		raw, err := json.Marshal(map[string]string{secretEnvelope: sealed})
		return string(raw), err
	}
	return sealed, nil
}

func encryptedSecret(c secretColumn, value string) (string, bool, error) {
	if c.json {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(value), &fields) != nil {
			return "", false, nil
		}
		entry, found := fields[secretEnvelope]
		if !found {
			return "", false, nil
		}
		if len(fields) != 1 || json.Unmarshal(entry, &value) != nil || !strings.HasPrefix(value, secretPrefix) {
			return "", false, fmt.Errorf("%s: повреждённый зашифрованный JSON", c.label())
		}
	}
	return value, strings.HasPrefix(value, secretPrefix), nil
}

func (b *secretBox) open(c secretColumn, value string) (string, bool, error) {
	encoded, sealed, err := encryptedSecret(c, value)
	if err != nil || !sealed {
		return value, false, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, secretPrefix))
	if err != nil {
		return "", true, fmt.Errorf("%s: повреждённый шифротекст", c.label())
	}
	plain, err := b.Open(nil, nil, raw, []byte(c.label()))
	if err != nil {
		return "", true, fmt.Errorf("%s: неверный ключ или повреждённый шифротекст", c.label())
	}
	return string(plain), true, nil
}

func sealSecret(c secretColumn, value string) (string, error) {
	b := secretCipher.Load()
	if b == nil {
		return "", errors.New("ключ шифрования PostgreSQL не загружен")
	}
	return b.seal(c, value)
}

func openSecret(c secretColumn, value string) (string, error) {
	b := secretCipher.Load()
	if b == nil {
		return "", errors.New("ключ шифрования PostgreSQL не загружен")
	}
	plain, _, err := b.open(c, value)
	return plain, err
}

func openJSONSecret(c secretColumn, value *json.RawMessage) error {
	plain, err := openSecret(c, string(*value))
	if err == nil {
		*value = json.RawMessage(plain)
	}
	return err
}

func parseSecretKey(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if key, err := base64.StdEncoding.DecodeString(value); err == nil && len(key) == 32 {
		return key, nil
	}
	if key, err := hex.DecodeString(value); err == nil && len(key) == 32 {
		return key, nil
	}
	return nil, errors.New("ключ должен содержать 32 байта в Base64 или hex")
}

func loadSecretKey(existing bool) ([]byte, error) {
	path := os.Getenv("ARTEX_SECRET_KEY_FILE")
	if path == "" {
		dir := os.Getenv("LOCALAPPDATA")
		if dir == "" {
			var err error
			dir, err = os.UserConfigDir()
			if err != nil {
				return nil, err
			}
		}
		path = filepath.Join(dir, "ARTEX", "keys", "secret.key")
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		return parseSecretKey(string(raw))
	}
	if !errors.Is(err, os.ErrNotExist) || existing {
		return nil, fmt.Errorf("прочитайте или восстановите файл ключа %s: %w", path, err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	temp, err := os.CreateTemp(dir, ".secret-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.WriteString(base64.StdEncoding.EncodeToString(key) + "\n")
	if err := errors.Join(writeErr, temp.Sync(), temp.Close()); err != nil {
		return nil, err
	}
	// Publish a complete key without clobbering another startup's key.
	if err := os.Link(temp.Name(), path); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		return parseSecretKey(string(raw))
	}
	return key, nil
}

func initSecrets(ctx context.Context, conn *sql.Conn) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var check string
	err = tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, secretKeyCheck).Scan(&check)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	existing := err == nil
	key, err := loadSecretKey(existing)
	if err != nil {
		return err
	}
	box, err := newSecretBox(key)
	if err != nil {
		return err
	}
	checkColumn := secretSetting(secretKeyCheck)
	if existing {
		value, sealed, err := box.open(checkColumn, check)
		if err != nil || !sealed || value != secretKeyCheck {
			return errors.New("файл ключа не соответствует зашифрованной базе ARTEX")
		}
	} else {
		columns := []secretColumn{colLLMKey, colLLMProxy, colMCPEnv, colNotifConfig, colBotToken, colBotProxy, colToolExec, colEvReqHead, colEvRespHead}
		for _, key := range secretSettings {
			columns = append(columns, secretSetting(key))
		}
		for _, column := range columns {
			if err := migrateSecretColumn(ctx, tx, box, column); err != nil {
				return fmt.Errorf("миграция %s: %w", column.label(), err)
			}
		}
		value, err := box.seal(checkColumn, secretKeyCheck)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key,value) VALUES ($1,$2)`, secretKeyCheck, value); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	secretCipher.Store(box)
	return nil
}

func migrateSecretColumn(ctx context.Context, tx *sql.Tx, box *secretBox, c secretColumn) error {
	idColumn, filter := "id", ""
	var args []any
	switch c.table {
	case "settings":
		idColumn, filter, args = "key", " AND key=$1", []any{c.key}
	case "tools":
		idColumn, filter = "key", " AND system=false"
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+idColumn+`, `+c.name+`::text FROM `+c.table+` WHERE `+c.name+` IS NOT NULL`+filter+` FOR UPDATE`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type update struct {
		id    any
		value string
	}
	var updates []update
	for rows.Next() {
		var id any
		var old string
		if err := rows.Scan(&id, &old); err != nil {
			return err
		}
		if _, sealed, err := box.open(c, old); err != nil || sealed {
			if err != nil {
				return err
			}
			continue
		}
		sealed, err := box.seal(c, old)
		if err != nil {
			return err
		}
		if old != sealed {
			updates = append(updates, update{id, sealed})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, u := range updates {
		if _, err := tx.ExecContext(ctx, `UPDATE `+c.table+` SET `+c.name+`=$1 WHERE `+idColumn+`=$2`, u.value, u.id); err != nil {
			return err
		}
	}
	return nil
}
