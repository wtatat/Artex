package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Autumn-27/artex/db"
)

const maxTaskAuditRequestBytes = 1 << 20

type taskAuditResponse struct {
	*db.TaskAudit
	History []db.TaskAuditEvent `json:"history"`
}

func writeTaskAuditError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrTaskAuditInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrTaskAuditNotFound), errors.Is(err, db.ErrTaskAuditCheckNotFound),
		errors.Is(err, db.ErrTaskAuditResultNotFound), errors.Is(err, db.ErrTaskAuditArtifactNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrTaskAuditPhase), errors.Is(err, db.ErrTaskAuditCompletion), errors.Is(err, db.ErrTaskAuditImportConflict):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) taskAuditTask(w http.ResponseWriter, r *http.Request) (int64, bool) {
	task, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "task not found")
		return 0, false
	}
	taskID, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad task id")
		return 0, false
	}
	return taskID, true
}

func decodeTaskAuditRequest(w http.ResponseWriter, r *http.Request, request any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxTaskAuditRequestBytes)
	if err := decode(r, request); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "Слишком большой размер запроса")
		} else {
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return false
	}
	return true
}

func (s *Server) getTaskAudit(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	audit, err := s.m.PG().GetTaskAudit(taskID)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	history, err := s.m.PG().ListTaskAuditEvents(taskID, nil, 200)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, taskAuditResponse{TaskAudit: audit, History: history})
}

func (s *Server) createTaskAuditCheck(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	var request db.TaskAuditCheckInput
	if !decodeTaskAuditRequest(w, r, &request) {
		return
	}
	check, err := s.m.PG().CreateTaskAuditCheck(taskID, request)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, check)
}

func (s *Server) updateTaskAuditCheck(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	checkID, ok := pathInt(r, "checkID")
	if !ok || checkID <= 0 {
		writeErr(w, http.StatusBadRequest, "bad check id")
		return
	}
	var request db.TaskAuditCheckPatch
	if !decodeTaskAuditRequest(w, r, &request) {
		return
	}
	check, err := s.m.PG().UpdateTaskAuditCheck(taskID, checkID, request)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, check)
}

func (s *Server) deleteTaskAuditCheck(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	checkID, ok := pathInt(r, "checkID")
	if !ok || checkID <= 0 {
		writeErr(w, http.StatusBadRequest, "bad check id")
		return
	}
	if err := s.m.PG().DeleteTaskAuditCheck(taskID, checkID); err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": checkID})
}

func (s *Server) transitionTaskAudit(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	var request struct {
		Phase string `json:"phase"`
	}
	if !decodeTaskAuditRequest(w, r, &request) {
		return
	}
	audit, err := s.m.PG().TransitionTaskAudit(taskID, request.Phase)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, audit)
}

func (s *Server) reopenTaskAuditCheck(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	checkID, ok := pathInt(r, "checkID")
	if !ok || checkID <= 0 {
		writeErr(w, http.StatusBadRequest, "bad check id")
		return
	}
	var request struct {
		Reason string `json:"reason"`
	}
	if !decodeTaskAuditRequest(w, r, &request) {
		return
	}
	// An audit finalized by an older build has no saved Markdown yet.
	state, err := s.m.PG().GetTaskAudit(taskID)
	if err == nil && state.CompletedAt != nil {
		var found bool
		_, found, err = s.m.PG().PublishedTaskAuditReport(taskID)
		if err == nil && !found {
			task, ok := s.m.Task(r.PathValue("id"))
			if !ok {
				writeErr(w, 404, "task not found")
				return
			}
			_, _, err = s.renderTaskReport(task, false)
		}
	}
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	audit, err := s.m.PG().ReopenTaskAuditCheck(taskID, checkID, request.Reason)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, audit)
}

func (s *Server) acceptTaskAuditGap(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	checkID, ok := pathInt(r, "checkID")
	if !ok || checkID <= 0 {
		writeErr(w, http.StatusBadRequest, "bad check id")
		return
	}
	var request struct {
		Reason string `json:"reason"`
	}
	if !decodeTaskAuditRequest(w, r, &request) {
		return
	}
	check, err := s.m.PG().AcceptTaskAuditGap(taskID, checkID, request.Reason)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, check)
}

func (s *Server) selectTaskAuditResult(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	checkID, err := strconv.ParseInt(r.PathValue("checkID"), 10, 64)
	if err != nil || checkID <= 0 {
		writeErr(w, 400, "Некорректный идентификатор проверки")
		return
	}
	var input struct {
		ResultID int64 `json:"result_id"`
	}
	if !decodeTaskAuditRequest(w, r, &input) {
		return
	}
	check, err := s.m.PG().SelectTaskAuditResult(taskID, checkID, input.ResultID)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, check)
}

func (s *Server) completeTaskAudit(w http.ResponseWriter, r *http.Request) {
	task, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	audit, _, err := s.renderTaskReport(task, true)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, audit)
}
