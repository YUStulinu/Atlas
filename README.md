# Atlas

> **Use it from your AI agent.** The [Trip Planner & Travel Itinerary: City Walking Tour by Day](https://agensi.io/skills/trip-planner-travel-itinerary-city-walking-tour-by-day) skill on Agensi teaches Claude Code, Codex, Cursor and other agents to run it for you. Also on [Payhip](https://payhip.com/b/bpg0K), [Gumroad](https://iustinprodan.gumroad.com/l/eoxtdd) and [AgentAlley](https://agentalley.io/item/?slug=atlas-walking-trip-plans-with-real-opening-hours).

> **Try it free first.** [Atlas Lite](https://agensi.io/skills/free-city-walking-itinerary-day-plan-by-neighbourhood) is a free, instructions-only version: paste your input and your agent does the core job, nothing to install. Also on [Payhip](https://payhip.com/b/6bl5s), [Gumroad](https://iustinprodan.gumroad.com/l/atlas-lite) and [AgentAlley](https://agentalley.io/item/?slug=atlas-lite-free-walking-day-plan-for-a-city).

A walking-trip planner that takes real constraints seriously. You say what you want, in Romanian or
English ("3 zile în Roma, muzee dimineața, maxim 20 de minute de mers între obiective"), and Atlas
plans the days:

- **opening hours** from OpenStreetMap, on the actual dates of the trip;
- **real walking times** on the city's streets, from its own routing engine;
- **your rules**: the longest walk between two places, museums in the morning, a lunch break,
  must-sees, places and kinds of places to leave out, rainy days indoors.

The plan is shown on a map and exports to your calendar. On the way you can say what changed
("plouă azi", "skip the Pantheon", "we're tired"): what you already did stays, and the rest of
the day is planned again from where you are.

A local language model (llama.cpp) reads the requests; no account, no API key, and nothing leaves
the computer except the map tiles (and, if you turn it on, a weather forecast).

| A plan for two days in Rome | The same plan after "plouă azi" at 11:00 |
|---|---|
| ![Plan](docs/plan.png) | ![Replanned](docs/replan.png) |

## How it works

```
"2 zile, muzee dimineața,        ┌──────────────────────── atlas-api (Go) ────────────────────────┐
 maxim 15 minute de mers"  ───►  │ llama-server (Qwen2.5-7B) → constraints (JSON schema)           │
                                 │ checks: names must be in the text, distances → minutes, dates   │
 React + MapLibre  ◄──────────►  │ candidates: categories, interests, budget, skip/avoid, must-see  │
 (map, days, replan, .ics)       │ cache (LRU + disk), plans on disk, .ics, Open-Meteo (optional)   │
                                 └─────────────── JSON lines over stdin/stdout ───────────────────┘
                                                              │
                                 ┌───────────────── atlas-engine (C++) ───────────────────────────┐
                                 │ walking graph from OSM → contraction hierarchy                  │
                                 │ opening_hours parser → time windows on the trip's dates         │
                                 │ travel-time matrix (many-to-many) → TOPTW solver (ILS)          │
                                 │ walking routes for the map                                      │
                                 └─────────────────────────────────────────────────────────────────┘
```

| Part | Language | Where |
|---|---|---|
| Routing (contraction hierarchies), opening hours, the planning solver, benchmarks | C++20 | [engine/](engine/) |
| Service: language model, constraints, candidates, replanning, calendar, cache, weather; evaluation | Go | [api/](api/) |
| Web app: map, days, editing and replanning | TypeScript (React, MapLibre) | [web/](web/) |

### The street network and routing

[scripts/fetch-osm.sh](scripts/fetch-osm.sh) downloads each city's streets and places from the
Overpass API **as they were on 1 October 2026** (dated "attic" queries), in tiles, so the same
command always gives the same data. Each file is normalised (the server's timestamp and version
removed, elements sorted) and checked against its SHA-256 in [data/osm.sha256](data/osm.sha256).

`atlas-engine build` turns the ways into a walking graph:

- walking speed 1.3 m/s;
- steps count 1.6×, primary and secondary roads 1.15×, tertiary 1.05×;
- motorways, trunk roads, platforms and ways closed to walkers (`access` or `foot` private/no) are
  left out;
- only the largest connected component is kept.

It then builds a **contraction hierarchy**:

- nodes are contracted in edge-difference order with lazy updates;
- witness searches are bounded;
- a query is a bidirectional upward search;
- a whole travel-time matrix comes from buckets (many-to-many);
- shortcuts are unpacked into street geometry for the map.

### Places and opening hours

Places are the city's sights (museums, galleries, churches, ruins, palaces, castles, viewpoints,
parks, monuments, attractions, the zoo), plus restaurants and cafés for lunch:

- **Value.** A sight's value grows with how known it is: names in other languages, a Wikidata or
  Wikipedia link, a heritage listing.
- **Visit time.** The time a visit takes depends on the kind of place; famous museums get longer.
- **Duplicates.** The same place mapped twice (same name within 150 m) is kept once.

The `opening_hours` parser covers the syntax places actually use:
- day and month ranges;
- specific dates (`Dec 24,31`, `Jan 01 off`);
- several time ranges;
- times after midnight;
- open ends (`17:30+`);
- additive groups (`Mo-Fr 10:00-18:00, Sa 10:00-14:00`);
- `sunrise`/`sunset`.

Public-holiday rules are skipped. A value outside this subset counts as unknown: the planner then
assumes 09:00–18:00 and says so.

### Planning

A day is an orienteering problem with time windows (TOPTW): choose and order the visits so the
day is worth the most. Every rule is checked when a day is timed:

- visits start and end inside opening hours;
- the walk between two places is within your limit (the walk from your hotel is not limited);
- lunch starts between 12:30 and 14:00 and lasts an hour;
- museums (or whatever you asked for) end by 13:00 in the morning, except on rainy days;
- on rainy days, indoor places only;
- you are back at your base before the day ends;
- at most 4, 6 or 10 places a day, for a relaxed, normal or packed pace.

The solver is an iterated local search, after Vansteenwegen et al. (2009):
- **insertion** by value² / added time;
- **2-opt** within days;
- **swaps** of a planned visit for a better unplanned one;
- a **shake** that removes a run of visits and lets insertion rebuild.

Must-sees carry a large bonus and the shake never removes them. A must-see that does not fit is
reported with the reason: closed on all the days, outdoors with rain on the days it is open, or
no room with the other rules.

**Replanning** keeps the stops that end before "now" and plans the rest of the day from the last
place reached. The first walk from there is between two places, so the limit applies to it, and
the day still ends at your base. Later days are planned again with the new constraints.

### Reading a request

The language model (Qwen2.5-7B-Instruct, Q4_K_M, on llama.cpp) answers in a JSON schema: days,
dates, hours, budget, walking limit, pace, interests, categories to avoid, must-sees, places to
skip, morning categories, lunch, base, rainy days. A replanning instruction becomes a smaller
"change" in the same way.

The model is good at reading and bad at arithmetic and at leaving things alone, so the service
checks its answer against the text:
- **Names.** A place it names must appear in the request: Romanian endings are allowed
  ("Pantheonul" names the Pantheon), but a description like "outdoor sights" is dropped.
- **Avoided categories.** A category to avoid must be spoken of in the request ("fără biserici").
- **Distances.** A limit given as a distance ("max 1 km", "500 de metri", "a mile") is turned into
  minutes in code.
- **Dates.** A date without a year is the next such date (the model tends to invent a past year).

## Results

Measured on a laptop with an RTX 2060 (6 GB) and the data of 1 October 2026. Every number below
is in [results/](results/).

### The cities

Twelve city centres are prepared, from the same dated snapshot (1 October 2026):

| City | Area | Walking graph (nodes / edges) | Places | Sights | Sights with opening hours (parsed) |
|---|---|---|---|---|---|
| Rome | 41.87–41.93 N, 12.45–12.53 E | 145,698 / 164,727 | 3,975 | 1,314 | 172 (140) |
| Bucharest | 44.41–44.47 N, 26.06–26.14 E | 57,153 / 64,775 | 1,441 | 403 | 77 (68) |
| Paris | 48.83–48.89 N, 2.29–2.37 E | 206,640 / 248,866 | 9,410 | 1,688 | 300 (252) |
| London | 51.49–51.53 N, 0.18 W–0.06 W | 150,862 / 174,073 | 6,250 | 1,941 | 173 (141) |
| Barcelona | 41.37–41.43 N, 2.13–2.21 E | 146,665 / 183,782 | 5,671 | 1,056 | 87 (40) |
| Amsterdam | 52.35–52.39 N, 4.86–4.94 E | 52,446 / 60,708 | 2,330 | 437 | 106 (85) |
| Prague | 50.06–50.10 N, 14.38–14.44 E | 61,778 / 70,537 | 2,925 | 1,270 | 142 (126) |
| Lisbon | 38.69–38.73 N, 9.22 W–9.12 W | 66,297 / 75,030 | 2,956 | 802 | 99 (69) |
| Vienna | 48.19–48.23 N, 16.34–16.40 E | 52,188 / 61,003 | 3,677 | 1,725 | 163 (124) |
| Florence | 43.76–43.78 N, 11.24–11.28 E | 20,181 / 23,550 | 1,338 | 445 | 54 (39) |
| Berlin | 52.50–52.54 N, 13.36–13.42 E | 57,332 / 68,565 | 2,914 | 1,633 | 177 (153) |
| Madrid | 40.40–40.43 N, 3.72 W–3.68 W | 27,719 / 32,837 | 3,039 | 733 | 57 (32) |

Each builds in 1 to 18 seconds. Travellers' English names for the main sights are matched to their
OpenStreetMap names ("Sagrada Familia", "St Stephen's Cathedral", "Duomo"). A few famous places are
not in the data under a name the search finds (Casa Batlló and Casa Milà in Barcelona) or are squares,
which are not places (Old Town Square in Prague).

Most sights have no opening hours in OpenStreetMap. For them the planner assumes 09:00–18:00
and the app says so on each stop.

### Routing (1,000 random pairs per city, against plain Dijkstra)

| | Rome | Bucharest |
|---|---|---|
| Wrong distances / wrong paths | **0 / 0** | **0 / 0** |
| One query, median | 213 µs (Dijkstra: 16.0 ms, 75× slower) | 91 µs (Dijkstra: 4.7 ms, 52×) |
| A 60×60 travel-time matrix | 17.9 ms (60 Dijkstras: 889 ms); 0 wrong cells | 6.8 ms (287 ms); 0 wrong cells |

### The solver

On 50 single days per city, the ILS solver is compared with the proven optimum, computed by
dynamic programming over subsets:
- each day has 14 real sights near a random point, with their real hours on a Wednesday in
  November;
- walking limits are 10, 15, 20 minutes or none.

On top of that, 10 instances of three days with 60 candidates and lunch breaks per city are too
big for the exact method, so the solver is compared with greedy insertion.

| | Rome | Bucharest |
|---|---|---|
| Single days: ILS optimal | **98%** (mean gap 0.06%, worst 3.1%) | **96%** (mean gap 0.08%, worst 3.8%) |
| Single days: greedy optimal | 62% (mean gap 2.3%) | 56% (mean gap 4.3%) |
| Single days: time (ILS / exact) | 7 ms / 8 ms | 6 ms / 4 ms |
| Three days: ILS over greedy | +5.5% value, 0.69 s | +41% value, 0.38 s |
| Plans breaking a rule | 0 | 0 |

Three bugs are fixed, the first two found by these benchmarks:
- **Rule-breaking plans.** The shake could remove a visit whose two neighbours were then too far
  apart for the walking limit, and the plan kept that gap. Now the cut goes on until the day is
  feasible.
- **Stuck on one cluster.** With a walking limit the places form clusters, and the search kept
  rebuilding the first one it found: the worst Bucharest day was 46% below the optimum. Now and
  then a day restarts from a random seed visit. The worst gap fell to 3.8%, and the optimum share
  rose from 86% to 96%.
- **A must-see dropped for fillers.** The search compared plans without the must-see bonus, so when
  a must-see needed a cheap stop on the way (Notre-Dame to the Louvre is more than a 20-minute
  walk), the plan with more small museums won. Found on the Paris data; an engine test now covers it.

On Bucharest's three-day instances greedy does badly: the sights are sparse, and greedy fills
the mornings with what is near.

### The planner's rules (50 plans, then the same plans replanned)

The 50 bench requests (35 in Rome, 15 in Bucharest) were planned from their reference
constraints, starting on Tuesday 3 November 2026. Then each was **replanned** at 11:00 on day 1,
with rain that day and the next place dropped.

Every rule is checked again from the returned plan, not from the solver's own bookkeeping:

| Rule | Plans | Replanned |
|---|---|---|
| visits inside the day's hours | 620/620 | 606/606 |
| every walk between two places within the limit | 119/119 | 110/110 |
| lunch starts between 12:30 and 14:00 | 99/99 | 99/99 |
| morning categories end by 13:00 (dry days) | 32/32 | 14/14 |
| rain days: indoor places only | 46/46 | 236/236 |
| no avoided category (a named must-see excepted), no skipped place | 620/620 | 540/540 |
| each place at most once in the trip | 620/620 | 606/606 |
| back at the base before the day ends | 106/106 | 106/106 |
| a must-see left out is reported with its reason | | 6/6 |
| what was done before 11:00 stays as it was | | 50/50 |

All 14 must-sees were planned. A plan has 5.8 places and 114 minutes of walking per day, and the
solver takes 190 ms per plan (median). The solver has a time limit, so the replanned counts move
by a few stops from run to run.

The must-see rule found a bug: a change that skipped "Colosseo" left the must-see "Colosseum" in
place, so the plan dropped it without a word. A change now matches places, not spellings.

### Reading requests (Qwen2.5, Q4_K_M)

The bench has 50 requests (25 Romanian, 25 English) with reference constraints
([bench/requests.jsonl](bench/requests.jsonl)). Each request is scored on every field: the
fields it states, and the fields it does not state, which must keep their defaults. Names count
as right when they lead to the same place.

The prompts and checks were tuned on this set. So a **held-out** set was written afterwards and
never used for tuning: 15 requests and 10 replanning instructions, with other phrasings and
places ([bench/requests-heldout.jsonl](bench/requests-heldout.jsonl),
[bench/replans-heldout.jsonl](bench/replans-heldout.jsonl)).

| | 7B, main set | 7B, held-out | 3B, main set | 3B, held-out |
|---|---|---|---|---|
| Requests read entirely right | **0.74** (ro 0.68, en 0.80) | **0.73** (ro 0.57, en 0.88) | 0.38 | 0.47 |
| Stated fields right | 0.977 | 0.979 | 0.881 | 0.938 |
| Unstated fields left at their default | 0.983 | 0.977 | 0.953 | 0.949 |
| Replanning instructions read exactly right | **20/20** | **9/10** | 12/20 | 6/10 |
| Time per request (median) | 3.4 s | 3.4 s | 2.0 s | 2.0 s |

The first version reached 0.06 on requests and 3/20 on instructions. The model filled every field
it was not told about with a guess: a 25-minute walking limit, museums in the morning, whole
lists of categories to avoid. It also could not convert distances, and it gave dates without a
year the year 2023.

Explicit defaults with three examples in the prompts, plus the checks against the text (above),
brought it to 0.74 and 20/20. The held-out set shows the gain carries over.

What is still wrong:
- **Interests.** The model adds interests for places the request only names ("I want to see the
  Palace of the Parliament" → palaces).
- **Calm requests.** It sometimes reads a calm request as a normal pace.
- **Partial rain.** "a doua jumătate de zi plouă" (rain in the afternoon) is not read as a rainy
  day.

The 3B model is about 40% faster but reads requests much worse, so 7B is the default.

### Limits

- **Opening hours** are only as good as OpenStreetMap's. Most sights have none, and holidays are
  not known.
- **Squares and districts** ("Piața Unirii", "the old town") are not among the places. As a
  starting point they fall back to the city centre, and the app says so.
- **Walking times** come from the street network and a fixed speed. There are no traffic lights,
  slopes or crowds.
- **The same building twice.** OpenStreetMap sometimes maps a building and the museum inside it
  as two places (the Palais du Louvre and the Musée du Louvre), and both can be planned.
- **Weather** comes from what you say. The optional Open-Meteo check only suggests which days
  look rainy.

## Tests

| What | Where |
|---|---|
| Opening hours (ranges, dates, additive groups, past midnight, months), the hierarchy against Dijkstra on a grid, every rule of a day, the solver against the exact optimum, multi-day plans with lunch and a walking limit keep every rule, a resumed day's first walk, must-sees, place classes | [engine/tests/engine_tests.cpp](engine/tests/engine_tests.cpp) (`ctest`) |
| Constraints and their checks (names in the text, distances, dates, categories), finding places by name (Romanian endings), candidates, extraction and replanning with a scripted model, the calendar file | [api/internal/plan/plan_test.go](api/internal/plan/plan_test.go) |
| A real neighbourhood of Rome, end to end: the engine plans two days (lunch, rain, a walking limit, museums in the morning, a must-see), then a stop is skipped on the way and the rest is replanned | [api/internal/plan/engine_test.go](api/internal/plan/engine_test.go) |
| The rule checker (a must-see beats an avoided category), grounding constraints written by an agent, changes that name a place differently | [api/internal/plan/plan_test.go](api/internal/plan/plan_test.go) |
| The cache, the weather client | `go test ./...` in `api/` |
| The web app type-checks, builds and lints | `npm run build`, `npm run lint` in `web/` |

CI ([.github/workflows/ci.yml](.github/workflows/ci.yml)):
- builds and tests the engine on Linux and Windows;
- builds the committed neighbourhood of Rome ([data/fixture](data/fixture)) and checks its routing
  against Dijkstra;
- runs the Go tests against that engine;
- builds the web app.

The release ([.github/workflows/release.yml](.github/workflows/release.yml)) builds for Linux, Windows
and macOS and prepares the twelve cities from the dated snapshot, each file checked against
[data/osm.sha256](data/osm.sha256). It then plans and replans the sample from the unpacked archive,
outside the repository.

The evaluations need both cities' data and a GGUF model, so they run locally.

## From an AI agent, without the language model

An AI agent (Claude Code, Codex, Cursor and others) reads a request better than a 7B model. What
it cannot do is walk the streets: it does not know how long the walk from the Pantheon to the
Colosseum takes, whether a museum is open on a given Tuesday, or how to fit eight places, lunch
and a walking limit into one day. `atlas` does that part; the agent writes the constraints.

```bash
bin/atlas cities                                    # the prepared cities
bin/atlas schema                                    # the constraints and change formats, with defaults
bin/atlas find --city rome Colosseum "Trevi Fountain"   # is a place on the map, under what name
bin/atlas plan --city rome --constraints c.json --request "the traveller's words" --ics trip.ics
bin/atlas replan --plan ID --change ch.json --instruction "it's raining, skip the Forum" --day 1 --now 11:00
bin/atlas add-city paris --name Paris --bbox 48.84,2.31,48.88,2.37 --timezone Europe/Paris
```

Every answer is JSON:
- **`plan`** is the itinerary: per day, the stops with their times, the walk to each in minutes
  and metres, and whether the opening hours are known. Lunch comes with a nearby restaurant.
- **`checks`** checks every rule of the table above on the plan as returned, with
  `all_rules_kept` and, for a broken rule, the stop that breaks it.
- **`grounding`** says what was taken back, when the request is given: a name the request does not
  contain, a category it does not speak of, or a walking limit it gives as a distance, which is
  turned into minutes in code. These are the same checks the local model's answers go through.

`add-city` downloads a city centre from OpenStreetMap, at most 0.08° each way, which takes about two
minutes per 0.02° tile on the public servers. It then builds its walking graph, and needs bash, curl
and Python 3.

The [releases](https://github.com/YUStulinu/Atlas/releases) hold the engine and `atlas` for
Linux, Windows and macOS, with all twelve cities prepared: nothing to build or install. The skill
on [Agensi](https://agensi.io/skills/trip-planner-travel-itinerary-city-walking-tour-by-day) does not need them:
it brings its own planner in one Python file. It also keeps booked tickets at their exact time, makes a
printable day sheet with a street map, writes GPX and KML files, knows the national holidays of 28
European countries, and checks an itinerary you already have.
[samples/](samples/) has a worked example.

## Using it

Requirements:
- a C++20 compiler and CMake;
- Go 1.27;
- Node 24;
- Python 3 (for the data script);
- a GGUF model. Qwen2.5-7B-Instruct Q4_K_M was best here; the 3B one runs on smaller GPUs but
  reads requests much worse (see the results).

```bash
bash scripts/fetch-deps.sh                 # nlohmann/json, llama.cpp server (CUDA on Windows; --cpu without an NVIDIA GPU)
bash scripts/fetch-osm.sh all              # every city of data/cities.json as on 2026-10-01 (about an hour)
cmake -S engine -B engine/build && cmake --build engine/build --config Release
engine/build/Release/atlas-engine build rome
engine/build/Release/atlas-engine build bucharest
cd web && npm ci && npm run build && cd ..
cd api && go build -o ../bin/ ./cmd/... && cd ..
```

On Linux the engine is `engine/build/atlas-engine`. Start the model, then the service, each in its
own terminal:

```bash
third_party/llama/llama-server -m /path/to/Qwen2.5-7B-Instruct-Q4_K_M.gguf --host 127.0.0.1 --port 8721 -ngl 99 -c 8192
```

```bash
cd api && ../bin/atlas-api
```

Open http://127.0.0.1:8720. Settings are environment variables:

| Variable | Default | |
|---|---|---|
| `ATLAS_LLM` | `http://127.0.0.1:8721` | the llama.cpp server |
| `ATLAS_MODEL` | `Qwen2.5-7B-Instruct-Q4_K_M` | the model's name (cache key) |
| `ATLAS_WEATHER` | off | `1` lets the app ask Open-Meteo for the forecast: the only call to the internet besides the map tiles |
| `ATLAS_ADDR` | `127.0.0.1:8720` | where the service listens |
| `ATLAS_DATA`, `ATLAS_ENGINE`, `ATLAS_WEB` | `../data`, the built engine, `../web/dist` | |

**The evaluations** (with the model server running):

```bash
engine/build/Release/atlas-engine bench-routing rome --pairs 1000
engine/build/Release/atlas-engine bench-solver rome
cd api
../bin/atlas-eval -model Qwen2.5-7B-Instruct-Q4_K_M extract              # bench/requests.jsonl
../bin/atlas-eval -model Qwen2.5-7B-Instruct-Q4_K_M replan               # bench/replans.jsonl
../bin/atlas-eval -set heldout -model Qwen2.5-7B-Instruct-Q4_K_M extract # bench/*-heldout.jsonl
../bin/atlas-eval plans                                                  # no model: the planner's rules
```

Results go to [results/](results/). The screenshots come from
`node scripts/screenshots.mjs` with the app running.

## Licenses

The code is MIT ([LICENSE](LICENSE)). Its dependencies and data come under their own licenses:

| Component | License |
|---|---|
| OpenStreetMap data (the fixture, and what the scripts download) | © OpenStreetMap contributors, ODbL 1.0 |
| Map tiles | OpenFreeMap, © OpenMapTiles, data © OpenStreetMap |
| llama.cpp | MIT |
| nlohmann/json | MIT |
| MapLibre GL JS | BSD-3-Clause |
| React | MIT |
| The Qwen2.5 models | Qwen license; 3B: research license, not for commercial use |

---

[Commit history](https://github.com/YUStulinu/Atlas/commits/main/) · [Contributors](https://github.com/YUStulinu/Atlas/graphs/contributors)
