package plan

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YUStulinu/atlas/api/internal/cache"
	"github.com/YUStulinu/atlas/api/internal/engine"
	"github.com/YUStulinu/atlas/api/internal/llm"
)

func testCity() *City {
	ps := []Place{
		{Name: "Colosseo", NameEn: "Colosseum", Kind: "sight", Category: "ruins", Value: 12, Lat: 41.8902, Lon: 12.4922, VisitMinutes: 45},
		{Name: "Musei Capitolini", NameEn: "Capitoline Museums", Kind: "sight", Category: "museum", Indoor: true, Value: 9, Lat: 41.8930, Lon: 12.4828, VisitMinutes: 90, Fee: "yes"},
		{Name: "Pantheon", Kind: "sight", Category: "church", Indoor: true, Value: 11, Lat: 41.8986, Lon: 12.4769, VisitMinutes: 25},
		{Name: "Fontana di Trevi", NameEn: "Trevi Fountain", Kind: "sight", Category: "attraction", Value: 10, Lat: 41.9009, Lon: 12.4833, VisitMinutes: 15},
		{Name: "Villa Borghese", Kind: "sight", Category: "park", Value: 6, Lat: 41.9142, Lon: 12.4923, VisitMinutes: 40},
		{Name: "Trattoria da Enzo", Kind: "food", Category: "restaurant", Lat: 41.8903, Lon: 12.4920},
		{Name: "Hotel Artemide", Kind: "sight", Category: "monument", Value: 1, Lat: 41.9006, Lon: 12.4952, VisitMinutes: 10},
	}
	for i := range ps {
		ps[i].ID = i
	}
	return &City{ID: "rome", Name: "Roma", Timezone: "Europe/Rome", Center: [2]float64{41.8986, 12.4769}, Places: ps}
}

func TestNormalize(t *testing.T) {
	c := Constraints{Days: 12, DayStart: "9:00", DayEnd: "7pm", Budget: "cheap", Pace: "fast", MaxWalkMinutes: 500,
		Interests: []string{"Museum", "art", "museum"}, Avoid: []string{"museum", "zoo"}, Morning: []string{"museum"},
		MustSee: []string{"Pantheon", "pantheon", " "}, RainDays: []int{0, 2, 9}, StartDate: "next week"}
	c.Normalize()
	if c.Days != 7 || c.DayStart != "09:00" || c.DayEnd != "19:00" || c.Budget != "medium" || c.Pace != "normal" || c.MaxWalkMinutes != 0 {
		t.Fatalf("ranges and defaults: %+v", c)
	}
	if !slices.Equal(c.Interests, []string{"museum"}) || !slices.Equal(c.Avoid, []string{"zoo"}) {
		t.Fatalf("categories: wanted wins over avoided, unknown dropped: %v %v", c.Interests, c.Avoid)
	}
	if len(c.MustSee) != 1 || !slices.Equal(c.RainDays, []int{2}) || c.StartDate != "" {
		t.Fatalf("names, rain days, date: %+v", c)
	}
}

func TestFind(t *testing.T) {
	c := testCity()
	for q, want := range map[string]string{
		"Colosseum": "Colosseo", "colosseo": "Colosseo", "Muzeele Capitoline": "", "capitoline museums": "Musei Capitolini",
		"Fântâna di Trevi": "Fontana di Trevi", "trevi fountain": "Fontana di Trevi", "the pantheon": "", "Pantheon": "Pantheon",
	} {
		got := c.Find(q)
		if (got == nil) != (want == "") || (got != nil && got.Name != want) {
			name := "<nil>"
			if got != nil {
				name = got.Name
			}
			t.Errorf("Find(%q) = %s, want %q", q, name, want)
		}
	}
}

// fakeEngine records the request and plans the first candidates in order, two per day.
type fakeEngine struct {
	last engine.PlanRequest
}

func (f *fakeEngine) Plan(r engine.PlanRequest) (*engine.PlanResult, error) {
	f.last = r
	out := &engine.PlanResult{}
	k := 0
	for range r.Days {
		var stops []engine.Stop
		t := 9 * 60
		for j := 0; j < 2 && k < len(r.Candidates); j++ {
			id := r.Candidates[k].Place
			stops = append(stops, engine.Stop{Place: &id, Name: "p", Start: hm(t), End: hm(t + 60), Lat: 41.89, Lon: 12.49})
			t += 90
			k++
		}
		stops = append(stops, engine.Stop{Lunch: true, Start: "12:30", End: "13:30"})
		out.Days = append(out.Days, engine.DayResult{Stops: stops, BackAt: "18:00"})
	}
	return out, nil
}

func hm(m int) string { return time.Date(0, 1, 1, m/60, m%60, 0, 0, time.UTC).Format("15:04") }

func (f *fakeEngine) Route(city string, from, to [2]float64) (*engine.Route, error) {
	return &engine.Route{Coords: [][2]float64{{from[1], from[0]}, {to[1], to[0]}}, Minutes: 7}, nil
}

func planner(m llm.Model) (*Planner, *fakeEngine) {
	fe := &fakeEngine{}
	return &Planner{Engine: fe, Model: m, Cities: map[string]*City{"rome": testCity()}, Cache: cache.New(100, "")}, fe
}

func TestCandidatesFollowTheConstraints(t *testing.T) {
	p, fe := planner(nil)
	c := Constraints{Days: 2, Pace: "relaxed", Interests: []string{"park"}, Avoid: []string{"church"}, Morning: []string{"museum"},
		MustSee: []string{"Hotel Artemide"}, Skip: []string{"Trevi Fountain"}, Budget: "low", Lunch: true, MaxWalkMinutes: 20,
		RainDays: []int{2}, Base: "Colosseum", StartDate: "2026-11-03"}
	it, err := p.PlanConstraints("rome", c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	r := fe.last
	if len(r.Days) != 2 || r.Days[0].Date != "2026-11-03" || r.Days[1].Date != "2026-11-04" || r.MaxLeg != 20 {
		t.Fatalf("days: %+v", r.Days)
	}
	if r.Days[0].MaxVisits != 4 || r.Days[0].Lunch == nil || r.Days[0].Rain || !r.Days[1].Rain {
		t.Fatalf("pace, lunch, rain: %+v", r.Days)
	}
	if r.Days[0].Base != [2]float64{41.8902, 12.4922} {
		t.Fatalf("the base is the Colosseum: %v", r.Days[0].Base)
	}
	byID := map[int]engine.Candidate{}
	for _, cd := range r.Candidates {
		byID[cd.Place] = cd
	}
	if _, ok := byID[2]; ok {
		t.Error("an avoided category (church) is not a candidate")
	}
	if _, ok := byID[3]; ok {
		t.Error("a skipped place is not a candidate")
	}
	if _, ok := byID[5]; ok {
		t.Error("restaurants are not sights")
	}
	if !byID[6].Mandatory || r.Candidates[0].Place != 6 {
		t.Error("the must-see place is mandatory and first")
	}
	if !byID[1].Morning || math.Abs(byID[1].Value-9*1.6*0.5) > 1e-9 {
		t.Errorf("museum: morning (so an interest), half value on a low budget with a fee: %+v", byID[1])
	}
	if math.Abs(byID[4].Value-6*1.6) > 1e-9 {
		t.Errorf("an interest (park) is worth more: %v", byID[4].Value)
	}
	// The itinerary: lunch gets the nearest restaurant, stops get their walks.
	lunch := it.Days[0].Stops[len(it.Days[0].Stops)-1]
	if lunch.Restaurant == nil || lunch.Restaurant.Name != "Trattoria da Enzo" || it.Days[0].Stops[0].Leg == nil {
		t.Errorf("decoration: %+v", it.Days[0].Stops)
	}
}

func TestExtractAndReplan(t *testing.T) {
	m := llm.Scripted{
		"Request:": `{"days":2,"start_date":"2026-11-03","day_start":"09:00","day_end":"19:00","budget":"medium","max_walk_minutes":20,
			"pace":"normal","interests":["museum"],"avoid":[],"must_see":["Colosseum"],"skip":[],"morning":["museum"],"lunch":true,"base":"","rain_days":[]}`,
		"Change: plouă": `{"rain_days":[1],"dry_days":[],"skip":["Pantheon"],"add":[],"pace":"","max_walk_minutes":-1,"day_end":"","morning":[],"avoid":[]}`,
	}
	p, fe := planner(m)
	it, err := p.Plan(context.Background(), "rome", "2 zile, muzee dimineața, maxim 20 de minute pe jos", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if it.Constraints.MaxWalkMinutes != 20 || !slices.Equal(it.Constraints.Morning, []string{"museum"}) || len(it.Days) != 2 {
		t.Fatalf("constraints: %+v", it.Constraints)
	}
	first := *it.Days[0].Stops[0].Place
	// It rains today at 11:00: the first visit (09:00-10:00) is done and stays; the rest of today and
	// tomorrow are planned again, without what is done, with rain today.
	it2, err := p.Replan(context.Background(), it.ID, "plouă azi, sari peste Pantheon", 0, "11:00")
	if err != nil {
		t.Fatal(err)
	}
	r := fe.last
	if r.Days[0].Start != "11:00" || !r.Days[0].Rain || r.Days[1].Rain {
		t.Fatalf("today continues at 11:00 in the rain: %+v", r.Days)
	}
	for _, cd := range r.Candidates {
		if cd.Place == first || cd.Place == 2 {
			t.Fatalf("done or skipped places are not planned again: %d", cd.Place)
		}
	}
	if !it2.Days[0].Stops[0].Done || *it2.Days[0].Stops[0].Place != first {
		t.Fatalf("the done stop stays at the start of today: %+v", it2.Days[0].Stops[0])
	}
	if len(it2.History) != 1 || !slices.Contains(it2.Constraints.Skip, "Pantheon") {
		t.Fatalf("history and constraints: %+v", it2)
	}
}

func TestICS(t *testing.T) {
	c := testCity()
	id := 0
	it := &Itinerary{ID: "x", City: "rome", Days: []Day{{Date: "2026-11-03", Stops: []Stop{
		{Stop: engine.Stop{Place: &id, Name: "Colosseo", Start: "09:15", End: "10:00", WalkMinutes: 12, Lat: 41.89, Lon: 12.49}, Hours: "Mo-Su 09:00-19:00"},
		{Stop: engine.Stop{Lunch: true, Start: "12:30", End: "13:30"}, Restaurant: &c.Places[5]},
	}}}}
	s, err := ICS(it, c)
	if err != nil {
		t.Fatal(err)
	}
	// Rome is UTC+1 in November.
	for _, want := range []string{"BEGIN:VCALENDAR", "DTSTART:20261103T081500Z", "DTEND:20261103T090000Z", "SUMMARY:Colosseo",
		"SUMMARY:Lunch — Trattoria da Enzo", "GEO:41.890000;12.490000", "Opening hours: Mo-Su 09:00-19:00", "END:VCALENDAR\r\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("ICS lacks %q:\n%s", want, s)
		}
	}
	if strings.Count(s, "BEGIN:VEVENT") != 2 {
		t.Error("one event per stop")
	}
}

func TestGrounding(t *testing.T) {
	got := mentioned([]string{"Panteon", "Colosseum", "obiective de exterior", "Fontana di Trevi"},
		"Sari peste Panteonul și adaugă Fontana di Trevi")
	if !slices.Equal(got, []string{"Panteon", "Fontana di Trevi"}) {
		t.Errorf("mentioned: %v", got)
	}
	ch := Change{RainDays: []int{2, 9}, DryDays: []int{2, 3}, Skip: []string{"outdoor sights"}, DayEnd: "25:00", MaxWalkMinutes: -7}
	ch.Ground("it rains today", 3)
	if !slices.Equal(ch.RainDays, []int{2}) || !slices.Equal(ch.DryDays, []int{3}) || ch.Skip != nil || ch.DayEnd != "" || ch.MaxWalkMinutes != -1 {
		t.Errorf("ground: %+v", ch)
	}
}

func TestFindOtherCities(t *testing.T) {
	c := &City{Places: []Place{{ID: 0, Name: "Basilique du Sacré-Cœur", Value: 9}, {ID: 1, Name: "Escoles de la Sagrada Família", Value: 3},
		{ID: 2, Name: "Basílica de la Sagrada Família", Value: 9}, {ID: 3, Name: "Domschatz", NameEn: "Treasure of St. Stephen's Cathedral", Value: 4},
		{ID: 4, Name: "Stephansdom", NameEn: "Saint Stephen's Cathedral", Value: 9}, {ID: 5, Name: "Duomo", Value: 1},
		{ID: 6, Name: "Cattedrale di Santa Maria del Fiore", Value: 9}, {ID: 7, Name: "Straßenbahn", Value: 1}}}
	for q, want := range map[string]int{"Sacre Coeur": 0, "Sagrada Familia": 2, "St Stephen's Cathedral": 4, "Duomo": 6,
		"Florence Cathedral": 6, "strassenbahn": 7} {
		if p := c.Find(q); p == nil || p.ID != want {
			t.Errorf("%s -> %+v", q, p)
		}
	}
}

func TestFindRomanianArticle(t *testing.T) {
	c := &City{Places: []Place{{ID: 0, Name: "Pantheon", Value: 9}, {ID: 1, Name: "Colosseo", Value: 10}, {ID: 2, Name: "Ateneul Român", Value: 8}}}
	for q, want := range map[string]int{"Pantheonul": 0, "Colosseumul": 1, "ateneul roman": 2, "Ateneului Român": 2} {
		if p := c.Find(q); p == nil || p.ID != want {
			t.Errorf("%s -> %+v", q, p)
		}
	}
	if c.Find("Muzeul Satului") != nil {
		t.Error("an unknown place is not found")
	}
}

func TestWalkLimitFromDistance(t *testing.T) {
	for text, want := range map[string]int{
		"O zi, să nu mergem mai mult de 1 km între obiective": 13,
		"walking up to a mile between stops is fine":          21,
		"max 1,5 kilometri":                     20,
		"no more than 800 m between places":     11,
		"cel mult 500 de metri între obiective": 7,
	} {
		if got, ok := walkLimit(text); !ok || got != want {
			t.Errorf("%q: %d %v, want %d", text, got, ok, want)
		}
	}
	for _, text := range []string{"max 15 minutes on foot (about 1 km)", "3 zile în Roma", "a museum"} {
		if _, ok := walkLimit(text); ok {
			t.Errorf("%q has no distance limit to convert", text)
		}
	}
}

func TestStatedMinutes(t *testing.T) {
	if m, ok := statedMinutes("nu mai vrem să mergem mai mult de 10 minute între obiective"); !ok || m != 10 {
		t.Errorf("10 minute: %d %v", m, ok)
	}
	if _, ok := statedMinutes("from 10 minutes to 20 minutes"); ok {
		t.Error("two numbers: none")
	}
	ch := Change{MaxWalkMinutes: 60, Avoid: []string{"church", "attraction"}}
	ch.Ground("max 10 minutes on foot from now, no more churches", 3)
	if ch.MaxWalkMinutes != 10 || !slices.Equal(ch.Avoid, []string{"church"}) {
		t.Errorf("ground: %+v", ch)
	}
}

func TestUpcoming(t *testing.T) {
	today := time.Date(2026, 10, 28, 15, 0, 0, 0, time.UTC)
	for _, c := range [][3]string{
		{"2023-11-03", "din 3 noiembrie", "2026-11-03"},
		{"2023-03-10", "from March 10", "2027-03-10"},
		{"2027-05-10", "pe 10 mai 2027", "2027-05-10"},
		{"", "3 zile", ""},
	} {
		if got := Upcoming(c[0], c[1], today); got != c[2] {
			t.Errorf("%s %q: %s, want %s", c[0], c[1], got, c[2])
		}
	}
}

// Constraints written by someone else (an AI agent through the command line) are grounded in the
// request the same way, and every change is reported.
func TestGroundReportsWhatItChanged(t *testing.T) {
	c := Constraints{Days: 1, MaxWalkMinutes: 15, MustSee: []string{"Pantheon", "Eiffel Tower"}, Avoid: []string{"church", "park"}}
	notes := c.Ground("one day, the Pantheonul for sure, no churches, at most 1 km between sights")
	if !slices.Equal(c.MustSee, []string{"Pantheon"}) || !slices.Equal(c.Avoid, []string{"church"}) || c.MaxWalkMinutes != 13 {
		t.Fatalf("grounded: %+v", c)
	}
	if len(notes) != 3 {
		t.Fatalf("one note per change (Eiffel Tower, park, 15 -> 13): %q", notes)
	}
}

// The checker reads the plan as returned: a must-see in an avoided category is not a broken rule,
// any other avoided place is.
func TestCheckMustSeeBeatsAvoid(t *testing.T) {
	city := testCity()
	pantheon, trevi := 2, 3
	it := &Itinerary{Constraints: Constraints{DayStart: "09:00", DayEnd: "19:00", Avoid: []string{"church", "attraction"}, MustSee: []string{"Pantheon"}},
		Days: []Day{{BackAt: "18:00", Stops: []Stop{
			{Stop: engine.Stop{Place: &pantheon, Start: "09:30", End: "10:00"}},
			{Stop: engine.Stop{Place: &trevi, Start: "10:10", End: "10:30"}},
		}}}}
	var broken []string
	for _, r := range Check(it, city) {
		if !r.OK {
			broken = append(broken, r.Detail)
		}
	}
	if !slices.Equal(broken, []string{"Fontana di Trevi (attraction)"}) {
		t.Fatalf("broken: %q", broken)
	}
}

// A change names a place differently from the plan: skipping "Colosseo" drops the must-see
// "Colosseum", adding "Trevi Fountain" undoes skipping "Fontana di Trevi".
func TestChangeMatchesPlacesNotSpellings(t *testing.T) {
	p, _ := planner(nil)
	it, err := p.PlanConstraints("rome", Constraints{Days: 1, MustSee: []string{"Colosseum"}, Skip: []string{"Fontana di Trevi"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	it, err = p.Edit(it.ID, Change{Skip: []string{"Colosseo"}, Add: []string{"Trevi Fountain"}, MaxWalkMinutes: -1}, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(it.Constraints.MustSee, []string{"Trevi Fountain"}) || !slices.Equal(it.Constraints.Skip, []string{"Colosseo"}) {
		t.Fatalf("must-see %q, skip %q", it.Constraints.MustSee, it.Constraints.Skip)
	}
}
