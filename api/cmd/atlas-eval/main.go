// atlas-eval: the evaluation of what the language model and the planner do on the bench sets.
//
//	atlas-eval extract  -llm URL -model NAME   requests in words -> constraints, field by field (bench/requests.jsonl)
//	atlas-eval replan   -llm URL -model NAME   replanning instructions -> changes (bench/replans.jsonl)
//	atlas-eval plans                           plans from the reference constraints, every rule checked independently
//
// -set heldout uses bench/requests-heldout.jsonl and bench/replans-heldout.jsonl instead: cases
// written after the prompts were tuned on the main sets, to see how far the tuning carries.
//
// Results go to results/<what>-<model>.json and are summarized on standard output.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/YUStulinu/atlas/api/internal/cache"
	"github.com/YUStulinu/atlas/api/internal/engine"
	"github.com/YUStulinu/atlas/api/internal/llm"
	"github.com/YUStulinu/atlas/api/internal/plan"
)

type request struct {
	ID   string          `json:"id"`
	Lang string          `json:"lang"`
	City string          `json:"city"`
	Text string          `json:"text"`
	Gold json.RawMessage `json:"gold"`
	// replans
	Days  int `json:"days"`
	Today int `json:"today"`
}

func read(path string) []request {
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	var out []request
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var r request
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			log.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func write(path string, v any) {
	os.MkdirAll(filepath.Dir(path), 0o755)
	b, _ := json.MarshalIndent(v, "", " ")
	os.WriteFile(path, b, 0o644)
}

// Defaults: what an unmentioned field should be.
func defaults() plan.Constraints {
	return plan.Constraints{Days: 1, DayStart: "09:00", DayEnd: "19:00", Budget: "medium", Pace: "normal", Lunch: true,
		Interests: []string{}, Avoid: []string{}, MustSee: []string{}, Skip: []string{}, Morning: []string{}, RainDays: []int{}}
}

func sameSet[T comparable](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	for _, x := range a {
		if !slices.Contains(b, x) {
			return false
		}
	}
	return true
}

// Names are equal if they lead to the same place on the map (or read the same).
func sameNames(city *plan.City, a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	key := func(n string) string {
		if city != nil {
			if p := city.Find(n); p != nil {
				return fmt.Sprint(p.ID)
			}
		}
		return strings.ToLower(strings.TrimSpace(n))
	}
	var ka, kb []string
	for _, x := range a {
		ka = append(ka, key(x))
	}
	for _, x := range b {
		kb = append(kb, key(x))
	}
	return sameSet(ka, kb)
}

// fieldsEqual compares one field of the constraints (maxWalk within 5 minutes: "1 km" or "a mile"
// have no single right number).
func fieldsEqual(city *plan.City, f string, got, want plan.Constraints) bool {
	switch f {
	case "days":
		return got.Days == want.Days
	case "start_date":
		return got.StartDate == want.StartDate
	case "day_start":
		return got.DayStart == want.DayStart
	case "day_end":
		return got.DayEnd == want.DayEnd
	case "budget":
		return got.Budget == want.Budget
	case "max_walk_minutes":
		if want.MaxWalkMinutes == 0 {
			return got.MaxWalkMinutes == 0
		}
		return math.Abs(float64(got.MaxWalkMinutes-want.MaxWalkMinutes)) <= 5
	case "pace":
		return got.Pace == want.Pace
	case "interests":
		return sameSet(got.Interests, want.Interests)
	case "avoid":
		return sameSet(got.Avoid, want.Avoid)
	case "morning":
		return sameSet(got.Morning, want.Morning)
	case "must_see":
		return sameNames(city, got.MustSee, want.MustSee)
	case "skip":
		return sameNames(city, got.Skip, want.Skip)
	case "lunch":
		return got.Lunch == want.Lunch
	case "base":
		if want.Base == "" {
			return got.Base == ""
		}
		return sameNames(city, []string{got.Base}, []string{want.Base})
	case "rain_days":
		return sameSet(got.RainDays, want.RainDays)
	}
	return false
}

var fields = []string{"days", "start_date", "day_start", "day_end", "budget", "max_walk_minutes", "pace", "interests", "avoid", "morning",
	"must_see", "skip", "lunch", "base", "rain_days"}

func goldKeys(raw json.RawMessage) []string {
	var m map[string]any
	json.Unmarshal(raw, &m)
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func extract(model llm.Model, cities map[string]*plan.City, in, out string) {
	reqs := read(in)
	type row struct {
		ID, Lang string
		Wrong    []string
		Got      plan.Constraints
		Ms       int64
	}
	stated := map[string][2]int{}  // field -> [right, total] where the request says something
	implied := map[string][2]int{} // field -> [right, total] where the request says nothing (default expected)
	var rows []row
	fully := 0
	var ms []int64
	for _, r := range reqs {
		want := defaults()
		json.Unmarshal(r.Gold, &want)
		want.Normalize()
		t0 := time.Now()
		got, err := plan.Extract(context.Background(), model, r.Text)
		if err != nil {
			log.Fatalf("%s: %v", r.ID, err)
		}
		el := time.Since(t0).Milliseconds()
		ms = append(ms, el)
		keys := goldKeys(r.Gold)
		var wrong []string
		for _, f := range fields {
			ok := fieldsEqual(cities[r.City], f, *got, want)
			bucket := implied
			if slices.Contains(keys, f) {
				bucket = stated
			}
			v := bucket[f]
			v[1]++
			if ok {
				v[0]++
			} else {
				wrong = append(wrong, f)
			}
			bucket[f] = v
		}
		if len(wrong) == 0 {
			fully++
		}
		rows = append(rows, row{r.ID, r.Lang, wrong, *got, el})
		fmt.Fprint(os.Stderr, ".")
	}
	fmt.Fprintln(os.Stderr)
	acc := func(m map[string][2]int) (map[string]float64, float64) {
		res := map[string]float64{}
		r, t := 0, 0
		for f, v := range m {
			res[f] = float64(v[0]) / float64(v[1])
			r += v[0]
			t += v[1]
		}
		return res, float64(r) / float64(max(t, 1))
	}
	sf, sAll := acc(stated)
	_, iAll := acc(implied)
	byLang := map[string][2]int{}
	for _, r := range rows {
		v := byLang[r.Lang]
		v[1]++
		if len(r.Wrong) == 0 {
			v[0]++
		}
		byLang[r.Lang] = v
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i] < ms[j] })
	res := map[string]any{"model": model.Name(), "requests": len(reqs), "fully_correct": float64(fully) / float64(len(reqs)),
		"stated_fields_accuracy": sAll, "unstated_fields_kept_default": iAll, "by_field_stated": sf,
		"fully_correct_ro": float64(byLang["ro"][0]) / float64(max(1, byLang["ro"][1])),
		"fully_correct_en": float64(byLang["en"][0]) / float64(max(1, byLang["en"][1])),
		"ms_median":        ms[len(ms)/2], "rows": rows}
	write(out, res)
	fmt.Printf("%s: fully correct %.2f (ro %.2f, en %.2f); stated fields %.3f; unstated kept default %.3f; median %d ms\n", model.Name(),
		res["fully_correct"], res["fully_correct_ro"], res["fully_correct_en"], sAll, iAll, ms[len(ms)/2])
	var fs []string
	for f := range sf {
		fs = append(fs, f)
	}
	sort.Strings(fs)
	for _, f := range fs {
		fmt.Printf("  %-17s %.2f (%d)\n", f, sf[f], stated[f][1])
	}
}

func replan(model llm.Model, cities map[string]*plan.City, in, out string) {
	reqs := read(in)
	right, extra := 0, 0
	type row struct {
		ID   string
		Got  plan.Change
		OK   bool
		Note string
	}
	var rows []row
	for _, r := range reqs {
		got, err := plan.ExtractChange(context.Background(), model, r.Days, r.Today, r.Text)
		if err != nil {
			log.Fatalf("%s: %v", r.ID, err)
		}
		want := plan.Change{MaxWalkMinutes: -1}
		json.Unmarshal(r.Gold, &want)
		city := cities["rome"]
		ok := sameSet(got.RainDays, want.RainDays) && sameSet(got.DryDays, want.DryDays) && sameNames(city, got.Skip, want.Skip) &&
			sameNames(city, got.Add, want.Add) && got.Pace == want.Pace && got.MaxWalkMinutes == want.MaxWalkMinutes &&
			got.DayEnd == want.DayEnd && sameSet(got.Morning, want.Morning) && sameSet(got.Avoid, want.Avoid)
		if ok {
			right++
		}
		rows = append(rows, row{r.ID, *got, ok, r.Text})
		fmt.Fprint(os.Stderr, ".")
	}
	fmt.Fprintln(os.Stderr)
	res := map[string]any{"model": model.Name(), "instructions": len(reqs), "exactly_right": float64(right) / float64(len(reqs)), "extra": extra, "rows": rows}
	write(out, res)
	fmt.Printf("%s: %d/%d instructions understood exactly\n", model.Name(), right, len(reqs))
}

func hm(s string) int {
	var h, m int
	fmt.Sscanf(s, "%d:%d", &h, &m)
	return h*60 + m
}

// plans: the reference constraints (no model), planned on the real cities; each rule checked here,
// apart from the engine that was supposed to follow it.
func plans(p *plan.Planner, out string) {
	reqs := read("../bench/requests.jsonl")
	type check struct{ ok, total int }
	rules := map[string]*check{}
	note := func(rule string, ok bool) {
		c := rules[rule]
		if c == nil {
			c = &check{}
			rules[rule] = c
		}
		c.total++
		if ok {
			c.ok++
		}
	}
	var perDay, walking, solverMs []float64
	missedMust, must := 0, 0
	type failure struct{ ID, Rule, Detail string }
	var fails []failure
	// Every rule, checked from the plan as returned (not from the engine's own bookkeeping). `pre`
	// names the plans checked: "" for the first plans, "replanned: " for the same after a change.
	checkPlan := func(id, pre string, it *plan.Itinerary, city *plan.City) {
		seen := map[int]bool{}
		for _, d := range it.Days {
			for k, s := range d.Stops {
				if s.Lunch {
					ok := hm(s.Stop.Start) >= hm("12:30") && hm(s.Stop.Start) <= hm("14:00")
					note(pre+"lunch starts between 12:30 and 14:00", ok)
					continue
				}
				pl := city.Places[*s.Place]
				note(pre+"each place at most once in the trip", !seen[pl.ID])
				seen[pl.ID] = true
				if k > 0 && it.Constraints.MaxWalkMinutes > 0 {
					prev := -1
					for j := k - 1; j >= 0; j-- {
						if !d.Stops[j].Lunch {
							prev = j
							break
						}
					}
					if prev >= 0 {
						ok := s.WalkMinutes <= it.Constraints.MaxWalkMinutes
						note(pre+"every walk between two places within the limit", ok)
						if !ok {
							fails = append(fails, failure{id, pre + "walk", fmt.Sprintf("%s: %d min", pl.Name, s.WalkMinutes)})
						}
					}
				}
				// On rainy days the morning preference gives way (indoor places are most of what is left).
				if slices.Contains(it.Constraints.Morning, pl.Category) && !d.Rain {
					ok := hm(s.Stop.End) <= hm("13:00")
					note(pre+"morning categories end by 13:00 (dry days)", ok)
					if !ok {
						fails = append(fails, failure{id, pre + "morning", pl.Name + " " + s.Stop.Start})
					}
				}
				if d.Rain && !s.Done {
					note(pre+"rain days: indoor places only", pl.Indoor)
				}
				note(pre+"visits inside the day's hours", hm(s.Stop.Start) >= hm(it.Constraints.DayStart) && hm(s.Stop.End) <= hm(it.Constraints.DayEnd))
				if !s.Done {
					avoided := slices.Contains(it.Constraints.Avoid, pl.Category)
					note(pre+"no avoided category", !avoided)
					if avoided {
						fails = append(fails, failure{id, pre + "avoid", pl.Name + " (" + pl.Category + ")"})
					}
					note(pre+"no skipped place", !slices.ContainsFunc(it.Constraints.Skip, func(n string) bool {
						f := city.Find(n)
						return f != nil && f.ID == pl.ID
					}))
				}
			}
			note(pre+"back at the base before the day ends", hm(d.BackAt) <= hm(it.Constraints.DayEnd))
		}
	}
	day0 := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC) // plans start on Tuesday 3 November 2026
	skipped := 0
	for _, r := range reqs {
		c := defaults()
		json.Unmarshal(r.Gold, &c)
		c.StartDate = ""
		if p.Cities[r.City] == nil {
			skipped++ // that city is not built
			continue
		}
		it, err := p.PlanConstraints(r.City, c, day0)
		if err != nil {
			log.Fatalf("%s: %v", r.ID, err)
		}
		city := p.Cities[r.City]
		solverMs = append(solverMs, it.SolverMs)
		checkPlan(r.ID, "", it, city)
		planned := map[int]bool{}
		for _, d := range it.Days {
			places := 0
			for _, s := range d.Stops {
				if !s.Lunch {
					places++
					planned[*s.Place] = true
				}
			}
			perDay = append(perDay, float64(places))
			walking = append(walking, float64(d.WalkingMinutes))
		}
		for _, n := range it.Constraints.MustSee {
			if f := city.Find(n); f != nil {
				must++
				if !planned[f.ID] {
					missedMust++
					reported := slices.ContainsFunc(it.Missed, func(m engine.Missed) bool { return m.Place == f.ID })
					note("a must-see left out is reported with a reason", reported)
				}
			}
		}
		// The same plan replanned on the way: at 11:00 on day 1 it starts raining and the traveller
		// drops the next place still ahead.
		var next string
		for _, s := range it.Days[0].Stops {
			if !s.Lunch && s.Stop.Start >= "11:00" {
				next = s.Name
				break
			}
		}
		ch := plan.Change{RainDays: []int{1}, MaxWalkMinutes: -1}
		if next != "" {
			ch.Skip = []string{next}
		}
		var before []plan.Stop
		for _, s := range it.Days[0].Stops {
			if s.Stop.End <= "11:00" {
				before = append(before, s)
			}
		}
		it2, err := p.Edit(it.ID, ch, 0, "11:00")
		if err != nil {
			log.Fatalf("%s replanned: %v", r.ID, err)
		}
		kept := len(it2.Days[0].Stops) >= len(before)
		for k := 0; kept && k < len(before); k++ {
			a, b := before[k], it2.Days[0].Stops[k]
			kept = a.Name == b.Name && a.Stop.Start == b.Stop.Start && b.Done
		}
		note("replanned: what was done before 11:00 stays as it was", kept)
		checkPlan(r.ID, "replanned: ", it2, city)
		fmt.Fprint(os.Stderr, ".")
	}
	fmt.Fprintln(os.Stderr)
	if skipped > 0 {
		fmt.Fprintf(os.Stderr, "%d requests skipped: their city is not built\n", skipped)
	}
	mean := func(v []float64) float64 {
		s := 0.0
		for _, x := range v {
			s += x
		}
		return s / float64(max(1, len(v)))
	}
	sort.Float64s(solverMs)
	summary := map[string]any{}
	for k, v := range rules {
		summary[k] = map[string]int{"ok": v.ok, "checked": v.total}
	}
	res := map[string]any{"plans": len(reqs) - skipped, "rules": summary, "places_per_day": mean(perDay), "walking_minutes_per_day": mean(walking),
		"must_see_planned": float64(must-missedMust) / float64(max(1, must)), "solver_ms_median": solverMs[len(solverMs)/2], "failures": fails}
	write(out, res)
	fmt.Printf("%d plans: %.1f places and %.0f min walking per day; must-sees planned %d/%d; solver median %.0f ms\n", len(reqs)-skipped,
		mean(perDay), mean(walking), must-missedMust, must, solverMs[len(solverMs)/2])
	var ks []string
	for k := range rules {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	for _, k := range ks {
		fmt.Printf("  %-58s %d/%d\n", k, rules[k].ok, rules[k].total)
	}
}

func main() {
	llmURL := flag.String("llm", "http://127.0.0.1:8721", "llama.cpp server")
	name := flag.String("model", "model", "the model's name (for the results file)")
	set := flag.String("set", "main", "main or heldout")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: atlas-eval [-llm URL -model NAME] extract|replan|plans")
	}
	cities, err := plan.LoadCities("../data")
	if err != nil {
		log.Fatal(err)
	}
	suffix := ""
	if *set == "heldout" {
		suffix = "-heldout"
	} else if *set != "main" {
		log.Fatal("-set main or heldout")
	}
	c := cache.New(1000, "") // no disk cache: every run asks the model
	model := llm.NewServer(*llmURL, *name, c)
	switch flag.Arg(0) {
	case "extract":
		extract(model, cities, "../bench/requests"+suffix+".jsonl", "../results/extract"+suffix+"-"+*name+".json")
	case "replan":
		replan(model, cities, "../bench/replans"+suffix+".jsonl", "../results/replan"+suffix+"-"+*name+".json")
	case "plans":
		exe := "atlas-engine"
		if runtime.GOOS == "windows" {
			exe += ".exe"
		}
		bin := filepath.Join("..", "engine", "build", "Release", exe)
		if _, err := os.Stat(bin); err != nil {
			bin = filepath.Join("..", "engine", "build", exe)
		}
		eng := engine.New(bin, "../data/cities")
		defer eng.Close()
		p := &plan.Planner{Engine: eng, Cities: cities, Cache: cache.New(10000, "")}
		plans(p, "../results/plans.json")
	default:
		log.Fatal("unknown evaluation")
	}
}
