// Package track holds the domain: what a lead is, where it sits in the
// pipeline, and the vocabulary the rest of the program scores and renders it
// with.
//
// Nothing here talks to Postgres or to HTTP. The enums in particular are
// deliberately plain strings rather than Postgres enum types -- a search grows
// new statuses as it goes, and ALTER TYPE is a migration where adding a string
// to a CHECK constraint is a one-liner.
package track

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// reParenGroup matches a parenthetical aside in a job title.
var reParenGroup = regexp.MustCompile(`\([^)]*\)`)

// Status is a lead's position in the pipeline.
type Status string

// The pipeline, in order. Board columns render in exactly this sequence.
const (
	StatusNew        Status = "new"
	StatusTriaged    Status = "triaged"
	StatusInterested Status = "interested"
	StatusApplied    Status = "applied"
	StatusScreening  Status = "screening"
	StatusInterview  Status = "interview"
	StatusOffer      Status = "offer"
	StatusRejected   Status = "rejected"
	StatusDeclined   Status = "declined"
	StatusArchived   Status = "archived"
)

// Statuses is every status in pipeline order.
var Statuses = []Status{
	StatusNew, StatusTriaged, StatusInterested, StatusApplied, StatusScreening,
	StatusInterview, StatusOffer, StatusRejected, StatusDeclined, StatusArchived,
}

// activeStatuses are the ones that get a board column. The three terminal
// statuses are reachable from the lead page and listed under a filter, because
// a board with a "rejected" column that only ever grows is a board you stop
// looking at.
var activeStatuses = []Status{
	StatusNew, StatusTriaged, StatusInterested, StatusApplied, StatusScreening,
	StatusInterview, StatusOffer,
}

// ActiveStatuses returns the statuses the board draws as columns.
func ActiveStatuses() []Status { return slices.Clone(activeStatuses) }

// Terminal reports whether a status means the lead is done moving.
func (s Status) Terminal() bool {
	return s == StatusRejected || s == StatusDeclined || s == StatusArchived
}

// Valid reports whether s is a status this program knows.
func (s Status) Valid() bool { return slices.Contains(Statuses, s) }

// Label is the human-facing name.
func (s Status) Label() string {
	switch s {
	case StatusNew:
		return "New"
	case StatusTriaged:
		return "Triaged"
	case StatusInterested:
		return "Interested"
	case StatusApplied:
		return "Applied"
	case StatusScreening:
		return "Screening"
	case StatusInterview:
		return "Interview"
	case StatusOffer:
		return "Offer"
	case StatusRejected:
		return "Rejected"
	case StatusDeclined:
		return "Declined"
	case StatusArchived:
		return "Archived"
	}
	return string(s)
}

// WorkMode is where the work happens.
type WorkMode string

// The work modes. Unknown is common and honest: most recruiter mail never says.
const (
	ModeUnknown WorkMode = "unknown"
	ModeRemote  WorkMode = "remote"
	ModeHybrid  WorkMode = "hybrid"
	ModeOnsite  WorkMode = "onsite"
)

// WorkModes is every work mode.
var WorkModes = []WorkMode{ModeUnknown, ModeRemote, ModeHybrid, ModeOnsite}

// Valid reports whether m is a work mode this program knows.
func (m WorkMode) Valid() bool { return slices.Contains(WorkModes, m) }

// Label is the human-facing name.
func (m WorkMode) Label() string {
	if m == ModeUnknown || m == "" {
		return "Unknown"
	}
	return strings.ToUpper(string(m)[:1]) + string(m)[1:]
}

// Source is how a lead arrived, and it is a quality signal rather than a
// bookkeeping detail. An in-house recruiter who read your background converts
// at a wholly different rate than an automated job-board blast, and the scorer
// weights this accordingly.
type Source string

// The sources, roughly best-to-worst as predictors.
const (
	SourceInHouse  Source = "inhouse_recruiter"
	SourceAgency   Source = "agency_recruiter"
	SourceReferral Source = "referral"
	SourceJobBoard Source = "job_board"
	SourceDigest   Source = "digest"
	SourceOutbound Source = "outbound"
	SourceManual   Source = "manual"
)

// Sources is every source.
var Sources = []Source{
	SourceInHouse, SourceAgency, SourceReferral, SourceJobBoard,
	SourceDigest, SourceOutbound, SourceManual,
}

// Valid reports whether s is a source this program knows.
func (s Source) Valid() bool { return slices.Contains(Sources, s) }

// Label is the human-facing name.
func (s Source) Label() string {
	switch s {
	case SourceInHouse:
		return "In-house recruiter"
	case SourceAgency:
		return "Agency recruiter"
	case SourceReferral:
		return "Referral"
	case SourceJobBoard:
		return "Job board"
	case SourceDigest:
		return "Job alert digest"
	case SourceOutbound:
		return "Outbound (mine)"
	case SourceManual:
		return "Manual entry"
	}
	return string(s)
}

// Lead is one opportunity.
//
// Company is the only required field, and that is deliberate: most recruiter
// mail names a company and very little else. A tracker that demands a salary
// band before it will record a lead is a tracker you route around with a text
// file.
type Lead struct {
	ID        string
	Company   string
	Title     string
	Status    Status
	WorkMode  WorkMode
	City      string
	CompMin   *int // annual USD base; nil means not stated
	CompMax   *int
	TechStack []string
	Source    Source
	// SourceDetail is the specific channel -- which job board, which
	// platform, which saved search.
	SourceDetail string
	URL          string
	Notes        string
	// Grade and GradeReasons come from the scorer. Reasons are stored
	// alongside the grade because an opaque letter is not something you would
	// triage on, and the UI shows both.
	Grade        string
	GradeReasons []string
	// ExternalID is the sending platform's own identifier for a posting, when
	// it gives one.
	ExternalID *string
	// NeedsReview marks a lead whose company was guessed during ingestion.
	NeedsReview bool
	ContactID   *string
	ReceivedAt  *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time

	// Contact is populated by the store's list and get queries; it is not a
	// column.
	Contact *Contact
}

// CompLabel renders the band the way the emails state it.
func (l Lead) CompLabel() string {
	switch {
	case l.CompMin == nil && l.CompMax == nil:
		return "Not stated"
	case l.CompMin == nil:
		return "up to " + money(*l.CompMax)
	case l.CompMax == nil:
		return money(*l.CompMin) + "+"
	case *l.CompMin == *l.CompMax:
		return money(*l.CompMin)
	}
	return money(*l.CompMin) + " – " + money(*l.CompMax)
}

// LocationLabel combines the work mode and the city into the one string a board
// card has room for.
func (l Lead) LocationLabel() string {
	switch {
	case l.City != "" && l.WorkMode != ModeUnknown && l.WorkMode != "":
		return l.WorkMode.Label() + " · " + l.City
	case l.City != "":
		return l.City
	case l.WorkMode != "" && l.WorkMode != ModeUnknown:
		return l.WorkMode.Label()
	}
	return "Location unknown"
}

// money formats whole units as 120k, or in full below five figures. Every
// number this program prints is a salary, so there is one format and no
// options. Fractional thousands are preserved -- posted bands are not always
// round, and rounding 152,900 to 152k quietly loses the figure.
func money(v int) string {
	if v >= 1000 && v%1000 == 0 {
		return "$" + itoa(v/1000) + "k"
	}
	if v >= 1000 {
		return "$" + itoa(v/1000) + "." + itoa((v%1000)/100) + "k"
	}
	return "$" + itoa(v)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// Contact is a person attached to a lead.
type Contact struct {
	ID          string
	Name        string
	Email       string
	Org         string
	RoleTitle   string
	Phone       string
	LinkedInURL string
	// IsAgency separates third-party recruiters from in-house ones, which is
	// the distinction that decides whether you hand over an exclusive.
	IsAgency  bool
	Notes     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ActivityKind is what happened.
type ActivityKind string

// The activity kinds.
const (
	ActivityNote          ActivityKind = "note"
	ActivityEmailReceived ActivityKind = "email_received"
	ActivityEmailSent     ActivityKind = "email_sent"
	ActivityStatusChange  ActivityKind = "status_change"
	ActivityCall          ActivityKind = "call"
	ActivityAssessment    ActivityKind = "assessment"
	ActivityApplication   ActivityKind = "application"
)

// ActivityKinds is every activity kind.
var ActivityKinds = []ActivityKind{
	ActivityNote, ActivityEmailReceived, ActivityEmailSent, ActivityStatusChange,
	ActivityCall, ActivityAssessment, ActivityApplication,
}

// Valid reports whether k is an activity kind this program knows.
func (k ActivityKind) Valid() bool { return slices.Contains(ActivityKinds, k) }

// Label is the human-facing name.
func (k ActivityKind) Label() string {
	switch k {
	case ActivityNote:
		return "Note"
	case ActivityEmailReceived:
		return "Email received"
	case ActivityEmailSent:
		return "Email sent"
	case ActivityStatusChange:
		return "Status change"
	case ActivityCall:
		return "Call"
	case ActivityAssessment:
		return "Assessment"
	case ActivityApplication:
		return "Application"
	}
	return string(k)
}

// Activity is one append-only event on a lead's timeline.
//
// Nothing updates or deletes these. The timeline is the record of what actually
// happened, and a search you are running for months is exactly the situation
// where "did I already reply to this person" is a real question.
type Activity struct {
	ID         string
	LeadID     string
	Kind       ActivityKind
	Body       string
	OccurredAt time.Time
	CreatedAt  time.Time
}

// Task is a next action, optionally attached to a lead.
//
// LeadID is nullable because plenty of the work in a search belongs to no lead
// at all: fixing a job-board profile, or chasing a referral that has no posting
// behind it yet.
type Task struct {
	ID        string
	LeadID    *string
	Title     string
	DueOn     *time.Time
	DoneAt    *time.Time
	CreatedAt time.Time

	// Lead is populated by the store's list query when LeadID is set.
	Lead *Lead
}

// Done reports whether the task is complete.
func (t Task) Done() bool { return t.DoneAt != nil }

// Overdue reports whether the task has a due date in the past and is not done.
func (t Task) Overdue(now time.Time) bool {
	return t.DoneAt == nil && t.DueOn != nil && t.DueOn.Before(now)
}

// Criteria is what counts as a good lead, and it is data rather than
// constants.
//
// A comp floor, the cities that work, the titles to rule out, the languages
// worth a bonus -- all of that is personal to whoever is running the search.
// Baking it into the binary would make this one person's tool, and putting it
// in deployment manifests would put a salary target into a Git repository. It
// lives in the database and is edited in the UI.
//
// The zero value applies no criteria at all, which is the honest default
// before anyone has said what they want: nothing is scored out.
type Criteria struct {
	// CompFloor is the base salary below which a lead is flagged. nil means
	// no floor is being applied, which is distinct from a floor of zero.
	CompFloor *int
	Currency  string

	PreferredCities []string
	RemoteOK        bool
	// ExcludeDistantOnsite rules out onsite roles outside PreferredCities.
	ExcludeDistantOnsite bool

	// ExcludeTitles are case-insensitive substrings that disqualify a role on
	// its title alone -- "Lead", "Manager", "Director".
	ExcludeTitles []string
	// PreferredStack are languages and technologies worth a bonus.
	PreferredStack []string
	// PreferredCompanies are places worth a bonus whatever the posting says --
	// a former employer, somewhere a referral is available. This is the only
	// criterion about the searcher rather than the role, and it exists because
	// the strongest signal in a search is usually not written in the mail.
	PreferredCompanies []string

	UpdatedAt time.Time
}

// TitleExcluded reports whether a role title matches any exclusion.
//
// Substring rather than word matching, because the titles worth ruling out
// appear in forms a word list would miss: "Engineering Manager", "Team Lead",
// "Lead Software Engineer".
//
// The exception is a posting written as an alternation -- "Senior / Lead /
// Principal Software Engineer" is one req open at three levels, and one of
// them is the level being looked for. Excluding it loses a real opportunity
// rather than filtering a wrong one, so a title whose alternatives are not all
// excluded is kept.
func (c Criteria) TitleExcluded(title string) bool {
	if len(c.ExcludeTitles) == 0 || strings.TrimSpace(title) == "" {
		return false
	}

	if alts := splitAlternation(title); len(alts) > 1 {
		for _, alt := range alts {
			if !c.matchesExclusion(alt) {
				return false
			}
		}
		return true
	}

	return c.matchesExclusion(title)
}

func (c Criteria) matchesExclusion(title string) bool {
	lower := strings.ToLower(title)
	for _, ex := range c.ExcludeTitles {
		if ex = strings.ToLower(strings.TrimSpace(ex)); ex != "" && strings.Contains(lower, ex) {
			return true
		}
	}
	return false
}

// splitAlternation expands "Senior / Lead / Principal Software Engineer" into
// the three titles it stands for.
//
// The trailing noun phrase belongs to every alternative -- the last segment
// carries it, and the earlier ones are bare levels -- so it is appended to
// each. A title with no slash, or one whose segments are long enough to be
// whole titles in their own right, is returned unchanged.
func splitAlternation(title string) []string {
	// Parenthetical groups are stripped first: "(Infrastructure/Platform)" is
	// a slash that has nothing to do with seniority, and splitting on it turns
	// a three-level alternation into fragments that parse as neither.
	bare := strings.TrimSpace(reParenGroup.ReplaceAllString(title, " "))
	if !strings.Contains(bare, "/") {
		return []string{title}
	}

	parts := strings.Split(bare, "/")
	last := strings.TrimSpace(parts[len(parts)-1])

	// The tail has to look like "<Level> <Role>" for the earlier bare levels
	// to borrow from. Without it this is a slash used for something else, like
	// "Backend/Full Stack".
	words := strings.Fields(last)
	if len(words) < 2 {
		return []string{title}
	}
	suffix := strings.Join(words[1:], " ")

	out := make([]string, 0, len(parts))
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if i == len(parts)-1 {
			out = append(out, p)
			continue
		}
		// A segment that is already several words is its own title.
		if len(strings.Fields(p)) > 2 {
			return []string{title}
		}
		out = append(out, p+" "+suffix)
	}
	return out
}

// MeetsCompFloor reports whether a lead clears the floor, scoring on the top of
// the band.
//
// A lead with no stated band passes. Most recruiter mail states none, and
// treating silence as failure would rule out most of the inbox on a fact
// nobody asserted.
func (c Criteria) MeetsCompFloor(l Lead) bool {
	if c.CompFloor == nil {
		return true
	}
	top := l.CompMax
	if top == nil {
		top = l.CompMin
	}
	if top == nil {
		return true
	}
	return *top >= *c.CompFloor
}

// CompanyPreferred reports whether a company is one worth a bonus.
//
// Substring, case-insensitive, in both directions -- ingestion writes
// "Meridian Media" where the list says "Meridian", and a saved search writes
// "CNN Worldwide" where the list says "CNN".
func (c Criteria) CompanyPreferred(company string) bool {
	lower := strings.ToLower(strings.TrimSpace(company))
	if lower == "" {
		return false
	}
	for _, p := range c.PreferredCompanies {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" &&
			(strings.Contains(lower, p) || strings.Contains(p, lower)) {
			return true
		}
	}
	return false
}

// CityPreferred reports whether a city is one of the preferred ones.
func (c Criteria) CityPreferred(city string) bool {
	lower := strings.ToLower(strings.TrimSpace(city))
	if lower == "" {
		return false
	}
	for _, p := range c.PreferredCities {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" && strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// LocationAcceptable reports whether a lead's location is one worth pursuing.
func (c Criteria) LocationAcceptable(l Lead) bool {
	switch l.WorkMode {
	case ModeRemote:
		return c.RemoteOK
	case ModeOnsite, ModeHybrid:
		if !c.ExcludeDistantOnsite || len(c.PreferredCities) == 0 {
			return true
		}
		// An onsite role with no city stated is not evidence of a bad
		// location, so it is not ruled out on one.
		return l.City == "" || c.CityPreferred(l.City)
	}
	return true
}
