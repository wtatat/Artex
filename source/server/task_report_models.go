package server

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
)

type taskReportModel struct {
	taskLLMResolution
	provider llm.Provider
	config   agent.Config
}

type taskReportModelSelection struct {
	Profiles db.TaskReportProfiles `json:"profiles"`
	Summary  taskReportModel       `json:"summary"`
	Draft    taskReportModel       `json:"draft"`
}

func taskReportProfileID(profiles map[string]int64, key string) *int64 {
	if id, ok := profiles[key]; ok {
		return &id
	}
	return nil
}

func (s *Server) taskReportModelForProfile(id int64, source string) (taskReportModel, error) {
	p, err := s.m.PG().ProfileByID(id)
	if err != nil {
		return taskReportModel{}, err
	}
	model := taskReportModel{taskLLMResolution: s.resolutionFromProfile(p, source)}
	if model.Available {
		provider, config, ok := s.providerForProfile(id)
		model.provider, model.config, model.Available = provider, config, ok
		if ok {
			model.Model, model.Format = config.Model, config.Provider()
		} else {
			model.Reason = "Выбранный LLM-профиль недоступен"
		}
	}
	return model, nil
}

func (s *Server) reportModelSelection(t *Task, taskID int64, session string) (taskReportModelSelection, error) {
	var result taskReportModelSelection
	profiles, err := s.m.PG().TaskSessionProfiles(taskID)
	if err != nil {
		return result, err
	}
	result.Profiles = db.TaskReportProfiles{
		SummaryID: taskReportProfileID(profiles, db.TaskReportSummaryProfile),
		DraftID:   taskReportProfileID(profiles, db.TaskReportDraftProfile),
	}
	if chatID := taskReportProfileID(profiles, session); session != "" && chatID != nil {
		model, err := s.taskReportModelForProfile(*chatID, "chat")
		result.Summary, result.Draft = model, model
		return result, err
	}

	var inherited taskReportModel
	if result.Profiles.SummaryID == nil || result.Profiles.DraftID == nil {
		role, ok := taskSessionRole(session)
		if !ok {
			role = "mainagent"
		}
		resolved, err := s.resolveTaskRoleLLM(t, role)
		if err != nil {
			return result, err
		}
		switch {
		case resolved.Available && resolved.ProfileID != nil:
			inherited, err = s.taskReportModelForProfile(*resolved.ProfileID, resolved.Source)
			if err != nil {
				return result, err
			}
		case resolved.Available:
			s.cfgMu.Lock()
			inherited = taskReportModel{taskLLMResolution: resolved, provider: s.llmDirect, config: s.llmCfg}
			s.cfgMu.Unlock()
			inherited.Model, inherited.Format = inherited.config.Model, inherited.config.Provider()
			inherited.Available = inherited.provider != nil
			if !inherited.Available {
				inherited.Reason = "Общий LLM-профиль недоступен"
			}
		default:
			inherited.taskLLMResolution = resolved
		}
	}
	result.Summary, result.Draft = inherited, inherited
	if result.Profiles.SummaryID != nil {
		result.Summary, err = s.taskReportModelForProfile(*result.Profiles.SummaryID, "purpose")
		if err != nil {
			return result, err
		}
	}
	if result.Profiles.DraftID != nil {
		result.Draft, err = s.taskReportModelForProfile(*result.Profiles.DraftID, "purpose")
	}
	return result, err
}

func validateReportSession(session string) error {
	if _, ok := taskSessionRole(session); session != "" && !ok {
		return fmt.Errorf("Некорректный чат задачи")
	}
	return nil
}

func (s *Server) updateTaskReportProfiles(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "Задача не найдена")
		return
	}
	if !s.engine.beginTaskOperation(t.ID) {
		writeErr(w, http.StatusConflict, "Задача закрывается или архивируется")
		return
	}
	defer s.engine.decInflight(t.ID)
	var preferences db.TaskReportProfiles
	if !decodeTaskAuditRequest(w, r, &preferences) {
		return
	}
	for _, id := range []*int64{preferences.SummaryID, preferences.DraftID} {
		if id == nil {
			continue
		}
		if *id <= 0 {
			writeErr(w, http.StatusBadRequest, "Некорректный LLM-профиль")
			return
		}
		p, err := s.taskReportModelForProfile(*id, "purpose")
		if err != nil {
			writeTaskAuditError(w, err)
			return
		}
		if !p.Available {
			writeErr(w, http.StatusBadRequest, strings.TrimSpace(p.Reason))
			return
		}
	}

	taskID, _ := parseTaskID(t.ID)
	if err := s.m.PG().SetTaskReportProfiles(taskID, preferences); err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "Задача недоступна")
		case errors.Is(err, db.ErrLLMProfileNotFound):
			writeErr(w, http.StatusBadRequest, "LLM-профиль не найден")
		default:
			writeTaskAuditError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, preferences)
}
