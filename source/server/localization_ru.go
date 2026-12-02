package server

import (
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Only exact shipped defaults are eligible. Hashes avoid duplicating the old
// language in the runtime catalog, and user edits never match a default hash.
//
//go:embed localization_ru.json
var russianDefaultCatalog []byte

func russianDefaults() (map[string]string, error) {
	var defaults map[string]string
	err := json.Unmarshal(russianDefaultCatalog, &defaults)
	return defaults, err
}

func translateRussianDefault(text string, defaults map[string]string) string {
	hash := sha256.Sum256([]byte(text))
	if translated, ok := defaults[hex.EncodeToString(hash[:])]; ok {
		return translated
	}
	return text
}

// Schema keys, identifiers and enum values are wire contracts. Localize only
// human-readable descriptions and titles, including nested property schemas.
func translateRussianSchema(value any, defaults map[string]string) {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if text, ok := child.(string); ok && (key == "description" || key == "title") {
				v[key] = translateRussianDefault(text, defaults)
			} else {
				translateRussianSchema(child, defaults)
			}
		}
	case []any:
		for _, child := range v {
			translateRussianSchema(child, defaults)
		}
	}
}

// Migrate persisted built-in text once, atomically. Current prompts receive a
// new version; previous versions and all user-authored text remain available.
func (s *Server) localizeRussianDefaults() error {
	defaults, err := russianDefaults()
	if err != nil {
		return err
	}
	tx, err := s.m.pg.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`SELECT pg_advisory_xact_lock(7337741011)`); err != nil {
		return err
	}
	const flag = "localization_ru_defaults_v1"
	var done string
	err = tx.QueryRow(`SELECT value FROM settings WHERE key=$1`, flag).Scan(&done)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if done == "true" {
		return nil
	}
	// Close each result before updates: a transaction uses one connection.
	rows, err := tx.Query(`SELECT a.id,p.template_text FROM agents a
		JOIN agent_prompts p ON p.id=a.current_prompt_id ORDER BY a.id FOR UPDATE OF a`)
	if err != nil {
		return err
	}
	type promptUpdate struct {
		id   int64
		text string
	}
	var prompts []promptUpdate
	for rows.Next() {
		var id int64
		var old string
		if err = rows.Scan(&id, &old); err != nil {
			rows.Close()
			return err
		}
		if text := translateRussianDefault(old, defaults); text != old {
			prompts = append(prompts, promptUpdate{id, text})
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, p := range prompts {
		var id int64
		if err = tx.QueryRow(`INSERT INTO agent_prompts(agent_id,version,template_text,note,updated_by)
			SELECT $1,COALESCE(max(version),0)+1,$2,'Перевод встроенного шаблона на русский','system'
			FROM agent_prompts WHERE agent_id=$1 RETURNING id`, p.id, p.text).Scan(&id); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE agents SET current_prompt_id=$1 WHERE id=$2`, id, p.id); err != nil {
			return err
		}
	}
	// All statements below have fixed table/column names owned by this migration.
	fields := []struct{ table, id, column, filter string }{
		{"agents", "id", "name", "builtin OR key IN ('reporter','retester')"},
		{"agents", "id", "description", "builtin OR key IN ('reporter','retester')"},
		{"agents", "id", "wrapup_prompt", "true"},
		{"agents", "id", "task_timeout_wrapup_prompt", "true"},
		{"intercept_rules", "id", "name", "true"},
		{"intercept_rules", "id", "message", "true"},
		{"asset_intercept_rules", "id", "note", "builtin"},
		{"agent_triggers", "id", "tool_call_message", "agent_key='reporter'"},
		{"tools", "key", "description", "system"},
		{"settings", "key", "value", "key='llm_judge_prompt'"},
	}
	for _, field := range fields {
		query := fmt.Sprintf("SELECT %s::text,COALESCE(%s,'') FROM %s WHERE %s", field.id, field.column, field.table, field.filter)
		rows, err = tx.Query(query)
		if err != nil {
			return err
		}
		type update struct{ id, old, text string }
		var updates []update
		for rows.Next() {
			var id, old string
			if err = rows.Scan(&id, &old); err != nil {
				rows.Close()
				return err
			}
			if text := translateRussianDefault(old, defaults); text != old {
				updates = append(updates, update{id, old, text})
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, u := range updates {
			query = fmt.Sprintf("UPDATE %s SET %s=$1 WHERE %s::text=$2 AND %s=$3", field.table, field.column, field.id, field.column)
			if _, err = tx.Exec(query, u.text, u.id, u.old); err != nil {
				return err
			}
		}
	}
	rows, err = tx.Query(`SELECT key,schema FROM tools WHERE system`)
	if err != nil {
		return err
	}
	type schemaUpdate struct {
		key    string
		schema []byte
	}
	var schemas []schemaUpdate
	for rows.Next() {
		var key string
		var raw []byte
		if err = rows.Scan(&key, &raw); err != nil {
			rows.Close()
			return err
		}
		var schema any
		if err = json.Unmarshal(raw, &schema); err != nil {
			rows.Close()
			return err
		}
		translateRussianSchema(schema, defaults)
		translated, marshalErr := json.Marshal(schema)
		if marshalErr != nil {
			rows.Close()
			return marshalErr
		}
		schemas = append(schemas, schemaUpdate{key, translated})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, schema := range schemas {
		if _, err = tx.Exec(`UPDATE tools SET schema=$1 WHERE key=$2 AND schema IS DISTINCT FROM $1::jsonb`, schema.schema, schema.key); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`INSERT INTO settings(key,value) VALUES ($1,'true')
		ON CONFLICT(key) DO UPDATE SET value='true'`, flag); err != nil {
		return err
	}
	return tx.Commit()
}
