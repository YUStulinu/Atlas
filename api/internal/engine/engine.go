// Package engine talks to atlas-engine, the C++ routing and planning process: one request per line
// on its standard input, one answer per line on its standard output. A single process serves all
// requests, one at a time; it is restarted if it dies.
package engine

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
)

// Engine is what the planner needs from the engine (an interface, so tests can fake it).
type Engine interface {
	Plan(req PlanRequest) (*PlanResult, error)
	Route(city string, from, to [2]float64) (*Route, error)
}

type Day struct {
	Date      string      `json:"date"`
	Start     string      `json:"start"`
	End       string      `json:"end"`
	Base      [2]float64  `json:"base"`
	Back      *[2]float64 `json:"back,omitempty"`       // where the day ends, if not at Base
	FromPlace bool        `json:"from_place,omitempty"` // Base is a place already visited (a replanned day)
	Rain      bool        `json:"rain"`
	Lunch     *Lunch      `json:"lunch,omitempty"`
	MaxVisits int         `json:"max_visits,omitempty"`
}

type Lunch struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Minutes int    `json:"minutes"`
}

type Candidate struct {
	Place     int     `json:"place"`
	Value     float64 `json:"value"`
	Mandatory bool    `json:"mandatory,omitempty"`
	Day       int     `json:"day"`
	Morning   bool    `json:"morning,omitempty"`
	Minutes   int     `json:"minutes,omitempty"`
}

type PlanRequest struct {
	Op           string      `json:"op"`
	City         string      `json:"city"`
	Days         []Day       `json:"days"`
	MaxLeg       int         `json:"max_leg"`
	MorningUntil string      `json:"morning_until,omitempty"`
	Candidates   []Candidate `json:"candidates"`
	TimeLimitMs  float64     `json:"time_limit_ms,omitempty"`
}

type Stop struct {
	Place       *int    `json:"place,omitempty"`
	Name        string  `json:"name,omitempty"`
	Lunch       bool    `json:"lunch,omitempty"`
	Arrive      string  `json:"arrive,omitempty"`
	Start       string  `json:"start"`
	End         string  `json:"end"`
	WalkMinutes int     `json:"walk_minutes,omitempty"`
	WaitMinutes int     `json:"wait_minutes,omitempty"`
	Indoor      bool    `json:"indoor,omitempty"`
	HoursKnown  bool    `json:"hours_known,omitempty"`
	Lat         float64 `json:"lat,omitempty"`
	Lon         float64 `json:"lon,omitempty"`
}

type DayResult struct {
	Stops          []Stop  `json:"stops"`
	BackAt         string  `json:"back_at"`
	WalkingMinutes int     `json:"walking_minutes"`
	Value          float64 `json:"value"`
}

type Missed struct {
	Place int    `json:"place"`
	Name  string `json:"name"`
	Why   string `json:"why"`
}

type PlanResult struct {
	Days           []DayResult `json:"days"`
	Value          float64     `json:"value"`
	WalkingMinutes int         `json:"walking_minutes"`
	Missed         []Missed    `json:"missed"`
	Solver         struct {
		Iterations int     `json:"iterations"`
		Ms         float64 `json:"ms"`
		Candidates int     `json:"candidates"`
	} `json:"solver"`
}

type Route struct {
	Coords  [][2]float64 `json:"coords"` // [lon, lat]
	Minutes int          `json:"minutes"`
	Metres  float64      `json:"metres"`
}

// Process runs atlas-engine serve.
type Process struct {
	bin, cities string
	mu          sync.Mutex
	cmd         *exec.Cmd
	in          io.WriteCloser
	out         *bufio.Reader
	next        int
}

func New(bin, citiesDir string) *Process { return &Process{bin: bin, cities: citiesDir} }

func (p *Process) start() error {
	cmd := exec.Command(p.bin, "serve", "--cities", p.cities)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start %s: %w", p.bin, err)
	}
	p.cmd, p.in, p.out = cmd, in, bufio.NewReaderSize(out, 1<<20)
	return nil
}

func (p *Process) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd != nil {
		p.in.Close()
		p.cmd.Wait()
		p.cmd = nil
	}
}

// call sends one request and reads its answer (restarting the process once if it died).
func (p *Process) call(req map[string]any, result any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for attempt := 0; attempt < 2; attempt++ {
		if p.cmd == nil {
			if err := p.start(); err != nil {
				return err
			}
		}
		p.next++
		req["id"] = p.next
		line, _ := json.Marshal(req)
		if _, err := p.in.Write(append(line, '\n')); err != nil {
			p.cmd = nil
			continue
		}
		answer, err := p.out.ReadBytes('\n')
		if err != nil {
			p.cmd = nil
			continue
		}
		var env struct {
			OK     bool            `json:"ok"`
			Error  string          `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(answer, &env); err != nil {
			return fmt.Errorf("engine answer: %w", err)
		}
		if !env.OK {
			return errors.New(env.Error)
		}
		return json.Unmarshal(env.Result, result)
	}
	return errors.New("the engine stopped")
}

func (p *Process) Plan(req PlanRequest) (*PlanResult, error) {
	req.Op = "plan"
	var m map[string]any
	b, _ := json.Marshal(req)
	json.Unmarshal(b, &m)
	var out PlanResult
	if err := p.call(m, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (p *Process) Route(city string, from, to [2]float64) (*Route, error) {
	var out Route
	if err := p.call(map[string]any{"op": "route", "city": city, "from": from, "to": to}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
