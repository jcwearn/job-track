package ingest

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/jcwearn/job-track/internal/track"
)

// Candidate is one opportunity read out of a message.
//
// A message yields zero, one, or many: a job-alert digest is a single email
// carrying six unrelated listings, and treating it as one lead is how five of
// them get lost.
type Candidate struct {
	Lead    track.Lead
	Contact *track.Contact
	// ExternalID is the sender's own identifier when there is one -- a job
	// board's posting id. It is a better dedupe key than company and title,
	// because the same posting reaches you through several digests.
	ExternalID string
	// NeedsReview marks a candidate whose company had to be guessed. Mail from
	// a person often names no company at all -- an agency withholding a client,
	// a recruiter opening with "let\'s connect" -- and a guess presented as a
	// fact is worse than one presented as a guess.
	NeedsReview bool
}

// Kind is what sort of mail a message is.
type Kind string

// The kinds this can read.
const (
	KindJobBoardMatch Kind = "job_board_match" // one posting, pushed by a board
	KindDigest        Kind = "digest"          // a saved search, many postings
	KindInMail        Kind = "inmail"          // a platform message from a person
	KindRecruiter     Kind = "recruiter"       // ordinary mail from a person
	KindNotAJob       Kind = "not_a_job"       // marketing, newsletters, invitations
)

// Classify decides what a message is, from its sender and headers rather than
// its subject. Subjects are written to be enticing; headers are written to be
// routed.
func Classify(m Message) Kind {
	domain := m.From.Domain()
	local := strings.ToLower(m.From.Email)

	switch {
	case strings.Contains(local, "donotreply@match.indeed.com"),
		strings.HasSuffix(domain, "match.indeed.com"):
		return KindJobBoardMatch

	case strings.Contains(local, "jobalerts-noreply@linkedin.com"),
		strings.EqualFold(m.Headers["X-LinkedIn-Class"], "SAVEDSEARCH"):
		return KindDigest

	case strings.Contains(local, "inmail-hit-reply@linkedin.com"):
		return KindInMail

	// Connection invitations and "career insights" arrive from the same domain
	// as real mail and carry no opportunity at all.
	case strings.Contains(local, "invitations@linkedin.com"),
		strings.Contains(local, "messages-noreply@linkedin.com"):
		return KindNotAJob

	case looksLikeMarketing(m):
		return KindNotAJob
	}

	return KindRecruiter
}

// marketingSubjects are phrasings that only ever appear on mail selling a
// service rather than offering a role. Matched on the subject because that is
// where the pitch is.
var marketingSubjects = []string{
	"webinar", "unsubscribe", "newsletter",
	"craft a resume", "resume that showcases",
	"empower your job search",
}

func looksLikeMarketing(m Message) bool {
	s := strings.ToLower(m.Subject)
	for _, p := range marketingSubjects {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

// Extract reads every opportunity out of a message.
func Extract(m Message) []Candidate {
	switch Classify(m) {
	case KindJobBoardMatch:
		return extractJobBoardMatch(m)
	case KindDigest:
		return extractDigest(m)
	case KindInMail:
		return extractInMail(m)
	case KindRecruiter:
		return extractRecruiter(m)
	}
	return nil
}

// ---- job-board match ----

// A pushed listing states itself in a block: title, company, location, then
// labelled facts.
//
//	Lead Software Engineer, Backend
//	Vertex
//	Remote
//	Salary: $215,000 - $245,000 a year
//	Work setting: Remote
var (
	reSalaryLine  = regexp.MustCompile(`(?i)^salary:\s*(.+)$`)
	reWorkSetting = regexp.MustCompile(`(?i)^work setting:\s*(.+)$`)
	// "<Title> @ <Company>" and "<Title> at <Company>" are how both boards
	// write the subject, and it is the most reliable statement of either.
	reSubjectAt = regexp.MustCompile(`^(.*?)\s+(?:@|at)\s+(.+?)\s*$`)
)

func extractJobBoardMatch(m Message) []Candidate {
	lines := textLines(m.Text)

	var l track.Lead
	l.Source = track.SourceJobBoard
	l.SourceDetail = "Job board match"
	l.Status = track.StatusNew
	if !m.Date.IsZero() {
		d := m.Date
		l.ReceivedAt = &d
	}

	// The subject is the most reliable statement of title and company.
	if mt := reSubjectAt.FindStringSubmatch(m.Subject); mt != nil {
		l.Title = strings.TrimSpace(mt[1])
		l.Company = strings.TrimSpace(mt[2])
	}

	for i, ln := range lines {
		if mt := reSalaryLine.FindStringSubmatch(ln); mt != nil {
			l.CompMin, l.CompMax = parseBand(mt[1])
			// The three lines above a salary are title, company, location --
			// which is where to get a location, and a fallback for the rest.
			if i >= 3 {
				if l.Title == "" {
					l.Title = lines[i-3]
				}
				if l.Company == "" {
					l.Company = lines[i-2]
				}
				l.WorkMode, l.City = parseLocation(lines[i-1])
			}
			continue
		}
		if mt := reWorkSetting.FindStringSubmatch(ln); mt != nil {
			if mode, _ := parseLocation(mt[1]); mode != track.ModeUnknown {
				l.WorkMode = mode
			}
		}
	}

	if l.Company == "" {
		return nil
	}
	return []Candidate{{Lead: l}}
}

// ---- digest ----

// A digest is listings separated by a rule, each of them:
//
//	<Title>
//	<Company>
//	<City, ST>
//	[a badge line]
//	View job: https://.../jobs/view/<id>/?...
var (
	reDigestSplit = regexp.MustCompile(`(?m)^-{10,}\s*$`)
	reViewJob     = regexp.MustCompile(`(?i)view job:\s*(\S+)`)
	reJobID       = regexp.MustCompile(`/jobs/view/(\d+)`)
	// Badges sit between the location and the link and are never part of it.
	reBadge = regexp.MustCompile(`(?i)^(\d+ (company alum|connection|alumni)s?|this company is actively hiring|` +
		`apply with resume|easy apply|promoted|\d+ (company )?alumni)`)
)

func extractDigest(m Message) []Candidate {
	var out []Candidate

	for _, block := range reDigestSplit.Split(m.Text, -1) {
		link := reViewJob.FindStringSubmatch(block)
		if link == nil {
			// A block with no job link is the header or the footer.
			continue
		}

		// Only the lines before the link describe the job, and they are read
		// backwards from it. The first block of a digest carries the alert's
		// own header ("Your job alert for ...") above the first listing, so
		// counting forwards reads the header as a job.
		before, _, _ := strings.Cut(block, "View job:")
		lines := dropWhile(textLines(before), func(s string) bool {
			return reBadge.MatchString(s) || strings.HasPrefix(s, "http")
		})
		if len(lines) < 2 {
			continue
		}

		var l track.Lead

		// A location line is optional, so it is taken only if the last line
		// actually reads as one.
		if mode, city := parseLocation(lines[len(lines)-1]); mode != track.ModeUnknown || city != "" {
			l.WorkMode, l.City = mode, city
			lines = lines[:len(lines)-1]
		}
		if len(lines) < 2 {
			continue
		}
		l.Company = lines[len(lines)-1]
		l.Title = lines[len(lines)-2]

		// Boards routinely put the arrangement in the title -- "(USA Remote)"
		// -- and that is the only statement of it when the location line is
		// just a city.
		if l.WorkMode == track.ModeUnknown {
			if mode, _ := parseLocation(l.Title); mode != track.ModeUnknown {
				l.WorkMode = mode
			}
		}

		l.Source = track.SourceDigest
		l.SourceDetail = "Saved-search digest"
		l.Status = track.StatusNew
		if !m.Date.IsZero() {
			d := m.Date
			l.ReceivedAt = &d
		}

		c := Candidate{Lead: l}
		if id := reJobID.FindStringSubmatch(link[1]); id != nil {
			c.ExternalID = "linkedin:" + id[1]
		}
		out = append(out, c)
	}

	return out
}

// ---- from a person ----

func extractInMail(m Message) []Candidate {
	c := extractFromPerson(m)
	if c == nil {
		return nil
	}
	c.Lead.Source = track.SourceAgency
	c.Lead.SourceDetail = "Platform InMail"
	return []Candidate{*c}
}

func extractRecruiter(m Message) []Candidate {
	c := extractFromPerson(m)
	if c == nil {
		return nil
	}
	// In-house or agency is not knowable from the mail itself, and guessing
	// wrong on the field that decides whether to hand over an exclusive is
	// worse than leaving it for a human. The sender's domain is recorded so
	// the answer is one glance away.
	c.Lead.Source = track.SourceInHouse
	c.Lead.SourceDetail = "Direct email from " + m.From.Domain()
	return []Candidate{*c}
}

// reCompany pulls a company out of the phrasings people actually use.
var reCompany = regexp.MustCompile(`(?i)\b(?:role|position|opportunity|opening)\s+(?:here\s+)?at\s+([A-Z][\w.&'-]*(?:\s+[A-Z][\w.&'-]*){0,3})`)

func extractFromPerson(m Message) *Candidate {
	var l track.Lead
	l.Status = track.StatusNew
	if !m.Date.IsZero() {
		d := m.Date
		l.ReceivedAt = &d
	}

	subject := stripSubjectPrefix(m.Subject)
	if mt := reSubjectAt.FindStringSubmatch(subject); mt != nil {
		l.Title = cleanName(mt[1])
		if c, ok := cleanCompany(mt[2]); ok {
			l.Company = c
		}
	} else if looksLikeARoleTitle(subject) {
		// Only when the subject reads like a role. Recruiters open with
		// "Let\'s connect!" and "one last time from us", and recording that as
		// a job title makes the board unreadable.
		l.Title = cleanName(subject)
	}

	if l.Company == "" {
		if mt := reCompany.FindStringSubmatch(m.Text); mt != nil {
			if c, ok := cleanCompany(mt[1]); ok {
				l.Company = c
			}
		}
	}

	l.CompMin, l.CompMax = parseBand(m.Subject)
	if l.CompMin == nil && l.CompMax == nil {
		l.CompMin, l.CompMax = parseBand(m.Text)
	}
	l.WorkMode, l.City = parseLocation(m.Subject)
	if l.WorkMode == track.ModeUnknown {
		l.WorkMode, _ = parseLocation(m.Text)
	}

	// A message from a person always yields a contact, even when the role is
	// vague: knowing who wrote is worth more than the role title they withheld.
	contact := &track.Contact{Name: m.From.Name, Email: m.From.Email}
	if contact.Name == "" {
		contact.Name = m.From.Email
	}

	needsReview := false
	if l.Company == "" {
		// Nothing in the message names a company, which is common and not a
		// parse failure: agencies withhold the client on purpose. Fall back to
		// whoever sent it so the lead still lands somewhere a human can fix.
		l.Company = senderOrg(m)
		needsReview = true
	}
	if l.Company == "" {
		return nil
	}

	return &Candidate{Lead: l, Contact: contact, NeedsReview: needsReview}
}

var reSubjectPrefix = regexp.MustCompile(`(?i)^\s*(re|fwd|fw)\s*:\s*`)

func stripSubjectPrefix(s string) string {
	for reSubjectPrefix.MatchString(s) {
		s = reSubjectPrefix.ReplaceAllString(s, "")
	}
	return strings.TrimSpace(s)
}

// ---- shared readers ----

var (
	// Bands as they are actually written: "$215,000 - $245,000 a year",
	// "$160K-$180K", "up to $185k", "150,000 - 200,000 USD".
	reBand   = regexp.MustCompile(`(?i)\$?\s*([\d,]+(?:\.\d+)?)\s*([kK])?\s*(?:-|–|—|to)\s*\$?\s*([\d,]+(?:\.\d+)?)\s*([kK])?`)
	reUpTo   = regexp.MustCompile(`(?i)up to\s*\$?\s*([\d,]+(?:\.\d+)?)\s*([kK])?`)
	reSingle = regexp.MustCompile(`(?i)\$\s*([\d,]+(?:\.\d+)?)\s*([kK])?`)
)

// parseBand reads a compensation range. Both halves are nil when nothing is
// stated, which is the common case and must stay distinct from zero.
func parseBand(s string) (low, high *int) {
	if mt := reBand.FindStringSubmatch(s); mt != nil {
		lo, okLo := money(mt[1], mt[2])
		hi, okHi := money(mt[3], mt[4])
		// A "k" on only the upper half applies to both: "$160-180K".
		if okLo && okHi && mt[2] == "" && mt[4] != "" && lo < 1000 {
			lo *= 1000
		}
		if okLo && okHi && hi >= lo && plausibleSalary(lo) && plausibleSalary(hi) {
			return &lo, &hi
		}
	}
	if mt := reUpTo.FindStringSubmatch(s); mt != nil {
		if hi, ok := money(mt[1], mt[2]); ok && plausibleSalary(hi) {
			return nil, &hi
		}
	}
	if mt := reSingle.FindStringSubmatch(s); mt != nil {
		if v, ok := money(mt[1], mt[2]); ok && plausibleSalary(v) {
			return &v, &v
		}
	}
	return nil, nil
}

func money(digits, suffix string) (int, bool) {
	f, err := strconv.ParseFloat(strings.ReplaceAll(digits, ",", ""), 64)
	if err != nil {
		return 0, false
	}
	if suffix != "" {
		f *= 1000
	}
	return int(f), true
}

// plausibleSalary rejects the numbers that are not salaries -- a year, a job
// id, a phone number, a referral bonus. Anything outside this range is far
// more likely to be one of those than a base.
func plausibleSalary(v int) bool { return v >= 30000 && v <= 2000000 }

var (
	reRemote = regexp.MustCompile(`(?i)\b(fully remote|remote-first|100% remote|remote)\b`)
	reHybrid = regexp.MustCompile(`(?i)\bhybrid\b`)
	reOnsite = regexp.MustCompile(`(?i)\b(on-?site|in office|in-person)\b`)
	// "Springfield, IL", "Springfield Metropolitan Area", "Berlin, DE".
	reCity = regexp.MustCompile(`^([A-Z][\w.'-]*(?:\s+[A-Z][\w.'-]*){0,3}),\s*([A-Z]{2}|[A-Z][a-z]+)$`)
	reArea = regexp.MustCompile(`^([A-Z][\w.'-]*(?:\s+[A-Z][\w.'-]*){0,3})\s+(?:Metropolitan Area|Metro Area)$`)
)

// parseLocation reads a work mode and a city out of a line.
//
// Hybrid is checked before remote because "hybrid remote" is a real phrasing
// and means hybrid; onsite is checked last because a remote listing often
// mentions an office.
func parseLocation(s string) (mode track.WorkMode, city string) {
	s = strings.TrimSpace(s)

	mode = track.ModeUnknown
	switch {
	case reHybrid.MatchString(s):
		mode = track.ModeHybrid
	case reRemote.MatchString(s):
		mode = track.ModeRemote
	case reOnsite.MatchString(s):
		mode = track.ModeOnsite
	}

	if mt := reCity.FindStringSubmatch(s); mt != nil {
		city = mt[0]
	} else if mt := reArea.FindStringSubmatch(s); mt != nil {
		city = mt[1]
	}

	return mode, city
}

// textLines splits a body into trimmed, non-empty lines with the
// quoted-printable soft-break artefacts removed.
func textLines(s string) []string {
	var out []string
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(strings.ReplaceAll(ln, "\r", ""))
		ln = strings.TrimSuffix(ln, "=20")
		ln = strings.TrimSpace(ln)
		if ln != "" {
			out = append(out, ln)
		}
	}
	return out
}

func dropWhile(in []string, drop func(string) bool) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if !drop(v) {
			out = append(out, v)
		}
	}
	return out
}

// roleWords are the words a job title contains. A subject with none of them is
// a greeting, not a role.
var roleWords = []string{
	"engineer", "developer", "architect", "scientist", "analyst", "programmer",
	"sre", "devops", "sdet", "cto", "technologist", "consultant",
}

func looksLikeARoleTitle(s string) bool {
	lower := strings.ToLower(s)
	for _, w := range roleWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

// senderOrg names whoever sent a message, for use when nothing else does.
//
// The sending domain is usually the answer, but not for platform mail: every
// InMail comes from linkedin.com, and recording that as the company would file
// six different agencies under one name. The display name carries the person,
// so it is used instead once the platform suffix is stripped.
func senderOrg(m Message) string {
	domain := m.From.Domain()

	if isPlatformDomain(domain) {
		name := reViaPlatform.ReplaceAllString(m.From.Name, "")
		if name = cleanName(name); name != "" {
			return "Unknown (via " + name + ")"
		}
		return ""
	}
	return domain
}

var (
	reViaPlatform    = regexp.MustCompile(`(?i)\s+via\s+\w+\s*$`)
	platformDomains  = []string{"linkedin.com", "indeed.com", "ziprecruiter.com", "dice.com"}
	reTrailingPunct  = regexp.MustCompile(`[\s.,;:!\-]+$`)
	reLeadingPunct   = regexp.MustCompile(`^[\s.,;:!\-]+`)
	reCollapseSpaces = regexp.MustCompile(`\s+`)
)

func isPlatformDomain(d string) bool {
	for _, p := range platformDomains {
		if d == p || strings.HasSuffix(d, "."+p) {
			return true
		}
	}
	return false
}

// cleanName trims the punctuation a sentence leaves on a name lifted out of it
// -- "a role at Northwind." yields the trailing full stop otherwise.
func cleanName(s string) string {
	s = reCollapseSpaces.ReplaceAllString(strings.TrimSpace(s), " ")
	s = reTrailingPunct.ReplaceAllString(s, "")
	s = reLeadingPunct.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// reParenthetical is the "(Fully Remote)" that subjects append to a company.
// It is a statement about the role, and carrying it into the company name
// produces two companies where there is one.
var reParenthetical = regexp.MustCompile(`\s*\([^)]*\)\s*$`)

// genericClients are the phrasings agencies use in place of naming a client.
// Reading one as a company name files every agency lead under the same
// meaningless heading.
var genericClients = []string{
	"one of our clients", "our client", "a client", "our partner",
	"a leading company", "a fast-growing company", "confidential", "stealth",
}

// cleanCompany normalises a company name and reports whether it is real.
func cleanCompany(s string) (string, bool) {
	s = cleanName(reParenthetical.ReplaceAllString(cleanName(s), ""))
	if s == "" {
		return "", false
	}
	lower := strings.ToLower(s)
	for _, g := range genericClients {
		if lower == g || strings.HasPrefix(lower, g) {
			return "", false
		}
	}
	return s, true
}
