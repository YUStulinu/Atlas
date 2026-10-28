package plan

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/YUStulinu/atlas/api/internal/cache"
	"github.com/YUStulinu/atlas/api/internal/engine"
	"github.com/YUStulinu/atlas/api/internal/llm"
)

// How many places a day holds at each pace.
var paceVisits = map[string]int{"relaxed": 4, "normal": 6, "packed": 10}

// Candidates per plan: the most valuable places after the request's preferences.
const maxCandidates = 110

type Leg struct {
	Coords  [][2]float64 `json:"coords"` // [lon, lat]
	Minutes int          `json:"minutes"`
	Metres  float64      `json:"metres"`
}

type Stop struct {
	engine.Stop
	Category   string `json:"category,omitempty"`
	Hours      string `json:"hours,omitempty"`
	Fee        string `json:"fee,omitempty"`
	Website    string `json:"website,omitempty"`
	Leg        *Leg   `json:"leg,omitempty"` // the walk to this stop
	Restaurant *Place `json:"restaurant,omitempty"`
	Done       bool   `json:"done,omitempty"`
}

type Day struct {
	Date           string     `json:"date"`
	Rain           bool       `json:"rain"`
	Base           [2]float64 `json:"base"`
	Stops          []Stop     `json:"stops"`
	BackAt         string     `json:"back_at"`
	BackLeg        *Leg       `json:"back_leg,omitempty"`
	WalkingMinutes int        `json:"walking_minutes"`
	Value          float64    `json:"value"`
}

type Itinerary struct {
	ID          string          `json:"id"`
	City        string          `json:"city"`
	Request     string          `json:"request"`
	Constraints Constraints     `json:"constraints"`
	Days        []Day           `json:"days"`
	Missed      []engine.Missed `json:"missed"`
	Unknown     []string        `json:"unknown_names"` // must-see or skip names not found in the city
	Notes       []string        `json:"notes"`
	Value       float64         `json:"value"`
	SolverMs    float64         `json:"solver_ms"`
	ModelMs     float64         `json:"model_ms"`
	Created     time.Time       `json:"created"`
	History     []string        `json:"history"` // replanning instructions, in order
}

type Planner struct {
	Engine engine.Engine
	Model  llm.Model
	Cities map[string]*City
	Cache  *cache.Cache
	Dir    string // where itineraries are kept ("" = memory only)

	mu    sync.Mutex
	plans map[string]*Itinerary
}

func (p *Planner) store(it *Itinerary) {
	p.mu.Lock()
	if p.plans == nil {
		p.plans = map[string]*Itinerary{}
	}
	p.plans[it.ID] = it
	p.mu.Unlock()
	if p.Dir != "" {
		os.MkdirAll(p.Dir, 0o755)
		b, _ := json.MarshalIndent(it, "", " ")
		os.WriteFile(filepath.Join(p.Dir, it.ID+".json"), b, 0o644)
	}
}

func (p *Planner) Get(id string) (*Itinerary, error) {
	p.mu.Lock()
	it, ok := p.plans[id]
	p.mu.Unlock()
	if ok {
		return it, nil
	}
	if p.Dir != "" {
		if b, err := os.ReadFile(filepath.Join(p.Dir, filepath.Base(id)+".json")); err == nil {
			var it Itinerary
			if json.Unmarshal(b, &it) == nil {
				p.store(&it)
				return &it, nil
			}
		}
	}
	return nil, fmt.Errorf("no itinerary %s", id)
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Plan reads a request, turns it into constraints and plans the trip.
func (p *Planner) Plan(ctx context.Context, cityID, request string, today time.Time) (*Itinerary, error) {
	city, ok := p.Cities[cityID]
	if !ok {
		return nil, fmt.Errorf("unknown city %q", cityID)
	}
	t0 := time.Now()
	c, err := Extract(ctx, p.Model, request)
	if err != nil {
		return nil, err
	}
	c.StartDate = Upcoming(c.StartDate, request, today)
	it := &Itinerary{ID: newID(), City: cityID, Request: request, Constraints: *c, ModelMs: float64(time.Since(t0).Milliseconds()), Created: time.Now()}
	if err := p.solve(city, it, today, 0, nil); err != nil {
		return nil, err
	}
	p.store(it)
	return it, nil
}

// PlanConstraints plans from constraints given directly (the evaluation and the editor use this).
func (p *Planner) PlanConstraints(cityID string, c Constraints, today time.Time) (*Itinerary, error) {
	city, ok := p.Cities[cityID]
	if !ok {
		return nil, fmt.Errorf("unknown city %q", cityID)
	}
	c.Normalize()
	it := &Itinerary{ID: newID(), City: cityID, Constraints: c, Created: time.Now()}
	if err := p.solve(city, it, today, 0, nil); err != nil {
		return nil, err
	}
	p.store(it)
	return it, nil
}

// progress says what of the trip is already behind: days before `day` are kept as they are, and on
// `day`, the stops before `now` are kept and the day continues from `now`.
type progress struct {
	day  int
	now  string
	kept []Stop
	at   [2]float64
}

// solve plans days [from, days) of the itinerary.
func (p *Planner) solve(city *City, it *Itinerary, today time.Time, from int, prog *progress) error {
	c := &it.Constraints
	start := today.AddDate(0, 0, 1)
	if c.StartDate != "" {
		if d, err := time.Parse("2006-01-02", c.StartDate); err == nil {
			start = d
		}
	}
	base := city.Center
	it.Notes = it.Notes[:0]
	if c.Base != "" {
		if b := city.Find(c.Base); b != nil {
			base = [2]float64{b.Lat, b.Lon}
		} else {
			it.Notes = append(it.Notes, fmt.Sprintf("%q is not on our map of %s: the days start from the centre.", c.Base, city.Name))
		}
	}
	// Places named in the request.
	must := map[int]bool{}
	skip := map[int]bool{}
	it.Unknown = nil
	for _, n := range c.MustSee {
		if pl := city.Find(n); pl != nil && pl.Kind == "sight" {
			must[pl.ID] = true
		} else {
			it.Unknown = append(it.Unknown, n)
		}
	}
	for _, n := range c.Skip {
		if pl := city.Find(n); pl != nil {
			skip[pl.ID] = true
		} else {
			it.Unknown = append(it.Unknown, n)
		}
	}
	// What is already done stays out of the rest of the trip.
	done := map[int]bool{}
	for d := 0; d < from && d < len(it.Days); d++ {
		for _, s := range it.Days[d].Stops {
			if s.Place != nil {
				done[*s.Place] = true
			}
		}
	}
	if prog != nil {
		for _, s := range prog.kept {
			if s.Place != nil {
				done[*s.Place] = true
			}
		}
	}

	req := engine.PlanRequest{City: city.ID, MaxLeg: c.MaxWalkMinutes, MorningUntil: "13:00", TimeLimitMs: 1500}
	for d := from; d < c.Days; d++ {
		day := engine.Day{
			Date: start.AddDate(0, 0, d).Format("2006-01-02"), Start: c.DayStart, End: c.DayEnd, Base: base,
			Rain: slices.Contains(c.RainDays, d+1), MaxVisits: paceVisits[c.Pace],
		}
		if c.Lunch {
			day.Lunch = &engine.Lunch{From: "12:30", To: "14:00", Minutes: 60}
		}
		if prog != nil && d == prog.day {
			day.Start = prog.now
			day.Base = prog.at
			if prog.at != base {
				back := base
				day.Back, day.FromPlace = &back, true
			}
			day.MaxVisits = max(0, day.MaxVisits-len(prog.kept))
			for _, s := range prog.kept {
				if s.Lunch {
					day.Lunch = nil
				}
			}
			if day.Start >= day.End {
				day.Start = day.End
			}
		}
		req.Days = append(req.Days, day)
	}
	if len(req.Days) == 0 {
		return nil
	}
	type cand struct {
		engine.Candidate
		score float64
	}
	var cands []cand
	for _, pl := range city.Places {
		if pl.Kind != "sight" || skip[pl.ID] || done[pl.ID] {
			continue
		}
		if slices.Contains(c.Avoid, pl.Category) && !must[pl.ID] {
			continue
		}
		v := pl.Value
		if slices.Contains(c.Interests, pl.Category) {
			v *= 1.6
		}
		if c.Budget == "low" && pl.Fee == "yes" {
			v *= 0.5
		}
		cd := engine.Candidate{Place: pl.ID, Value: v, Day: -1, Mandatory: must[pl.ID], Morning: slices.Contains(c.Morning, pl.Category)}
		cands = append(cands, cand{cd, v + map[bool]float64{true: 1000}[must[pl.ID]]})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	if len(cands) > maxCandidates {
		cands = cands[:maxCandidates]
	}
	for _, x := range cands {
		req.Candidates = append(req.Candidates, x.Candidate)
	}
	res, err := p.Engine.Plan(req)
	if err != nil {
		return err
	}
	it.SolverMs = res.Solver.Ms
	it.Missed = res.Missed
	if it.Missed == nil {
		it.Missed = []engine.Missed{}
	}
	// Merge: days before `from` stay; the planned ones replace the rest.
	days := append([]Day(nil), it.Days[:min(from, len(it.Days))]...)
	for i, dr := range res.Days {
		d := Day{Date: req.Days[i].Date, Rain: req.Days[i].Rain, Base: base, BackAt: dr.BackAt, WalkingMinutes: dr.WalkingMinutes, Value: dr.Value, Stops: []Stop{}}
		if prog != nil && from+i == prog.day {
			d.Stops = append(d.Stops, prog.kept...)
		}
		for _, s := range dr.Stops {
			st := Stop{Stop: s}
			if s.Place != nil {
				pl := city.Places[*s.Place]
				st.Category, st.Hours, st.Fee, st.Website = pl.Category, pl.Hours, pl.Fee, pl.Website
			}
			d.Stops = append(d.Stops, st)
		}
		p.decorate(city, &d, req.Days[i].Base)
		days = append(days, d)
	}
	it.Days = days
	it.Value = 0
	for _, d := range it.Days {
		it.Value += d.Value
	}
	if len(it.Missed) > 0 {
		for _, m := range it.Missed {
			it.Notes = append(it.Notes, fmt.Sprintf("%s could not be planned: %s.", m.Name, m.Why))
		}
	}
	return nil
}

// decorate adds the walking routes and a lunch place near where lunch falls.
func (p *Planner) decorate(city *City, d *Day, base [2]float64) {
	at := base
	for i := range d.Stops {
		s := &d.Stops[i]
		if s.Lunch {
			s.Restaurant = nearestFood(city, at)
			continue
		}
		if s.Done {
			at = [2]float64{s.Lat, s.Lon}
			continue
		}
		to := [2]float64{s.Lat, s.Lon}
		if leg := p.leg(city.ID, at, to); leg != nil {
			s.Leg = leg
		}
		at = to
	}
	d.BackLeg = p.leg(city.ID, at, d.Base)
}

func (p *Planner) leg(city string, from, to [2]float64) *Leg {
	key := cache.Key("route", city, fmt.Sprint(from, to))
	if v, ok := p.Cache.Get(key); ok {
		var l Leg
		if json.Unmarshal([]byte(v), &l) == nil {
			return &l
		}
	}
	r, err := p.Engine.Route(city, from, to)
	if err != nil {
		return nil
	}
	l := &Leg{Coords: r.Coords, Minutes: r.Minutes, Metres: r.Metres}
	b, _ := json.Marshal(l)
	p.Cache.Put(key, string(b))
	return l
}

// nearestFood: the closest restaurant (or café) to a point, within 500 m.
func nearestFood(city *City, at [2]float64) *Place {
	var best *Place
	bd := 500.0
	for i := range city.Places {
		f := &city.Places[i]
		if f.Kind != "food" {
			continue
		}
		d := distance(at[0], at[1], f.Lat, f.Lon)
		if f.Category == "cafe" {
			d += 100 // a lunch is better at a restaurant
		}
		if d < bd {
			bd, best = d, f
		}
	}
	if best == nil {
		return nil
	}
	cp := *best
	return &cp
}
