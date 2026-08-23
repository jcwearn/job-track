// Package score grades a lead against the criteria configured for a search.
//
// Two properties matter more than the arithmetic.
//
// It explains itself. Every grade carries the reasons that produced it, because
// a letter you cannot interrogate is one you stop trusting the first time it
// disagrees with you -- and then the scoring is worse than none, because the
// board is sorted on a basis nobody checked.
//
// Silence is not evidence. Most recruiter mail states no salary, no location
// and no stack. A rubric that reads an unstated band as a low one rules out
// most of an inbox on a fact nobody asserted. Unstated facts neither help nor
// hurt; only stated ones move a score.
package score

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jcwearn/job-track/internal/track"
)

// Result is a grade and why.
type Result struct {
	Grade   string
	Score   int
	Reasons []string
	// Excluded marks a lead ruled out by a hard rule rather than scored down.
	// The distinction is real: a Lead-titled role is not a weak match, it is
	// the wrong job.
	Excluded bool
}

// Grade scores a lead.
func Grade(l track.Lead, c track.Criteria) Result {
	// Hard exclusions short-circuit, because a role ruled out on its title
	// does not become interesting for paying well.
	if c.TitleExcluded(l.Title) {
		return Result{
			Grade:    "F",
			Excluded: true,
			Reasons:  []string{fmt.Sprintf("Title %q matches an exclusion", l.Title)},
		}
	}
	if !c.LocationAcceptable(l) {
		return Result{
			Grade:    "F",
			Excluded: true,
			Reasons:  []string{"Location is ruled out: " + l.LocationLabel()},
		}
	}

	score := 0
	reasons := []string{}
	add := func(points int, format string, args ...any) {
		score += points
		reasons = append(reasons, fmt.Sprintf("%+d  ", points)+fmt.Sprintf(format, args...))
	}
	note := func(format string, args ...any) {
		reasons = append(reasons, " 0  "+fmt.Sprintf(format, args...))
	}

	// Compensation, scored on the top of a posted band because that is what is
	// negotiated towards.
	switch top := topOfBand(l); {
	case top == nil:
		note("No band stated")
	case c.CompFloor == nil:
		add(1, "Band stated (%s)", l.CompLabel())
	case *top >= *c.CompFloor+25000:
		add(3, "Band clears the floor comfortably (%s)", l.CompLabel())
	case *top >= *c.CompFloor:
		add(2, "Band clears the floor (%s)", l.CompLabel())
	default:
		add(-3, "Band is below the floor (%s)", l.CompLabel())
	}

	switch {
	case c.CityPreferred(l.City) && l.WorkMode == track.ModeHybrid:
		add(3, "Hybrid in a preferred city (%s)", l.City)
	case c.CityPreferred(l.City):
		add(2, "In a preferred city (%s)", l.City)
	case l.WorkMode == track.ModeRemote && c.RemoteOK:
		add(1, "Fully remote")
	case l.WorkMode == track.ModeUnknown || l.WorkMode == "":
		note("Location not stated")
	}

	if hits := stackHits(l.TechStack, c.PreferredStack); len(hits) > 0 {
		add(len(hits), "Preferred stack: %s", strings.Join(hits, ", "))
	} else if len(l.TechStack) == 0 {
		note("No stack stated")
	}

	// Where it came from. An in-house recruiter who read your background
	// converts at a wholly different rate than a blast, and this is the field
	// most predictive of whether anything actually happens.
	switch l.Source {
	case track.SourceReferral:
		add(3, "Referral")
	case track.SourceInHouse:
		add(2, "In-house recruiter reached out")
	case track.SourceAgency:
		add(1, "Agency recruiter reached out")
	case track.SourceJobBoard:
		note("Job-board match: a cold apply")
	case track.SourceDigest:
		add(-1, "Saved-search digest: nobody reached out")
	}

	// A preferred company outweighs almost everything a posting states,
	// because it stands for a path in rather than a description of the job.
	if c.CompanyPreferred(l.Company) {
		add(4, "Preferred company (%s)", l.Company)
	}

	if l.NeedsReview {
		add(-1, "Company had to be guessed during ingestion")
	}

	return Result{Score: score, Reasons: reasons, Grade: letter(score)}
}

// topOfBand is what a lead is worth at its best. A lead stating only a minimum
// is taken at that minimum, since it is the most that is known.
func topOfBand(l track.Lead) *int {
	if l.CompMax != nil {
		return l.CompMax
	}
	return l.CompMin
}

func stackHits(have, want []string) []string {
	var hits []string
	for _, w := range want {
		if w = strings.TrimSpace(w); w == "" {
			continue
		}
		for _, h := range have {
			if strings.EqualFold(strings.TrimSpace(h), w) {
				hits = append(hits, w)
				break
			}
		}
	}
	sort.Strings(hits)
	return hits
}

// letter maps a score to a grade.
//
// Deliberately generous at the top and unforgiving at the bottom: a search has
// room for a handful of A leads and none at all for pursuing the ones that are
// merely not disqualifying.
func letter(score int) string {
	switch {
	case score >= 7:
		return "A"
	case score >= 5:
		return "A-"
	case score >= 3:
		return "B+"
	case score >= 2:
		return "B"
	case score >= 1:
		return "C+"
	case score >= 0:
		return "C"
	case score >= -2:
		return "D"
	}
	return "F"
}
