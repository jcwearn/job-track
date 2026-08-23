package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/jcwearn/job-track/internal/track"
)

var now = time.Date(2026, 8, 23, 12, 0, 0, 0, time.UTC)

func render(t *testing.T, c templ.Component) string {
	t.Helper()
	var sb strings.Builder
	if err := c.Render(t.Context(), &sb); err != nil {
		t.Fatalf("render: %v", err)
	}
	return sb.String()
}

func sampleLead() track.Lead {
	low, high := 150000, 200000
	received := time.Date(2026, 8, 17, 16, 0, 0, 0, time.UTC)
	return track.Lead{
		ID:           "11111111-1111-1111-1111-111111111111",
		Company:      "Northwind",
		Title:        "Senior Software Engineer, Platform",
		Status:       track.StatusInterested,
		WorkMode:     track.ModeRemote,
		CompMin:      &low,
		CompMax:      &high,
		TechStack:    []string{"Go", "Postgres"},
		Source:       track.SourceInHouse,
		SourceDetail: "Direct email",
		Grade:        "A",
		GradeReasons: []string{"Stack and level both match"},
		Notes:        "Reply before the sequence closes.",
		ReceivedAt:   &received,
	}
}

func TestBoardRenders(t *testing.T) {
	lead := sampleLead()
	d := BoardData{
		Page: Page{Title: "Board", Nav: "board", Now: now},
		Columns: []Column{
			{Status: track.StatusNew, Leads: nil},
			{Status: track.StatusInterested, Leads: []track.Lead{lead}},
		},
		Tasks: []track.Task{
			{ID: "t1", Title: "Reply to the recruiter", DueOn: ptrTime(now.AddDate(0, 0, -1)),
				Lead: &track.Lead{ID: lead.ID, Company: "Northwind"}},
			{ID: "t2", Title: "Fix the job-board profile"},
		},
		Counts: map[track.Status]int{track.StatusInterested: 1},
	}

	out := render(t, Board(d))

	for _, want := range []string{
		"Northwind",
		"$150k – $200k",
		"Remote",
		"grade grade-A",
		"Reply to the recruiter",
		"Fix the job-board profile",
		`id="task-list"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("board is missing %q", want)
		}
	}

	// The overdue task must be marked, because that highlight is the entire
	// reason the panel exists.
	if !strings.Contains(out, "due overdue") {
		t.Error("an overdue task rendered without the overdue class")
	}
}

func TestLeadPageRenders(t *testing.T) {
	d := LeadData{
		Page: Page{Title: "Northwind", Nav: "leads", Now: now},
		Lead: sampleLead(),
		Timeline: []track.Activity{
			{ID: "a1", Kind: track.ActivityEmailReceived, Body: "Close-out note", OccurredAt: now},
		},
		Tasks: []track.Task{{ID: "t1", Title: "Reply"}},
	}

	out := render(t, Lead(d))

	for _, want := range []string{
		"Senior Software Engineer, Platform",
		"In-house recruiter",
		"Stack and level both match",
		"Reply before the sequence closes.",
		"Email received",
		`id="timeline"`,
		"/leads/11111111-1111-1111-1111-111111111111/status",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lead page is missing %q", want)
		}
	}
}

// A lead with nothing but a company is the common case out of recruiter mail,
// and every optional block on the page has to tolerate it.
func TestLeadPageRendersSparseLead(t *testing.T) {
	d := LeadData{
		Page: Page{Nav: "leads", Now: now},
		Lead: track.Lead{ID: "abc", Company: "Lantern Health", Status: track.StatusNew,
			WorkMode: track.ModeUnknown, Source: track.SourceInHouse},
	}

	out := render(t, Lead(d))

	if !strings.Contains(out, "Lantern Health") {
		t.Error("sparse lead did not render its company")
	}
	if !strings.Contains(out, "Role not stated") {
		t.Error("sparse lead should say the role is not stated")
	}
	if !strings.Contains(out, "Not stated") {
		t.Error("sparse lead should show comp as not stated")
	}
	if !strings.Contains(out, "Nothing logged yet.") {
		t.Error("an empty timeline should say so")
	}
}

func TestListRenders(t *testing.T) {
	d := ListData{
		Page:   Page{Nav: "leads", Now: now},
		Leads:  []track.Lead{sampleLead()},
		Filter: Filter{Search: "email", Status: string(track.StatusInterested)},
	}

	out := render(t, Leads(d))

	if !strings.Contains(out, `value="email"`) {
		t.Error("the filter form did not render its search term back")
	}
	// The selected status must survive the round trip, or filtering twice
	// silently resets to Any.
	if !strings.Contains(out, `value="interested" selected`) {
		t.Error("the filter form did not preselect the active status")
	}
}

func TestListRendersEmpty(t *testing.T) {
	out := render(t, Leads(ListData{Page: Page{Nav: "leads", Now: now}}))
	if !strings.Contains(out, "Nothing matches") {
		t.Error("an empty list should say so")
	}
}

func TestFormRendersNewAndEdit(t *testing.T) {
	contacts := []track.Contact{{ID: "c1", Name: "Dana Okafor", Org: "Northwind", Email: "dana@northwind.example"}}

	newOut := render(t, Form(FormData{
		Page: Page{Nav: "leads", Now: now}, Contacts: contacts, IsNew: true,
		Lead: track.Lead{Status: track.StatusNew, WorkMode: track.ModeUnknown, Source: track.SourceManual},
	}))
	if !strings.Contains(newOut, `action="/leads"`) {
		t.Error("the new form should post to /leads")
	}
	if !strings.Contains(newOut, "data-autofocus") {
		t.Error("the new form should focus the company field")
	}

	lead := sampleLead()
	lead.ContactID = &contacts[0].ID
	editOut := render(t, Form(FormData{
		Page: Page{Nav: "leads", Now: now}, Contacts: contacts, Lead: lead,
		Errors: map[string]string{"company": "A lead needs a company."},
	}))
	if !strings.Contains(editOut, "/leads/"+lead.ID+"/edit") {
		t.Error("the edit form should post to its own edit route")
	}
	if !strings.Contains(editOut, "A lead needs a company.") {
		t.Error("field errors should render")
	}
	// A blank comp field is how "not stated" is expressed, so a nil salary must
	// not render as 0.
	blank := render(t, Form(FormData{Page: Page{Now: now}, IsNew: true}))
	if strings.Contains(blank, `name="comp_min" value="0"`) {
		t.Error("an unstated salary rendered as 0")
	}
}

// Rendered output is HTML, so anything a recruiter typed has to be escaped.
// Company names and note bodies both come straight from email.
func TestUserContentIsEscaped(t *testing.T) {
	lead := sampleLead()
	lead.Company = `Evil<script>alert(1)</script>`
	lead.Notes = `<img src=x onerror=alert(1)>`

	out := render(t, Lead(LeadData{Page: Page{Now: now}, Lead: lead}))

	if strings.Contains(out, "<script>alert(1)</script>") {
		t.Error("a company name rendered unescaped")
	}
	if strings.Contains(out, "<img src=x onerror=alert(1)>") {
		t.Error("notes rendered unescaped")
	}
}

func TestGradeClass(t *testing.T) {
	tests := map[string]string{
		"A":  "grade grade-A",
		"A-": "grade grade-A",
		"b+": "grade grade-B",
		"F":  "grade grade-F",
		"":   "grade grade-C",
	}
	for in, want := range tests {
		if got := gradeClass(in); got != want {
			t.Errorf("gradeClass(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDayOmitsCurrentYear(t *testing.T) {
	if got := day(time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC), now); got != "Aug 21" {
		t.Errorf("day() in the current year = %q, want %q", got, "Aug 21")
	}
	if got := day(time.Date(2025, 8, 21, 0, 0, 0, 0, time.UTC), now); got != "Aug 21, 2025" {
		t.Errorf("day() in another year = %q, want %q", got, "Aug 21, 2025")
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// A lead page lists its whole task history, done included. A completed task
// that renders with an empty checkbox reads as outstanding.
func TestCompletedTaskRendersAsDone(t *testing.T) {
	done := now.AddDate(0, 0, -1)
	out := render(t, TaskList([]track.Task{
		{ID: "t1", Title: "Completed thing", DoneAt: &done},
		{ID: "t2", Title: "Outstanding thing"},
	}, now))

	if !strings.Contains(out, `<li class="done">`) {
		t.Error("a completed task did not get the done class")
	}
	// The done row must not offer a button that would re-complete it.
	if strings.Count(out, `hx-post="/tasks/`) != 1 {
		t.Errorf("expected exactly one actionable checkbox, got %d",
			strings.Count(out, `hx-post="/tasks/`))
	}
	if !strings.Contains(out, `hx-post="/tasks/t2/done"`) {
		t.Error("the outstanding task lost its checkbox")
	}
}

// A done task is never overdue, however long ago it was due.
func TestDoneTaskIsNotMarkedOverdue(t *testing.T) {
	due := now.AddDate(0, 0, -10)
	doneAt := now
	out := render(t, TaskList([]track.Task{
		{ID: "t1", Title: "Long done", DueOn: &due, DoneAt: &doneAt},
	}, now))

	if strings.Contains(out, "due overdue") {
		t.Error("a completed task was marked overdue")
	}
}
