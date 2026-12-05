package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	TaskAuditOutcomeNoDeviation     = "no_deviation"
	TaskAuditOutcomeDeviationFound  = "deviation_found"
	TaskAuditOutcomeExecutionFailed = "execution_failed"
	TaskAuditOutcomeNotPerformed    = "not_performed"

	TaskAuditStanceSupports    = "supports"
	TaskAuditStanceContradicts = "contradicts"
	TaskAuditStanceHypothesis  = "hypothesis"

	MaxTaskAuditArtifactBytes      = 5 << 20
	MaxTaskAuditImportObservations = 20
	MaxTaskAuditVersionRunes       = 128
	MaxTaskAuditRunIDRunes         = 256
	MaxTaskAuditExternalIDRunes    = 512
)

var (
	ErrTaskAuditImportConflict   = errors.New("imported task audit result conflicts with existing result")
	ErrTaskAuditResultNotFound   = errors.New("task audit result not found")
	ErrTaskAuditArtifactNotFound = errors.New("task audit artifact not found")
)

type TaskAuditArtifactInput struct {
	Name          string `json:"name"`
	MediaType     string `json:"media_type"`
	ContentBase64 string `json:"content_base64"`
	SHA256        string `json:"sha256,omitempty"`
	SizeBytes     int64  `json:"size_bytes,omitempty"`
}

type TaskAuditObservationInput struct {
	Stance        string                 `json:"stance"`
	Observation   string                 `json:"observation"`
	Basis         string                 `json:"basis"`
	ArtifactBasis string                 `json:"artifact_basis"`
	Artifact      TaskAuditArtifactInput `json:"artifact"`
}

type TaskAuditImportInput struct {
	CheckID          int64                       `json:"check_id"`
	Source           string                      `json:"source"`
	ExternalResultID string                      `json:"external_result_id"`
	RunID            string                      `json:"run_id"`
	AppVersion       string                      `json:"app_version"`
	TestRole         string                      `json:"test_role"`
	Outcome          string                      `json:"outcome"`
	Conclusion       string                      `json:"conclusion"`
	CheckBasis       string                      `json:"check_basis"`
	RunBasis         string                      `json:"run_basis"`
	Observations     []TaskAuditObservationInput `json:"observations"`
}

type TaskAuditArtifact struct {
	TaskID    int64     `json:"task_id"`
	SHA256    string    `json:"sha256"`
	Name      string    `json:"name"`
	MediaType string    `json:"media_type"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

type TaskAuditObservation struct {
	ID             int64                 `json:"id"`
	ResultID       int64                 `json:"result_id"`
	Stance         string                `json:"stance"`
	Observation    string                `json:"observation"`
	Basis          string                `json:"basis"`
	ArtifactSHA256 string                `json:"artifact_sha256"`
	ArtifactBasis  string                `json:"artifact_basis"`
	CreatedAt      time.Time             `json:"created_at"`
	EvidenceRef    *TaskAuditEvidenceRef `json:"evidence_ref,omitempty"`
	Artifact       *TaskAuditArtifact    `json:"artifact,omitempty"`
}

type TaskAuditResult struct {
	Selected         bool                   `json:"selected"`
	ID               int64                  `json:"id"`
	TaskID           int64                  `json:"task_id"`
	AttemptID        int64                  `json:"attempt_id"`
	CheckID          int64                  `json:"check_id"`
	CheckTitle       string                 `json:"check_title"`
	WSTGID           string                 `json:"wstg_id"`
	Conclusion       string                 `json:"conclusion"`
	CheckBasis       string                 `json:"check_basis"`
	CreatedAt        time.Time              `json:"created_at"`
	IsCurrentVersion bool                   `json:"is_current_version"`
	Observations     []TaskAuditObservation `json:"observations"`
}

type TaskAuditAttempt struct {
	ID               int64           `json:"id"`
	TaskID           int64           `json:"task_id"`
	CheckID          int64           `json:"check_id"`
	Source           string          `json:"source"`
	ExternalResultID string          `json:"external_result_id"`
	RunID            string          `json:"run_id"`
	AppVersion       string          `json:"app_version"`
	TestRole         string          `json:"test_role"`
	Outcome          string          `json:"outcome"`
	Basis            string          `json:"basis"`
	CreatedAt        time.Time       `json:"created_at"`
	IsCurrentVersion bool            `json:"is_current_version"`
	Result           TaskAuditResult `json:"result"`
}

type TaskAuditJournalFilter struct {
	BeforeID    int64
	Outcome     string
	CurrentOnly bool
	Paged       bool
	SummaryOnly bool
	AttemptID   *int64
	ResultID    *int64
	Limit       int
}

type TaskAuditCheckSummary struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

type TaskAuditJournal struct {
	NextBefore        int64                   `json:"next_before,omitempty"`
	Matching          int                     `json:"matching"`
	ArtifactCount     int                     `json:"artifact_count"`
	OutcomeCounts     map[string]int          `json:"outcome_counts,omitempty"`
	UnperformedChecks []TaskAuditCheckSummary `json:"unperformed_checks"`
	TaskID            int64                   `json:"task_id"`
	CurrentAppVersion string                  `json:"current_app_version"`
	Attempts          []TaskAuditAttempt      `json:"attempts"`
	Artifacts         []TaskAuditArtifact     `json:"artifacts"`
}

type TaskAuditImportResult struct {
	Attempt        TaskAuditAttempt `json:"attempt"`
	Idempotent     bool             `json:"idempotent"`
	ArtifactSHA256 []string         `json:"artifact_sha256"`
}

type TaskAuditArtifactContent struct {
	Artifact TaskAuditArtifact `json:"artifact"`
	Content  []byte            `json:"content"`
}

func validTaskAuditOutcome(outcome string) bool {
	switch outcome {
	case TaskAuditOutcomeNoDeviation, TaskAuditOutcomeDeviationFound,
		TaskAuditOutcomeExecutionFailed, TaskAuditOutcomeNotPerformed:
		return true
	default:
		return false
	}
}

func validTaskAuditStance(stance string) bool {
	return stance == TaskAuditStanceSupports || stance == TaskAuditStanceContradicts || stance == TaskAuditStanceHypothesis
}

func normalizeTaskAuditArtifact(input TaskAuditArtifactInput) (TaskAuditArtifactInput, []byte, error) {
	encoded := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, input.ContentBase64)
	content, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return input, nil, fmt.Errorf("%w: артефакт должен содержать корректный base64", ErrTaskAuditInvalid)
	}
	if len(content) == 0 || len(content) > MaxTaskAuditArtifactBytes {
		return input, nil, fmt.Errorf("%w: размер артефакта должен быть от 1 байта до %d МиБ", ErrTaskAuditInvalid, MaxTaskAuditArtifactBytes>>20)
	}
	hash := sha256.Sum256(content)
	input.SHA256 = hex.EncodeToString(hash[:])
	input.SizeBytes = int64(len(content))
	input.ContentBase64 = base64.StdEncoding.EncodeToString(content)
	input.Name = strings.TrimSpace(input.Name)
	input.MediaType = strings.TrimSpace(input.MediaType)
	if input.Name == "" {
		input.Name = "artifact-" + input.SHA256[:12] + ".bin"
	}
	if input.MediaType == "" {
		input.MediaType = "application/octet-stream"
	} else {
		mediaType, _, err := mime.ParseMediaType(input.MediaType)
		if err != nil {
			return input, nil, fmt.Errorf("%w: некорректный MIME-тип артефакта", ErrTaskAuditInvalid)
		}
		input.MediaType = mediaType
	}
	if utf8.RuneCountInString(input.Name) > 500 || utf8.RuneCountInString(input.MediaType) > 200 {
		return input, nil, fmt.Errorf("%w: слишком длинное имя или MIME-тип артефакта", ErrTaskAuditInvalid)
	}
	return input, content, nil
}

func normalizeTaskAuditImport(input TaskAuditImportInput) (TaskAuditImportInput, string, error) {
	input.Source = strings.TrimSpace(input.Source)
	if input.Source == "" {
		input.Source = "manual"
	}
	if input.Source == planResultSource {
		return input, "", fmt.Errorf("%w: источник зарезервирован для результатов плана", ErrTaskAuditInvalid)
	}
	input.ExternalResultID = strings.TrimSpace(input.ExternalResultID)
	input.RunID = strings.TrimSpace(input.RunID)
	input.AppVersion = strings.TrimSpace(input.AppVersion)
	input.TestRole = strings.TrimSpace(input.TestRole)
	input.Outcome = strings.TrimSpace(input.Outcome)
	input.Conclusion = strings.TrimSpace(input.Conclusion)
	input.CheckBasis = strings.TrimSpace(input.CheckBasis)
	input.RunBasis = strings.TrimSpace(input.RunBasis)
	if input.CheckID <= 0 || input.ExternalResultID == "" || input.RunID == "" || input.AppVersion == "" || input.TestRole == "" {
		return input, "", fmt.Errorf("%w: check_id, external_result_id, run_id, app_version и test_role обязательны", ErrTaskAuditInvalid)
	}
	if input.Conclusion == "" || input.CheckBasis == "" || input.RunBasis == "" {
		return input, "", fmt.Errorf("%w: вывод и основания связей с проверкой и запуском обязательны", ErrTaskAuditInvalid)
	}
	if utf8.RuneCountInString(input.Source) > 100 || utf8.RuneCountInString(input.ExternalResultID) > MaxTaskAuditExternalIDRunes ||
		utf8.RuneCountInString(input.RunID) > MaxTaskAuditRunIDRunes || utf8.RuneCountInString(input.AppVersion) > MaxTaskAuditVersionRunes ||
		utf8.RuneCountInString(input.TestRole) > 200 {
		return input, "", fmt.Errorf("%w: превышена длина идентификатора запуска, версии или роли", ErrTaskAuditInvalid)
	}
	if utf8.RuneCountInString(input.Conclusion) > MaxTaskAuditResultRunes ||
		utf8.RuneCountInString(input.CheckBasis) > MaxTaskAuditReasonRunes || utf8.RuneCountInString(input.RunBasis) > MaxTaskAuditReasonRunes {
		return input, "", fmt.Errorf("%w: слишком длинный вывод или основание", ErrTaskAuditInvalid)
	}
	if !validTaskAuditOutcome(input.Outcome) {
		return input, "", fmt.Errorf("%w: неизвестный исход проверки %q", ErrTaskAuditInvalid, input.Outcome)
	}
	requiresEvidence := input.Outcome == TaskAuditOutcomeNoDeviation || input.Outcome == TaskAuditOutcomeDeviationFound
	if requiresEvidence && len(input.Observations) == 0 {
		return input, "", fmt.Errorf("%w: выполненная проверка требует хотя бы одно наблюдение", ErrTaskAuditInvalid)
	}
	if len(input.Observations) > MaxTaskAuditImportObservations {
		return input, "", fmt.Errorf("%w: допускается не более %d наблюдений", ErrTaskAuditInvalid, MaxTaskAuditImportObservations)
	}
	for i := range input.Observations {
		observation := &input.Observations[i]
		observation.Stance = strings.TrimSpace(observation.Stance)
		observation.Observation = strings.TrimSpace(observation.Observation)
		observation.Basis = strings.TrimSpace(observation.Basis)
		observation.ArtifactBasis = strings.TrimSpace(observation.ArtifactBasis)
		if !validTaskAuditStance(observation.Stance) {
			return input, "", fmt.Errorf("%w: неизвестное отношение наблюдения %q", ErrTaskAuditInvalid, observation.Stance)
		}
		if observation.Observation == "" || observation.Basis == "" || observation.ArtifactBasis == "" {
			return input, "", fmt.Errorf("%w: наблюдение %d и основания его связей обязательны", ErrTaskAuditInvalid, i+1)
		}
		if utf8.RuneCountInString(observation.Observation) > MaxTaskAuditResultRunes ||
			utf8.RuneCountInString(observation.Basis) > MaxTaskAuditReasonRunes || utf8.RuneCountInString(observation.ArtifactBasis) > MaxTaskAuditReasonRunes {
			return input, "", fmt.Errorf("%w: слишком длинное наблюдение или основание", ErrTaskAuditInvalid)
		}
		artifact, _, err := normalizeTaskAuditArtifact(observation.Artifact)
		if err != nil {
			return input, "", err
		}
		observation.Artifact = artifact
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return input, "", err
	}
	digest := sha256.Sum256(raw)
	return input, hex.EncodeToString(digest[:]), nil
}

func (d *DB) ImportTaskAuditResult(taskID int64, input TaskAuditImportInput) (*TaskAuditImportResult, error) {
	normalized, importHash, err := normalizeTaskAuditImport(input)
	if err != nil {
		return nil, err
	}
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	audit, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return nil, err
	}
	var existingID int64
	var existingHash string
	err = tx.QueryRow(`SELECT id, import_hash FROM task_audit_attempts
WHERE task_id=$1 AND source=$2 AND external_result_id=$3`, taskID, normalized.Source, normalized.ExternalResultID).
		Scan(&existingID, &existingHash)
	if err == nil {
		if existingHash != importHash {
			return nil, fmt.Errorf("%w: %s/%s", ErrTaskAuditImportConflict, normalized.Source, normalized.ExternalResultID)
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return d.getTaskAuditImportResult(taskID, existingID, true, normalized.Observations)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if audit.CompletedAt != nil || audit.Phase == TaskAuditPhaseReview {
		return nil, fmt.Errorf("%w: для добавления вывода повторно откройте проверку", ErrTaskAuditPhase)
	}
	if audit.CurrentAppVersion == "" {
		if err := changeAuditVersionTx(tx, audit, normalized.AppVersion, "Установлено при первом импорте результата"); err != nil {
			return nil, err
		}
	}
	check, err := getTaskAuditCheckTx(tx, taskID, normalized.CheckID, true)
	if err != nil {
		return nil, err
	}
	artifactSet := map[string]bool{}
	for _, observation := range normalized.Observations {
		artifact := observation.Artifact
		if _, err := tx.Exec(`INSERT INTO task_audit_artifacts(
task_id, sha256, name, media_type, size_bytes, content_base64)
VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (task_id,sha256) DO NOTHING`,
			taskID, artifact.SHA256, artifact.Name, artifact.MediaType, artifact.SizeBytes, artifact.ContentBase64); err != nil {
			return nil, err
		}
		var storedContent string
		if err := tx.QueryRow(`SELECT content_base64 FROM task_audit_artifacts WHERE task_id=$1 AND sha256=$2`, taskID, artifact.SHA256).Scan(&storedContent); err != nil {
			return nil, err
		}
		if storedContent != artifact.ContentBase64 {
			return nil, fmt.Errorf("%w: содержимое хэша %s не совпадает", ErrTaskAuditImportConflict, artifact.SHA256)
		}
		artifactSet[artifact.SHA256] = true
	}
	var attemptID int64
	if err := tx.QueryRow(`INSERT INTO task_audit_attempts(
task_id, check_id, source, external_result_id, import_hash, run_id, app_version, test_role, outcome, basis)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, taskID, normalized.CheckID, normalized.Source,
		normalized.ExternalResultID, importHash, normalized.RunID, normalized.AppVersion, normalized.TestRole,
		normalized.Outcome, normalized.RunBasis).Scan(&attemptID); err != nil {
		return nil, err
	}
	var resultID int64
	if err := tx.QueryRow(`INSERT INTO task_audit_results(task_id, attempt_id, check_id, conclusion, check_basis,check_title,wstg_id)
VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, taskID, attemptID, normalized.CheckID, normalized.Conclusion, normalized.CheckBasis, check.Title, check.WSTGID).Scan(&resultID); err != nil {
		return nil, err
	}
	for _, observation := range normalized.Observations {
		if _, err := tx.Exec(`INSERT INTO task_audit_observations(
task_id, result_id, stance, observation, basis, artifact_sha256, artifact_basis)
VALUES ($1,$2,$3,$4,$5,$6,$7)`, taskID, resultID, observation.Stance, observation.Observation,
			observation.Basis, observation.Artifact.SHA256, observation.ArtifactBasis); err != nil {
			return nil, err
		}
	}
	performed := normalized.Outcome == TaskAuditOutcomeNoDeviation || normalized.Outcome == TaskAuditOutcomeDeviationFound
	if performed && normalized.AppVersion == audit.CurrentAppVersion && canSelectAuditResult(check) {
		if _, err := selectAuditResultTx(tx, check, resultID, audit.CurrentAppVersion); err != nil {
			return nil, err
		}
	}
	hashes := make([]string, 0, len(artifactSet))
	for hash := range artifactSet {
		hashes = append(hashes, hash)
	}
	sort.Strings(hashes)
	if err := recordTaskAuditEventTx(tx, taskID, &normalized.CheckID, "result_imported", normalized.RunID, nil, map[string]any{
		"attempt_id": attemptID, "result_id": resultID, "external_result_id": normalized.ExternalResultID,
		"app_version": normalized.AppVersion, "artifact_sha256": hashes,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.getTaskAuditImportResult(taskID, attemptID, false, normalized.Observations)
}

func (d *DB) getTaskAuditImportResult(taskID, attemptID int64, idempotent bool, observations []TaskAuditObservationInput) (*TaskAuditImportResult, error) {
	journal, err := d.GetTaskAuditJournal(taskID, TaskAuditJournalFilter{AttemptID: &attemptID, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(journal.Attempts) != 1 {
		return nil, ErrTaskAuditResultNotFound
	}
	set := map[string]bool{}
	for _, observation := range observations {
		set[observation.Artifact.SHA256] = true
	}
	hashes := make([]string, 0, len(set))
	for hash := range set {
		hashes = append(hashes, hash)
	}
	sort.Strings(hashes)
	return &TaskAuditImportResult{Attempt: journal.Attempts[0], Idempotent: idempotent, ArtifactSHA256: hashes}, nil
}

func (d *DB) SetTaskAuditCurrentVersion(taskID int64, version, reason string) (*TaskAudit, error) {
	version = strings.TrimSpace(version)
	reason = strings.TrimSpace(reason)
	if version == "" || utf8.RuneCountInString(version) > MaxTaskAuditVersionRunes || utf8.RuneCountInString(reason) > MaxTaskAuditReasonRunes {
		return nil, fmt.Errorf("%w: укажите текущую версию приложения", ErrTaskAuditInvalid)
	}
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	audit, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return nil, err
	}
	if err := changeAuditVersionTx(tx, audit, version, reason); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetTaskAudit(taskID)
}

func (d *DB) TaskAuditArtifactContent(taskID int64, hash string) (*TaskAuditArtifactContent, error) {
	return d.TaskAuditArtifactContentContext(context.Background(), taskID, hash)
}

func (d *DB) TaskAuditArtifactContentContext(ctx context.Context, taskID int64, hash string) (*TaskAuditArtifactContent, error) {
	hash = strings.ToLower(strings.TrimSpace(hash))
	var result TaskAuditArtifactContent
	var encoded string
	err := d.QueryRowContext(ctx, `SELECT task_id, sha256, name, media_type, size_bytes, content_base64, created_at
FROM task_audit_artifacts WHERE task_id=$1 AND sha256=$2`, taskID, hash).Scan(
		&result.Artifact.TaskID, &result.Artifact.SHA256, &result.Artifact.Name, &result.Artifact.MediaType,
		&result.Artifact.SizeBytes, &encoded, &result.Artifact.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTaskAuditArtifactNotFound
	}
	if err != nil {
		return nil, err
	}
	result.Content, err = base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(result.Content)
	if hex.EncodeToString(digest[:]) != hash || int64(len(result.Content)) != result.Artifact.SizeBytes {
		return nil, fmt.Errorf("%w: сохранённый артефакт не прошёл проверку SHA-256", ErrTaskAuditInvalid)
	}
	return &result, nil
}
