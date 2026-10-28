// atlas-api: the planning service. It runs the engine (atlas-engine serve) and talks to a local
// llama.cpp server; the web app is served from the same address.
//
// Environment:
//
//	ATLAS_DATA    data folder (cities.json, cities/), default ../data
//	ATLAS_ENGINE  the engine program, default ../engine/build/Release/atlas-engine(.exe)
//	ATLAS_LLM     the llama.cpp server, default http://127.0.0.1:8721
//	ATLAS_MODEL   the model's name (for the cache key and the health page)
//	ATLAS_WEATHER 1 to allow Open-Meteo forecasts (the only call outside this computer)
//	ATLAS_ADDR    listen address, default 127.0.0.1:8720
//	ATLAS_WEB     the built web app, default ../web/dist
package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/YUStulinu/atlas/api/internal/cache"
	"github.com/YUStulinu/atlas/api/internal/engine"
	"github.com/YUStulinu/atlas/api/internal/llm"
	"github.com/YUStulinu/atlas/api/internal/plan"
	"github.com/YUStulinu/atlas/api/internal/server"
	"github.com/YUStulinu/atlas/api/internal/weather"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	data := env("ATLAS_DATA", "../data")
	exe := "atlas-engine"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	bin := env("ATLAS_ENGINE", filepath.Join("..", "engine", "build", "Release", exe))
	if _, err := os.Stat(bin); err != nil {
		bin = env("ATLAS_ENGINE", filepath.Join("..", "engine", "build", exe))
	}
	cities, err := plan.LoadCities(data)
	if err != nil {
		log.Fatalf("cities: %v", err)
	}
	if len(cities) == 0 {
		log.Fatalf("no built cities in %s/cities (run atlas-engine build <city>)", data)
	}
	c := cache.New(5000, filepath.Join(data, "cache"))
	eng := engine.New(bin, filepath.Join(data, "cities"))
	defer eng.Close()
	model := llm.NewServer(env("ATLAS_LLM", "http://127.0.0.1:8721"), env("ATLAS_MODEL", "Qwen2.5-7B-Instruct-Q4_K_M"), c)
	if !model.Healthy() {
		log.Printf("warning: no language model at %s yet (requests in words need it; edits do not)", model.URL)
	}
	s := &server.Server{
		Planner: &plan.Planner{Engine: eng, Model: model, Cities: cities, Cache: c, Dir: filepath.Join(data, "plans")},
		Static:  env("ATLAS_WEB", filepath.Join("..", "web", "dist")),
		Now:     time.Now,
	}
	if os.Getenv("ATLAS_WEATHER") == "1" {
		s.Weather = weather.New()
	}
	if _, err := os.Stat(s.Static); err != nil {
		s.Static = ""
	}
	addr := env("ATLAS_ADDR", "127.0.0.1:8720")
	for id := range cities {
		log.Printf("city %s: %d places", id, len(cities[id].Places))
	}
	log.Printf("Atlas on http://%s", addr)
	log.Fatal(http.ListenAndServe(addr, s.Handler()))
}
