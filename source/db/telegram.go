package db

// Telegram connections: bots the operator has connected for testing. The token is
// a secret — it lives only in this table and is never serialized back to the UI
// (the API returns a hint instead), exactly like llm_profiles.api_key.

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// TelegramConnection is one connected bot.
type TelegramConnection struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Token string `json:"-"` // never marshalled; the API exposes token_hint instead
	// TokenHint is filled by the API layer (last 4 chars), not stored.
	TokenHint   string `json:"token_hint,omitempty"`
	Proxy       string `json:"proxy"`
	Enabled     bool   `json:"enabled"`
	BotID       int64  `json:"bot_id,omitempty"`
	BotUsername string `json:"bot_username,omitempty"`
	BotName     string `json:"bot_name,omitempty"`
}

const telegramCols = `id,name,COALESCE(token,''),COALESCE(proxy,''),COALESCE(enabled,true),COALESCE(bot_id,0),COALESCE(bot_username,''),COALESCE(bot_name,'')`

func scanTelegramConnection(sc interface{ Scan(...any) error }) (*TelegramConnection, error) {
	var c TelegramConnection
	if err := sc.Scan(&c.ID, &c.Name, &c.Token, &c.Proxy, &c.Enabled, &c.BotID, &c.BotUsername, &c.BotName); err != nil {
		return nil, err
	}
	var err error
	if c.Token, err = openSecret(colBotToken, c.Token); err != nil {
		return nil, err
	}
	if c.Proxy, err = openSecret(colBotProxy, c.Proxy); err != nil {
		return nil, err
	}
	return &c, nil
}

// ListTelegramConnections returns every connection, tokens included (callers that
// talk to the API must strip them).
func (d *DB) ListTelegramConnections() ([]*TelegramConnection, error) {
	rows, err := d.Query(`SELECT ` + telegramCols + ` FROM telegram_connections ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*TelegramConnection
	for rows.Next() {
		c, err := scanTelegramConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// TelegramConnectionByID returns one connection (token included) or nil.
func (d *DB) TelegramConnectionByID(id int64) (*TelegramConnection, error) {
	c, err := scanTelegramConnection(d.QueryRow(`SELECT `+telegramCols+` FROM telegram_connections WHERE id=$1`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return c, err
}

// TelegramConnectionByName looks a connection up by its operator-given name.
func (d *DB) TelegramConnectionByName(name string) (*TelegramConnection, error) {
	c, err := scanTelegramConnection(d.QueryRow(`SELECT `+telegramCols+` FROM telegram_connections WHERE name=$1`, strings.TrimSpace(name)))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return c, err
}

// FirstEnabledTelegramConnection returns the single enabled connection when there
// is exactly one — the default for tools called without a connection argument.
// More than one → nil, so the agent has to name it explicitly.
func (d *DB) FirstEnabledTelegramConnection() (*TelegramConnection, error) {
	rows, err := d.Query(`SELECT ` + telegramCols + ` FROM telegram_connections WHERE enabled ORDER BY id LIMIT 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []*TelegramConnection
	for rows.Next() {
		c, err := scanTelegramConnection(rows)
		if err != nil {
			return nil, err
		}
		found = append(found, c)
	}
	if len(found) != 1 {
		return nil, rows.Err()
	}
	return found[0], nil
}

// SaveTelegramConnection inserts (ID==0) or updates a connection. On update an
// empty token keeps the stored one, mirroring the LLM profile behaviour: the UI
// never receives the secret, so it cannot send it back.
func (d *DB) SaveTelegramConnection(c *TelegramConnection) (int64, error) {
	if c == nil {
		return 0, errors.New("telegram: пустое подключение")
	}
	name := strings.TrimSpace(c.Name)
	if name == "" {
		return 0, errors.New("telegram: укажите название подключения")
	}
	token, err := sealSecret(colBotToken, strings.TrimSpace(c.Token))
	if err != nil {
		return 0, err
	}
	proxy, err := sealSecret(colBotProxy, strings.TrimSpace(c.Proxy))
	if err != nil {
		return 0, err
	}
	if c.ID == 0 {
		if token == "" {
			return 0, errors.New("telegram: для нового подключения нужен bot token")
		}
		var id int64
		err := d.QueryRow(`INSERT INTO telegram_connections(name,token,proxy,enabled)
VALUES ($1,$2,$3,$4) RETURNING id`, name, token, proxy, c.Enabled).Scan(&id)
		if err != nil {
			return 0, telegramSaveError(err)
		}
		return id, nil
	}
	if token == "" {
		_, err = d.Exec(`UPDATE telegram_connections SET name=$1,proxy=$2,enabled=$3 WHERE id=$4`, name, proxy, c.Enabled, c.ID)
	} else {
		_, err = d.Exec(`UPDATE telegram_connections SET name=$1,token=$2,proxy=$3,enabled=$4 WHERE id=$5`, name, token, proxy, c.Enabled, c.ID)
	}
	if err != nil {
		return 0, telegramSaveError(err)
	}
	return c.ID, nil
}

func telegramSaveError(err error) error {
	if err != nil && strings.Contains(err.Error(), "23505") {
		return errors.New("telegram: подключение с таким названием уже есть")
	}
	return err
}

// DeleteTelegramConnection removes a connection.
func (d *DB) DeleteTelegramConnection(id int64) error {
	_, err := d.Exec(`DELETE FROM telegram_connections WHERE id=$1`, id)
	return err
}

// SetTelegramBotInfo caches the getMe identity so the list can show @username
// without a network round-trip on every page load.
func (d *DB) SetTelegramBotInfo(id, botID int64, username, name string) error {
	_, err := d.Exec(`UPDATE telegram_connections SET bot_id=NULLIF($2,0),bot_username=NULLIF($3,''),bot_name=NULLIF($4,'') WHERE id=$1`,
		id, botID, strings.TrimSpace(username), strings.TrimSpace(name))
	if err != nil {
		return fmt.Errorf("telegram: сохранение данных бота: %w", err)
	}
	return nil
}
