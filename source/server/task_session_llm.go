package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/transcript"
)

func taskSessionRole(key string) (string, bool) {
	if key == "plan" {
		return "planner", true
	}
	for prefix, role := range map[string]string{"main:": "mainagent", "intent:": "worker"} {
		if strings.HasPrefix(key, prefix) {
			n, err := strconv.ParseInt(strings.TrimPrefix(key, prefix), 10, 64)
			return role, err == nil && n >= 0 && (prefix == "main:" || n > 0) && key == prefix+strconv.FormatInt(n, 10)
		}
	}
	return "", false
}

// transcriptSessionKey maps stable transcript IDs to the keys shown in Tasks.
func transcriptSessionKey(id string) string {
	_, lane, ok := strings.Cut(id, "-")
	if !ok || !strings.HasPrefix(id, "exp") {
		return ""
	}
	switch {
	case lane == "main":
		return "main:0"
	case strings.HasPrefix(lane, "main-s"):
		return "main:" + strings.TrimPrefix(lane, "main-s")
	case lane == "planner" || lane == "goals":
		return "plan"
	case strings.HasPrefix(lane, "worker-i"):
		return "intent:" + strings.TrimPrefix(lane, "worker-i")
	}
	return ""
}

// ConfigureSession snapshots the explicit choice for this run. A switch applies
// to the next message/run; in-flight replies retain their original model and
// compatible vision, streaming and context settings.
func (r *taskLLMRuntime) ConfigureSession(ctx context.Context, opts *agentcore.Options) (context.Context, error) {
	ctx = llmrec.WithTaskID(ctx, r.taskID)
	sessionID := opts.SessionID
	if sessionID == "" {
		sessionID = transcript.SessionIDFrom(ctx)
	}
	key := transcriptSessionKey(sessionID)
	if _, ok := taskSessionRole(key); !ok {
		return ctx, nil
	}
	taskID, err := parseTaskID(r.taskID)
	if err != nil {
		return ctx, err
	}
	id, err := r.s.m.pg.TaskSessionProfile(taskID, key)
	if err != nil {
		return ctx, err
	}
	if id == nil {
		return ctx, nil
	}
	prov, cfg, ok := r.s.providerForProfile(*id)
	if !ok {
		return ctx, fmt.Errorf("модель этого чата недоступна; выберите другой LLM-профиль")
	}
	opts.Provider = prov
	opts.NonStreaming = !cfg.Stream
	opts.Vision = cfg.VisionEnabled()
	opts.MaxTokens = cfg.MaxTokens
	// Preserve compaction policy while using the selected model's context limit.
	if opts.Compaction != nil {
		opts.Compaction.ContextWindow = cfg.CompactionWindow()
		opts.Compaction.MaxOutputTokens = cfg.MaxTokens
	}
	return ctx, nil
}

func (s *Server) updateTaskSessionLLM(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Session   string `json:"session"`
		ProfileID *int64 `json:"profile_id"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	role, valid := taskSessionRole(req.Session)
	if !valid {
		writeErr(w, 400, "Некорректный чат")
		return
	}
	if role == "worker" {
		id, _ := strconv.ParseInt(strings.TrimPrefix(req.Session, "intent:"), 10, 64)
		n, err := t.Store.GetNode(id)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if n == nil || n.Kind != db.KindIntent {
			writeErr(w, 404, "Чат исполнителя не найден")
			return
		}
	} else if role == "mainagent" {
		seg, _ := strconv.Atoi(strings.TrimPrefix(req.Session, "main:"))
		sessions, err := t.Store.ListMainSessions()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		found := seg == 0
		for _, session := range sessions {
			if session.Seq == seg {
				found = true
			}
		}
		if !found {
			writeErr(w, 404, "Чат не найден")
			return
		}
	}
	if req.ProfileID != nil {
		if *req.ProfileID <= 0 {
			writeErr(w, 400, "Некорректный LLM-профиль")
			return
		}
		p, err := s.m.pg.ProfileByID(*req.ProfileID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if p == nil {
			writeErr(w, 400, "LLM-профиль не найден")
			return
		}
		if resolved := s.resolutionFromProfile(p, "chat"); !resolved.Available {
			writeErr(w, 400, resolved.Reason)
			return
		}
	}
	id, _ := parseTaskID(t.ID)
	if err := s.m.pg.SetTaskSessionProfile(id, req.Session, req.ProfileID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 404, "Задача недоступна")
		} else if errors.Is(err, db.ErrLLMProfileNotFound) {
			writeErr(w, 400, "LLM-профиль не найден")
		} else {
			writeErr(w, 500, err.Error())
		}
		return
	}
	resolved, err := s.resolveTaskRoleLLM(t, role)
	if req.ProfileID != nil {
		p, e := s.m.pg.ProfileByID(*req.ProfileID)
		err = e
		resolved = s.resolutionFromProfile(p, "chat")
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, resolved)
}

func (s *Server) taskChatModelAvailable(t *Task, key string) bool {
	id, err := parseTaskID(t.ID)
	if err != nil {
		return false
	}
	profile, err := s.m.pg.TaskSessionProfile(id, key)
	if err != nil || profile == nil {
		return false
	}
	_, _, ok := s.providerForProfile(*profile)
	return ok
}

func (s *Server) taskRoleChatModelAvailable(t *Task, role string) bool {
	// Main-agent admission uses the exact segment in taskChatModelAvailable.
	if role == "mainagent" {
		return false
	}
	if s.m == nil || s.m.pg == nil {
		return false
	}
	id, err := parseTaskID(t.ID)
	if err != nil {
		return false
	}
	profiles, err := s.m.pg.TaskSessionProfiles(id)
	if err != nil {
		return false
	}
	for key, profile := range profiles {
		if sessionRole, ok := taskSessionRole(key); ok && sessionRole == role {
			if _, _, ok := s.providerForProfile(profile); ok {
				return true
			}
		}
	}
	return false
}
