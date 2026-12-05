package server

import (
	"errors"
	"mime"
	"net/http"
	"strconv"

	"github.com/Autumn-27/artex/db"
)

const maxTaskAuditImportBytes = 32 << 20

func (s *Server) getTaskAuditJournal(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	filter := db.TaskAuditJournalFilter{Outcome: q.Get("outcome"), CurrentOnly: q.Get("current") == "1", SummaryOnly: q.Get("summary") == "1"}
	if q.Has("limit") || q.Has("before") || filter.Outcome != "" || filter.CurrentOnly {
		filter.Paged = true
		filter.Limit = 50
		var err error
		if q.Has("limit") {
			filter.Limit, err = strconv.Atoi(q.Get("limit"))
			if err != nil || filter.Limit < 1 || filter.Limit > 200 {
				writeErr(w, 400, "Размер страницы должен быть от 1 до 200")
				return
			}
		}
		if q.Has("before") {
			filter.BeforeID, err = strconv.ParseInt(q.Get("before"), 10, 64)
			if err != nil || filter.BeforeID <= 0 {
				writeErr(w, 400, "Некорректный курсор журнала")
				return
			}
		}
	}
	journal, err := s.m.PG().GetTaskAuditJournal(taskID, filter)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, journal)
}

func (s *Server) importTaskAuditResult(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTaskAuditImportBytes)
	var request db.TaskAuditImportInput
	if err := decode(r, &request); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "Слишком большой импортируемый результат")
		} else {
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	result, err := s.m.PG().ImportTaskAuditResult(taskID, request)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	status := http.StatusCreated
	if result.Idempotent {
		status = http.StatusOK
	}
	writeJSON(w, status, result)
}

func (s *Server) getTaskAuditTraceGraph(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	var resultID *int64
	if raw := r.URL.Query().Get("result_id"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "bad result id")
			return
		}
		resultID = &parsed
	}
	graph, err := s.m.PG().GetTaskAuditTraceGraph(taskID, resultID)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, graph)
}

func (s *Server) updateTaskAuditContext(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	var request struct {
		CurrentAppVersion string `json:"current_app_version"`
		Reason            string `json:"reason"`
	}
	if !decodeTaskAuditRequest(w, r, &request) {
		return
	}
	audit, err := s.m.PG().SetTaskAuditCurrentVersion(taskID, request.CurrentAppVersion, request.Reason)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, audit)
}

func (s *Server) auditEvidenceNode(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("nodeID"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "Некорректный идентификатор узла")
		return
	}
	n, err := t.Store.GetNode(id)
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	if n == nil {
		writeErr(w, 404, "Узел не найден в этой задаче")
		return
	}
	writeJSON(w, http.StatusOK, n)
}

func (s *Server) downloadTaskAuditArtifact(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.taskAuditTask(w, r)
	if !ok {
		return
	}
	artifact, err := s.m.PG().TaskAuditArtifactContent(taskID, r.PathValue("sha256"))
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": artifact.Artifact.Name})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", artifact.Artifact.MediaType)
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Content-Length", strconv.Itoa(len(artifact.Content)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(artifact.Content)
}
