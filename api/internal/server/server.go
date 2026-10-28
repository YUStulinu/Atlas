// Package server is the HTTP API the web app uses (and serves the app itself).
package server

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/YUStulinu/atlas/api/internal/plan"
	"github.com/YUStulinu/atlas/api/internal/weather"
)

func init() {
	// The map's worker is an .mjs module; browsers refuse it unless it is served as JavaScript, and
	// the system's type table (Windows' registry) may not know the extension.
	mime.AddExtensionType(".mjs", "text/javascript")
}

type Server struct {
	Planner *plan.Planner
	Weather *weather.Client // nil: weather is off
	Static  string          // the built web app, or ""
	Now     func() time.Time
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"ok": true, "model": s.Planner.Model.Name(), "weather": s.Weather != nil})
	})
	mux.HandleFunc("GET /api/cities", s.cities)
	mux.HandleFunc("GET /api/cities/{city}/places", s.places)
	mux.HandleFunc("POST /api/plan", s.plan)
	mux.HandleFunc("GET /api/plans/{id}", s.get)
	mux.HandleFunc("POST /api/plans/{id}/replan", s.replan)
	mux.HandleFunc("POST /api/plans/{id}/edit", s.edit)
	mux.HandleFunc("GET /api/plans/{id}/ics", s.ics)
	mux.HandleFunc("GET /api/plans/{id}/weather", s.weather)
	if s.Static != "" {
		mux.Handle("/", http.FileServer(http.Dir(s.Static)))
	}
	return mux
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func (s *Server) cities(w http.ResponseWriter, r *http.Request) {
	var out []map[string]any
	for id, c := range s.Planner.Cities {
		sights := 0
		for _, p := range c.Places {
			if p.Kind == "sight" {
				sights++
			}
		}
		out = append(out, map[string]any{"id": id, "name": c.Name, "center": c.Center, "bbox": c.BBox, "sights": sights})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["id"].(string) > out[j]["id"].(string) })
	reply(w, out)
}

func (s *Server) places(w http.ResponseWriter, r *http.Request) {
	c, ok := s.Planner.Cities[r.PathValue("city")]
	if !ok {
		fail(w, http.StatusNotFound, errors.New("unknown city"))
		return
	}
	var out []plan.Place
	for _, p := range c.Places {
		if p.Kind == "sight" {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Value > out[j].Value })
	reply(w, out)
}

func (s *Server) plan(w http.ResponseWriter, r *http.Request) {
	var b struct {
		City        string            `json:"city"`
		Request     string            `json:"request"`
		Constraints *plan.Constraints `json:"constraints"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	var it *plan.Itinerary
	var err error
	if b.Constraints != nil {
		it, err = s.Planner.PlanConstraints(b.City, *b.Constraints, s.Now())
	} else {
		it, err = s.Planner.Plan(ctx, b.City, b.Request, s.Now())
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, it)
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	it, err := s.Planner.Get(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	reply(w, it)
}

func (s *Server) replan(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Instruction string `json:"instruction"`
		Day         int    `json:"day"` // 0-based; the day under way
		Now         string `json:"now"` // HH:MM, or "" to replan whole days
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	it, err := s.Planner.Replan(ctx, r.PathValue("id"), b.Instruction, b.Day, b.Now)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, it)
}

func (s *Server) edit(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Change plan.Change `json:"change"`
		Day    int         `json:"day"`
		Now    string      `json:"now"`
	}
	b.Change.MaxWalkMinutes = -1
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	it, err := s.Planner.Edit(r.PathValue("id"), b.Change, b.Day, b.Now)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, it)
}

func (s *Server) ics(w http.ResponseWriter, r *http.Request) {
	it, err := s.Planner.Get(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	text, err := plan.ICS(it, s.Planner.Cities[it.City])
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="atlas-`+it.City+`.ics"`)
	w.Write([]byte(text))
}

// weather: the forecast for the trip's days, and which of them look rainy (Open-Meteo, if enabled).
func (s *Server) weather(w http.ResponseWriter, r *http.Request) {
	if s.Weather == nil {
		fail(w, http.StatusNotImplemented, errors.New("weather is off (start the service with ATLAS_WEATHER=1)"))
		return
	}
	it, err := s.Planner.Get(r.PathValue("id"))
	if err != nil || len(it.Days) == 0 {
		fail(w, http.StatusNotFound, errors.New("no such itinerary"))
		return
	}
	c := s.Planner.Cities[it.City]
	f, err := s.Weather.Forecast(r.Context(), c.Center[0], c.Center[1], c.Timezone, it.Days[0].Date, it.Days[len(it.Days)-1].Date)
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	var rainy []int
	for _, d := range f {
		for i, day := range it.Days {
			if day.Date == d.Date && d.Rainy && !slices.Contains(rainy, i+1) {
				rainy = append(rainy, i+1)
			}
		}
	}
	reply(w, map[string]any{"days": f, "rainy_days": rainy})
}
