package store

import (
	"context"
	"time"

	"github.com/jcwearn/job-track/internal/track"
)

// AddActivity appends one event to a lead's timeline.
//
// There is no update and no delete, here or in the schema. The timeline is the
// answer to "did I already reply to this person", and a record you can quietly
// revise is not an answer.
func (s *Store) AddActivity(ctx context.Context, a track.Activity) (track.Activity, error) {
	occurred := a.OccurredAt
	if occurred.IsZero() {
		occurred = time.Now()
	}
	if !a.Kind.Valid() {
		a.Kind = track.ActivityNote
	}

	const q = `
		INSERT INTO activity (lead_id, kind, body, occurred_at)
		VALUES ($1,$2,$3,$4)
		RETURNING id, lead_id, kind, body, occurred_at, created_at`

	var out track.Activity
	err := s.pool.QueryRow(ctx, q, a.LeadID, a.Kind, a.Body, occurred).
		Scan(&out.ID, &out.LeadID, &out.Kind, &out.Body, &out.OccurredAt, &out.CreatedAt)
	if err != nil {
		return track.Activity{}, wrapErr(err)
	}
	return out, nil
}

// Timeline returns a lead's activity, most recent first.
func (s *Store) Timeline(ctx context.Context, leadID string) ([]track.Activity, error) {
	const q = `
		SELECT id, lead_id, kind, body, occurred_at, created_at
		FROM activity WHERE lead_id = $1
		ORDER BY occurred_at DESC, created_at DESC`

	rows, err := s.pool.Query(ctx, q, leadID)
	if err != nil {
		return nil, wrapErr(err)
	}
	defer rows.Close()

	var out []track.Activity
	for rows.Next() {
		var a track.Activity
		if err := rows.Scan(&a.ID, &a.LeadID, &a.Kind, &a.Body, &a.OccurredAt, &a.CreatedAt); err != nil {
			return nil, wrapErr(err)
		}
		out = append(out, a)
	}
	return out, wrapErr(rows.Err())
}
