package db

import (
	"database/sql"
	"maps"
	"slices"
)

const (
	TaskReportSummaryProfile = "report:summary"
	TaskReportDraftProfile   = "report:draft"
)

type TaskReportProfiles struct {
	SummaryID *int64 `json:"summary_profile_id"`
	DraftID   *int64 `json:"draft_profile_id"`
}

func (d *DB) SetTaskReportProfiles(taskID int64, preferences TaskReportProfiles) error {
	return d.setTaskSessionProfiles(taskID, map[string]*int64{
		TaskReportSummaryProfile: preferences.SummaryID,
		TaskReportDraftProfile:   preferences.DraftID,
	})
}

// TaskSessionProfiles keeps each conversation's explicit choice independent of
// task chains and reusable worker slots. Missing entries inherit task defaults.
func (d *DB) TaskSessionProfiles(taskID int64) (map[string]int64, error) {
	rows, err := d.Query(`SELECT session_key, profile_id FROM task_session_llm_profiles WHERE task_id=$1`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	profiles := map[string]int64{}
	for rows.Next() {
		var key string
		var id int64
		if err := rows.Scan(&key, &id); err != nil {
			return nil, err
		}
		profiles[key] = id
	}
	return profiles, rows.Err()
}

func (d *DB) SetTaskSessionProfile(taskID int64, key string, profileID *int64) error {
	return d.setTaskSessionProfiles(taskID, map[string]*int64{key: profileID})
}

func (d *DB) setTaskSessionProfiles(taskID int64, profiles map[string]*int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Match profile deletion's task -> profile lock order.
	var id int64
	if err := tx.QueryRow(`SELECT id FROM tasks WHERE id=$1 AND deleted_at IS NULL AND archived_at IS NULL FOR UPDATE`, taskID).Scan(&id); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(profiles)) {
		profileID := profiles[key]
		if profileID == nil {
			_, err = tx.Exec(`DELETE FROM task_session_llm_profiles WHERE task_id=$1 AND session_key=$2`, taskID, key)
		} else {
			if err = lockLLMProfileForReference(tx, profileID); err != nil {
				return err
			}
			_, err = tx.Exec(`INSERT INTO task_session_llm_profiles(task_id, session_key, profile_id) VALUES ($1,$2,$3)
				ON CONFLICT (task_id, session_key) DO UPDATE SET profile_id=EXCLUDED.profile_id`, taskID, key, *profileID)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) TaskSessionProfile(taskID int64, key string) (*int64, error) {
	var id int64
	err := d.QueryRow(`SELECT profile_id FROM task_session_llm_profiles WHERE task_id=$1 AND session_key=$2`, taskID, key).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}
