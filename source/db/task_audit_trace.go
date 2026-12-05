package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
)

type TaskAuditTraceNode struct {
	EvidenceRef      *TaskAuditEvidenceRef `json:"evidence_ref,omitempty"`
	ID               string                `json:"id"`
	Kind             string                `json:"kind"`
	Label            string                `json:"label"`
	State            string                `json:"state"`
	RefID            int64                 `json:"ref_id,omitempty"`
	RunID            string                `json:"run_id,omitempty"`
	AppVersion       string                `json:"app_version,omitempty"`
	TestRole         string                `json:"test_role,omitempty"`
	IsCurrentVersion bool                  `json:"is_current_version"`
	Stance           string                `json:"stance,omitempty"`
	SHA256           string                `json:"sha256,omitempty"`
	MediaType        string                `json:"media_type,omitempty"`
	SizeBytes        int64                 `json:"size_bytes,omitempty"`
}

type TaskAuditTraceEdge struct {
	ID        string `json:"id"`
	Source    string `json:"source"`
	Target    string `json:"target"`
	Relation  string `json:"relation"`
	Rationale string `json:"rationale"`
}

type TaskAuditTraceGraph struct {
	TaskID            int64                  `json:"task_id"`
	CurrentAppVersion string                 `json:"current_app_version"`
	Nodes             []TaskAuditTraceNode   `json:"nodes"`
	Edges             []TaskAuditTraceEdge   `json:"edges"`
	Supporting        []TaskAuditObservation `json:"supporting"`
	Contradicting     []TaskAuditObservation `json:"contradicting"`
	Hypotheses        []TaskAuditObservation `json:"hypotheses"`
	ResultIDs         []int64                `json:"result_ids"`
}

func (d *DB) GetTaskAuditJournal(taskID int64, filter TaskAuditJournalFilter) (*TaskAuditJournal, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	audit, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return nil, err
	}
	journal, err := readTaskAuditJournalTx(tx, audit, filter)
	if err != nil {
		return nil, err
	}
	return journal, tx.Commit()
}

func readTaskAuditJournalTotals(tx *sql.Tx, j *TaskAuditJournal, filter TaskAuditJournalFilter) error {
	if err := tx.QueryRow(`SELECT count(DISTINCT artifact_sha256) FROM task_audit_observations WHERE task_id=$1`, j.TaskID).Scan(&j.ArtifactCount); err != nil {
		return err
	}
	if !filter.Paged {
		return nil
	}
	rows, err := tx.Query(`SELECT outcome,(app_version=$2 AND $2<>''),count(*) FROM task_audit_attempts WHERE task_id=$1 GROUP BY 1,2`, j.TaskID, j.CurrentAppVersion)
	if err != nil {
		return err
	}
	defer rows.Close()
	j.OutcomeCounts = map[string]int{}
	for rows.Next() {
		var outcome string
		var current bool
		var n int
		if err := rows.Scan(&outcome, &current, &n); err != nil {
			return err
		}
		j.OutcomeCounts[outcome] += n
		if (filter.Outcome == "" || filter.Outcome == outcome) && (!filter.CurrentOnly || current) {
			j.Matching += n
		}
	}
	return rows.Err()
}

func readTaskAuditJournalTx(tx *sql.Tx, audit *taskAuditRow, filter TaskAuditJournalFilter) (*TaskAuditJournal, error) {
	taskID := audit.TaskID
	if filter.Paged && (filter.Limit < 1 || filter.Limit > 200) {
		return nil, fmt.Errorf("%w: размер страницы должен быть от 1 до 200", ErrTaskAuditInvalid)
	}
	var attemptID, resultID int64
	if filter.AttemptID != nil {
		attemptID = *filter.AttemptID
	}
	if filter.ResultID != nil {
		resultID = *filter.ResultID
	}
	journal := &TaskAuditJournal{TaskID: taskID, CurrentAppVersion: audit.CurrentAppVersion,
		Attempts: []TaskAuditAttempt{}, Artifacts: []TaskAuditArtifact{}}
	journal.UnperformedChecks = []TaskAuditCheckSummary{}
	if filter.AttemptID == nil && filter.ResultID == nil {
		rows, err := tx.Query(`SELECT c.id,c.title FROM task_audit_checks c WHERE c.task_id=$1 AND c.status<>'not_applicable' AND NOT EXISTS (SELECT FROM task_audit_attempts a WHERE a.task_id=c.task_id AND a.check_id=c.id AND a.app_version=$2 AND a.outcome<>'not_performed') ORDER BY c.position,c.id`, taskID, audit.CurrentAppVersion)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var check TaskAuditCheckSummary
			if err := rows.Scan(&check.ID, &check.Title); err != nil {
				rows.Close()
				return nil, err
			}
			journal.UnperformedChecks = append(journal.UnperformedChecks, check)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	limit := filter.Limit
	if filter.Paged {
		limit++
	}
	if filter.Paged || filter.SummaryOnly {
		if err := readTaskAuditJournalTotals(tx, journal, filter); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query(`SELECT
a.id, a.task_id, a.check_id, a.source, a.external_result_id, a.run_id,
a.app_version, a.test_role, a.outcome, a.basis, a.created_at,
r.id, r.conclusion, r.check_basis, r.created_at, COALESCE(r.check_title,c.title), COALESCE(r.wstg_id,c.wstg_id), COALESCE(c.selected_result_id=r.id,false)
FROM task_audit_attempts a
JOIN task_audit_results r ON r.attempt_id=a.id AND r.task_id=a.task_id
JOIN task_audit_checks c ON c.id=a.check_id AND c.task_id=a.task_id
WHERE a.task_id=$1 AND ($2=0 OR a.id=$2) AND ($3=0 OR r.id=$3)
AND ($5::bigint=0 OR a.id<$5) AND ($6::text='' OR a.outcome=$6)
AND (NOT $7::boolean OR (a.app_version=$8 AND $8<>''))
ORDER BY a.id DESC LIMIT NULLIF($4::bigint,0)`, taskID, attemptID, resultID, limit, filter.BeforeID, filter.Outcome, filter.CurrentOnly, audit.CurrentAppVersion)
	if err != nil {
		return nil, err
	}
	resultIndex := map[int64]int{}
	resultIDs := []int64{}
	for rows.Next() {
		var attempt TaskAuditAttempt
		var result TaskAuditResult
		if err := rows.Scan(&attempt.ID, &attempt.TaskID, &attempt.CheckID, &attempt.Source, &attempt.ExternalResultID,
			&attempt.RunID, &attempt.AppVersion, &attempt.TestRole, &attempt.Outcome, &attempt.Basis, &attempt.CreatedAt,
			&result.ID, &result.Conclusion, &result.CheckBasis, &result.CreatedAt, &result.CheckTitle, &result.WSTGID, &result.Selected); err != nil {
			rows.Close()
			return nil, err
		}
		attempt.IsCurrentVersion = journal.CurrentAppVersion != "" && attempt.AppVersion == journal.CurrentAppVersion
		result.TaskID = attempt.TaskID
		result.AttemptID = attempt.ID
		result.CheckID = attempt.CheckID
		result.IsCurrentVersion = attempt.IsCurrentVersion
		result.Observations = []TaskAuditObservation{}
		attempt.Result = result
		resultIndex[result.ID] = len(journal.Attempts)
		resultIDs = append(resultIDs, result.ID)
		journal.Attempts = append(journal.Attempts, attempt)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if filter.Paged && len(journal.Attempts) > filter.Limit {
		journal.Attempts = journal.Attempts[:filter.Limit]
		resultIDs = resultIDs[:filter.Limit]
		journal.NextBefore = journal.Attempts[filter.Limit-1].ID
	}
	if len(resultIDs) == 0 || filter.SummaryOnly {
		return journal, nil
	}
	observationRows, err := tx.Query(`SELECT
o.id, o.result_id, o.stance, o.observation, o.basis, COALESCE(o.artifact_sha256,''), o.artifact_basis, o.created_at, o.evidence_ref,
COALESCE(a.name,''), COALESCE(a.media_type,''), COALESCE(a.size_bytes,0), COALESCE(a.created_at,o.created_at)
FROM task_audit_observations o
LEFT JOIN task_audit_artifacts a ON a.task_id=o.task_id AND a.sha256=o.artifact_sha256
WHERE o.task_id=$1 AND o.result_id=ANY($2::bigint[])
ORDER BY o.id`, taskID, resultIDs)
	if err != nil {
		return nil, err
	}
	defer observationRows.Close()
	artifactByHash := map[string]TaskAuditArtifact{}
	for observationRows.Next() {
		var observation TaskAuditObservation
		var ref []byte
		var artifact TaskAuditArtifact
		if err := observationRows.Scan(&observation.ID, &observation.ResultID, &observation.Stance,
			&observation.Observation, &observation.Basis, &observation.ArtifactSHA256, &observation.ArtifactBasis,
			&observation.CreatedAt, &ref, &artifact.Name,
			&artifact.MediaType, &artifact.SizeBytes, &artifact.CreatedAt); err != nil {
			return nil, err
		}
		if len(ref) > 0 {
			if err := json.Unmarshal(ref, &observation.EvidenceRef); err != nil {
				return nil, err
			}
		} else {
			artifact.TaskID = taskID
			artifact.SHA256 = observation.ArtifactSHA256
			observation.Artifact = &artifact
			artifactByHash[artifact.SHA256] = artifact
		}
		index, ok := resultIndex[observation.ResultID]
		if !ok {
			return nil, fmt.Errorf("audit observation %d references unloaded result %d", observation.ID, observation.ResultID)
		}
		journal.Attempts[index].Result.Observations = append(journal.Attempts[index].Result.Observations, observation)
	}
	if err := observationRows.Err(); err != nil {
		return nil, err
	}
	for _, artifact := range artifactByHash {
		journal.Artifacts = append(journal.Artifacts, artifact)
	}
	sort.Slice(journal.Artifacts, func(i, j int) bool { return journal.Artifacts[i].SHA256 < journal.Artifacts[j].SHA256 })
	return journal, nil
}

func (d *DB) GetTaskAuditTraceGraph(taskID int64, resultID *int64) (*TaskAuditTraceGraph, error) {
	journal, err := d.GetTaskAuditJournal(taskID, TaskAuditJournalFilter{ResultID: resultID})
	if err != nil {
		return nil, err
	}
	if resultID != nil && len(journal.Attempts) == 0 {
		return nil, ErrTaskAuditResultNotFound
	}
	graph := &TaskAuditTraceGraph{TaskID: taskID, CurrentAppVersion: journal.CurrentAppVersion,
		Nodes: []TaskAuditTraceNode{}, Edges: []TaskAuditTraceEdge{}, Supporting: []TaskAuditObservation{},
		Contradicting: []TaskAuditObservation{}, Hypotheses: []TaskAuditObservation{}, ResultIDs: []int64{}}
	nodeIndexes := map[string]int{}
	addNode := func(node TaskAuditTraceNode) {
		if _, exists := nodeIndexes[node.ID]; exists {
			return
		}
		nodeIndexes[node.ID] = len(graph.Nodes)
		graph.Nodes = append(graph.Nodes, node)
	}
	addEdge := func(edge TaskAuditTraceEdge) {
		graph.Edges = append(graph.Edges, edge)
	}
	for _, attempt := range journal.Attempts {
		result := attempt.Result
		resultNodeID := fmt.Sprintf("result:%d", result.ID)
		attemptNodeID := fmt.Sprintf("attempt:%d", attempt.ID)
		checkNodeID := fmt.Sprintf("check:%d", attempt.CheckID)
		checkLabel := result.CheckTitle
		if result.WSTGID != "" {
			checkLabel = result.WSTGID + " · " + checkLabel
		}
		addNode(TaskAuditTraceNode{ID: checkNodeID, Kind: "check", Label: checkLabel, State: "selected", RefID: attempt.CheckID})
		addNode(TaskAuditTraceNode{ID: attemptNodeID, Kind: "attempt", Label: attempt.RunID, State: attempt.Outcome,
			RefID: attempt.ID, RunID: attempt.RunID, AppVersion: attempt.AppVersion, TestRole: attempt.TestRole,
			IsCurrentVersion: attempt.IsCurrentVersion})
		addNode(TaskAuditTraceNode{ID: resultNodeID, Kind: "result", Label: result.Conclusion, State: attempt.Outcome,
			RefID: result.ID, RunID: attempt.RunID, AppVersion: attempt.AppVersion, TestRole: attempt.TestRole,
			IsCurrentVersion: attempt.IsCurrentVersion})
		addEdge(TaskAuditTraceEdge{ID: fmt.Sprintf("attempt:%d-produced-result:%d", attempt.ID, result.ID),
			Source: attemptNodeID, Target: resultNodeID, Relation: "produced", Rationale: attempt.Basis})
		addEdge(TaskAuditTraceEdge{ID: fmt.Sprintf("result:%d-verifies-check:%d", result.ID, attempt.CheckID),
			Source: resultNodeID, Target: checkNodeID, Relation: "verifies", Rationale: result.CheckBasis})
		graph.ResultIDs = append(graph.ResultIDs, result.ID)
		for _, observation := range result.Observations {
			observationNodeID := fmt.Sprintf("observation:%d", observation.ID)
			artifactNodeID := "artifact:" + observation.ArtifactSHA256
			addNode(TaskAuditTraceNode{ID: observationNodeID, Kind: "observation", Label: observation.Observation,
				State: observation.Stance, RefID: observation.ID, Stance: observation.Stance, SHA256: observation.ArtifactSHA256})
			if ref := observation.EvidenceRef; ref != nil {
				artifactNodeID = "reference:" + ref.Kind + ":" + ref.Ref
				label := ref.Label
				if label == "" {
					label = ref.Ref
				}
				addNode(TaskAuditTraceNode{ID: artifactNodeID, Kind: "reference", Label: label, State: "linked", EvidenceRef: ref})
			} else {
				addNode(TaskAuditTraceNode{ID: artifactNodeID, Kind: "artifact", Label: observation.Artifact.Name,
					State: "stored", SHA256: observation.ArtifactSHA256, MediaType: observation.Artifact.MediaType,
					SizeBytes: observation.Artifact.SizeBytes})
			}
			addEdge(TaskAuditTraceEdge{ID: fmt.Sprintf("observation:%d-%s-result:%d", observation.ID, observation.Stance, result.ID),
				Source: observationNodeID, Target: resultNodeID, Relation: observation.Stance, Rationale: observation.Basis})
			addEdge(TaskAuditTraceEdge{ID: fmt.Sprintf("%s-source-observation:%d", artifactNodeID, observation.ID),
				Source: artifactNodeID, Target: observationNodeID, Relation: "source", Rationale: observation.ArtifactBasis})
			switch observation.Stance {
			case TaskAuditStanceSupports:
				graph.Supporting = append(graph.Supporting, observation)
			case TaskAuditStanceContradicts:
				graph.Contradicting = append(graph.Contradicting, observation)
			case TaskAuditStanceHypothesis:
				graph.Hypotheses = append(graph.Hypotheses, observation)
			}
		}
	}
	return graph, nil
}
