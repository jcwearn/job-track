// Package ui holds the templates and the small helpers that keep formatting
// logic out of them.
package ui

import (
	"strconv"
	"strings"
	"time"

	"github.com/jcwearn/job-track/internal/track"
)

// Page is what every full page render needs: the nav highlight and whatever
// the handler wants to say went wrong.
type Page struct {
	Title string
	Nav   string
	Flash string
	Now   time.Time
}

// BoardData backs the dashboard.
type BoardData struct {
	Page
	Columns []Column
	Tasks   []track.Task
	Counts  map[track.Status]int
}

// Column is one board column, already grouped.
type Column struct {
	Status track.Status
	Leads  []track.Lead
}

// ListData backs the table view.
type ListData struct {
	Page
	Leads  []track.Lead
	Filter Filter
}

// Filter mirrors the querystring so the form can render itself back.
type Filter struct {
	Status          string
	WorkMode        string
	Source          string
	Grade           string
	Search          string
	IncludeTerminal bool
}

// LeadData backs the detail page.
type LeadData struct {
	Page
	Lead     track.Lead
	Timeline []track.Activity
	Tasks    []track.Task
}

// SettingsData backs the criteria page.
type SettingsData struct {
	Page
	Criteria track.Criteria
	Saved    bool
	Regraded string
}

// FormData backs both the new and edit forms. Lead is zero for a new lead,
// which is what makes one template serve both.
type FormData struct {
	Page
	Lead     track.Lead
	Contacts []track.Contact
	IsNew    bool
	Errors   map[string]string
}

// gradeClass maps a grade to its badge class. Grades are letters with an
// optional modifier -- "A-", "B+" -- and the colour comes from the letter, so
// only the first character is significant.
func gradeClass(grade string) string {
	if grade == "" {
		return "grade grade-C"
	}
	return "grade grade-" + strings.ToUpper(grade[:1])
}

// itoa keeps strconv out of the templates. Every number they print is a small
// count.
func itoa(n int) string { return strconv.Itoa(n) }

// day formats a date the way a person scanning a list reads one. The year is
// included only when it is not the current one, because "Aug 21" is what you
// want in a due-date column and "Aug 21, 2026" is what you want in a timeline
// that spans a new year.
func day(t, now time.Time) string {
	if t.Year() == now.Year() {
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2, 2006")
}

// dayPtr formats an optional date, or returns the fallback.
func dayPtr(t *time.Time, now time.Time, fallback string) string {
	if t == nil {
		return fallback
	}
	return day(*t, now)
}

// stamp formats an activity's moment: the day, plus the time, because two
// emails on the same afternoon are a sequence and the order matters.
func stamp(t, now time.Time) string {
	return day(t, now) + " · " + t.Format("3:04pm")
}

// dateValue formats a date for an <input type="date">, which wants exactly
// this and nothing else.
func dateValue(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// intValue renders an optional salary for a number input, blank when not
// stated -- which is the distinction the whole nullable column exists for.
func intValue(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.Itoa(*v)
}

// stackValue joins a tech stack for the comma-separated text input it is
// edited in.
func stackValue(v []string) string { return strings.Join(v, ", ") }

// hasComp reports whether a band is worth drawing at all.
func hasComp(l track.Lead) bool { return l.CompMin != nil || l.CompMax != nil }

// contactLabel names a contact in a select option.
func contactLabel(c track.Contact) string {
	switch {
	case c.Org != "" && c.Email != "":
		return c.Name + " — " + c.Org + " (" + c.Email + ")"
	case c.Org != "":
		return c.Name + " — " + c.Org
	case c.Email != "":
		return c.Name + " (" + c.Email + ")"
	}
	return c.Name
}

// selected is templ's way of writing a conditional attribute without a
// conditional in the markup.
func selected(a, b string) bool { return a == b }
