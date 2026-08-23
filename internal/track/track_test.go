package track

import (
	"testing"
	"time"
)

func TestCompLabel(t *testing.T) {
	i := func(v int) *int { return &v }

	tests := []struct {
		name string
		min  *int
		max  *int
		want string
	}{
		{"not stated", nil, nil, "Not stated"},
		{"band", i(150000), i(200000), "$150k – $200k"},
		{"ceiling only", nil, i(210000), "up to $210k"},
		{"floor only", i(120000), nil, "$120k+"},
		{"single figure", i(210000), i(210000), "$210k"},
		// Posted bands are not always round. A formatter that rounds
		// 152,900 to 152k is quietly losing the figure.
		{"not a round thousand", i(152900), i(257100), "$152.9k – $257.1k"},
		{"below six figures", i(900), i(900), "$900"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := Lead{CompMin: tt.min, CompMax: tt.max}
			if got := l.CompLabel(); got != tt.want {
				t.Errorf("CompLabel() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLocationLabel(t *testing.T) {
	tests := []struct {
		name string
		mode WorkMode
		city string
		want string
	}{
		{"both", ModeHybrid, "Berlin, DE", "Hybrid · Berlin, DE"},
		{"mode only", ModeRemote, "", "Remote"},
		{"city only", ModeUnknown, "Lisbon, PT", "Lisbon, PT"},
		{"neither", ModeUnknown, "", "Location unknown"},
		{"empty mode is unknown", "", "", "Location unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := Lead{WorkMode: tt.mode, City: tt.city}
			if got := l.LocationLabel(); got != tt.want {
				t.Errorf("LocationLabel() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStatusTerminal(t *testing.T) {
	for _, s := range []Status{StatusRejected, StatusDeclined, StatusArchived} {
		if !s.Terminal() {
			t.Errorf("%s should be terminal", s)
		}
	}
	for _, s := range ActiveStatuses() {
		if s.Terminal() {
			t.Errorf("%s is a board column and must not be terminal", s)
		}
	}
}

// The board renders ActiveStatuses directly, so a status that is neither
// active nor terminal would silently never appear anywhere.
func TestEveryStatusIsActiveOrTerminal(t *testing.T) {
	active := make(map[Status]bool, len(ActiveStatuses()))
	for _, s := range ActiveStatuses() {
		active[s] = true
	}
	for _, s := range Statuses {
		if !active[s] && !s.Terminal() {
			t.Errorf("%s appears on no board column and is not terminal", s)
		}
	}
}

func TestActiveStatusesIsACopy(t *testing.T) {
	got := ActiveStatuses()
	got[0] = "clobbered"
	if ActiveStatuses()[0] != StatusNew {
		t.Fatal("ActiveStatuses returned the package-level slice; a caller can corrupt the board")
	}
}

func TestValid(t *testing.T) {
	if Status("promoted").Valid() {
		t.Error("unknown status reported valid")
	}
	if !StatusOffer.Valid() {
		t.Error("StatusOffer reported invalid")
	}
	if WorkMode("moon").Valid() {
		t.Error("unknown work mode reported valid")
	}
	if Source("carrier_pigeon").Valid() {
		t.Error("unknown source reported valid")
	}
	if ActivityKind("telepathy").Valid() {
		t.Error("unknown activity kind reported valid")
	}
}

func TestTaskOverdue(t *testing.T) {
	now := time.Date(2026, 8, 23, 12, 0, 0, 0, time.UTC)
	past := now.AddDate(0, 0, -1)
	future := now.AddDate(0, 0, 1)

	tests := []struct {
		name string
		task Task
		want bool
	}{
		{"undated is never overdue", Task{}, false},
		{"due tomorrow", Task{DueOn: &future}, false},
		{"due yesterday", Task{DueOn: &past}, true},
		{"done yesterday's task", Task{DueOn: &past, DoneAt: &now}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.task.Overdue(now); got != tt.want {
				t.Errorf("Overdue() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWorkModeLabel(t *testing.T) {
	if got := ModeUnknown.Label(); got != "Unknown" {
		t.Errorf("ModeUnknown.Label() = %q", got)
	}
	if got := WorkMode("").Label(); got != "Unknown" {
		t.Errorf("empty WorkMode.Label() = %q, want Unknown", got)
	}
	if got := ModeHybrid.Label(); got != "Hybrid" {
		t.Errorf("ModeHybrid.Label() = %q", got)
	}
}

func TestCriteriaTitleExcluded(t *testing.T) {
	c := Criteria{ExcludeTitles: []string{"Lead", "Manager", "Director", " VP "}}

	excluded := []string{
		"Lead Software Engineer, Backend",
		"Engineering Manager",
		"Team Lead",
		"Director of Engineering",
		"engineer lead senior", // real postings word it this way round too
		"VP Engineering",
	}
	for _, title := range excluded {
		if !c.TitleExcluded(title) {
			t.Errorf("TitleExcluded(%q) = false, want true", title)
		}
	}

	kept := []string{
		"Senior Software Engineer",
		"Staff Software Engineer, Backend",
		"Principal Engineer",
		"", // an unstated title is not evidence of a bad one
	}
	for _, title := range kept {
		if c.TitleExcluded(title) {
			t.Errorf("TitleExcluded(%q) = true, want false", title)
		}
	}

	// The zero value applies no rules.
	if (Criteria{}).TitleExcluded("Lead Software Engineer") {
		t.Error("empty criteria excluded a title")
	}
}

func TestCriteriaMeetsCompFloor(t *testing.T) {
	i := func(v int) *int { return &v }
	floor := Criteria{CompFloor: i(100000)}

	tests := []struct {
		name string
		lead Lead
		want bool
	}{
		// Silence is not failure. Most recruiter mail states no band, and
		// treating that as below-floor would rule out most of an inbox on a
		// fact nobody asserted.
		{"no band stated", Lead{}, true},
		{"top of band clears", Lead{CompMin: i(90000), CompMax: i(110000)}, true},
		{"top of band exactly at floor", Lead{CompMax: i(100000)}, true},
		{"whole band below", Lead{CompMin: i(70000), CompMax: i(95000)}, false},
		// Only a minimum stated: that minimum is the top of what is known.
		{"floor-only above", Lead{CompMin: i(130000)}, true},
		{"floor-only below", Lead{CompMin: i(60000)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := floor.MeetsCompFloor(tt.lead); got != tt.want {
				t.Errorf("MeetsCompFloor() = %v, want %v", got, tt.want)
			}
		})
	}

	if !(Criteria{}).MeetsCompFloor(Lead{CompMax: i(1)}) {
		t.Error("empty criteria applied a floor")
	}
}

func TestCriteriaLocationAcceptable(t *testing.T) {
	c := Criteria{
		PreferredCities:      []string{"Berlin"},
		RemoteOK:             true,
		ExcludeDistantOnsite: true,
	}

	tests := []struct {
		name string
		lead Lead
		want bool
	}{
		{"remote when remote is ok", Lead{WorkMode: ModeRemote}, true},
		{"hybrid in a preferred city", Lead{WorkMode: ModeHybrid, City: "Berlin, DE"}, true},
		{"onsite elsewhere", Lead{WorkMode: ModeOnsite, City: "Lisbon, PT"}, false},
		// An onsite role with no city is not evidence of a bad location.
		{"onsite with no city", Lead{WorkMode: ModeOnsite}, true},
		{"unknown mode", Lead{WorkMode: ModeUnknown}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := c.LocationAcceptable(tt.lead); got != tt.want {
				t.Errorf("LocationAcceptable() = %v, want %v", got, tt.want)
			}
		})
	}

	noRemote := Criteria{PreferredCities: []string{"Berlin"}, RemoteOK: false, ExcludeDistantOnsite: true}
	if noRemote.LocationAcceptable(Lead{WorkMode: ModeRemote}) {
		t.Error("remote accepted when RemoteOK is false")
	}

	// With no preferred cities there is nothing to be distant from.
	anywhere := Criteria{RemoteOK: true, ExcludeDistantOnsite: true}
	if !anywhere.LocationAcceptable(Lead{WorkMode: ModeOnsite, City: "Lisbon, PT"}) {
		t.Error("onsite ruled out with no preferred cities configured")
	}
}

// A req open at several levels is one of them being the level you want.
// Excluding it loses a real opportunity rather than filtering a wrong one.
func TestTitleExclusionHandlesAlternations(t *testing.T) {
	c := Criteria{ExcludeTitles: []string{"Lead", "Manager", "Director", "VP"}}

	kept := []string{
		"Senior / Lead / Principal Software Engineer, Full Stack (Product)",
		"Senior / Lead / Principal Software Engineer - Foundations Team",
		// A slash inside a parenthetical has nothing to do with seniority.
		"Senior / Lead / Principal Software Engineer - Foundations Team (Infrastructure/Platform)",
		"Software Engineer/Senior Software Engineer - AI Platform",
		// A slash used for something other than levels.
		"Senior Backend/Full Stack Engineer",
	}
	for _, title := range kept {
		if c.TitleExcluded(title) {
			t.Errorf("TitleExcluded(%q) = true; a Senior-eligible req was ruled out", title)
		}
	}

	excluded := []string{
		"Lead Software Engineer, Backend",
		"Engineer Lead Senior",
		"Sr. Lead Data Engineer",
		// Every alternative is excluded, so the whole thing is.
		"Lead / Principal Engineering Manager",
	}
	for _, title := range excluded {
		if !c.TitleExcluded(title) {
			t.Errorf("TitleExcluded(%q) = false; it should be ruled out", title)
		}
	}
}
