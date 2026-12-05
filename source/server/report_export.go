package server

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
)

func setReportDownload(w http.ResponseWriter, mediaType, filename string) {
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func serveReportExport(w http.ResponseWriter, r *http.Request, name, markdown string, findings []db.FindingReportEntry, zipped bool) {
	if !zipped {
		setReportDownload(w, "text/markdown; charset=utf-8", name+".md")
		_, _ = w.Write([]byte(markdown))
		return
	}
	file, err := os.CreateTemp("", "artex-report-*.zip")
	if err != nil {
		writeErr(w, 500, "Не удалось создать файл отчёта")
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := report.WriteReportZIP(file, markdown, findings); err != nil {
		writeErr(w, 500, "Не удалось собрать архив отчёта")
		return
	}
	if _, err := file.Seek(0, 0); err != nil {
		writeErr(w, 500, "Не удалось прочитать архив отчёта")
		return
	}
	setReportDownload(w, "application/zip", name+".zip")
	http.ServeContent(w, r, name+".zip", time.Time{}, file)
}
