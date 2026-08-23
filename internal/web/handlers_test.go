package web

import (
	"testing"
	"time"
)

func TestParseMoney(t *testing.T) {
	tests := []struct {
		in   string
		want *int
	}{
		// The nil cases are the ones that matter. A blank salary box means
		// "they did not say", and turning that into 0 would put every
		// unspecified lead at the bottom of a comp sort.
		{"", nil},
		{"   ", nil},
		{"not stated", nil},
		{"-5", nil},
		{"120000", ptr(120000)},
		{"$120,000", ptr(120000)},
		{" 95000 ", ptr(95000)},
		{"152_900", ptr(152900)},
		{"0", ptr(0)},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got := parseMoney(tt.in)
			switch {
			case tt.want == nil && got != nil:
				t.Fatalf("parseMoney(%q) = %d, want nil", tt.in, *got)
			case tt.want != nil && got == nil:
				t.Fatalf("parseMoney(%q) = nil, want %d", tt.in, *tt.want)
			case tt.want != nil && *got != *tt.want:
				t.Fatalf("parseMoney(%q) = %d, want %d", tt.in, *got, *tt.want)
			}
		})
	}
}

func TestParseDate(t *testing.T) {
	got, ok := parseDate("2026-08-21")
	if !ok {
		t.Fatal("parseDate rejected a valid date")
	}
	if got.Year() != 2026 || got.Month() != time.August || got.Day() != 21 {
		t.Fatalf("parseDate = %v", got)
	}
	// Local rather than UTC: these are human dates, and a UTC midnight renders
	// as the previous day for every US timezone all evening.
	if got.Location() != time.Local {
		t.Errorf("parseDate returned %v, want local time", got.Location())
	}

	for _, bad := range []string{"", "   ", "21/08/2026", "tomorrow", "2026-13-45"} {
		if _, ok := parseDate(bad); ok {
			t.Errorf("parseDate(%q) accepted an invalid date", bad)
		}
	}
}

func TestSplitStack(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"plain", "Go, Kubernetes, AWS", []string{"Go", "Kubernetes", "AWS"}},
		{"trailing comma", "Go, Postgres,", []string{"Go", "Postgres"}},
		{"gaps", "Go,,  ,Ember", []string{"Go", "Ember"}},
		{"empty", "", []string{}},
		{"only separators", " , , ", []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := splitStack(tt.in)
			if len(got) != len(tt.want) {
				t.Fatalf("splitStack(%q) = %v, want %v", tt.in, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("splitStack(%q) = %v, want %v", tt.in, got, tt.want)
				}
			}
		})
	}
}

// splitStack must never return nil: the tech_stack column is NOT NULL, and a
// nil slice would reach Postgres as NULL.
func TestSplitStackNeverNil(t *testing.T) {
	if splitStack("") == nil {
		t.Fatal("splitStack returned nil, which would violate the NOT NULL column")
	}
}

func ptr(v int) *int { return &v }
