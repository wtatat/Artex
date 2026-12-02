package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/telegram"
)

type telegramMonitorUpdate struct {
	ID      int64 `json:"update_id"`
	Message *struct {
		Text string `json:"text"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		From *struct {
			ID    int64 `json:"id"`
			IsBot bool  `json:"is_bot"`
		} `json:"from"`
	} `json:"message"`
}

func (u telegramMonitorUpdate) allowed(owners map[int64]bool) bool {
	m := u.Message
	return m != nil && m.From != nil && !m.From.IsBot && m.Chat.Type == "private" &&
		m.Chat.ID == m.From.ID && owners[m.From.ID]
}

func telegramMonitorOwners(raw string) (map[int64]bool, error) {
	owners := make(map[int64]bool)
	for _, entry := range strings.Split(raw, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(entry), 10, 64)
		if err != nil || id <= 0 {
			return nil, errors.New("укажите Telegram ID пользователей через запятую")
		}
		owners[id] = true
	}
	return owners, nil
}

func (s *Server) startTelegramMonitor() {
	file := strings.TrimSpace(os.Getenv("ARTEX_TELEGRAM_MONITOR_TOKEN_FILE"))
	if file == "" || s.m == nil || s.m.pg == nil {
		return
	}
	owners, err := telegramMonitorOwners(os.Getenv("ARTEX_TELEGRAM_MONITOR_USER_IDS"))
	if err != nil {
		log.Printf("[telegram-monitor] %v", err)
		return
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		log.Print("[telegram-monitor] файл токена недоступен")
		return
	}
	token := strings.TrimSpace(string(raw))
	botID, tokenPart, ok := strings.Cut(token, ":")
	if id, err := strconv.ParseInt(botID, 10, 64); !ok || id <= 0 || err != nil || tokenPart == "" || strings.ContainsAny(tokenPart, " /\\?#\r\n\t:") {
		log.Print("[telegram-monitor] неверный формат токена")
		return
	}
	client, err := telegram.NewClient(token, "", telegram.DefaultBaseURL)
	if err != nil {
		log.Print("[telegram-monitor] клиент Telegram не создан")
		return
	}
	go s.pollTelegramMonitor(client, owners)
}

func (s *Server) pollTelegramMonitor(client *telegram.Client, owners map[int64]bool) {
	offset := int64(-1) // Discard requests queued before this process started.
	for s.ctx.Err() == nil {
		request := map[string]any{"offset": offset, "timeout": 45, "allowed_updates": []string{"message"}}
		if offset < 0 {
			request["timeout"] = 0
		}
		raw, err := client.Call(s.ctx, "getUpdates", request)
		var updates []telegramMonitorUpdate
		if err != nil || json.Unmarshal(raw, &updates) != nil {
			if s.ctx.Err() == nil {
				log.Print("[telegram-monitor] не удалось получить команды, повтор через 10 секунд")
			}
			select {
			case <-s.ctx.Done():
			case <-time.After(10 * time.Second):
			}
			continue
		}
		initial := offset < 0
		if initial {
			offset = 0
		}
		for _, update := range updates {
			if update.ID < offset {
				continue
			}
			offset = update.ID + 1
			if initial || !update.allowed(owners) {
				continue
			}
			ctx, cancel := context.WithTimeout(s.ctx, 12*time.Second)
			reply := s.telegramMonitorReply(ctx, update.Message.Text)
			if reply != "" {
				_, err := client.Call(ctx, "sendMessage", map[string]any{
					"chat_id": update.Message.Chat.ID, "text": reply, "protect_content": true,
				})
				if err != nil && s.ctx.Err() == nil {
					log.Print("[telegram-monitor] не удалось отправить ответ")
				}
			}
			cancel()
		}
	}
}

func (s *Server) telegramMonitorReply(ctx context.Context, message string) string {
	fields := strings.Fields(message)
	if len(fields) == 0 {
		return ""
	}
	command, _, _ := strings.Cut(fields[0], "@")
	switch command {
	case "/start", "/help":
		return "ARTEX: /tasks — последние задачи, /status ID — состояние задачи."
	case "/tasks":
		rows, err := s.m.pg.QueryContext(ctx, `SELECT id, status, paused, queued FROM tasks
WHERE archived_at IS NULL AND deleted_at IS NULL ORDER BY id DESC LIMIT 10`)
		if err != nil {
			return "Не удалось прочитать список задач."
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			line, err := telegramTaskStatus(rows)
			if err != nil {
				return "Не удалось прочитать список задач."
			}
			lines = append(lines, line)
		}
		if rows.Err() != nil {
			return "Не удалось прочитать список задач."
		}
		if len(lines) == 0 {
			return "Задач пока нет."
		}
		return strings.Join(lines, "\n")
	case "/status":
		if len(fields) != 2 {
			return "Укажите номер задачи: /status ID."
		}
		id, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || id <= 0 {
			return "Укажите положительный номер задачи."
		}
		line, err := telegramTaskStatus(s.m.pg.QueryRowContext(ctx, `SELECT id, status, paused, queued FROM tasks
WHERE id=$1 AND archived_at IS NULL AND deleted_at IS NULL`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return "Задача не найдена."
		}
		if err != nil {
			return "Не удалось прочитать состояние задачи."
		}
		return line
	default:
		return ""
	}
}

func telegramTaskStatus(row interface{ Scan(...any) error }) (string, error) {
	var id int64
	var status string
	var paused, queued bool
	if err := row.Scan(&id, &status, &paused, &queued); err != nil {
		return "", err
	}
	if queued {
		status = "queued"
	} else if paused && !isTerminalStatus(status) {
		status = "paused"
	}
	labels := map[string]string{
		"created": "создана", "running": "выполняется", "paused": "на паузе", "queued": "в очереди",
		"done": "завершена", "failed": "ошибка", "timeout": "время вышло",
	}
	label := labels[status]
	if label == "" {
		label = "неизвестное состояние"
	}
	return fmt.Sprintf("#%d — %s", id, label), nil
}
