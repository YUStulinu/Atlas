// atlas: the planner on the command line, for an AI agent (or anyone) that reads the request itself
// and needs what it cannot do on its own: real walking times on the city's streets, opening hours
// on the trip's dates, and a plan that keeps every rule. No language model is involved; every
// answer is JSON on standard output.
//
//	atlas cities                                         the prepared cities
//	atlas schema                                         the constraints and change formats
//	atlas find --city ID NAME...                         is a place on the map, and under what name
//	atlas plan --city ID --constraints FILE [--request TEXT] [--today YYYY-MM-DD] [--ics FILE]
//	atlas replan --plan ID --change FILE [--instruction TEXT] [--day N] [--now HH:MM] [--ics FILE]
//	atlas add-city ID --name NAME --bbox S,W,N,E --timezone ZONE
//
// FILE may be "-" for standard input. plan and replan check the returned plan against every rule
// ("checks") and, given the words the constraints came from, drop what those words do not say
// ("grounding"). Plans are kept in DATA/plans, so a plan can be replanned later by its id.
//
// The data folder is ATLAS_DATA, or ../data next to this program; the engine is ATLAS_ENGINE, or
// atlas-engine next to this program.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/YUStulinu/atlas/api/internal/cache"
	"github.com/YUStulinu/atlas/api/internal/engine"
	"github.com/YUStulinu/atlas/api/internal/plan"
)

func fail(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", a...)
	os.Exit(1)
}

func emit(v any) {
	b, _ := json.MarshalIndent(v, "", " ")
	os.Stdout.Write(append(b, '\n'))
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// paths finds the data folder and the engine: from the environment, next to this program (a
// release), or in the source tree (a build from source).
func paths() (data, eng string) {
	exe := "atlas-engine"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	self, _ := os.Executable()
	dir := filepath.Dir(self)
	data = os.Getenv("ATLAS_DATA")
	if data == "" {
		data = filepath.Join(dir, "..", "data")
	}
	eng = os.Getenv("ATLAS_ENGINE")
	if eng == "" {
		for _, p := range []string{filepath.Join(dir, exe), filepath.Join(dir, "..", "engine", "build", "Release", exe), filepath.Join(dir, "..", "engine", "build", exe)} {
			if exists(p) {
				eng = p
				break
			}
		}
	}
	return filepath.Clean(data), eng
}

func readJSON(path string, v any) {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(os.Stdin)
	} else {
		b, err = os.ReadFile(path)
	}
	if err != nil {
		fail("%v", err)
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields() // a misspelt field would otherwise be silently ignored
	if err := dec.Decode(v); err != nil {
		fail("%s: %v (see: atlas schema)", path, err)
	}
}

type checks struct {
	Rules    map[string]map[string]int `json:"rules"` // rule -> {"ok", "checked"}
	Failures []plan.Result             `json:"failures"`
	AllKept  bool                      `json:"all_rules_kept"`
}

func check(it *plan.Itinerary, city *plan.City) checks {
	out := checks{Rules: map[string]map[string]int{}, Failures: []plan.Result{}}
	for _, r := range plan.Check(it, city) {
		if out.Rules[r.Rule] == nil {
			out.Rules[r.Rule] = map[string]int{"ok": 0, "checked": 0}
		}
		out.Rules[r.Rule]["checked"]++
		if r.OK {
			out.Rules[r.Rule]["ok"]++
		} else {
			out.Failures = append(out.Failures, r)
		}
	}
	out.AllKept = len(out.Failures) == 0
	return out
}

// result is what plan and replan print: the itinerary without the street geometry of each walk
// (thousands of coordinates an agent has no use for), the checks, and what grounding changed.
func result(it *plan.Itinerary, city *plan.City, grounding []string, icsPath string) {
	if icsPath != "" {
		ics, err := plan.ICS(it, city)
		if err != nil {
			fail("calendar: %v", err)
		}
		if err := os.WriteFile(icsPath, []byte(ics), 0o644); err != nil {
			fail("%v", err)
		}
	}
	view := *it
	view.Days = make([]plan.Day, len(it.Days))
	for i, d := range it.Days {
		d.Stops = append([]plan.Stop(nil), d.Stops...)
		for k := range d.Stops {
			if l := d.Stops[k].Leg; l != nil {
				d.Stops[k].Leg = &plan.Leg{Minutes: l.Minutes, Metres: l.Metres}
			}
		}
		if d.BackLeg != nil {
			d.BackLeg = &plan.Leg{Minutes: d.BackLeg.Minutes, Metres: d.BackLeg.Metres}
		}
		view.Days[i] = d
	}
	if grounding == nil {
		grounding = []string{}
	}
	if view.Notes == nil {
		view.Notes = []string{}
	}
	if view.Unknown == nil {
		view.Unknown = []string{}
	}
	emit(map[string]any{"plan": view, "checks": check(it, city), "grounding": grounding, "calendar": icsPath})
}

func planner(data, eng string, cities map[string]*plan.City) (*plan.Planner, *engine.Process) {
	if eng == "" {
		fail("atlas-engine not found (set ATLAS_ENGINE)")
	}
	e := engine.New(eng, filepath.Join(data, "cities"))
	return &plan.Planner{Engine: e, Cities: cities, Cache: cache.New(5000, ""), Dir: filepath.Join(data, "plans")}, e
}

func load(data string) map[string]*plan.City {
	cities, err := plan.LoadCities(data)
	if err != nil {
		fail("cities in %s: %v", data, err)
	}
	return cities
}

func main() {
	if len(os.Args) < 2 {
		fail("usage: atlas cities|schema|find|plan|replan|add-city ... (see the comment at the top of api/cmd/atlas/main.go)")
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	cityID := fs.String("city", "", "city id (atlas cities)")
	consFile := fs.String("constraints", "", "constraints JSON file, or - for standard input")
	request := fs.String("request", "", "the traveller's words the constraints were read from")
	today := fs.String("today", "", "today's date, YYYY-MM-DD (default: today); a trip without start_date starts the next day")
	icsPath := fs.String("ics", "", "also write the plan as a calendar file")
	planID := fs.String("plan", "", "plan id (from plan)")
	changeFile := fs.String("change", "", "change JSON file, or - for standard input")
	instruction := fs.String("instruction", "", "the traveller's words the change was read from")
	day := fs.Int("day", 1, "the trip day the change happens on (1-based)")
	now := fs.String("now", "", "HH:MM: what ends before it stays done; empty replans the whole day")
	name := fs.String("name", "", "city name")
	bbox := fs.String("bbox", "", "S,W,N,E in degrees")
	tz := fs.String("timezone", "", "IANA time zone, e.g. Europe/Paris")
	// Flags may come before or after the positional arguments.
	var pos []string
	for len(args) > 0 {
		fs.Parse(args)
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	data, eng := paths()

	switch cmd {
	case "cities":
		cities := load(data)
		var out []map[string]any
		for id, c := range cities {
			sights, hours := 0, 0
			for _, p := range c.Places {
				if p.Kind == "sight" {
					sights++
					if p.HoursKnown {
						hours++
					}
				}
			}
			out = append(out, map[string]any{"id": id, "name": c.Name, "timezone": c.Timezone, "bbox": c.BBox, "sights": sights,
				"sights_with_opening_hours": hours, "places": len(c.Places)})
		}
		if out == nil {
			out = []map[string]any{}
		}
		emit(out)

	case "schema":
		emit(map[string]any{"constraints": plan.Schema(), "change": plan.ChangeSchema(), "categories": plan.Categories,
			"constraints_defaults": map[string]any{"days": 1, "start_date": "", "day_start": "09:00", "day_end": "19:00", "budget": "medium",
				"max_walk_minutes": 0, "pace": "normal", "interests": []string{}, "avoid": []string{}, "must_see": []string{}, "skip": []string{},
				"morning": []string{}, "lunch": true, "base": "", "rain_days": []int{}},
			"change_unchanged": map[string]any{"rain_days": []int{}, "dry_days": []int{}, "skip": []string{}, "add": []string{}, "pace": "",
				"max_walk_minutes": -1, "day_end": "", "morning": []string{}, "avoid": []string{}}})

	case "find":
		c := load(data)[*cityID]
		if c == nil {
			fail("unknown city %q (atlas cities)", *cityID)
		}
		out := map[string]any{}
		for _, n := range pos {
			if p := c.Find(n); p != nil {
				out[n] = map[string]any{"name": p.Name, "name_en": p.NameEn, "kind": p.Kind, "category": p.Category, "indoor": p.Indoor,
					"hours": p.Hours, "hours_known": p.HoursKnown, "visit_minutes": p.VisitMinutes, "lat": p.Lat, "lon": p.Lon}
			} else {
				out[n] = nil
			}
		}
		emit(out)

	case "plan":
		cities := load(data)
		city := cities[*cityID]
		if city == nil {
			fail("unknown city %q (atlas cities)", *cityID)
		}
		if *consFile == "" {
			fail("--constraints is required (atlas schema)")
		}
		c := plan.Constraints{Days: 1, DayStart: "09:00", DayEnd: "19:00", Budget: "medium", Pace: "normal", Lunch: true}
		readJSON(*consFile, &c)
		t := time.Now()
		if *today != "" {
			var err error
			if t, err = time.Parse("2006-01-02", *today); err != nil {
				fail("--today: %v", err)
			}
		}
		var grounding []string
		if *request != "" {
			grounding = c.Ground(*request)
			if c.StartDate != "" {
				if up := plan.Upcoming(c.StartDate, *request, t); up != c.StartDate {
					grounding = append(grounding, fmt.Sprintf("start_date %s -> %s: the request gives no year, so the next such date", c.StartDate, up))
					c.StartDate = up
				}
			}
		}
		p, e := planner(data, eng, cities)
		defer e.Close()
		it, err := p.PlanConstraints(*cityID, c, t)
		if err != nil {
			fail("%v", err)
		}
		it.Request = *request
		result(it, city, grounding, *icsPath)

	case "replan":
		if *planID == "" || *changeFile == "" {
			fail("--plan and --change are required")
		}
		cities := load(data)
		p, e := planner(data, eng, cities)
		defer e.Close()
		it, err := p.Get(*planID)
		if err != nil {
			fail("%v", err)
		}
		if *day < 1 || *day > len(it.Days) {
			fail("--day must be between 1 and %d", len(it.Days))
		}
		ch := plan.Change{MaxWalkMinutes: -1}
		readJSON(*changeFile, &ch)
		var grounding []string
		if *instruction != "" {
			before, _ := json.Marshal(ch)
			ch.Ground(*instruction, len(it.Days))
			if after, _ := json.Marshal(ch); string(after) != string(before) {
				grounding = append(grounding, "change after grounding against the instruction: "+string(after))
			}
			it.History = append(it.History, *instruction)
		}
		it, err = p.Edit(*planID, ch, *day-1, *now)
		if err != nil {
			fail("%v", err)
		}
		result(it, cities[it.City], grounding, *icsPath)

	case "add-city":
		addCity(data, eng, pos, *name, *bbox, *tz)

	default:
		fail("unknown command %q", cmd)
	}
}

// addCity downloads a city's streets and places from OpenStreetMap (scripts/fetch-osm.sh, which
// needs bash, curl and Python 3) and builds its walking graph.
func addCity(data, eng string, pos []string, name, bbox, tz string) {
	if len(pos) != 1 || name == "" || bbox == "" || tz == "" {
		fail("usage: atlas add-city ID --name NAME --bbox S,W,N,E --timezone ZONE")
	}
	id := pos[0]
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			fail("the id is lowercase letters, digits and '-': %q", id)
		}
	}
	if _, err := time.LoadLocation(tz); err != nil {
		fail("time zone %q: %v", tz, err)
	}
	var b [4]float64
	parts := strings.Split(bbox, ",")
	if len(parts) != 4 {
		fail("--bbox is S,W,N,E")
	}
	for i, s := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			fail("--bbox: %v", err)
		}
		b[i] = v
	}
	// shortcut: a city centre up to about 9 x 6 km (16 tiles of 0.02 degrees, about 2 minutes each on
	// the public Overpass servers); a larger area takes too long. The sights are in the centre.
	if b[0] >= b[2] || b[1] >= b[3] || b[2]-b[0] > 0.08+1e-9 || b[3]-b[1] > 0.08+1e-9 || b[0] < -85 || b[2] > 85 || b[1] < -180 || b[3] > 180 {
		fail("--bbox must be S<N and W<E, at most 0.08 degrees each way (a city centre; about 2 minutes per 0.02 x 0.02 tile)")
	}
	if eng == "" {
		fail("atlas-engine not found (set ATLAS_ENGINE)")
	}
	root := filepath.Dir(data)
	script := filepath.Join(root, "scripts", "fetch-osm.sh")
	if !exists(script) {
		fail("%s not found", script)
	}
	// Register the city (the script reads its box from cities.json).
	cfgPath := filepath.Join(data, "cities.json")
	cfg := map[string]json.RawMessage{}
	if raw, err := os.ReadFile(cfgPath); err == nil {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			fail("%s: %v", cfgPath, err)
		}
	}
	entry, _ := json.Marshal(map[string]any{"name": name, "timezone": tz, "bbox": b, "center": [2]float64{(b[0] + b[2]) / 2, (b[1] + b[3]) / 2}})
	cfg[id] = entry
	out, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(cfgPath, append(out, '\n'), 0o644); err != nil {
		fail("%v", err)
	}
	run := func(name string, args ...string) {
		cmd := exec.Command(name, args...)
		cmd.Dir = root
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr // progress goes to stderr; stdout stays JSON
		if err := cmd.Run(); err != nil {
			var ee *exec.Error
			if errors.As(err, &ee) {
				fail("%s not found: adding a city needs bash, curl and Python 3 (on Windows: Git Bash)", name)
			}
			fail("%s: %v", name, err)
		}
	}
	bash := "bash"
	if runtime.GOOS == "windows" {
		// Not System32\bash.exe: that is WSL, which cannot see Windows paths as given.
		for _, p := range []string{`C:\Program Files\Git\bin\bash.exe`, `C:\Program Files (x86)\Git\bin\bash.exe`} {
			if exists(p) {
				bash = p
				break
			}
		}
	}
	run(bash, filepath.ToSlash(script), id)
	cmd := exec.Command(eng, "build", id, "--osm", filepath.Join(data, "osm"), "--out", filepath.Join(data, "cities"))
	cmd.Stderr = os.Stderr
	report, err := cmd.Output()
	if err != nil {
		fail("building %s: %v", id, err)
	}
	var r any
	if json.Unmarshal(report, &r) != nil {
		r = strings.TrimSpace(string(report))
	}
	emit(map[string]any{"city": id, "built": r})
}
