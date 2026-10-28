package plan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/YUStulinu/atlas/api/internal/cache"
	"github.com/YUStulinu/atlas/api/internal/engine"
)

// With the real engine and a real neighbourhood of Rome (data/fixture, built by atlas-engine):
// runs when ATLAS_TEST_ENGINE and ATLAS_TEST_CITIES point to them (CI does), skipped otherwise.
func TestWithTheRealEngine(t *testing.T) {
	bin, cities := os.Getenv("ATLAS_TEST_ENGINE"), os.Getenv("ATLAS_TEST_CITIES")
	if bin == "" || cities == "" {
		t.Skip("set ATLAS_TEST_ENGINE and ATLAS_TEST_CITIES (see .github/workflows/ci.yml)")
	}
	b, err := os.ReadFile(filepath.Join(cities, "fixture.places.json"))
	if err != nil {
		t.Fatal(err)
	}
	city := &City{ID: "fixture", Name: "Roma (fixture)", Timezone: "Europe/Rome", Center: [2]float64{41.8990, 12.4790}}
	if err := json.Unmarshal(b, &city.Places); err != nil {
		t.Fatal(err)
	}
	eng := engine.New(bin, cities)
	defer eng.Close()
	p := &Planner{Engine: eng, Cities: map[string]*City{"fixture": city}, Cache: cache.New(1000, "")}
	c := Constraints{Days: 2, Pace: "normal", MaxWalkMinutes: 12, Morning: []string{"museum"}, Lunch: true, RainDays: []int{2},
		MustSee: []string{"Pantheon"}, StartDate: "2026-11-03"}
	it, err := p.PlanConstraints("fixture", c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(it.Days) != 2 {
		t.Fatalf("two days: %+v", it)
	}
	pantheon := city.Find("Pantheon")
	if pantheon == nil {
		t.Fatal("the fixture has the Pantheon")
	}
	seen := map[int]bool{}
	found := false
	for di, d := range it.Days {
		if len(d.Stops) < 2 {
			t.Errorf("day %d is nearly empty: %+v", di+1, d.Stops)
		}
		lunch := false
		for k, s := range d.Stops {
			if s.Lunch {
				lunch = true
				continue
			}
			pl := city.Places[*s.Place]
			if seen[pl.ID] {
				t.Errorf("%s twice", pl.Name)
			}
			seen[pl.ID] = true
			found = found || pl.ID == pantheon.ID
			if k > 0 && s.WalkMinutes > 12 && !d.Stops[k-1].Lunch {
				t.Errorf("a %d-minute walk to %s (limit 12)", s.WalkMinutes, pl.Name)
			}
			if pl.Category == "museum" && !d.Rain && s.Stop.End > "13:00" {
				t.Errorf("museum %s after the morning on a dry day: %s", pl.Name, s.Stop.Start)
			}
			if d.Rain && !pl.Indoor {
				t.Errorf("outdoor %s on a rainy day", pl.Name)
			}
			if s.Leg == nil || len(s.Leg.Coords) < 2 {
				t.Errorf("no walking route to %s", pl.Name)
			}
		}
		if !lunch {
			t.Errorf("day %d has no lunch", di+1)
		}
	}
	if !found {
		t.Error("the must-see Pantheon is planned")
	}
	// Replanning by hand: skip a place of today after the first stop; the first stays.
	first := *it.Days[0].Stops[0].Place
	var victim string
	for _, s := range it.Days[0].Stops[1:] {
		if !s.Lunch {
			victim = s.Name
			break
		}
	}
	it2, err := p.Edit(it.ID, Change{Skip: []string{victim}, MaxWalkMinutes: -1}, 0, it.Days[0].Stops[0].Stop.End)
	if err != nil {
		t.Fatal(err)
	}
	if *it2.Days[0].Stops[0].Place != first || !it2.Days[0].Stops[0].Done {
		t.Error("the stop already done stays")
	}
	if slices.ContainsFunc(it2.Days[0].Stops, func(s Stop) bool { return s.Name == victim && !s.Done }) {
		t.Errorf("%s was skipped", victim)
	}
	// The walk from the last place reached to the next one is between places: limited too.
	for k, s := range it2.Days[0].Stops {
		if k > 0 && !s.Lunch && s.WalkMinutes > 12 && !it2.Days[0].Stops[k-1].Lunch {
			t.Errorf("after replanning, a %d-minute walk to %s (limit 12)", s.WalkMinutes, s.Name)
		}
	}
}
