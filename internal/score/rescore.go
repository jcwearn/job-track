package score

import (
	"context"
	"fmt"

	"github.com/jcwearn/job-track/internal/store"
	"github.com/jcwearn/job-track/internal/track"
)

// RescoreAll regrades every lead against the current criteria.
//
// It exists because criteria change. Editing a floor or adding a title
// exclusion has to be visible on the board immediately, and a grade computed
// under a rubric nobody uses any more is worse than no grade -- it is a wrong
// answer wearing the same badge as a right one.
func RescoreAll(ctx context.Context, s *store.Store) (int, error) {
	criteria, err := s.Criteria(ctx)
	if err != nil {
		return 0, fmt.Errorf("read criteria: %w", err)
	}

	// Terminal leads included: a rejected lead's grade is part of the record
	// of why it was pursued, and leaving it stale makes that record lie.
	leads, err := s.ListLeads(ctx, store.LeadFilter{IncludeTerminal: true})
	if err != nil {
		return 0, fmt.Errorf("list leads: %w", err)
	}

	n := 0
	for _, l := range leads {
		res := Grade(l, criteria)
		if res.Grade == l.Grade && sameReasons(res.Reasons, l.GradeReasons) {
			continue
		}
		if err := s.SetGrade(ctx, l.ID, res.Grade, res.Reasons); err != nil {
			return n, fmt.Errorf("grade %q: %w", l.Company, err)
		}
		n++
	}
	return n, nil
}

// GradeOne scores a single lead against the current criteria.
func GradeOne(ctx context.Context, s *store.Store, l track.Lead) (Result, error) {
	criteria, err := s.Criteria(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("read criteria: %w", err)
	}
	return Grade(l, criteria), nil
}

func sameReasons(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
