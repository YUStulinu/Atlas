// Package plan turns a request in words into formal constraints (with the language model), the
// constraints into a planning problem for the engine, and the engine's answer into an itinerary.
package plan

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/YUStulinu/atlas/api/internal/llm"
)

// Categories of places the engine knows.
var Categories = []string{"museum", "gallery", "church", "ruins", "palace", "castle", "viewpoint", "attraction", "park", "monument", "zoo"}

// Constraints is what a request means, formally.
type Constraints struct {
	Days           int      `json:"days"`             // 1-7
	StartDate      string   `json:"start_date"`       // YYYY-MM-DD, or "" (the next day)
	DayStart       string   `json:"day_start"`        // HH:MM
	DayEnd         string   `json:"day_end"`          // HH:MM
	Budget         string   `json:"budget"`           // low, medium, high
	MaxWalkMinutes int      `json:"max_walk_minutes"` // longest walk between two places; 0 = no limit
	Pace           string   `json:"pace"`             // relaxed, normal, packed
	Interests      []string `json:"interests"`        // categories to favour
	Avoid          []string `json:"avoid"`            // categories to leave out
	MustSee        []string `json:"must_see"`         // place names
	Skip           []string `json:"skip"`             // place names
	Morning        []string `json:"morning"`          // categories to visit in the morning
	Lunch          bool     `json:"lunch"`            // a lunch break
	Base           string   `json:"base"`             // where each day starts (a place or area), or ""
	RainDays       []int    `json:"rain_days"`        // 1-based days with rain: only indoor places
}

func enum(values []string) map[string]any {
	return map[string]any{"type": "string", "enum": values}
}

// Schema is the JSON schema the model answers in.
func Schema() map[string]any {
	cats := map[string]any{"type": "array", "items": enum(Categories)}
	names := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"days":             map[string]any{"type": "integer", "minimum": 1, "maximum": 7},
			"start_date":       map[string]any{"type": "string"},
			"day_start":        map[string]any{"type": "string"},
			"day_end":          map[string]any{"type": "string"},
			"budget":           enum([]string{"low", "medium", "high"}),
			"max_walk_minutes": map[string]any{"type": "integer", "minimum": 0, "maximum": 120},
			"pace":             enum([]string{"relaxed", "normal", "packed"}),
			"interests":        cats,
			"avoid":            cats,
			"must_see":         names,
			"skip":             names,
			"morning":          cats,
			"lunch":            map[string]any{"type": "boolean"},
			"base":             map[string]any{"type": "string"},
			"rain_days":        map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 1, "maximum": 7}},
		},
		"required": []string{"days", "start_date", "day_start", "day_end", "budget", "max_walk_minutes", "pace", "interests", "avoid",
			"must_see", "skip", "morning", "lunch", "base", "rain_days"},
	}
}

const extractSystem = `You turn a traveller's request (in Romanian or English) into planning constraints for a walking trip in a city.
Most requests say only two or three things. Every field the request does not mention keeps its default — do not guess, do not add what "would be nice":
- days: how many days. Default 1.
- start_date: YYYY-MM-DD only if a date is written; default "".
- day_start, day_end: HH:MM only if they say when to start or finish ("not before 10" -> day_start 10:00). Defaults "09:00" and "19:00".
- budget: "low" only if they say cheap/free/little money, "high" only if they say money is no issue. Default "medium".
- max_walk_minutes: only if they limit walking between places ("max 15 minutes on foot" -> 15; 1 km is about 13 minutes, a mile about 20). Default 0 (no limit). Saying "walking" or "on foot" is not a limit.
- pace: "relaxed" if they want it calm/slow/few places, "packed" if as much as possible. Default "normal".
- interests: every category they say they like or want, at any time of day ("parks in the afternoon" -> park). Default []. Naming a single place is not an interest. Use only: museum, gallery, church, ruins, palace, castle, viewpoint, attraction, park, monument, zoo. "art" -> museum, gallery; "history"/"ancient"/"ancient Rome" -> both ruins and monument; "nature"/"green" -> park; "views"/"panorama" -> viewpoint; "churches" -> church.
- avoid: only categories they explicitly refuse ("no churches", "fără muzee", "avoid ruins"). Default []. Skipping a named place goes in skip, never in avoid.
- must_see: places they name and want, written as in the request. Default [].
- skip: places they name and do not want. Default [].
- morning: categories they want in the morning, only if they say "morning"/"dimineața" about them. Default [].
- lunch: false only if they say they skip lunch. Default true.
- base: their hotel or starting area if they name one. Default "".
- rain_days: days (1-based) they say it rains. Default [].

Example. Request: "3 zile la Roma, vreau muzee și fără biserici, cazat lângă Termini"
-> {"days":3,"start_date":"","day_start":"09:00","day_end":"19:00","budget":"medium","max_walk_minutes":0,"pace":"normal","interests":["museum"],"avoid":["church"],"must_see":[],"skip":[],"morning":[],"lunch":true,"base":"Termini","rain_days":[]}
Example. Request: "2 zile, palate dimineața, după-amiaza parcuri, vreau Pantheonul și Castel Sant'Angelo"
-> {"days":2,"start_date":"","day_start":"09:00","day_end":"19:00","budget":"medium","max_walk_minutes":0,"pace":"normal","interests":["palace","park"],"avoid":[],"must_see":["Pantheonul","Castel Sant'Angelo"],"skip":[],"morning":["palace"],"lunch":true,"base":"","rain_days":[]}
Example. Request: "One relaxed day, see the Pantheon, it will rain"
-> {"days":1,"start_date":"","day_start":"09:00","day_end":"19:00","budget":"medium","max_walk_minutes":0,"pace":"relaxed","interests":[],"avoid":[],"must_see":["Pantheon"],"skip":[],"morning":[],"lunch":true,"base":"","rain_days":[1]}`

var (
	// Word boundaries by hand: RE2's \b is ASCII only ("milă"). Romanian may put "de" before the
	// unit ("500 de metri").
	distanceRe = regexp.MustCompile(`(?:^|[^\p{L}])(\d+(?:[.,]\d+)?|un|una|o|one|a|half a)\s*(?:de\s+)?(km|kilometr\p{L}*|kilometer\p{L}*|miles?|mil[ăa]|m|metri|meters|metres)(?:$|[^\p{L}])`)
	minutesRe  = regexp.MustCompile(`(?:^|[^\p{L}])(min|minut\p{L}*|minutes?|or[ăa]|ore|hours?|sfert)(?:$|[^\p{L}])`)
)

var statedMinutesRe = regexp.MustCompile(`(\d+)\s*(?:de\s+)?(?:min|minut\p{L}*|minutes?)(?:$|[^\p{L}])`)

// statedMinutes: the one number of minutes a text writes ("max 10 minute", "15 minutes"); none if
// it writes several or none.
func statedMinutes(text string) (int, bool) {
	ms := statedMinutesRe.FindAllStringSubmatch(strings.ToLower(text), -1)
	if len(ms) != 1 {
		return 0, false
	}
	var n int
	fmt.Sscanf(ms[0][1], "%d", &n)
	return n, n > 0 && n <= 120
}

// walkLimit reads a limit given as a distance ("max 1 km between sights", "up to a mile") and turns
// it into minutes at walking speed: the model is unreliable at that arithmetic. Only when the
// request gives no time of its own.
func walkLimit(request string) (int, bool) {
	t := strings.ToLower(request)
	if minutesRe.MatchString(t) {
		return 0, false
	}
	m := distanceRe.FindStringSubmatch(t)
	if m == nil {
		return 0, false
	}
	n := 1.0
	switch m[1] {
	case "half a":
		n = 0.5
	case "un", "una", "o", "one", "a":
	default:
		fmt.Sscanf(strings.ReplaceAll(m[1], ",", "."), "%g", &n)
	}
	metres := n
	switch {
	case m[2] == "km" || strings.HasPrefix(m[2], "kilomet"):
		metres = n * 1000
	case strings.HasPrefix(m[2], "mil"):
		metres = n * 1609
	}
	if metres < 100 || metres > 9000 {
		return 0, false
	}
	return int(math.Ceil(metres / 1.3 / 60)), true
}

var hhmm = regexp.MustCompile(`^([01]?\d|2[0-3]):[0-5]\d$`)

// Normalize fixes what a model may get slightly wrong: out-of-range numbers, unknown categories,
// bad times, duplicate names.
func (c *Constraints) Normalize() {
	if c.Days < 1 {
		c.Days = 1
	}
	if c.Days > 7 {
		c.Days = 7
	}
	if !hhmm.MatchString(c.DayStart) {
		c.DayStart = "09:00"
	}
	if !hhmm.MatchString(c.DayEnd) {
		c.DayEnd = "19:00"
	}
	if len(c.DayStart) == 4 {
		c.DayStart = "0" + c.DayStart
	}
	if len(c.DayEnd) == 4 {
		c.DayEnd = "0" + c.DayEnd
	}
	if c.DayEnd <= c.DayStart {
		c.DayStart, c.DayEnd = "09:00", "19:00"
	}
	if !slices.Contains([]string{"low", "medium", "high"}, c.Budget) {
		c.Budget = "medium"
	}
	if !slices.Contains([]string{"relaxed", "normal", "packed"}, c.Pace) {
		c.Pace = "normal"
	}
	if c.MaxWalkMinutes < 0 || c.MaxWalkMinutes > 120 {
		c.MaxWalkMinutes = 0
	}
	clean := func(in []string) []string {
		var out []string
		for _, x := range in {
			x = strings.ToLower(strings.TrimSpace(x))
			if slices.Contains(Categories, x) && !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
		return out
	}
	c.Interests, c.Avoid, c.Morning = clean(c.Interests), clean(c.Avoid), clean(c.Morning)
	// What they want in the morning they want: "museums in the morning" is an interest in museums.
	for _, m := range c.Morning {
		if !slices.Contains(c.Interests, m) {
			c.Interests = append(c.Interests, m)
		}
	}
	// OpenStreetMap tags ancient sites as ruins or as monuments, no rule which: an interest in
	// history is an interest in both.
	if slices.Contains(c.Interests, "ruins") != slices.Contains(c.Interests, "monument") {
		if slices.Contains(c.Interests, "ruins") {
			c.Interests = append(c.Interests, "monument")
		} else {
			c.Interests = append(c.Interests, "ruins")
		}
	}
	// Wanting everything is wanting nothing in particular.
	if len(c.Interests) == len(Categories) {
		c.Interests = nil
	}
	// A category cannot be both wanted and avoided: what they asked for wins.
	c.Avoid = slices.DeleteFunc(c.Avoid, func(x string) bool { return slices.Contains(c.Interests, x) || slices.Contains(c.Morning, x) })
	names := func(in []string) []string {
		var out []string
		for _, x := range in {
			x = strings.TrimSpace(x)
			if x != "" && !slices.ContainsFunc(out, func(y string) bool { return strings.EqualFold(x, y) }) {
				out = append(out, x)
			}
		}
		return out
	}
	c.MustSee, c.Skip = names(c.MustSee), names(c.Skip)
	var rain []int
	for _, d := range c.RainDays {
		if d >= 1 && d <= c.Days && !slices.Contains(rain, d) {
			rain = append(rain, d)
		}
	}
	c.RainDays = rain
	// Lists are never null in JSON: the web app maps over them.
	for _, l := range []*[]string{&c.Interests, &c.Avoid, &c.MustSee, &c.Skip, &c.Morning} {
		if *l == nil {
			*l = []string{}
		}
	}
	if c.RainDays == nil {
		c.RainDays = []int{}
	}
	if c.StartDate != "" && !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`).MatchString(c.StartDate) {
		c.StartDate = ""
	}
}

// Extract asks the model what a request means.
func Extract(ctx context.Context, m llm.Model, request string) (*Constraints, error) {
	out, err := m.JSON(ctx, extractSystem, "Request: "+request, Schema())
	if err != nil {
		return nil, err
	}
	var c Constraints
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		return nil, fmt.Errorf("the model's answer is not valid: %w", err)
	}
	c.Ground(request)
	return &c, nil
}

// Ground checks constraints against the request they were read from, whoever read them (the local
// model, or an AI agent through the command line): names not in the request are dropped, a
// category is avoided only if the request speaks of it, and a walking limit is the one the request
// writes. It returns what it changed, in words.
func (c *Constraints) Ground(request string) []string {
	var notes []string
	keep := func(field string, in, out []string) {
		for _, n := range in {
			if !slices.Contains(out, n) {
				notes = append(notes, fmt.Sprintf("%s %q dropped: the request does not name it", field, n))
			}
		}
	}
	must, skip := mentioned(c.MustSee, request), mentioned(c.Skip, request)
	keep("must_see", c.MustSee, must)
	keep("skip", c.Skip, skip)
	c.MustSee, c.Skip = must, skip
	c.Avoid = slices.DeleteFunc(c.Avoid, func(cat string) bool {
		if categoryMentioned(cat, request) {
			return false
		}
		notes = append(notes, fmt.Sprintf("avoid %q dropped: the request does not speak of it", cat))
		return true
	})
	was := c.MaxWalkMinutes
	if m, ok := walkLimit(request); ok {
		c.MaxWalkMinutes = m
	} else if m, ok := statedMinutes(request); ok && c.MaxWalkMinutes > 0 {
		// A limit was seen; the number is the one written.
		c.MaxWalkMinutes = m
	}
	if c.MaxWalkMinutes != was {
		notes = append(notes, fmt.Sprintf("max_walk_minutes %d -> %d, from the distance or time the request writes", was, c.MaxWalkMinutes))
	}
	c.Normalize()
	return notes
}

// mentioned keeps the names whose words all appear in the text (accents and case ignored, and a
// Romanian ending allowed: "Panteonul" mentions "Panteon"): a name the model made up, or a
// description it turned into a name ("outdoor sights"), is dropped.
func mentioned(names []string, text string) []string {
	words := strings.Fields(fold(text))
	has := func(w string) bool {
		return slices.ContainsFunc(words, func(t string) bool { return strings.HasPrefix(t, w) })
	}
	var out []string
	for _, n := range names {
		ws := strings.Fields(fold(n))
		if len(ws) > 0 && !slices.ContainsFunc(ws, func(w string) bool { return !has(w) }) {
			out = append(out, n)
		}
	}
	return out
}

// Words (beginnings of words, accents folded) that name each category, in Romanian and English.
var categoryWords = map[string][]string{
	"museum":     {"muze", "museum"},
	"gallery":    {"galer", "galler", "art"},
	"church":     {"biseric", "church", "catedral", "cathedral", "basilic", "bazilic", "manastir", "monaster"},
	"ruins":      {"ruin", "antic", "ancient", "istori", "histor", "arheolog", "archaeolog"},
	"palace":     {"palat", "palace"},
	"castle":     {"castel", "castle", "cetat", "fortress"},
	"viewpoint":  {"privelist", "panoram", "view", "belvedere"},
	"attraction": {"atracti", "attraction", "turistic", "touristy"},
	"park":       {"parc", "park", "gradin", "garden", "natur", "verde", "green"},
	"monument":   {"monument", "statui", "statue", "istori", "histor"},
	"zoo":        {"zoo"},
}

// categoryMentioned: the text speaks of the category (a model sometimes turns "skip the Trevi
// Fountain" into avoiding every attraction).
func categoryMentioned(cat, text string) bool {
	words := strings.Fields(fold(text))
	return slices.ContainsFunc(categoryWords[cat], func(stem string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.HasPrefix(w, stem) })
	})
}

// Upcoming: a date written without a year ("from 3 November") is the next one; the model fills in
// a year of its own (often the year its training data ends).
func Upcoming(date, request string, today time.Time) string {
	d, err := time.Parse("2006-01-02", date)
	if err != nil || strings.Contains(request, fmt.Sprint(d.Year())) {
		return date
	}
	t := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	d = time.Date(today.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	if d.Before(t) {
		d = d.AddDate(1, 0, 0)
	}
	return d.Format("2006-01-02")
}
