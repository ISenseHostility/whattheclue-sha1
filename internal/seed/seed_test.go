package seed

import (
	"strings"
	"testing"

	"github.com/isensehostility/whattheclue/internal/generator"
)

func TestEmbeddedSeedsAreValid(t *testing.T) {
	list, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	tutorials, daily := 0, 0
	titles := map[string]bool{}
	categories := map[string]int{}
	for _, c := range list {
		if titles[strings.ToLower(c.Title)] {
			t.Errorf("duplicate title %q", c.Title)
		}
		titles[strings.ToLower(c.Title)] = true
		if c.Kind == "tutorial" {
			tutorials++
		} else {
			daily++
			categories[c.Category]++
		}
		if issues := generator.ValidateStructure(&c); len(issues) > 0 {
			t.Errorf("%q: %v", c.Title, issues)
		}
		// The visible text must not give away the answer verbatim.
		for i, f := range c.Fragments {
			for _, fact := range f.RequiredFacts {
				if strings.Contains(strings.ToLower(c.Story), strings.ToLower(fact)) {
					t.Errorf("%q: required fact of fragment %d appears verbatim in the visible story", c.Title, i+1)
				}
			}
		}
		// Content policy: no self-harm as a mechanism in seed content.
		all := strings.ToLower(c.Story + " " + c.PremiseSummary)
		for _, f := range c.Fragments {
			all += " " + strings.ToLower(f.Body)
		}
		for _, banned := range []string{"suicide", "self-harm", "hanged himself", "killed herself", "killed himself"} {
			if strings.Contains(all, banned) {
				t.Errorf("%q mentions %q", c.Title, banned)
			}
		}
	}
	if tutorials != 1 {
		t.Errorf("tutorial mysteries = %d, want exactly 1", tutorials)
	}
	if daily < 7 {
		t.Errorf("daily seed mysteries = %d, want at least a week's worth", daily)
	}
	if len(categories) < 5 {
		t.Errorf("seed mysteries cover %d categories; want variety", len(categories))
	}
}

func TestParseRejectsBrokenSeedFiles(t *testing.T) {
	for name, data := range map[string]string{
		"not json":       `{`,
		"unknown field":  `[{"title":"X","answer":"y"}]`,
		"unknown kind":   `[{"kind":"weekly","title":"X"}]`,
		"invalid puzzle": `[{"title":"X","category":"crime","difficulty":2,"story":"short","question":"Why?","premise_summary":"p","fragments":[]}]`,
	} {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
