package server

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
)

const findingReportsPath = "/api/exploration/findings"

func (s *Server) registerFindingReports(mux *http.ServeMux) {
	mux.HandleFunc("GET "+findingReportsPath+"/export", s.findingsExport)
	mux.HandleFunc("GET "+findingReportsPath+"/{id}/report-details", s.findingReportDetails)
	mux.HandleFunc("PUT "+findingReportsPath+"/{id}/report-details", s.findingReportDetails)
	mux.HandleFunc("GET "+findingReportsPath+"/regression-templates", s.findingRegressionTemplates)
	mux.HandleFunc("POST "+findingReportsPath+"/regression-templates", s.saveFindingRegressionTemplate)
}

func (s *Server) findingReportDetails(w http.ResponseWriter, r *http.Request) {
	edit := r.Method == http.MethodPut
	id, ok := s.findingContextAccess(w, r, edit)
	if !ok {
		return
	}
	var details db.FindingReportDetails
	var err error
	if edit {
		var input struct {
			db.FindingReportDetails
			ExpectedEvidenceVersion *int64 `json:"expected_evidence_version"`
		}
		if !decodeTaskAuditRequest(w, r, &input) {
			return
		}
		details, err = report.NormalizeFindingReport(input.FindingReportDetails)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		details, err = s.m.pg.SaveFindingReportDetails(r.Context(), id, details, input.ExpectedEvidenceVersion)
	} else {
		details, err = s.m.pg.FindingReportDetails(r.Context(), id)
	}
	switch {
	case errors.Is(err, db.ErrEvidenceConflict):
		writeErr(w, 409, "Доказательства изменились. Обновите карточку находки и проверьте пояснение.")
	case errors.Is(err, sql.ErrNoRows):
		writeErr(w, 404, "Находка не найдена")
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, details)
	}
}

func (s *Server) findingRegressionTemplates(w http.ResponseWriter, r *http.Request) {
	rows, err := s.m.pg.FindingRegressionTemplates(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, rows)
}

func (s *Server) saveFindingRegressionTemplate(w http.ResponseWriter, r *http.Request) {
	var input struct {
		db.FindingRegressionTemplate
		Preview bool `json:"preview"`
	}
	if !decodeTaskAuditRequest(w, r, &input) {
		return
	}
	row := input.FindingRegressionTemplate
	row.ID = 0
	row.Name = report.ArtifactSafeText(row.Name, 120)
	var err error
	row.RegressionTest, err = report.NormalizeRegressionTest(row.RegressionTest)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if row.Name == "" || row.Verification == "" {
		writeErr(w, 400, "Укажите название шаблона и способ проверки исправления")
		return
	}
	if input.Preview {
		writeJSON(w, 200, row)
		return
	}
	row, err = s.m.pg.SaveFindingRegressionTemplate(r.Context(), row)
	if errors.Is(err, db.ErrRegressionTemplateName) {
		writeErr(w, 409, "Шаблон с этим названием уже существует. Выберите другое название.")
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, row)
}

func (s *Server) exportTaskReport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("task") == "" {
		writeErr(w, 400, "Укажите задачу для экспорта отчёта")
		return
	}
	task := s.m.ResolveTask(q.Get("task"))
	if task == nil {
		writeErr(w, 404, "Задача не найдена")
		return
	}
	taskID, err := parseTaskID(task.ID)
	if err != nil {
		writeErr(w, 400, "Некорректный идентификатор задачи")
		return
	}
	format := q.Get("format")
	if format != "md" && format != "zip" {
		writeErr(w, 400, "Выберите формат Markdown или ZIP")
		return
	}
	var revision *int64
	name := fmt.Sprintf("report-task-%d", taskID)
	if q.Has("revision") {
		value, err := strconv.ParseInt(q.Get("revision"), 10, 64)
		if err != nil || value <= 0 {
			writeErr(w, 400, "Некорректная версия отчёта")
			return
		}
		revision = &value
		name += fmt.Sprintf("-r%d", value)
	}
	data, err := s.m.pg.TaskAuditExport(taskID, revision)
	if errors.Is(err, db.ErrLegacyAuditExport) {
		writeErr(w, 409, "У этой версии отчёта нет структурированных данных. Экспортируйте текущий отчёт задачи.")
		return
	}
	if err != nil {
		writeTaskAuditError(w, err)
		return
	}
	rows := report.PortableFindings(data.ReportFindings)
	zipped := format == "zip"
	serveReportExport(w, r, name, report.TaskExportMarkdown(data, rows, zipped), rows, zipped)
}
