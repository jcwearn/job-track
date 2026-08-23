package score_test

import (
	"strings"
	"testing"

	"github.com/jcwearn/job-track/internal/score"
	"github.com/jcwearn/job-track/internal/track"
)

func i(v int) *int { return &v }

// criteria mirrors a realistic setup: a floor, one preferred city, remote
// acceptable, the usual title exclusions, a language preference.
func criteria() track.Criteria {
	return track.Criteria{
		CompFloor:            i(175000),
		Currency:             "USD",
		PreferredCities:      []string{"Springfield"},
		RemoteOK:             true,
		ExcludeDistantOnsite: true,
		ExcludeTitles:        []string{"Lead", "Manager", "Director", "VP"},
		PreferredStack:       []string{"Go", "Kubernetes"},
	}
}

// A ruled-out title is not a weak match, it is the wrong job -- and it must not
// be rescued by anything else on the lead.
func TestExclusionsShortCircuit(t *testing.T) {
	rich := track.Lead{
		Company: "Vertex", Title: "Lead Software Engineer, Backend",
		CompMin: i(215000), CompMax: i(245000),
		WorkMode: track.ModeRemote, Source: track.SourceInHouse,
		TechStack: []string{"Go", "Kubernetes"},
	}

	got := score.Grade(rich, criteria())
	if !got.Excluded || got.Grade != "F" {
		t.Fatalf("a Lead-titled role graded %q (excluded=%v) despite everything else", got.Grade, got.Excluded)
	}
	if len(got.Reasons) == 0 || !strings.Contains(got.Reasons[0], "exclusion") {
		t.Errorf("exclusion did not explain itself: %v", got.Reasons)
	}
}

func TestDistantOnsiteExcluded(t *testing.T) {
	got := score.Grade(track.Lead{
		Company: "Palette", Title: "Senior Software Engineer",
		WorkMode: track.ModeOnsite, City: "Lisbon, PT",
		CompMin: i(200000), CompMax: i(240000),
	}, criteria())

	if !got.Excluded {
		t.Errorf("onsite outside the preferred cities was not excluded: %+v", got)
	}
}

// The single most consequential rule: most recruiter mail states nothing, and
// reading silence as a negative rules out most of an inbox on no evidence.
func TestSilenceIsNotPenalised(t *testing.T) {
	bare := track.Lead{Company: "Northwind", Title: "Senior Software Engineer", Source: track.SourceInHouse}
	stated := bare
	stated.CompMin, stated.CompMax = i(100000), i(120000) // genuinely below the floor

	bareResult := score.Grade(bare, criteria())
	statedResult := score.Grade(stated, criteria())

	if statedResult.Score >= bareResult.Score {
		t.Errorf("a band below the floor (%d) did not score worse than no band at all (%d)",
			statedResult.Score, bareResult.Score)
	}
	if bareResult.Excluded {
		t.Error("a lead that states nothing was excluded")
	}

	var sawNote bool
	for _, r := range bareResult.Reasons {
		if strings.Contains(r, "No band stated") {
			sawNote = true
		}
		if strings.HasPrefix(r, "-") && strings.Contains(r, "band") {
			t.Errorf("an unstated band was penalised: %q", r)
		}
	}
	if !sawNote {
		t.Errorf("an unstated band was not explained: %v", bareResult.Reasons)
	}
}

// The ordering is the product. Exact scores can move; the ranking must not.
func TestRankingMatchesJudgement(t *testing.T) {
	c := criteria()

	inHouseStrong := track.Lead{ // an in-house recruiter, band over the floor, remote, right stack
		Company: "Northwind", Title: "Senior Software Engineer, Platform",
		CompMin: i(150000), CompMax: i(200000), WorkMode: track.ModeRemote,
		Source: track.SourceInHouse, TechStack: []string{"Go"},
	}
	hybridHome := track.Lead{ // hybrid in the preferred city, nothing else stated
		Company: "Meridian", Title: "Senior Software Engineer",
		WorkMode: track.ModeHybrid, City: "Springfield, IL", Source: track.SourceReferral,
	}
	boardBlast := track.Lead{ // pays well, but nobody reached out
		Company: "Beacon Labs", Title: "Senior Software Engineer, Backend",
		CompMin: i(190000), CompMax: i(230000), WorkMode: track.ModeRemote,
		Source: track.SourceJobBoard,
	}
	digestOnly := track.Lead{ // surfaced by a saved search, nothing stated
		Company: "Skyline", Title: "Senior Systems Engineer",
		City: "Springfield, IL", Source: track.SourceDigest,
	}
	guessed := track.Lead{ // an agency withholding its client
		Company: "Unknown (via Acme Talent)", Title: "Senior Backend Engineer",
		Source: track.SourceAgency, NeedsReview: true,
	}

	scores := map[string]int{}
	for name, l := range map[string]track.Lead{
		"inHouseStrong": inHouseStrong, "hybridHome": hybridHome,
		"boardBlast": boardBlast, "digestOnly": digestOnly, "guessed": guessed,
	} {
		scores[name] = score.Grade(l, c).Score
	}

	order := []string{"inHouseStrong", "hybridHome", "boardBlast", "digestOnly", "guessed"}
	for i := 0; i+1 < len(order); i++ {
		if scores[order[i]] < scores[order[i+1]] {
			t.Errorf("%s (%d) should not rank below %s (%d)",
				order[i], scores[order[i]], order[i+1], scores[order[i+1]])
		}
	}

	// And the strongest lead should actually reach the top band.
	if g := score.Grade(inHouseStrong, c).Grade; g != "A" && g != "A-" {
		t.Errorf("the strongest lead graded %q", g)
	}
}

// Empty criteria are the state before anyone has said what they want. Nothing
// should be excluded and nothing should be penalised.
func TestEmptyCriteriaExcludeNothing(t *testing.T) {
	var none track.Criteria
	for _, l := range []track.Lead{
		{Company: "Vertex", Title: "Lead Software Engineer"},
		{Company: "Palette", Title: "Senior Engineer", WorkMode: track.ModeOnsite, City: "Lisbon, PT"},
		{Company: "Skyline", CompMin: i(40000), CompMax: i(50000)},
	} {
		if got := score.Grade(l, none); got.Excluded {
			t.Errorf("%s was excluded by empty criteria: %v", l.Company, got.Reasons)
		}
	}
}

// Every grade must carry its reasons. A letter nobody can interrogate is a
// letter nobody trusts.
func TestEveryGradeExplainsItself(t *testing.T) {
	c := criteria()
	for _, l := range []track.Lead{
		{Company: "Northwind", Title: "Senior Software Engineer", Source: track.SourceInHouse},
		{Company: "Vertex", Title: "Lead Software Engineer"},
		{Company: "Skyline", Title: "Senior Systems Engineer", Source: track.SourceDigest},
	} {
		got := score.Grade(l, c)
		if len(got.Reasons) == 0 {
			t.Errorf("%s graded %q with no reasons", l.Company, got.Grade)
		}
		if got.Grade == "" {
			t.Errorf("%s got an empty grade", l.Company)
		}
	}
}

func TestStackHitsAreCaseInsensitiveAndCounted(t *testing.T) {
	c := criteria()
	one := score.Grade(track.Lead{Company: "A", Title: "Senior Engineer", TechStack: []string{"go"}}, c)
	two := score.Grade(track.Lead{Company: "B", Title: "Senior Engineer", TechStack: []string{"Go", "kubernetes"}}, c)

	if two.Score <= one.Score {
		t.Errorf("two stack matches (%d) did not beat one (%d)", two.Score, one.Score)
	}
}

// The strongest signal in a search is usually not in the mail: a former
// employer whose job-alert listing states nothing at all should still outrank
// a well-specified stranger.
func TestPreferredCompanyOutranksABareListing(t *testing.T) {
	c := criteria()
	c.PreferredCompanies = []string{"Meridian"}

	warm := track.Lead{ // a bare digest listing, but somewhere with a way in
		Company: "Meridian Media", Title: "Senior Software Engineer",
		City: "Springfield, IL", Source: track.SourceDigest,
	}
	cold := track.Lead{ // fully specified, pays well, but a cold apply
		Company: "Beacon Labs", Title: "Senior Software Engineer, Backend",
		CompMin: i(190000), CompMax: i(230000), WorkMode: track.ModeRemote,
		Source: track.SourceJobBoard,
	}

	warmScore := score.Grade(warm, c).Score
	coldScore := score.Grade(cold, c).Score
	if warmScore <= coldScore {
		t.Errorf("a preferred company (%d) did not outrank a cold well-paid listing (%d)", warmScore, coldScore)
	}

	// And it must say why.
	var explained bool
	for _, r := range score.Grade(warm, c).Reasons {
		if strings.Contains(r, "Preferred company") {
			explained = true
		}
	}
	if !explained {
		t.Error("the company bonus did not explain itself")
	}
}

func TestCompanyPreferredMatchesEitherDirection(t *testing.T) {
	c := track.Criteria{PreferredCompanies: []string{"Meridian"}}
	for _, name := range []string{"Meridian Media", "meridian", "MERIDIAN MEDIA INC"} {
		if !c.CompanyPreferred(name) {
			t.Errorf("CompanyPreferred(%q) = false", name)
		}
	}
	for _, name := range []string{"", "Beacon Labs", "Skyline"} {
		if c.CompanyPreferred(name) {
			t.Errorf("CompanyPreferred(%q) = true", name)
		}
	}
}
