package ingest_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jcwearn/job-track/internal/ingest"
	"github.com/jcwearn/job-track/internal/track"
)

func parseFixture(t *testing.T, name string) ingest.Message {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer func() { _ = f.Close() }()

	m, err := ingest.Parse(f)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return m
}

func TestClassify(t *testing.T) {
	tests := map[string]ingest.Kind{
		"job-board-match.eml": ingest.KindJobBoardMatch,
		"digest.eml":          ingest.KindDigest,
		"inmail.eml":          ingest.KindInMail,
		"recruiter.eml":       ingest.KindRecruiter,
		"marketing.eml":       ingest.KindNotAJob,
		"invitation.eml":      ingest.KindNotAJob,
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			if got := ingest.Classify(parseFixture(t, name)); got != want {
				t.Errorf("Classify() = %q, want %q", got, want)
			}
		})
	}
}

// The plain-text part is the one that parses. Taking the HTML alternative, or
// both, is the difference between a readable body and a wall of table markup.
func TestParseTakesPlainTextOnly(t *testing.T) {
	m := parseFixture(t, "job-board-match.eml")

	if !contains(m.Text, "Salary: $215,000 - $245,000 a year") {
		t.Error("plain body missing")
	}
	if contains(m.Text, "<html>") || contains(m.Text, "<table>") {
		t.Error("HTML alternative leaked into the parsed body")
	}
	if m.Subject != "Lead Software Engineer, Backend @ Vertex" {
		t.Errorf("subject = %q", m.Subject)
	}
	if m.From.Domain() != "match.indeed.com" {
		t.Errorf("from domain = %q", m.From.Domain())
	}
	if m.ID != "board-match-1@match.indeed.com" {
		t.Errorf("message id = %q (angle brackets should be stripped)", m.ID)
	}
}

// Quoted-printable soft breaks split words across lines. Left encoded, the
// body reads as gibberish and nothing matches.
func TestParseDecodesQuotedPrintable(t *testing.T) {
	m := parseFixture(t, "recruiter.eml")
	if !contains(m.Text, "product surfaces customers use") {
		t.Errorf("soft-wrapped line was not rejoined:\n%s", m.Text)
	}
	if contains(m.Text, "=\n") {
		t.Error("quoted-printable escapes survived decoding")
	}
}

func TestExtractJobBoardMatch(t *testing.T) {
	got := ingest.Extract(parseFixture(t, "job-board-match.eml"))
	if len(got) != 1 {
		t.Fatalf("got %d candidates, want 1", len(got))
	}
	l := got[0].Lead

	if l.Company != "Vertex" {
		t.Errorf("company = %q", l.Company)
	}
	if l.Title != "Lead Software Engineer, Backend" {
		t.Errorf("title = %q", l.Title)
	}
	if l.CompMin == nil || *l.CompMin != 215000 || l.CompMax == nil || *l.CompMax != 245000 {
		t.Errorf("band = %v", l.CompLabel())
	}
	if l.WorkMode != track.ModeRemote {
		t.Errorf("work mode = %q", l.WorkMode)
	}
	if l.Source != track.SourceJobBoard {
		t.Errorf("source = %q", l.Source)
	}
	if l.ReceivedAt == nil {
		t.Error("received date not carried over")
	}
}

// One digest is many unrelated listings. Treating it as a single lead loses
// all but one of them, which is the single most consequential thing this
// package gets right or wrong.
func TestExtractDigestYieldsEveryListing(t *testing.T) {
	got := ingest.Extract(parseFixture(t, "digest.eml"))
	if len(got) != 3 {
		t.Fatalf("got %d candidates, want 3", len(got))
	}

	want := []struct {
		company, title, city string
		mode                 track.WorkMode
		external             string
	}{
		{"Skyline", "Senior Systems Engineer", "Springfield, IL", track.ModeUnknown, "linkedin:4455562758"},
		{"Palette", "Principal AI Software Developer", "Springfield, IL", track.ModeUnknown, "linkedin:4429384478"},
		{"Beacon Labs", "Senior Backend Software Engineer (USA Remote)", "Springfield", track.ModeRemote, "linkedin:4441354448"},
	}

	for i, w := range want {
		l := got[i].Lead
		if l.Company != w.company || l.Title != w.title {
			t.Errorf("[%d] = %q / %q, want %q / %q", i, l.Company, l.Title, w.company, w.title)
		}
		if l.City != w.city {
			t.Errorf("[%d] city = %q, want %q", i, l.City, w.city)
		}
		if got[i].ExternalID != w.external {
			t.Errorf("[%d] external id = %q, want %q", i, got[i].ExternalID, w.external)
		}
		if l.Source != track.SourceDigest {
			t.Errorf("[%d] source = %q", i, l.Source)
		}
	}
}

// Badge lines sit between the location and the link and must never be mistaken
// for one of the three fields that matter.
func TestDigestIgnoresBadgeLines(t *testing.T) {
	for _, c := range ingest.Extract(parseFixture(t, "digest.eml")) {
		for _, bad := range []string{"company alum", "actively hiring", "connection"} {
			if contains(c.Lead.Company, bad) || contains(c.Lead.Title, bad) || contains(c.Lead.City, bad) {
				t.Errorf("badge text leaked into a field: %+v", c.Lead)
			}
		}
	}
}

func TestExtractInMail(t *testing.T) {
	got := ingest.Extract(parseFixture(t, "inmail.eml"))
	if len(got) != 1 {
		t.Fatalf("got %d candidates, want 1", len(got))
	}
	l, c := got[0].Lead, got[0].Contact

	// The band lives in the subject line on this shape.
	if l.CompMin == nil || *l.CompMin != 160000 || l.CompMax == nil || *l.CompMax != 180000 {
		t.Errorf("band = %v, want $160k - $180k", l.CompLabel())
	}
	if l.WorkMode != track.ModeRemote {
		t.Errorf("work mode = %q", l.WorkMode)
	}
	if l.Source != track.SourceAgency {
		t.Errorf("source = %q, want agency", l.Source)
	}
	if c == nil || c.Name == "" {
		t.Fatal("a message from a person must yield a contact")
	}
}

func TestExtractRecruiter(t *testing.T) {
	got := ingest.Extract(parseFixture(t, "recruiter.eml"))
	if len(got) != 1 {
		t.Fatalf("got %d candidates, want 1", len(got))
	}
	l, c := got[0].Lead, got[0].Contact

	if l.Company != "Northwind (Fully Remote)" && l.Company != "Northwind" {
		t.Errorf("company = %q", l.Company)
	}
	if l.CompMin == nil || *l.CompMin != 150000 || l.CompMax == nil || *l.CompMax != 200000 {
		t.Errorf("band = %v, want $150k - $200k", l.CompLabel())
	}
	if c == nil || c.Email != "dana@northwind.example" {
		t.Errorf("contact = %+v", c)
	}
	// "Re:" is not part of a role title.
	if contains(l.Title, "Re:") {
		t.Errorf("subject prefix survived: %q", l.Title)
	}
}

func TestMarketingYieldsNothing(t *testing.T) {
	for _, name := range []string{"marketing.eml", "invitation.eml"} {
		if got := ingest.Extract(parseFixture(t, name)); len(got) != 0 {
			t.Errorf("%s produced %d candidates, want 0: %+v", name, len(got), got)
		}
	}
}

func contains(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) &&
		(haystack == needle || indexOf(haystack, needle) >= 0)
}

func indexOf(h, n string) int {
	for i := 0; i+len(n) <= len(h); i++ {
		if h[i:i+len(n)] == n {
			return i
		}
	}
	return -1
}
