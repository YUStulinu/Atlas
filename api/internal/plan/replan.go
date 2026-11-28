package plan

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/YUStulinu/atlas/api/internal/llm"
)

// Change is what a replanning instruction asks ("it rains today", "skip the Pantheon", "we start
// later", "add the Colosseum", "slower please").
type Change struct {
	RainDays       []int    `json:"rain_days"` // 1-based
	DryDays        []int    `json:"dry_days"`  // no more rain on these days
	Skip           []string `json:"skip"`
	Add            []string `json:"add"`
	Pace           string   `json:"pace"`             // "" = unchanged
	MaxWalkMinutes int      `json:"max_walk_minutes"` // -1 = unchanged, 0 = no limit
	DayEnd         string   `json:"day_end"`          // "" = unchanged
	Morning        []string `json:"morning"`          // replaces the morning categories if not empty
	Avoid          []string `json:"avoid"`            // added
}

func ChangeSchema() map[string]any {
	days := map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 1, "maximum": 7}}
	names := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	cats := map[string]any{"type": "array", "items": enum(Categories)}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"rain_days": days, "dry_days": days, "skip": names, "add": names,
			"pace":             enum([]string{"", "relaxed", "normal", "packed"}),
			"max_walk_minutes": map[string]any{"type": "integer", "minimum": -1, "maximum": 120},
			"day_end":          map[string]any{"type": "string"},
			"morning":          cats, "avoid": cats,
		},
		"required": []string{"rain_days", "dry_days", "skip", "add", "pace", "max_walk_minutes", "day_end", "morning", "avoid"},
	}
}

const changeSystem = `A traveller is on a %d-day walking trip; today is day %d. They ask to change the plan (in Romanian or English).
An instruction changes one or two things. Fill only what it says; every other field keeps its "unchanged" value: [] for lists, "" for pace and day_end, -1 for max_walk_minutes.
- rain_days: days (1-based) where it now rains. "today" is day %d, "tomorrow" day %d. Rain means indoor places only — it does not change skip, add, avoid or day_end.
- dry_days: days where it no longer rains ("the rain stopped").
- skip: places they name and no longer want ("sari peste X", "renunțăm la X", "skip X", "we've seen X"); add: places they name and now want ("adaugă X", "add X"). Only real place names written in the instruction, never descriptions like "outdoor sights".
- pace: "relaxed" if they are tired or want fewer places, "packed" if they want more; else "".
- max_walk_minutes: a new limit for the walk between two places, only if they give one; else -1.
- day_end: HH:MM only if they say when to finish ("we stop at 17" -> "17:00"); else "".
- morning: categories they now want in the morning; avoid: categories they no longer want ("no more churches" -> ["church"]). Categories: museum, gallery, church, ruins, palace, castle, viewpoint, attraction, park, monument, zoo.

Example (today is day 2). "plouă azi" -> {"rain_days":[2],"dry_days":[],"skip":[],"add":[],"pace":"","max_walk_minutes":-1,"day_end":"","morning":[],"avoid":[]}
Example (today is day 1). "nu mai plouă mâine, iar azi sari peste Muzeul Național de Artă" -> {"rain_days":[],"dry_days":[2],"skip":["Muzeul Național de Artă"],"add":[],"pace":"","max_walk_minutes":-1,"day_end":"","morning":[],"avoid":[]}
Example. "skip the Vatican, add Trastevere" -> {"rain_days":[],"dry_days":[],"skip":["Vatican"],"add":["Trastevere"],"pace":"","max_walk_minutes":-1,"day_end":"","morning":[],"avoid":[]}`

// Replan applies an instruction to an itinerary while it is under way: the days before `day`
// (0-based) stay as they were; on `day`, what ends before `now` (HH:MM) stays, and the rest of the
// day is planned again from the last place reached.
func (p *Planner) Replan(ctx context.Context, id, instruction string, day int, now string) (*Itinerary, error) {
	it, err := p.Get(id)
	if err != nil {
		return nil, err
	}
	city := p.Cities[it.City]
	c := &it.Constraints
	if day < 0 || day >= c.Days {
		day = 0
	}
	ch, err := ExtractChange(ctx, p.Model, c.Days, day+1, instruction)
	if err != nil {
		return nil, err
	}
	Apply(c, *ch)
	city.Settle(c, *ch)
	it.History = append(it.History, instruction)
	return p.continueFrom(city, it, day, now)
}

// ExtractChange asks the model what an instruction changes, on a trip of `days` days where today
// is day `today` (1-based).
func ExtractChange(ctx context.Context, m llm.Model, days, today int, instruction string) (*Change, error) {
	out, err := m.JSON(ctx, fmt.Sprintf(changeSystem, days, today, today, today+1), "Change: "+instruction, ChangeSchema())
	if err != nil {
		return nil, err
	}
	var ch Change
	if err := json.Unmarshal([]byte(out), &ch); err != nil {
		return nil, fmt.Errorf("the model's answer is not valid: %w", err)
	}
	ch.Ground(instruction, days)
	return &ch, nil
}

// Ground drops what a model may invent: names that are not in the instruction, days outside the
// trip, a day both rainy and dry, a bad time.
func (ch *Change) Ground(instruction string, days int) {
	ch.Skip, ch.Add = mentioned(ch.Skip, instruction), mentioned(ch.Add, instruction)
	ch.Avoid = slices.DeleteFunc(ch.Avoid, func(cat string) bool { return !categoryMentioned(cat, instruction) })
	if ch.MaxWalkMinutes > 0 {
		if m, ok := statedMinutes(instruction); ok {
			ch.MaxWalkMinutes = m
		} else if m, ok := walkLimit(instruction); ok {
			ch.MaxWalkMinutes = m
		}
	}
	outside := func(d int) bool { return d < 1 || d > days }
	ch.RainDays = slices.DeleteFunc(ch.RainDays, outside)
	ch.DryDays = slices.DeleteFunc(ch.DryDays, outside)
	ch.DryDays = slices.DeleteFunc(ch.DryDays, func(d int) bool { return slices.Contains(ch.RainDays, d) })
	if ch.DayEnd != "" && !hhmm.MatchString(ch.DayEnd) {
		ch.DayEnd = ""
	}
	if len(ch.DayEnd) == 4 {
		ch.DayEnd = "0" + ch.DayEnd
	}
	if ch.MaxWalkMinutes < -1 || ch.MaxWalkMinutes > 120 {
		ch.MaxWalkMinutes = -1
	}
}

// Apply merges a change into the constraints.
func Apply(c *Constraints, ch Change) {
	for _, d := range ch.RainDays {
		if !slices.Contains(c.RainDays, d) {
			c.RainDays = append(c.RainDays, d)
		}
	}
	c.RainDays = slices.DeleteFunc(c.RainDays, func(d int) bool { return slices.Contains(ch.DryDays, d) })
	for _, n := range ch.Skip {
		c.Skip = append(c.Skip, n)
		c.MustSee = slices.DeleteFunc(c.MustSee, func(m string) bool { return strings.EqualFold(m, n) })
	}
	for _, n := range ch.Add {
		c.MustSee = append(c.MustSee, n)
		c.Skip = slices.DeleteFunc(c.Skip, func(m string) bool { return strings.EqualFold(m, n) })
	}
	if ch.Pace != "" {
		c.Pace = ch.Pace
	}
	if ch.MaxWalkMinutes >= 0 {
		c.MaxWalkMinutes = ch.MaxWalkMinutes
	}
	if ch.DayEnd != "" {
		c.DayEnd = ch.DayEnd
	}
	if len(ch.Morning) > 0 {
		c.Morning = ch.Morning
	}
	c.Avoid = append(c.Avoid, ch.Avoid...)
	c.Normalize()
}

// Edit replans after a change made by hand in the editor (no model involved).
func (p *Planner) Edit(id string, ch Change, day int, now string) (*Itinerary, error) {
	it, err := p.Get(id)
	if err != nil {
		return nil, err
	}
	Apply(&it.Constraints, ch)
	p.Cities[it.City].Settle(&it.Constraints, ch)
	return p.continueFrom(p.Cities[it.City], it, day, now)
}

// Settle finishes Apply where names differ but the place is the same: a skipped "Colosseo" is no
// longer the must-see "Colosseum", and an added place is no longer skipped under another name.
func (city *City) Settle(c *Constraints, ch Change) {
	same := func(a string) func(string) bool {
		pa := city.Find(a)
		return func(b string) bool {
			pb := city.Find(b)
			return pa != nil && pb != nil && pa.ID == pb.ID
		}
	}
	for _, n := range ch.Skip {
		c.MustSee = slices.DeleteFunc(c.MustSee, same(n))
	}
	for _, n := range ch.Add {
		c.Skip = slices.DeleteFunc(c.Skip, same(n))
	}
}

func (p *Planner) continueFrom(city *City, it *Itinerary, day int, now string) (*Itinerary, error) {
	var prog *progress
	if day < len(it.Days) && now != "" && hhmm.MatchString(now) {
		if len(now) == 4 {
			now = "0" + now
		}
		pr := &progress{day: day, now: now, at: it.Days[day].Base}
		for _, s := range it.Days[day].Stops {
			if s.End <= now {
				s.Done = true
				pr.kept = append(pr.kept, s)
				if !s.Lunch {
					pr.at = [2]float64{s.Lat, s.Lon}
				}
			}
		}
		prog = pr
	}
	created := it.Created
	if err := p.solve(city, it, created, day, prog); err != nil {
		return nil, err
	}
	p.store(it)
	return it, nil
}

// Today's index and time for a trip, in the city's time zone (for the "now" of a replan).
func Now(it *Itinerary, loc *time.Location, at time.Time) (int, string) {
	t := at.In(loc)
	for i, d := range it.Days {
		if d.Date == t.Format("2006-01-02") {
			return i, t.Format("15:04")
		}
	}
	return 0, ""
}
