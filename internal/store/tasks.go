package store

import (
	"context"
	"time"

	"github.com/jcwearn/job-track/internal/track"
)

// CreateTask adds a next action, optionally attached to a lead.
func (s *Store) CreateTask(ctx context.Context, t track.Task) (track.Task, error) {
	const q = `
		INSERT INTO task (lead_id, title, due_on)
		VALUES ($1,$2,$3)
		RETURNING id, lead_id, title, due_on, done_at, created_at`
	return scanTask(s.pool.QueryRow(ctx, q, t.LeadID, t.Title, t.DueOn))
}

// SetTaskDone marks a task complete or reopens it.
func (s *Store) SetTaskDone(ctx context.Context, id string, done bool) (track.Task, error) {
	var at *time.Time
	if done {
		now := time.Now()
		at = &now
	}
	const q = `
		UPDATE task SET done_at = $2 WHERE id = $1
		RETURNING id, lead_id, title, due_on, done_at, created_at`
	return scanTask(s.pool.QueryRow(ctx, q, id, at))
}

// DeleteTask removes a task.
func (s *Store) DeleteTask(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM task WHERE id = $1`, id)
	if err != nil {
		return wrapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// OpenTasks returns every incomplete task, soonest due first, undated last.
//
// This is what the dashboard's "what's due" panel reads, and the ordering is
// the whole value of the panel: an undated "think about this one" must never
// appear above a dated "the assessment closes Friday".
func (s *Store) OpenTasks(ctx context.Context) ([]track.Task, error) {
	const q = `
		SELECT t.id, t.lead_id, t.title, t.due_on, t.done_at, t.created_at,
		       l.id, l.company, l.title, l.status
		FROM task t LEFT JOIN lead l ON l.id = t.lead_id
		WHERE t.done_at IS NULL
		ORDER BY t.due_on ASC NULLS LAST, t.created_at`

	rows, err := s.pool.Query(ctx, q)
	if err != nil {
		return nil, wrapErr(err)
	}
	defer rows.Close()

	var out []track.Task
	for rows.Next() {
		var (
			t        track.Task
			lID      *string
			lCompany *string
			lTitle   *string
			lStatus  *track.Status
		)
		if err := rows.Scan(&t.ID, &t.LeadID, &t.Title, &t.DueOn, &t.DoneAt, &t.CreatedAt,
			&lID, &lCompany, &lTitle, &lStatus); err != nil {
			return nil, wrapErr(err)
		}
		if lID != nil {
			t.Lead = &track.Lead{ID: *lID, Company: deref(lCompany), Title: deref(lTitle)}
			if lStatus != nil {
				t.Lead.Status = *lStatus
			}
		}
		out = append(out, t)
	}
	return out, wrapErr(rows.Err())
}

// TasksForLead returns a lead's tasks, open first.
func (s *Store) TasksForLead(ctx context.Context, leadID string) ([]track.Task, error) {
	const q = `
		SELECT id, lead_id, title, due_on, done_at, created_at
		FROM task WHERE lead_id = $1
		ORDER BY (done_at IS NOT NULL), due_on ASC NULLS LAST, created_at`

	rows, err := s.pool.Query(ctx, q, leadID)
	if err != nil {
		return nil, wrapErr(err)
	}
	defer rows.Close()

	var out []track.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, wrapErr(rows.Err())
}

func scanTask(row scanner) (track.Task, error) {
	var t track.Task
	if err := row.Scan(&t.ID, &t.LeadID, &t.Title, &t.DueOn, &t.DoneAt, &t.CreatedAt); err != nil {
		return track.Task{}, wrapErr(err)
	}
	return t, nil
}

// TaskExists reports whether a task with this exact title already hangs off
// this lead -- or off no lead at all, when leadID is nil.
//
// It exists for the seed importer. The schema deliberately allows repeated
// titles, because "Follow up" is a task you write more than once over a long
// search; it is only re-importing the same file that must not duplicate them.
func (s *Store) TaskExists(ctx context.Context, leadID *string, title string) (bool, error) {
	// IS NOT DISTINCT FROM rather than =, so a NULL lead_id matches a nil
	// leadID instead of comparing NULL to NULL and yielding NULL.
	const q = `
		SELECT exists(
			SELECT 1 FROM task
			WHERE title = $2 AND lead_id IS NOT DISTINCT FROM $1
		)`

	var found bool
	err := s.pool.QueryRow(ctx, q, leadID, title).Scan(&found)
	return found, wrapErr(err)
}
