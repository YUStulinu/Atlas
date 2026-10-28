#include "bench.hpp"

#include <algorithm>
#include <chrono>
#include <numeric>
#include <random>

#include "solver.hpp"

namespace atlas {

using nlohmann::json;
using Clock = std::chrono::steady_clock;

namespace {

double ms_since(Clock::time_point t) { return std::chrono::duration<double, std::milli>(Clock::now() - t).count(); }

double median(std::vector<double> v) {
    if (v.empty()) return 0;
    std::sort(v.begin(), v.end());
    return v[v.size() / 2];
}

std::vector<int32_t> component_nodes(const City& c) {
    auto mask = largest_component(c.graph);
    std::vector<int32_t> out;
    for (int32_t v = 0; v < c.graph.nodes(); ++v)
        if (mask[v]) out.push_back(v);
    return out;
}

}  // namespace

json bench_routing(const City& c, int pairs, unsigned seed) {
    auto nodes = component_nodes(c);
    std::mt19937 rng(seed);
    std::uniform_int_distribution<size_t> pick(0, nodes.size() - 1);
    int wrong = 0, path_wrong = 0;
    std::vector<double> ch_us, dij_ms;
    // Dijkstra is slow: compare against one full search per source, several targets each.
    int sources = std::max(1, pairs / 20);
    for (int s = 0; s < sources; ++s) {
        int32_t src = nodes[pick(rng)];
        auto t0 = Clock::now();
        auto ref = dijkstra(c.graph, src);
        dij_ms.push_back(ms_since(t0));
        for (int k = 0; k < 20; ++k) {
            int32_t dst = nodes[pick(rng)];
            auto t1 = Clock::now();
            Weight d = c.ch.distance(src, dst);
            ch_us.push_back(ms_since(t1) * 1000);
            if (d != ref[dst]) ++wrong;
            // The unpacked path must be a real path of exactly that length.
            if (k == 0) {
                auto p = c.ch.path(src, dst);
                Weight sum = 0;
                bool ok = !p.empty() && p.front() == src && p.back() == dst;
                for (size_t i = 1; ok && i < p.size(); ++i) {
                    Weight best = kInf;
                    for (int32_t a = c.graph.first[p[i - 1]]; a < c.graph.first[p[i - 1] + 1]; ++a)
                        if (c.graph.arcs[a].to == p[i]) best = std::min(best, c.graph.arcs[a].w);
                    ok = best < kInf;
                    sum += best;
                }
                if (!ok || sum != d) ++path_wrong;
            }
        }
    }
    // A 60 x 60 matrix (a planning request): buckets against 60 Dijkstra runs.
    std::vector<int32_t> pts;
    for (int i = 0; i < 60; ++i) pts.push_back(nodes[pick(rng)]);
    auto t2 = Clock::now();
    auto m = c.ch.matrix(pts, pts);
    double matrix_ms = ms_since(t2);
    int matrix_wrong = 0;
    auto t3 = Clock::now();
    for (size_t i = 0; i < pts.size(); ++i) {
        auto ref = dijkstra(c.graph, pts[i]);
        for (size_t j = 0; j < pts.size(); ++j) matrix_wrong += m[i * pts.size() + j] != ref[pts[j]];
    }
    double matrix_dij_ms = ms_since(t3);
    return {{"city", c.id},
            {"nodes", c.graph.nodes()},
            {"edges", c.graph.edges()},
            {"up_arcs", c.ch.up_arcs()},
            {"queries", ch_us.size()},
            {"wrong_distances", wrong},
            {"wrong_paths", path_wrong},
            {"ch_query_us_median", median(ch_us)},
            {"dijkstra_ms_median", median(dij_ms)},
            {"matrix_60x60_ms", matrix_ms},
            {"matrix_60x60_dijkstra_ms", matrix_dij_ms},
            {"matrix_wrong", matrix_wrong}};
}

namespace {

// A planning instance from the city's real places: `n` sights near a random centre, their real
// opening hours on a Wednesday in November, one base point.
Problem instance(const City& c, std::mt19937& rng, int n, int days, int max_leg, bool lunch) {
    std::vector<int> sights;
    for (auto& p : c.places)
        if (p.kind == "sight") sights.push_back(p.id);
    std::uniform_int_distribution<size_t> pick(0, sights.size() - 1);
    const Place& centre = c.places[sights[pick(rng)]];
    std::vector<std::pair<double, int>> near;
    for (int id : sights) near.push_back({haversine(centre.at, c.places[id].at), id});
    std::sort(near.begin(), near.end());
    // Take n at random among the 3n nearest (a neighbourhood, not just the n closest).
    size_t pool = std::min(near.size(), static_cast<size_t>(3 * n));
    std::vector<int> chosen;
    for (size_t i = 0; i < pool; ++i) chosen.push_back(near[i].second);
    std::shuffle(chosen.begin(), chosen.end(), rng);
    chosen.resize(std::min(chosen.size(), static_cast<size_t>(n)));
    Problem p;
    std::vector<int32_t> nodes = {centre.node};
    for (int d = 0; d < days; ++d) {
        Day day;
        day.start = 9 * 60;
        day.end = 18 * 60;
        day.start_loc = day.end_loc = 0;
        if (lunch) day.lunch = {12 * 60 + 30, 14 * 60, 60};
        p.days.push_back(day);
    }
    Date date{2026, 11, 4};  // a Wednesday
    for (int id : chosen) {
        const Place& pl = c.places[id];
        Visit v;
        v.loc = static_cast<int>(nodes.size());
        nodes.push_back(pl.node);
        v.duration = pl.visit_minutes;
        v.value = pl.value;
        for (int d = 0; d < days; ++d) {
            Date dd = date;
            dd.day += d;
            std::vector<Interval> w = pl.parsed ? pl.parsed->on(dd) : std::vector<Interval>{{540, 1080}};
            for (auto& x : w) {
                x.open = std::max(x.open, 540);
                x.close = std::min(x.close, 1080);
            }
            w.erase(std::remove_if(w.begin(), w.end(), [](const Interval& x) { return x.close <= x.open; }), w.end());
            v.windows.push_back(w);
        }
        p.visits.push_back(v);
    }
    p.locs = static_cast<int>(nodes.size());
    auto m = c.ch.matrix(nodes, nodes);
    p.travel.resize(m.size());
    for (size_t i = 0; i < m.size(); ++i) p.travel[i] = static_cast<int>((m[i] + 599) / 600);
    p.max_leg = max_leg;
    return p;
}

bool valid(const Problem& p, const Solution& s) {
    std::vector<int> seen(p.visits.size(), 0);
    for (size_t d = 0; d < s.routes.size(); ++d) {
        if (!schedule(p, static_cast<int>(d), s.routes[d])) return false;
        for (int v : s.routes[d])
            if (seen[v]++) return false;
    }
    return true;
}

}  // namespace

json bench_solver(const City& c, int instances, unsigned seed) {
    std::mt19937 rng(seed);
    const int legs[] = {10, 15, 20, 1 << 20};
    // Single days with 14 candidates: the exact optimum is computable.
    std::vector<double> gap_ils, gap_greedy, ms_exact, ms_ils;
    int ils_optimal = 0, greedy_optimal = 0, invalid = 0, rows = 0;
    for (int k = 0; k < instances; ++k) {
        Problem p = instance(c, rng, 14, 1, legs[k % 4], false);
        auto t0 = Clock::now();
        Solution ex = exact_one_day(p);
        ms_exact.push_back(ms_since(t0));
        if (ex.value <= 0) continue;
        SolverOptions o;
        o.seed = seed + k;
        Solution il = solve(p, o);
        Solution gr = greedy(p);
        ms_ils.push_back(il.ms);
        invalid += !valid(p, il) + !valid(p, gr);
        gap_ils.push_back(100 * (ex.value - il.value) / ex.value);
        gap_greedy.push_back(100 * (ex.value - gr.value) / ex.value);
        ils_optimal += il.value >= ex.value - 1e-9;
        greedy_optimal += gr.value >= ex.value - 1e-9;
        ++rows;
    }
    auto mean = [](const std::vector<double>& v) { return v.empty() ? 0 : std::accumulate(v.begin(), v.end(), 0.0) / v.size(); };
    // Three days, 60 candidates, lunch breaks: no exact optimum, ILS against greedy.
    std::vector<double> gain, ms3;
    int invalid3 = 0;
    for (int k = 0; k < std::max(5, instances / 5); ++k) {
        Problem p = instance(c, rng, 60, 3, legs[k % 4], true);
        SolverOptions o;
        o.seed = seed + 1000 + k;
        Solution il = solve(p, o);
        Solution gr = greedy(p);
        invalid3 += !valid(p, il) + !valid(p, gr);
        ms3.push_back(il.ms);
        if (gr.value > 0) gain.push_back(100 * (il.value - gr.value) / gr.value);
    }
    return {{"city", c.id},
            {"single_day", {{"instances", rows},
                            {"candidates", 14},
                            {"ils_optimal_share", rows ? double(ils_optimal) / rows : 0},
                            {"ils_gap_mean_pct", mean(gap_ils)},
                            {"ils_gap_max_pct", gap_ils.empty() ? 0 : *std::max_element(gap_ils.begin(), gap_ils.end())},
                            {"greedy_optimal_share", rows ? double(greedy_optimal) / rows : 0},
                            {"greedy_gap_mean_pct", mean(gap_greedy)},
                            {"exact_ms_median", median(ms_exact)},
                            {"ils_ms_median", median(ms_ils)}}},
            {"three_days", {{"instances", gain.size()}, {"candidates", 60}, {"ils_gain_over_greedy_mean_pct", mean(gain)},
                            {"ils_ms_median", median(ms3)}}},
            {"invalid_plans", invalid + invalid3}};
}

}  // namespace atlas
