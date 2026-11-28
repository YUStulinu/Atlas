package plan

import (
	"fmt"
	"slices"

	"github.com/YUStulinu/atlas/api/internal/engine"
)

// Result is one rule checked on one stop or day of a plan.
type Result struct {
	Rule   string `json:"rule"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"` // what broke it, when it is broken
}

func minutesOf(s string) int {
	var h, m int
	fmt.Sscanf(s, "%d:%d", &h, &m)
	return h*60 + m
}

// Check checks every rule from the plan as returned, apart from the engine that was supposed to
// follow it (the evaluation and the command line both use it).
func Check(it *Itinerary, city *City) []Result {
	var out []Result
	note := func(rule string, ok bool, detail string) {
		r := Result{Rule: rule, OK: ok}
		if !ok {
			r.Detail = detail
		}
		out = append(out, r)
	}
	c := it.Constraints
	seen := map[int]bool{}
	planned := map[int]bool{}
	must := map[int]bool{} // a must-see is planned even in an avoided category: what they named wins
	for _, n := range c.MustSee {
		if f := city.Find(n); f != nil {
			must[f.ID] = true
		}
	}
	for di, d := range it.Days {
		for k, s := range d.Stops {
			if s.Lunch {
				note("lunch starts between 12:30 and 14:00", minutesOf(s.Stop.Start) >= minutesOf("12:30") && minutesOf(s.Stop.Start) <= minutesOf("14:00"),
					fmt.Sprintf("day %d: lunch at %s", di+1, s.Stop.Start))
				continue
			}
			pl := city.Places[*s.Place]
			planned[pl.ID] = true
			note("each place at most once in the trip", !seen[pl.ID], pl.Name)
			seen[pl.ID] = true
			if k > 0 && c.MaxWalkMinutes > 0 {
				prev := -1
				for j := k - 1; j >= 0; j-- {
					if !d.Stops[j].Lunch {
						prev = j
						break
					}
				}
				if prev >= 0 {
					note("every walk between two places within the limit", s.WalkMinutes <= c.MaxWalkMinutes,
						fmt.Sprintf("%s: %d min", pl.Name, s.WalkMinutes))
				}
			}
			// On rainy days the morning preference gives way (indoor places are most of what is left).
			if slices.Contains(c.Morning, pl.Category) && !d.Rain {
				note("morning categories end by 13:00 (dry days)", minutesOf(s.Stop.End) <= minutesOf("13:00"), pl.Name+" ends "+s.Stop.End)
			}
			if d.Rain && !s.Done {
				note("rain days: indoor places only", pl.Indoor, pl.Name)
			}
			note("visits inside the day's hours", minutesOf(s.Stop.Start) >= minutesOf(c.DayStart) && minutesOf(s.Stop.End) <= minutesOf(c.DayEnd),
				fmt.Sprintf("%s %s-%s", pl.Name, s.Stop.Start, s.Stop.End))
			if !s.Done {
				note("no avoided category (must-sees excepted)", must[pl.ID] || !slices.Contains(c.Avoid, pl.Category), pl.Name+" ("+pl.Category+")")
				note("no skipped place", !slices.ContainsFunc(c.Skip, func(n string) bool {
					f := city.Find(n)
					return f != nil && f.ID == pl.ID
				}), pl.Name)
			}
		}
		note("back at the base before the day ends", minutesOf(d.BackAt) <= minutesOf(c.DayEnd), fmt.Sprintf("day %d: back at %s", di+1, d.BackAt))
	}
	for _, n := range c.MustSee {
		if f := city.Find(n); f != nil && !planned[f.ID] {
			reported := slices.ContainsFunc(it.Missed, func(m engine.Missed) bool { return m.Place == f.ID })
			note("a must-see left out is reported with a reason", reported, f.Name)
		}
	}
	return out
}
