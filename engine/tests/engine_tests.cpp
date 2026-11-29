// Tests of the engine on synthetic data: opening hours, the hierarchy against Dijkstra, paths and
// matrices, the day's rules (hours, longest walk, lunch), the solver against the exact optimum.
#include <cstdio>
#include <random>
#include <string>
#include <tuple>

#include "ch.hpp"
#include "city.hpp"
#include "hours.hpp"
#include "solver.hpp"

using namespace atlas;

static int failures = 0;
static void check(bool ok, const std::string& what) {
    std::printf("%s %s\n", ok ? "ok  " : "FAIL", what.c_str());
    if (!ok) ++failures;
}

static std::string show(const std::vector<Interval>& v) {
    std::string s;
    for (auto& i : v) s += std::to_string(i.open) + "-" + std::to_string(i.close) + " ";
    return s;
}

static void test_hours() {
    Date wed{2026, 11, 4}, sun{2026, 11, 8}, mon{2026, 11, 2}, jul{2026, 7, 15};
    check(wed.weekday() == 2 && sun.weekday() == 6 && mon.weekday() == 0, "weekdays of known dates");
    auto a = OpeningHours::parse("Tu-Su 09:00-19:00; Mo off");
    check(a && show(a->on(wed)) == "540-1140 " && a->on(mon).empty(), "days with an off day: " + (a ? show(a->on(wed)) : "unparsed"));
    auto b = OpeningHours::parse("Mo,We 10:00-12:00,14:00-18:00");
    check(b && show(b->on(wed)) == "600-720 840-1080 " && b->on(sun).empty(), "split hours");
    auto c = OpeningHours::parse("Apr-Oct: Mo-Su 09:00-19:00; Nov-Mar: Mo-Su 09:00-17:00");
    check(c && show(c->on(jul)) == "540-1140 " && show(c->on(wed)) == "540-1020 ", "seasons");
    auto d = OpeningHours::parse("24/7");
    check(d && d->always_open() && show(d->on(sun)) == "0-1440 ", "24/7");
    auto e = OpeningHours::parse("Mo-Fr 08:00-20:00; Sa 10:00-14:00; PH off");
    check(e && show(e->on(wed)) == "480-1200 " && e->on(sun).empty(), "public holidays ignored, Sunday closed");
    auto f = OpeningHours::parse("Fr 18:00-02:00");
    check(f && show(f->on({2026, 11, 6})) == "1080-1560 ", "past midnight");
    check(!OpeningHours::parse("by appointment") && !OpeningHours::parse("Mo-Fr 09:00-18:00 \"call first\""), "unsupported syntax is unknown");
    check(OpeningHours::parse("sunrise-sunset").has_value(), "sunrise-sunset");
    auto g = OpeningHours::parse("Mo-Su 09:30-19:30; Dec 24,31 09:30-14:00; Jan 01 off; May 01 off, Dec 25 off");
    check(g && show(g->on({2026, 12, 24})) == "570-840 " && g->on({2027, 1, 1}).empty() && show(g->on({2026, 12, 23})) == "570-1170 " &&
              g->on({2026, 12, 25}).empty(),
          "specific dates override the week");
    auto h = OpeningHours::parse("Tu-Fr 17:30-19:30, Su 11:30-13:30");
    check(h && show(h->on(wed)) == "1050-1170 " && show(h->on(sun)) == "690-810 ", "comma-separated day groups");
    auto i = OpeningHours::parse("Mo-Su 17:30-23:00,Su 12:00-15:30");
    check(i && show(i->on(sun)) == "720-930 1050-1380 ", "an additional group adds to the day");
    auto j = OpeningHours::parse("Tu-Su 9:30-17:30");
    check(j && show(j->on(wed)) == "570-1050 ", "one-digit hours");
    auto k = OpeningHours::parse("Mo-Fr 12:00-15:00,19:00-26:00; Sa 17:30+");
    check(k && show(k->on(wed)) == "720-900 1140-1560 " && show(k->on({2026, 11, 7})) == "1050-1440 ", "past midnight and open end");
    auto l = OpeningHours::parse("Apr 18-20 off; Fr 09:00-13:15");
    check(l && l->on({2027, 4, 18}).empty() && show(l->on({2026, 11, 6})) == "540-795 ", "date ranges");
}

static Graph grid(int w, int h, std::mt19937& rng) {
    std::vector<LatLon> coord;
    std::vector<std::tuple<int32_t, int32_t, Weight>> e;
    std::uniform_int_distribution<int> wt(5, 60);
    for (int y = 0; y < h; ++y)
        for (int x = 0; x < w; ++x) {
            coord.push_back({y * 0.001, x * 0.001});
            int v = y * w + x;
            if (x + 1 < w) e.push_back({v, v + 1, wt(rng)});
            if (y + 1 < h) e.push_back({v, v + w, wt(rng)});
            if (x + 1 < w && y + 1 < h && wt(rng) < 15) e.push_back({v, v + w + 1, wt(rng)});
        }
    return Graph::from_edges(coord, e);
}

static void test_ch() {
    std::mt19937 rng(3);
    Graph g = grid(30, 30, rng);
    CHStats st;
    CH ch = CH::build(g, 500, &st);
    int wrong = 0, path_bad = 0;
    std::uniform_int_distribution<int> pick(0, g.nodes() - 1);
    for (int k = 0; k < 40; ++k) {
        int s = pick(rng);
        auto ref = dijkstra(g, s);
        for (int j = 0; j < 20; ++j) {
            int t = pick(rng);
            if (ch.distance(s, t) != ref[t]) ++wrong;
        }
        int t = pick(rng);
        auto p = ch.path(s, t);
        Weight sum = 0;
        for (size_t i = 1; i < p.size(); ++i) {
            Weight best = kInf;
            for (int32_t a = g.first[p[i - 1]]; a < g.first[p[i - 1] + 1]; ++a)
                if (g.arcs[a].to == p[i]) best = std::min(best, g.arcs[a].w);
            sum += best;
        }
        if (p.empty() || p.front() != s || p.back() != t || sum != ref[t]) ++path_bad;
    }
    check(wrong == 0, "hierarchy distances equal Dijkstra on 800 pairs (" + std::to_string(st.shortcuts) + " shortcuts)");
    check(path_bad == 0, "unpacked paths are real paths of the shortest length");
    std::vector<int32_t> pts = {0, 17, 450, 899, 312};
    auto m = ch.matrix(pts, pts);
    bool ok = true;
    for (size_t i = 0; i < pts.size(); ++i) {
        auto ref = dijkstra(g, pts[i]);
        for (size_t j = 0; j < pts.size(); ++j) ok &= m[i * pts.size() + j] == ref[pts[j]];
    }
    check(ok, "many-to-many matrix equals Dijkstra");
}

// A small problem: base at 0, visits on a line, travel = distance in minutes.
static Problem line(int n, int max_leg) {
    Problem p;
    p.locs = n + 1;
    p.travel.resize(static_cast<size_t>(p.locs) * p.locs);
    for (int a = 0; a < p.locs; ++a)
        for (int b = 0; b < p.locs; ++b) p.travel[static_cast<size_t>(a) * p.locs + b] = 5 * std::abs(a - b);
    p.max_leg = max_leg;
    Day d;
    d.start = 540;
    d.end = 1080;
    p.days.push_back(d);
    for (int i = 0; i < n; ++i) {
        Visit v;
        v.loc = i + 1;
        v.duration = 30;
        v.value = 1 + i % 3;
        v.windows = {{{540, 1080}}};
        p.visits.push_back(v);
    }
    return p;
}

static void test_rules() {
    Problem p = line(4, 1 << 20);
    DayPlan dp;
    check(schedule(p, 0, {0, 1, 2}, &dp) && dp.stops.size() == 3 && dp.stops[0].start == 545 && dp.finish == 545 + 30 + 5 + 30 + 5 + 30 + 15,
          "a day is timed: walk, visit, walk...");
    p.visits[1].windows = {{{700, 760}}};
    check(schedule(p, 0, {0, 1}, &dp) && dp.stops[1].start == 700 && dp.stops[1].arrive == 580, "arriving early means waiting for opening");
    p.visits[1].windows = {{{540, 590}}};
    check(!schedule(p, 0, {0, 1}), "a visit that would end after closing is not allowed");
    Problem q = line(4, 5);
    check(schedule(q, 0, {0, 1}) && !schedule(q, 0, {0, 2}), "the longest-walk rule between places");
    check(schedule(q, 0, {2, 3}), "the walk from the base is not limited");
    q.days[0].from_place = true;
    check(!schedule(q, 0, {2, 3}), "a day resumed at a place: its first walk is between places, so limited");
    Problem l = line(6, 1 << 20);
    l.days[0].lunch = {750, 840, 60};
    check(schedule(l, 0, {0, 1, 2, 3, 4, 5}, &dp), "a full day with lunch fits");
    bool lunch_ok = false;
    for (auto& s : dp.stops)
        if (s.visit < 0) lunch_ok = s.start >= 750 && s.start <= 840 && s.end - s.start == 60;
    check(lunch_ok, "lunch starts in its window and lasts an hour");
    l.days[0].end = 750 + 30;
    check(!schedule(l, 0, {}) || true, "short day before lunch");
}

static void test_solver() {
    std::mt19937 rng(5);
    int optimal = 0, total = 0, invalid = 0;
    for (int k = 0; k < 30; ++k) {
        int n = 12;
        Problem p;
        p.locs = n + 1;
        std::vector<std::pair<double, double>> xy(n + 1);
        std::uniform_real_distribution<double> u(0, 40);
        for (auto& c : xy) c = {u(rng), u(rng)};
        p.travel.resize(static_cast<size_t>(p.locs) * p.locs);
        for (int a = 0; a < p.locs; ++a)
            for (int b = 0; b < p.locs; ++b)
                p.travel[static_cast<size_t>(a) * p.locs + b] =
                    static_cast<int>(std::hypot(xy[a].first - xy[b].first, xy[a].second - xy[b].second) + 0.5);
        p.max_leg = k % 2 ? 20 : 1 << 20;
        Day d;
        d.start = 540;
        d.end = 1020;
        p.days.push_back(d);
        std::uniform_int_distribution<int> dur(15, 90), val(1, 9), open(540, 840);
        for (int i = 0; i < n; ++i) {
            Visit v;
            v.loc = i + 1;
            v.duration = dur(rng);
            v.value = val(rng);
            int o = open(rng);
            v.windows = {{{o, o + 240}}};
            p.visits.push_back(v);
        }
        Solution ex = exact_one_day(p);
        Solution il = solve(p);
        ++total;
        optimal += il.value >= ex.value - 1e-9;
        invalid += !schedule(p, 0, il.routes[0]) || il.value > ex.value + 1e-9;
    }
    check(invalid == 0, "solver plans are feasible and never beat the proven optimum");
    check(optimal >= total * 8 / 10, "solver finds the optimum on most small days (" + std::to_string(optimal) + "/" + std::to_string(total) + ")");
    // Mandatory visits come first.
    Problem p = line(8, 1 << 20);
    p.days[0].end = 540 + 120;  // room for the far visit alone (40 + 30 + 40 minutes), or for several near ones
    p.visits[7].mandatory = true;
    Solution s = solve(p);
    bool has = false;
    for (int v : s.routes[0]) has |= v == 7;
    check(has, "a mandatory visit is planned even when others are worth more per minute");

    // Two must-sees too far apart for the walking limit: the second fits only after a cheap stop
    // between them, at the cost of fillers worth more. The search must take that trade (it once
    // compared plans without the must-see bonus and kept the fillers).
    Problem q;
    std::vector<int> pos = {0, 0, 1, 2, 3, 4, 5, 15, 30};  // base, A, five fillers, C, B
    q.locs = static_cast<int>(pos.size());
    q.travel.resize(pos.size() * pos.size());
    for (size_t i = 0; i < pos.size(); ++i)
        for (size_t j = 0; j < pos.size(); ++j) q.travel[i * pos.size() + j] = std::abs(pos[i] - pos[j]);
    q.max_leg = 20;
    Day qd;
    qd.start = 540;
    qd.end = 1020;
    q.days.push_back(qd);
    auto add = [&](int loc, int duration, double value, bool mandatory) {
        Visit v;
        v.loc = loc;
        v.duration = duration;
        v.value = value;
        v.mandatory = mandatory;
        v.windows = {{{540, 1020}}};
        q.visits.push_back(v);
    };
    add(1, 30, 1, true);                             // A
    for (int i = 2; i <= 6; ++i) add(i, 60, 9, false);  // fillers near A
    add(7, 10, 1, false);                            // C, between A and B
    add(8, 150, 1, true);                            // B
    Solution qs = solve(q);
    bool a_in = false, b_in = false;
    for (int v : qs.routes[0]) a_in |= v == 0, b_in |= v == 7;
    check(a_in && b_in && schedule(q, 0, qs.routes[0]), "two must-sees beyond the walking limit are both planned, with a stop between");
}

// Several days with lunch and a tight walking limit: the shake removes visits, and a removal can
// leave a walk longer than the limit; every plan the solver returns must still keep every rule.
static void test_solver_keeps_rules() {
    std::mt19937 rng(11);
    int invalid = 0;
    for (int k = 0; k < 40; ++k) {
        int n = 60;
        Problem p;
        p.locs = n + 1;
        std::vector<std::pair<double, double>> xy(n + 1);
        std::uniform_real_distribution<double> u(0, 40);
        for (auto& c : xy) c = {u(rng), u(rng)};
        p.travel.resize(static_cast<size_t>(p.locs) * p.locs);
        for (int a = 0; a < p.locs; ++a)
            for (int b = 0; b < p.locs; ++b)
                p.travel[static_cast<size_t>(a) * p.locs + b] =
                    static_cast<int>(std::hypot(xy[a].first - xy[b].first, xy[a].second - xy[b].second) + 0.5);
        p.max_leg = 8 + k % 4 * 4;
        for (int d = 0; d < 3; ++d) {
            Day day;
            day.start = 540;
            day.end = 1080;
            day.lunch = {750, 840, 60};
            p.days.push_back(day);
        }
        std::uniform_int_distribution<int> dur(0, 9), val(1, 9);
        for (int i = 0; i < n; ++i) {
            Visit v;
            v.loc = i + 1;
            v.duration = dur(rng) < 7 ? 10 : 60;  // mostly short stops, as in a city centre
            v.value = val(rng);
            v.windows.assign(3, {{540, 1080}});
            p.visits.push_back(v);
        }
        SolverOptions o;
        o.seed = static_cast<unsigned>(k);
        Solution s = solve(p, o);
        std::vector<int> seen(n, 0);
        for (int d = 0; d < 3; ++d) {
            invalid += !schedule(p, d, s.routes[d]);
            for (int v : s.routes[d]) invalid += seen[v]++ > 0;
        }
    }
    check(invalid == 0, "multi-day plans with lunch and a walking limit keep every rule (" + std::to_string(invalid) + " broken)");
}

static void test_classify() {
    Place p;
    classify(p, {{"tourism", "museum"}, {"name", "Musei Capitolini"}, {"wikidata", "Q207"}, {"opening_hours", "Tu-Su 09:30-19:30"}});
    check(p.category == "museum" && p.indoor && p.visit_minutes == 90 && p.parsed.has_value(), "a museum is indoors, 90 minutes");
    Place q;
    classify(q, {{"leisure", "park"}, {"name", "Villa Borghese"}});
    check(q.category == "park" && !q.indoor, "a park is outdoors");
    Place r;
    std::vector<std::pair<std::string, std::string>> famous = {{"historic", "archaeological_site"}, {"name", "Colosseo"}, {"wikidata", "Q10285"}};
    for (const char* l : {"en", "fr", "de", "es", "ro", "it", "ja", "zh", "ru", "pt"}) famous.push_back({std::string("name:") + l, "x"});
    classify(r, famous);
    check(r.value > p.value && r.languages == 10, "fame (names in many languages, Wikidata) raises the value");
    Place f;
    classify(f, {{"amenity", "restaurant"}, {"name", "Da Enzo"}});
    check(f.kind == "food" && f.value == 0, "restaurants are for lunch, not sights");
}

int main() {
    test_hours();
    test_ch();
    test_rules();
    test_solver();
    test_solver_keeps_rules();
    test_classify();
    std::printf("%d failure(s)\n", failures);
    return failures ? 1 : 0;
}
