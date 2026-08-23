package store_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jcwearn/job-track/internal/seed"
	"github.com/jcwearn/job-track/internal/store"
	"github.com/jcwearn/job-track/internal/track"
)

// These run against a real Postgres, because everything worth testing in this
// package is the SQL: the partial unique index on contact email, the ON
// CONFLICT that must not blank out fields, the transaction in SetStatus.
// A fake would test the fake.
//
//	make test-all
//
// Every test truncates first, so they share one database and must not run
// concurrently with each other or with a second `go test` invocation against
// the same DSN -- two runs will truncate each other's fixtures mid-test and
// fail in ways that do not reproduce. Hence no t.Parallel() anywhere in here.
func testStore(t *testing.T) *store.Store {
	t.Helper()

	dsn := os.Getenv("JOBTRACK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set JOBTRACK_TEST_DATABASE_URL to run store tests (see compose.yaml)")
	}
	mustBeATestDatabase(t, dsn)

	ctx := t.Context()
	if err := store.Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	s, err := store.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(s.Close)

	// Each test starts from an empty database. Cascades take the rest.
	if err := truncate(ctx, dsn); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return s
}

func TestCreateAndGetLead(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	low, high := 150000, 200000
	received := time.Date(2026, 8, 17, 16, 0, 0, 0, time.UTC)

	created, err := s.CreateLead(ctx, track.Lead{
		Company:    "Northwind",
		Title:      "Senior Software Engineer, Platform",
		Status:     track.StatusInterested,
		WorkMode:   track.ModeRemote,
		CompMin:    &low,
		CompMax:    &high,
		TechStack:  []string{"Go", "Postgres"},
		Source:     track.SourceInHouse,
		Grade:      "A",
		ReceivedAt: &received,
	})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	if created.ID == "" {
		t.Fatal("CreateLead returned no ID")
	}

	got, err := s.GetLead(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetLead: %v", err)
	}
	if got.Company != "Northwind" || got.Grade != "A" {
		t.Fatalf("GetLead round-tripped wrong: %+v", got)
	}
	if got.CompMin == nil || *got.CompMin != low {
		t.Fatal("comp_min did not survive the round trip")
	}
	if len(got.TechStack) != 2 {
		t.Fatalf("tech_stack = %v", got.TechStack)
	}
}

// A nil salary means "they did not say" and has to stay distinguishable from
// zero all the way through Postgres.
func TestUnstatedCompStaysNil(t *testing.T) {
	s := testStore(t)

	created, err := s.CreateLead(t.Context(), track.Lead{Company: "Lantern Health"})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	if created.CompMin != nil || created.CompMax != nil {
		t.Fatalf("unstated comp came back as %v/%v", created.CompMin, created.CompMax)
	}
	if created.CompLabel() != "Not stated" {
		t.Errorf("CompLabel() = %q", created.CompLabel())
	}
}

func TestDuplicateLeadRejected(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	l := track.Lead{Company: "Beacon Labs", Title: "Senior Software Engineer, Backend"}
	if _, err := s.CreateLead(ctx, l); err != nil {
		t.Fatalf("first CreateLead: %v", err)
	}

	// Same company and role from a different sender is the same opportunity.
	// Case must not defeat the index.
	_, err := s.CreateLead(ctx, track.Lead{Company: "beacon labs", Title: "SENIOR SOFTWARE ENGINEER, BACKEND"})
	if !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("second CreateLead err = %v, want ErrDuplicate", err)
	}
}

func TestGetMissingLead(t *testing.T) {
	s := testStore(t)
	_, err := s.GetLead(t.Context(), "00000000-0000-0000-0000-000000000000")
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// SetStatus must record the move it made. A status that changed with no trace
// of when or from what is what makes a months-long search unauditable.
func TestSetStatusWritesTimelineEntry(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	l, err := s.CreateLead(ctx, track.Lead{Company: "Acme Talent", Title: "Senior Software Engineer"})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}

	moved, err := s.SetStatus(ctx, l.ID, track.StatusApplied)
	if err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	if moved.Status != track.StatusApplied {
		t.Fatalf("status = %s, want applied", moved.Status)
	}

	timeline, err := s.Timeline(ctx, l.ID)
	if err != nil {
		t.Fatalf("Timeline: %v", err)
	}
	if len(timeline) != 1 {
		t.Fatalf("got %d timeline entries, want 1", len(timeline))
	}
	if timeline[0].Kind != track.ActivityStatusChange {
		t.Errorf("kind = %s", timeline[0].Kind)
	}
	if timeline[0].Body != "New → Applied" {
		t.Errorf("body = %q, want %q", timeline[0].Body, "New → Applied")
	}
}

// Re-selecting the status a lead already has is a no-op, not a timeline entry.
func TestSetStatusToSameValueLogsNothing(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	l, _ := s.CreateLead(ctx, track.Lead{Company: "Cornerstone", Status: track.StatusNew})
	if _, err := s.SetStatus(ctx, l.ID, track.StatusNew); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}

	timeline, _ := s.Timeline(ctx, l.ID)
	if len(timeline) != 0 {
		t.Fatalf("got %d timeline entries for a no-op move, want 0", len(timeline))
	}
}

// Recruiters run sequences: the same person arrives repeatedly, and a later,
// thinner message must not erase what an earlier one carried.
func TestUpsertContactKeepsExistingDetail(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	full, err := s.UpsertContact(ctx, track.Contact{
		Name: "Sam Reyes", Email: "sam@ridgeway.example", Org: "Ridgeway Search",
		Phone: "+1 555 0100", IsAgency: true,
	})
	if err != nil {
		t.Fatalf("UpsertContact: %v", err)
	}

	thin, err := s.UpsertContact(ctx, track.Contact{Name: "Sam Reyes", Email: "SAM@ridgeway.example"})
	if err != nil {
		t.Fatalf("second UpsertContact: %v", err)
	}

	if thin.ID != full.ID {
		t.Fatal("a differently-cased address created a second contact")
	}
	if thin.Org != "Ridgeway Search" {
		t.Errorf("org was blanked to %q", thin.Org)
	}
	if thin.Phone == "" {
		t.Error("phone was blanked")
	}
	if !thin.IsAgency {
		t.Error("is_agency was cleared; an agency does not become in-house")
	}
}

// Contacts with no email have nothing to collapse on and must not collide.
func TestUpsertContactWithoutEmail(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	a, err := s.UpsertContact(ctx, track.Contact{Name: "Unknown recruiter"})
	if err != nil {
		t.Fatalf("UpsertContact: %v", err)
	}
	b, err := s.UpsertContact(ctx, track.Contact{Name: "Another unknown"})
	if err != nil {
		t.Fatalf("UpsertContact: %v", err)
	}
	if a.ID == b.ID {
		t.Fatal("two email-less contacts collapsed into one")
	}
}

func TestListLeadsFiltersAndExcludesTerminal(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	mk := func(company string, st track.Status, mode track.WorkMode, stack []string) {
		t.Helper()
		if _, err := s.CreateLead(ctx, track.Lead{
			Company: company, Title: "Senior Software Engineer", Status: st,
			WorkMode: mode, TechStack: stack, Source: track.SourceAgency,
		}); err != nil {
			t.Fatalf("CreateLead(%s): %v", company, err)
		}
	}

	mk("Acme Talent", track.StatusInterested, track.ModeRemote, []string{"Go", "React"})
	mk("Vertex", track.StatusDeclined, track.ModeRemote, nil)
	mk("Meridian Media", track.StatusNew, track.ModeHybrid, []string{"Node.js"})

	all, err := s.ListLeads(ctx, store.LeadFilter{})
	if err != nil {
		t.Fatalf("ListLeads: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("default list returned %d leads, want 2 (declined excluded)", len(all))
	}

	withTerminal, _ := s.ListLeads(ctx, store.LeadFilter{IncludeTerminal: true})
	if len(withTerminal) != 3 {
		t.Fatalf("terminal-inclusive list returned %d, want 3", len(withTerminal))
	}

	hybrid, _ := s.ListLeads(ctx, store.LeadFilter{WorkMode: track.ModeHybrid})
	if len(hybrid) != 1 || hybrid[0].Company != "Meridian Media" {
		t.Fatalf("work mode filter returned %v", hybrid)
	}

	// Search covers the tech stack array, which is the whole reason to store
	// it as an array rather than a string.
	goLeads, _ := s.ListLeads(ctx, store.LeadFilter{Search: "go"})
	if len(goLeads) != 1 || goLeads[0].Company != "Acme Talent" {
		t.Fatalf("stack search returned %v", goLeads)
	}
}

func TestBoardGroupsByStatus(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	for _, c := range []struct {
		company string
		status  track.Status
	}{
		{"A Corp", track.StatusNew},
		{"B Corp", track.StatusNew},
		{"C Corp", track.StatusOffer},
		{"D Corp", track.StatusRejected},
	} {
		if _, err := s.CreateLead(ctx, track.Lead{Company: c.company, Status: c.status}); err != nil {
			t.Fatalf("CreateLead: %v", err)
		}
	}

	board, err := s.Board(ctx)
	if err != nil {
		t.Fatalf("Board: %v", err)
	}
	if len(board[track.StatusNew]) != 2 {
		t.Errorf("new column has %d, want 2", len(board[track.StatusNew]))
	}
	if len(board[track.StatusOffer]) != 1 {
		t.Errorf("offer column has %d, want 1", len(board[track.StatusOffer]))
	}
	if len(board[track.StatusRejected]) != 0 {
		t.Error("the board should not carry terminal leads")
	}
}

// The panel's ordering is its value: a dated deadline must never sort below an
// undated "think about it".
func TestOpenTasksOrderDatedFirst(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	soon := time.Date(2026, 8, 25, 0, 0, 0, 0, time.UTC)
	later := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)

	if _, err := s.CreateTask(ctx, track.Task{Title: "undated"}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := s.CreateTask(ctx, track.Task{Title: "later", DueOn: &later}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	done, err := s.CreateTask(ctx, track.Task{Title: "soon", DueOn: &soon})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	tasks, err := s.OpenTasks(ctx)
	if err != nil {
		t.Fatalf("OpenTasks: %v", err)
	}
	if len(tasks) != 3 {
		t.Fatalf("got %d open tasks, want 3", len(tasks))
	}
	if tasks[0].Title != "soon" || tasks[1].Title != "later" || tasks[2].Title != "undated" {
		t.Fatalf("order = %s, %s, %s", tasks[0].Title, tasks[1].Title, tasks[2].Title)
	}

	if _, err := s.SetTaskDone(ctx, done.ID, true); err != nil {
		t.Fatalf("SetTaskDone: %v", err)
	}
	open, _ := s.OpenTasks(ctx)
	if len(open) != 2 {
		t.Fatalf("a completed task is still open: %d remain", len(open))
	}
}

func TestTaskCarriesItsLead(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	l, _ := s.CreateLead(ctx, track.Lead{Company: "Harbor Financial"})
	if _, err := s.CreateTask(ctx, track.Task{LeadID: &l.ID, Title: "Complete the take-home assessment"}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	tasks, _ := s.OpenTasks(ctx)
	if len(tasks) != 1 || tasks[0].Lead == nil {
		t.Fatal("the task did not come back with its lead")
	}
	if tasks[0].Lead.Company != "Harbor Financial" {
		t.Errorf("lead = %q", tasks[0].Lead.Company)
	}
}

// Deleting a lead has to take its timeline and tasks with it, or the "what's
// due" panel keeps pointing at something that no longer exists.
func TestDeleteLeadCascades(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	l, _ := s.CreateLead(ctx, track.Lead{Company: "Bridgeway"})
	if _, err := s.AddActivity(ctx, track.Activity{LeadID: l.ID, Kind: track.ActivityNote, Body: "start date already past"}); err != nil {
		t.Fatalf("AddActivity: %v", err)
	}
	if _, err := s.CreateTask(ctx, track.Task{LeadID: &l.ID, Title: "decide"}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	if err := s.DeleteLead(ctx, l.ID); err != nil {
		t.Fatalf("DeleteLead: %v", err)
	}

	if tasks, _ := s.OpenTasks(ctx); len(tasks) != 0 {
		t.Errorf("%d tasks survived the lead", len(tasks))
	}
	if err := s.DeleteLead(ctx, l.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("second delete err = %v, want ErrNotFound", err)
	}
}

func TestLeadCarriesItsContact(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	c, err := s.UpsertContact(ctx, track.Contact{
		Name: "Dana Okafor", Email: "dana@northwind.example",
		Org: "Northwind", RoleTitle: "Senior Technical Recruiter",
	})
	if err != nil {
		t.Fatalf("UpsertContact: %v", err)
	}

	l, err := s.CreateLead(ctx, track.Lead{Company: "Northwind", ContactID: &c.ID})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	if l.Contact == nil {
		t.Fatal("the lead came back without its contact")
	}
	if l.Contact.RoleTitle != "Senior Technical Recruiter" {
		t.Errorf("contact = %+v", l.Contact)
	}

	// The join is a LEFT JOIN, so a lead with no contact must still load.
	bare, err := s.CreateLead(ctx, track.Lead{Company: "Palette"})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	if bare.Contact != nil {
		t.Error("a lead with no contact came back with one")
	}
}

func TestUpdateLead(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	l, _ := s.CreateLead(ctx, track.Lead{Company: "Acme Talent", Title: "Senior Software Engineer"})

	high := 180000
	l.CompMax = &high
	l.Notes = "Asked whether the top of the band is firm."
	l.TechStack = []string{"Go", "Kubernetes"}

	got, err := s.UpdateLead(ctx, l)
	if err != nil {
		t.Fatalf("UpdateLead: %v", err)
	}
	if got.CompMax == nil || *got.CompMax != high {
		t.Error("comp_max did not persist")
	}
	if got.Notes == "" || len(got.TechStack) != 2 {
		t.Errorf("update did not persist: %+v", got)
	}
	if !got.UpdatedAt.After(got.CreatedAt) && got.UpdatedAt.Equal(got.CreatedAt) {
		t.Error("updated_at was not touched")
	}
}

// An invalid enum from a caller must be corrected rather than reaching the
// CHECK constraint as a 500.
func TestInvalidEnumsFallBack(t *testing.T) {
	s := testStore(t)

	l, err := s.CreateLead(t.Context(), track.Lead{
		Company: "Standard Mutual", Status: "promoted", WorkMode: "moon", Source: "pigeon",
	})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	if l.Status != track.StatusNew || l.WorkMode != track.ModeUnknown || l.Source != track.SourceManual {
		t.Fatalf("bad enums were not defaulted: %s / %s / %s", l.Status, l.WorkMode, l.Source)
	}
}

func TestFindLead(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	created, err := s.CreateLead(ctx, track.Lead{Company: "Skyline", Title: "Senior Systems Engineer"})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}

	// Case-insensitive, matching the unique index it stands in for.
	found, err := s.FindLead(ctx, "skyline", "SENIOR SYSTEMS ENGINEER")
	if err != nil {
		t.Fatalf("FindLead: %v", err)
	}
	if found.ID != created.ID {
		t.Fatal("FindLead returned a different lead")
	}

	if _, err := s.FindLead(ctx, "Skyline", "Staff Engineer"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("FindLead for a missing title = %v, want ErrNotFound", err)
	}

	// Leads with an empty title are the common case out of recruiter mail, and
	// the lookup has to match them too.
	if _, err := s.CreateLead(ctx, track.Lead{Company: "Lantern Health"}); err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	if _, err := s.FindLead(ctx, "Lantern Health", ""); err != nil {
		t.Fatalf("FindLead for an untitled lead: %v", err)
	}
}

func TestTaskExists(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	l, _ := s.CreateLead(ctx, track.Lead{Company: "Meridian Media"})
	if _, err := s.CreateTask(ctx, track.Task{Title: "Standalone"}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := s.CreateTask(ctx, track.Task{LeadID: &l.ID, Title: "Attached"}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// A NULL lead_id has to match a nil leadID, which is what IS NOT DISTINCT
	// FROM buys over =.
	ok, err := s.TaskExists(ctx, nil, "Standalone")
	if err != nil || !ok {
		t.Fatalf("TaskExists(nil, Standalone) = %v, %v", ok, err)
	}
	if ok, _ := s.TaskExists(ctx, &l.ID, "Attached"); !ok {
		t.Error("TaskExists missed a lead-attached task")
	}
	// Same title, different owner: not the same task.
	if ok, _ := s.TaskExists(ctx, &l.ID, "Standalone"); ok {
		t.Error("a standalone task matched when scoped to a lead")
	}
	if ok, _ := s.TaskExists(ctx, nil, "Attached"); ok {
		t.Error("a lead-attached task matched when scoped to no lead")
	}
}

// The migration seeds one settings row, and it must be readable before anyone
// has visited the page.
func TestCriteriaDefaultsAreEmpty(t *testing.T) {
	s := testStore(t)

	c, err := s.Criteria(t.Context())
	if err != nil {
		t.Fatalf("Criteria: %v", err)
	}
	if c.CompFloor != nil {
		t.Errorf("default comp floor = %d, want nil", *c.CompFloor)
	}
	if len(c.ExcludeTitles) != 0 || len(c.PreferredCities) != 0 || len(c.PreferredStack) != 0 {
		t.Errorf("default criteria are not empty: %+v", c)
	}
	// An empty criteria set must score nothing out.
	if c.TitleExcluded("Lead Software Engineer") {
		t.Error("default criteria excluded a title")
	}
}

func TestSaveCriteriaRoundTrip(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	floor := 120000
	saved, err := s.SaveCriteria(ctx, track.Criteria{
		CompFloor:            &floor,
		Currency:             "USD",
		PreferredCities:      []string{"Berlin", "Lisbon"},
		RemoteOK:             true,
		ExcludeDistantOnsite: true,
		ExcludeTitles:        []string{"Lead", "Manager"},
		PreferredStack:       []string{"Go"},
	})
	if err != nil {
		t.Fatalf("SaveCriteria: %v", err)
	}
	if saved.CompFloor == nil || *saved.CompFloor != floor {
		t.Fatal("comp floor did not persist")
	}
	if len(saved.PreferredCities) != 2 || len(saved.ExcludeTitles) != 2 {
		t.Fatalf("arrays did not persist: %+v", saved)
	}

	// Saving is an UPDATE of the single row, not an insert.
	again, err := s.SaveCriteria(ctx, track.Criteria{RemoteOK: false})
	if err != nil {
		t.Fatalf("second SaveCriteria: %v", err)
	}
	if again.CompFloor != nil {
		t.Error("clearing the floor did not persist as nil")
	}
	if again.Currency != "USD" {
		t.Errorf("currency defaulted to %q, want USD", again.Currency)
	}
	if !again.UpdatedAt.After(saved.UpdatedAt) && !again.UpdatedAt.Equal(saved.UpdatedAt) {
		t.Error("updated_at went backwards")
	}
}

// A pod starting alongside its database finds nothing listening for the first
// half minute. Both entry points have to wait rather than exit, or an ordinary
// cold start becomes a crash-loop.
func TestConnectWaitsForAnAbsentDatabase(t *testing.T) {
	// Port 1 on the loopback: nothing listens there, and connections are
	// refused immediately rather than hanging, so this exercises the retry
	// path rather than a timeout.
	const dead = "postgres://nobody:nobody@127.0.0.1:1/nothing?sslmode=disable&connect_timeout=1"

	ctx, cancel := context.WithTimeout(t.Context(), 2500*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := store.New(ctx, dead)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("New succeeded against a port with nothing behind it")
	}
	// It must have retried rather than returned on the first refusal.
	if elapsed < time.Second {
		t.Errorf("New gave up after %v; it should retry until the context expires", elapsed)
	}
	// And the error has to name the underlying problem. "context deadline
	// exceeded" alone would send someone looking at timeouts when the real
	// answer is a wrong password or a wrong host.
	if !strings.Contains(err.Error(), "connect") && !strings.Contains(err.Error(), "refused") {
		t.Errorf("error does not carry the last failure: %v", err)
	}
}

func TestMigrateWaitsForAnAbsentDatabase(t *testing.T) {
	const dead = "postgres://nobody:nobody@127.0.0.1:1/nothing?sslmode=disable&connect_timeout=1"

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	start := time.Now()
	err := store.Migrate(ctx, dead)

	if err == nil {
		t.Fatal("Migrate succeeded against a port with nothing behind it")
	}
	if time.Since(start) < time.Second {
		t.Errorf("Migrate gave up after %v; it should retry", time.Since(start))
	}
}

// The wait must not slow down the case where the database is already there.
func TestConnectIsPromptWhenTheDatabaseIsUp(t *testing.T) {
	dsn := os.Getenv("JOBTRACK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set JOBTRACK_TEST_DATABASE_URL to run store tests (see compose.yaml)")
	}
	mustBeATestDatabase(t, dsn)

	start := time.Now()
	s, err := store.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer s.Close()

	if elapsed := time.Since(start); elapsed > retryInterval {
		t.Errorf("New took %v against a live database; the retry loop should not delay the first attempt", elapsed)
	}
}

// retryInterval mirrors the unexported constant in the store package. If that
// changes, this test's assumption about a prompt first attempt changes with it.
const retryInterval = time.Second

// The timeout error has to remain matchable as both a deadline and whatever
// actually went wrong, which is why both are wrapped rather than one formatted.
func TestWaitErrorWrapsBothCauses(t *testing.T) {
	const dead = "postgres://nobody:nobody@127.0.0.1:1/nothing?sslmode=disable&connect_timeout=1"

	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	defer cancel()

	_, err := store.New(ctx, dead)
	if err == nil {
		t.Fatal("New succeeded against a port with nothing behind it")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error is not matchable as a deadline: %v", err)
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) {
		t.Errorf("error does not carry the underlying network failure: %v", err)
	}
}

// Applying a config with a criteria block sets them; applying one without
// leaves whatever is configured alone. That distinction is what makes it safe
// to re-import leads without resetting a rubric.
func TestApplyConfigCriteria(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	dir := t.TempDir()
	withCriteria := filepath.Join(dir, "with.json")
	if err := os.WriteFile(withCriteria, []byte(`{
	  "criteria": {
	    "comp_floor": 120000,
	    "currency": "usd",
	    "preferred_cities": ["Berlin"],
	    "remote_ok": true,
	    "exclude_titles": ["Lead", "Manager"],
	    "preferred_stack": ["Go"]
	  },
	  "leads": [{"company": "Northwind", "title": "Senior Software Engineer"}]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := seed.Apply(ctx, s, withCriteria, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !res.CriteriaSet || res.LeadsCreated != 1 {
		t.Fatalf("result = %+v", res)
	}

	c, err := s.Criteria(ctx)
	if err != nil {
		t.Fatalf("Criteria: %v", err)
	}
	if c.CompFloor == nil || *c.CompFloor != 120000 {
		t.Error("comp floor was not applied")
	}
	if c.Currency != "USD" {
		t.Errorf("currency = %q, want USD (normalised)", c.Currency)
	}
	if !c.TitleExcluded("Engineering Manager") {
		t.Error("title exclusions were not applied")
	}

	// A file with no criteria block must not wipe them.
	noCriteria := filepath.Join(dir, "without.json")
	if err := os.WriteFile(noCriteria, []byte(`{"leads": [{"company": "Beacon Labs"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	res2, err := seed.Apply(ctx, s, noCriteria, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if res2.CriteriaSet {
		t.Error("a file with no criteria block reported setting them")
	}

	after, _ := s.Criteria(ctx)
	if after.CompFloor == nil || *after.CompFloor != 120000 {
		t.Fatal("criteria were reset by a file that did not mention them")
	}
}

// Re-applying the same file must change nothing the second time.
func TestApplyConfigIsIdempotent(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	first, err := seed.Apply(ctx, s, "../../config.example.json", log)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if first.LeadsCreated == 0 || first.TasksCreated == 0 {
		t.Fatalf("the example config imported nothing: %+v", first)
	}

	second, err := seed.Apply(ctx, s, "../../config.example.json", log)
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if second.LeadsCreated != 0 || second.TasksCreated != 0 {
		t.Fatalf("re-applying created rows: %+v", second)
	}
	if second.LeadsSkipped != first.LeadsCreated || second.TasksSkipped != first.TasksCreated {
		t.Fatalf("re-apply did not account for everything: %+v vs %+v", second, first)
	}
}

// Reading a mailbox twice must cost nothing the second time, which is what the
// unique Message-ID and the boolean from RecordMessage are for.
func TestRecordMessageIsIdempotent(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	m := store.EmailMessage{
		MessageID: "abc@example.com",
		FromName:  "Dana Okafor",
		FromEmail: "dana@northwind.example",
		Subject:   "Senior Software Engineer at Northwind",
		Kind:      "recruiter",
	}

	first, fresh, err := s.RecordMessage(ctx, m)
	if err != nil || !fresh {
		t.Fatalf("first RecordMessage: fresh=%v err=%v", fresh, err)
	}
	second, fresh, err := s.RecordMessage(ctx, m)
	if err != nil {
		t.Fatalf("second RecordMessage: %v", err)
	}
	if fresh {
		t.Error("a message already read reported itself as new")
	}
	if second.ID != first.ID {
		t.Error("the second call returned a different row")
	}
	if second.Subject != m.Subject {
		t.Errorf("the existing row came back empty: %+v", second)
	}
}

// A posting reaches you through several digests, and the wording drifts. The
// platform's own identifier is what holds those together.
func TestMatchLeadPrefersExternalID(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	ext := "linkedin:4455562758"
	created, err := s.CreateLead(ctx, track.Lead{
		Company: "Skyline", Title: "Senior Systems Engineer", ExternalID: &ext,
	})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}

	// Same posting, title worded differently in a later digest.
	got, err := s.MatchLead(ctx, &ext, "Skyline", "Sr. Systems Engineer")
	if err != nil {
		t.Fatalf("MatchLead: %v", err)
	}
	if got.ID != created.ID {
		t.Error("the external id did not match an existing lead")
	}

	// No external id: fall back to company and title.
	got, err = s.MatchLead(ctx, nil, "skyline", "SENIOR SYSTEMS ENGINEER")
	if err != nil {
		t.Fatalf("MatchLead by name: %v", err)
	}
	if got.ID != created.ID {
		t.Error("the company and title fallback did not match")
	}

	// Neither: genuinely new.
	if _, err := s.MatchLead(ctx, nil, "Palette", "Staff Engineer"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown lead matched something: %v", err)
	}
}

func TestLinkMessageIsIdempotent(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	l, _ := s.CreateLead(ctx, track.Lead{Company: "Northwind"})
	m, _, err := s.RecordMessage(ctx, store.EmailMessage{MessageID: "link@example.com"})
	if err != nil {
		t.Fatalf("RecordMessage: %v", err)
	}

	for range 2 {
		if err := s.LinkMessage(ctx, l.ID, m.ID); err != nil {
			t.Fatalf("LinkMessage: %v", err)
		}
	}

	msgs, err := s.MessagesForLead(ctx, l.ID)
	if err != nil {
		t.Fatalf("MessagesForLead: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("got %d links, want 1", len(msgs))
	}
}

// A follow-up that names a company but no role belongs on the lead that
// already exists there, not on a second one. This is what stops a recruiter's
// three-message sequence becoming three leads.
func TestMatchLeadFallsBackToCompanyWhenUntitled(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	created, err := s.CreateLead(ctx, track.Lead{
		Company: "Northwind", Title: "Senior Engineer, Email Channel",
	})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}

	// Untitled, and differently cased -- a domain-derived company name.
	got, err := s.MatchLead(ctx, nil, "northwind", "")
	if err != nil {
		t.Fatalf("MatchLead: %v", err)
	}
	if got.ID != created.ID {
		t.Error("an untitled message did not match the company's existing lead")
	}

	// A message that DOES name a different role is a different lead, and must
	// not be swallowed by this fallback.
	if _, err := s.MatchLead(ctx, nil, "Northwind", "Staff Platform Engineer"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a distinct role matched an existing lead: %v", err)
	}

	// And an untitled message for a company with nothing tracked is new.
	if _, err := s.MatchLead(ctx, nil, "Palette", ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an untitled message for an unknown company matched: %v", err)
	}
}
