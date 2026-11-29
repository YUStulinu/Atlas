#include "solver.hpp"

#include <algorithm>
#include <chrono>
#include <limits>
#include <random>
#include <stdexcept>

namespace atlas {

namespace {

// The earliest start >= t such that [start, start+dur] fits in one of the windows; -1 if none.
int earliest_start(const std::vector<Interval>& windows, int t, int dur) {
    for (const auto& w : windows) {
        int s = std::max(t, w.open);
        if (s + dur <= w.close) return s;
    }
    return -1;
}

constexpr double kMandatoryBonus = 1000;

double worth(const Visit& v) { return v.value + (v.mandatory ? kMandatoryBonus : 0); }

}  // namespace

bool schedule(const Problem& p, int day, const std::vector<int>& route, DayPlan* out) {
    const Day& d = p.days[day];
    if (static_cast<int>(route.size()) > d.max_visits) return false;
    int now = d.start, loc = d.start_loc, walking = 0;
    bool lunched = d.lunch.earliest < 0;
    if (out) {
        out->stops.clear();
        out->value = 0;
    }
    auto take_lunch = [&](int at) {
        int s = std::max(at, d.lunch.earliest);
        if (s > d.lunch.latest) return false;
        if (out) out->stops.push_back({-1, at, s, s + d.lunch.minutes, 0});
        now = s + d.lunch.minutes;
        lunched = true;
        return true;
    };
    for (size_t k = 0; k < route.size(); ++k) {
        const Visit& v = p.visits[route[k]];
        if (v.day >= 0 && v.day != day) return false;
        const auto& win = v.windows[day];
        if (win.empty()) return false;
        int leg = p.t(loc, v.loc);
        // The longest-walk rule is between places; the walk from the day's base is not limited.
        if ((k > 0 || d.from_place) && leg > p.max_leg) return false;
        if (!lunched) {
            // Lunch now if it is time, or if the next visit would end after the lunch window closes.
            int arrive = now + leg;
            int s = earliest_start(win, arrive, v.duration);
            if (now >= d.lunch.earliest || s < 0 || s + v.duration > d.lunch.latest) {
                if (!take_lunch(now)) return false;
            }
        }
        int arrive = now + leg;
        int s = earliest_start(win, arrive, v.duration);
        if (s < 0) return false;
        walking += leg;
        if (out) {
            out->stops.push_back({route[k], arrive, s, s + v.duration, leg});
            out->value += v.value;
        }
        now = s + v.duration;
        loc = v.loc;
    }
    if (!lunched && now <= d.lunch.latest) {
        if (!take_lunch(now)) return false;
    }
    if (!lunched && d.end > d.lunch.latest) return false;
    int back = p.t(loc, d.end_loc);
    if (now + back > d.end) return false;
    walking += back;
    if (out) {
        out->finish = now + back;
        out->walking = walking;
    }
    return true;
}

namespace {

struct State {
    std::vector<std::vector<int>> routes;
    std::vector<int> finish;  // per day, the time back at the base
    std::vector<int> walking;
    std::vector<bool> used;
    double value = 0;  // what the search maximises: visit values, plus the bonus of each must-see

    int total_walking() const {
        int w = 0;
        for (int x : walking) w += x;
        return w;
    }
};

bool better(const State& a, const State& b) {
    if (a.value != b.value) return a.value > b.value;
    return a.total_walking() < b.total_walking();
}

void retime(const Problem& p, State& s, int day) {
    DayPlan dp;
    schedule(p, day, s.routes[day], &dp);
    s.finish[day] = dp.finish;
    s.walking[day] = dp.walking;
}

// Greedy insertion: repeatedly add the visit with the best value² / added time, anywhere it fits.
void insert_all(const Problem& p, State& s) {
    DayPlan dp;
    for (;;) {
        double best = -1;
        int bv = -1, bd = -1, bpos = -1;
        int bfinish = 0, bwalk = 0;
        for (size_t v = 0; v < p.visits.size(); ++v) {
            if (s.used[v]) continue;
            double w = worth(p.visits[v]);
            if (w <= 0) continue;
            for (size_t d = 0; d < p.days.size(); ++d) {
                if (p.visits[v].day >= 0 && p.visits[v].day != static_cast<int>(d)) continue;
                if (p.visits[v].windows[d].empty()) continue;
                auto& r = s.routes[d];
                for (size_t pos = 0; pos <= r.size(); ++pos) {
                    r.insert(r.begin() + static_cast<long>(pos), static_cast<int>(v));
                    bool ok = schedule(p, static_cast<int>(d), r, &dp);
                    r.erase(r.begin() + static_cast<long>(pos));
                    if (!ok) continue;
                    // Added time: a later return to base (visit time plus extra walking).
                    double added = std::max(1, dp.finish - s.finish[d]) + 0.1 * (dp.walking - s.walking[d]);
                    double ratio = w * w / std::max(1.0, added);
                    if (ratio > best) {
                        best = ratio;
                        bv = static_cast<int>(v);
                        bd = static_cast<int>(d);
                        bpos = static_cast<int>(pos);
                        bfinish = dp.finish;
                        bwalk = dp.walking;
                    }
                }
            }
        }
        if (bv < 0) return;
        s.routes[bd].insert(s.routes[bd].begin() + bpos, bv);
        s.used[bv] = true;
        s.value += worth(p.visits[bv]);
        s.finish[bd] = bfinish;
        s.walking[bd] = bwalk;
    }
}

// Within each day, try every swap and 2-opt reversal that keeps the day feasible and shortens it.
void improve_order(const Problem& p, State& s) {
    DayPlan dp;
    for (size_t d = 0; d < p.days.size(); ++d) {
        bool changed = true;
        while (changed) {
            changed = false;
            auto& r = s.routes[d];
            for (size_t i = 0; i + 1 < r.size() && !changed; ++i)
                for (size_t j = i + 1; j < r.size() && !changed; ++j) {
                    std::reverse(r.begin() + static_cast<long>(i), r.begin() + static_cast<long>(j) + 1);
                    if (schedule(p, static_cast<int>(d), r, &dp) &&
                        (dp.finish < s.finish[d] || (dp.finish == s.finish[d] && dp.walking < s.walking[d]))) {
                        s.finish[d] = dp.finish;
                        s.walking[d] = dp.walking;
                        changed = true;
                    } else {
                        std::reverse(r.begin() + static_cast<long>(i), r.begin() + static_cast<long>(j) + 1);
                    }
                }
        }
    }
}

State empty_state(const Problem& p) {
    State s;
    s.routes.assign(p.days.size(), {});
    s.finish.assign(p.days.size(), 0);
    s.walking.assign(p.days.size(), 0);
    s.used.assign(p.visits.size(), false);
    for (size_t d = 0; d < p.days.size(); ++d) {
        DayPlan dp;
        if (schedule(p, static_cast<int>(d), {}, &dp)) {
            s.finish[d] = dp.finish;
            s.walking[d] = dp.walking;
        }
    }
    return s;
}

// Replace one planned visit by an unplanned one worth more, at the best position in the same day
// (insertion alone never gives up a visit it already took, so it misses these trades).
bool swap_in(const Problem& p, State& s) {
    DayPlan dp;
    bool any = false;
    for (size_t d = 0; d < p.days.size(); ++d) {
        auto& r = s.routes[d];
        for (size_t i = 0; i < r.size(); ++i) {
            int out = r[i];
            if (p.visits[out].mandatory) continue;
            double best_gain = 1e-9;
            int best_v = -1, best_pos = -1;
            std::vector<int> without = r;
            without.erase(without.begin() + static_cast<long>(i));
            for (size_t v = 0; v < p.visits.size(); ++v) {
                if (s.used[v] || p.visits[v].windows[d].empty()) continue;
                if (p.visits[v].day >= 0 && p.visits[v].day != static_cast<int>(d)) continue;
                double gain = worth(p.visits[v]) - worth(p.visits[out]);
                if (gain <= best_gain) continue;
                for (size_t pos = 0; pos <= without.size(); ++pos) {
                    without.insert(without.begin() + static_cast<long>(pos), static_cast<int>(v));
                    bool ok = schedule(p, static_cast<int>(d), without);
                    without.erase(without.begin() + static_cast<long>(pos));
                    if (ok) {
                        best_gain = gain;
                        best_v = static_cast<int>(v);
                        best_pos = static_cast<int>(pos);
                        break;
                    }
                }
            }
            if (best_v >= 0) {
                without.insert(without.begin() + best_pos, best_v);
                r = without;
                s.used[out] = false;
                s.used[best_v] = true;
                s.value += worth(p.visits[best_v]) - worth(p.visits[out]);
                retime(p, s, static_cast<int>(d));
                any = true;
            }
        }
    }
    return any;
}

Solution to_solution(const Problem& p, const State& s) {
    Solution out;
    out.routes = s.routes;
    out.value = 0;
    for (auto& r : s.routes)
        for (int v : r) out.value += p.visits[v].value;
    out.walking = s.total_walking();
    return out;
}

}  // namespace

void local_search(const Problem& p, State& s) {
    insert_all(p, s);
    improve_order(p, s);
    insert_all(p, s);
    for (int round = 0; round < 10 && swap_in(p, s); ++round) {
        improve_order(p, s);
        insert_all(p, s);
    }
}

Solution greedy(const Problem& p) {
    State s = empty_state(p);
    insert_all(p, s);
    return to_solution(p, s);
}

// Empties day `d` but for its mandatory visits and plants one random unplanned visit that fits there.
static void reseed_day(const Problem& p, State& s, int d, std::mt19937& rng) {
    auto& r = s.routes[d];
    std::vector<int> kept;
    for (int v : r)
        if (p.visits[v].mandatory) kept.push_back(v);
        else {
            s.used[v] = false;
            s.value -= worth(p.visits[v]);
        }
    r = kept;
    std::vector<int> pool;
    for (size_t v = 0; v < p.visits.size(); ++v)
        if (!s.used[v] && !p.visits[v].windows[d].empty() && (p.visits[v].day < 0 || p.visits[v].day == d)) pool.push_back(static_cast<int>(v));
    std::shuffle(pool.begin(), pool.end(), rng);
    for (int v : pool) {
        bool placed = false;
        for (size_t pos = 0; pos <= r.size() && !placed; ++pos) {
            r.insert(r.begin() + static_cast<long>(pos), v);
            if (schedule(p, d, r)) placed = true;
            else r.erase(r.begin() + static_cast<long>(pos));
        }
        if (placed) {
            s.used[v] = true;
            s.value += worth(p.visits[v]);
            break;
        }
    }
    retime(p, s, d);
}

Solution solve(const Problem& p, const SolverOptions& o) {
    auto t0 = std::chrono::steady_clock::now();
    for (auto& v : p.visits)
        if (v.windows.size() != p.days.size()) throw std::runtime_error("each visit needs one window list per day");
    State cur = empty_state(p);
    local_search(p, cur);
    State best = cur;
    // Shake parameters as in the paper: remove `strength` consecutive visits from position `start`.
    int start = 0, strength = 1, no_improve = 0, it = 0;
    std::mt19937 rng(o.seed);
    while (no_improve < o.max_no_improve) {
        double ms = std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - t0).count();
        if (ms > o.time_limit_ms) break;
        ++it;
        for (size_t d = 0; d < p.days.size(); ++d) {
            auto& r = cur.routes[d];
            if (r.empty()) continue;
            const std::vector<int> before = r;
            const double value_before = cur.value;
            int from = start % static_cast<int>(r.size());
            int count = std::min(strength, static_cast<int>(r.size()) - from);
            for (int k = 0; k < count; ++k) {
                int v = r[from];
                // Mandatory visits stay put: the plan must keep them.
                if (p.visits[v].mandatory) {
                    ++from;
                    if (from >= static_cast<int>(r.size())) break;
                    continue;
                }
                cur.used[v] = false;
                cur.value -= worth(p.visits[v]);
                r.erase(r.begin() + from);
                if (from >= static_cast<int>(r.size())) break;
            }
            // Removing a visit is not always feasible: the walk that replaces it may be longer than
            // the limit, or lunch may move. Then the cut goes on to the end of the day (what is
            // left before it is a prefix of a feasible day, so feasible), keeping mandatory visits;
            // if those still do not fit, this day is not shaken.
            for (int k = from; !schedule(p, static_cast<int>(d), r) && k < static_cast<int>(r.size());) {
                int v = r[k];
                if (p.visits[v].mandatory) {
                    ++k;
                    continue;
                }
                cur.used[v] = false;
                cur.value -= worth(p.visits[v]);
                r.erase(r.begin() + k);
            }
            if (!schedule(p, static_cast<int>(d), r)) {
                for (int v : r) cur.used[v] = false;
                r = before;
                for (int v : r) cur.used[v] = true;
                cur.value = value_before;
            }
            retime(p, cur, static_cast<int>(d));
        }
        // With a walking limit the places fall into clusters, and insertion always grows the same
        // one. Every few rounds one day starts over from a random seed visit (mandatory ones stay),
        // so the search also tries the other clusters.
        if (it % 4 == 0) reseed_day(p, cur, static_cast<int>(rng() % p.days.size()), rng);
        local_search(p, cur);
        if (better(cur, best)) {
            best = cur;
            strength = 1;
            no_improve = 0;
        } else {
            ++no_improve;
        }
        start += strength;
        ++strength;
        if (it % 7 == 0) start = static_cast<int>(rng() % 16);
        int smallest = 1 << 30;
        for (auto& r : cur.routes) smallest = std::min(smallest, static_cast<int>(r.size()));
        if (start >= std::max(1, smallest)) start -= std::max(1, smallest);
        if (strength > std::max(1, static_cast<int>(p.visits.size() / (3 * std::max<size_t>(1, p.days.size()))))) strength = 1;
        // Now and then restart from the best plan, so the search does not drift too far.
        if (no_improve > 0 && no_improve % 30 == 0) cur = best;
    }
    Solution out = to_solution(p, best);
    out.iterations = it;
    out.ms = std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - t0).count();
    return out;
}

Solution exact_one_day(const Problem& p) {
    if (p.days.size() != 1) throw std::runtime_error("exact_one_day: one day only");
    const Day& d = p.days[0];
    if (d.lunch.earliest >= 0) throw std::runtime_error("exact_one_day: no lunch break");
    int n = static_cast<int>(p.visits.size());
    if (n > 18) throw std::runtime_error("exact_one_day: at most 18 visits");
    const int INF = std::numeric_limits<int>::max();
    size_t states = (static_cast<size_t>(1) << n) * n;
    // dp[mask][last] = earliest time the visits in mask can be done ending with last.
    std::vector<int> dp(states, INF);
    std::vector<int8_t> parent(states, -1);
    auto at = [&](size_t mask, int last) { return mask * n + last; };
    for (int v = 0; v < n; ++v) {
        if (p.visits[v].windows[0].empty()) continue;
        int s = earliest_start(p.visits[v].windows[0], d.start + p.t(d.start_loc, p.visits[v].loc), p.visits[v].duration);
        if (s >= 0) dp[at(size_t{1} << v, v)] = s + p.visits[v].duration;
    }
    double best_value = 0;
    int best_walk = 0;
    size_t best_mask = 0;
    int best_last = -1;
    for (size_t mask = 1; mask < (size_t{1} << n); ++mask) {
        double value = 0;
        int visits = 0;
        for (int v = 0; v < n; ++v)
            if (mask >> v & 1) {
                value += p.visits[v].value;
                ++visits;
            }
        for (int last = 0; last < n; ++last) {
            int t = dp[at(mask, last)];
            if (t == INF) continue;
            // Can the day end here?
            if (visits <= d.max_visits && t + p.t(p.visits[last].loc, d.end_loc) <= d.end && value > best_value + 1e-9) {
                best_value = value;
                best_mask = mask;
                best_last = last;
            }
            for (int nx = 0; nx < n; ++nx) {
                if (mask >> nx & 1) continue;
                const Visit& v = p.visits[nx];
                int leg = p.t(p.visits[last].loc, v.loc);
                if (leg > p.max_leg || v.windows[0].empty()) continue;
                int s = earliest_start(v.windows[0], t + leg, v.duration);
                if (s < 0) continue;
                size_t m2 = mask | (size_t{1} << nx);
                int& slot = dp[at(m2, nx)];
                if (s + v.duration < slot) {
                    slot = s + v.duration;
                    parent[at(m2, nx)] = static_cast<int8_t>(last);
                }
            }
        }
    }
    Solution out;
    out.routes.assign(1, {});
    if (best_last >= 0) {
        std::vector<int> r;
        size_t mask = best_mask;
        int last = best_last;
        while (last >= 0) {
            r.push_back(last);
            int prev = parent[at(mask, last)];
            mask &= ~(size_t{1} << last);
            last = prev;
        }
        std::reverse(r.begin(), r.end());
        out.routes[0] = r;
        DayPlan dpl;
        schedule(p, 0, r, &dpl);
        best_walk = dpl.walking;
    }
    out.value = best_value;
    out.walking = best_walk;
    return out;
}

}  // namespace atlas
