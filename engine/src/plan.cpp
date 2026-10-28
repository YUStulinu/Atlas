#include "plan.hpp"

#include <algorithm>
#include <cmath>
#include <stdexcept>

namespace atlas {

using nlohmann::json;

int parse_hhmm(const std::string& s) {
    auto c = s.find(':');
    if (c == std::string::npos) throw std::runtime_error("bad time " + s);
    return std::stoi(s.substr(0, c)) * 60 + std::stoi(s.substr(c + 1));
}

std::string hhmm(int m) {
    char b[8];
    std::snprintf(b, sizeof b, "%02d:%02d", (m / 60) % 24, m % 60);
    return b;
}

namespace {

Date parse_date(const std::string& s) {
    if (s.size() != 10) throw std::runtime_error("bad date " + s);
    return {std::stoi(s.substr(0, 4)), std::stoi(s.substr(5, 2)), std::stoi(s.substr(8, 2))};
}

std::vector<Interval> clip(const std::vector<Interval>& in, int a, int b) {
    std::vector<Interval> out;
    for (auto w : in) {
        w.open = std::max(w.open, a);
        w.close = std::min(w.close, b);
        if (w.close > w.open) out.push_back(w);
    }
    return out;
}

// Walking minutes, rounded up (a 61-second walk is two minutes on a plan).
int minutes(Weight w) { return w >= kInf ? 1 << 20 : static_cast<int>((w + 599) / 600); }

}  // namespace

json route(const City& city, LatLon from, LatLon to) {
    int32_t a = city.snap(from, 500), b = city.snap(to, 500);
    if (a < 0 || b < 0) return {{"error", "point too far from a walkable street"}};
    auto nodes = city.ch.path(a, b);
    json coords = json::array();
    coords.push_back({from.lon, from.lat});
    for (int32_t v : nodes) coords.push_back({city.graph.coord[v].lon, city.graph.coord[v].lat});
    coords.push_back({to.lon, to.lat});
    double metres = 0;
    for (size_t i = 1; i < nodes.size(); ++i) metres += haversine(city.graph.coord[nodes[i - 1]], city.graph.coord[nodes[i]]);
    return {{"coords", coords}, {"minutes", minutes(city.ch.distance(a, b))}, {"metres", std::round(metres)}};
}

json plan(const City& city, const json& req) {
    Problem p;
    json notes = json::array();
    int max_leg = req.value("max_leg", 0);
    p.max_leg = max_leg > 0 ? max_leg : 1 << 20;
    int morning_until = parse_hhmm(req.value("morning_until", std::string("13:00")));

    // Locations: each day's base, then the candidates.
    std::vector<int32_t> nodes;
    std::vector<Date> dates;
    std::vector<bool> rain;
    for (auto& d : req.at("days")) {
        Day day;
        day.start = parse_hhmm(d.value("start", std::string("09:00")));
        day.end = parse_hhmm(d.value("end", std::string("19:00")));
        if (d.contains("lunch") && !d["lunch"].is_null()) {
            day.lunch.earliest = parse_hhmm(d["lunch"].value("from", std::string("12:30")));
            day.lunch.latest = parse_hhmm(d["lunch"].value("to", std::string("14:00")));
            day.lunch.minutes = d["lunch"].value("minutes", 60);
        }
        day.max_visits = d.value("max_visits", 99);
        auto b = d.at("base");
        int32_t node = city.snap({b[0].get<double>(), b[1].get<double>()}, 800);
        if (node < 0) throw std::runtime_error("the day's starting point is not near a walkable street");
        day.start_loc = day.end_loc = static_cast<int>(nodes.size());
        nodes.push_back(node);
        // A day replanned while under way starts where the traveller is and still ends at the base.
        if (d.contains("back") && !d["back"].is_null()) {
            auto e = d["back"];
            int32_t back = city.snap({e[0].get<double>(), e[1].get<double>()}, 800);
            if (back < 0) throw std::runtime_error("the day's base is not near a walkable street");
            day.end_loc = static_cast<int>(nodes.size());
            nodes.push_back(back);
        }
        day.from_place = d.value("from_place", false);
        p.days.push_back(day);
        dates.push_back(parse_date(d.at("date").get<std::string>()));
        rain.push_back(d.value("rain", false));
    }
    std::vector<int> place_of;
    std::vector<bool> rained_out;  // open on some day, but only on rainy ones (and outdoors)
    for (auto& c : req.at("candidates")) {
        int id = c.at("place");
        if (id < 0 || id >= static_cast<int>(city.places.size())) continue;
        const Place& pl = city.places[id];
        Visit v;
        v.loc = static_cast<int>(nodes.size());
        v.duration = c.value("minutes", pl.visit_minutes);
        v.value = c.value("value", pl.value);
        v.mandatory = c.value("mandatory", false);
        v.day = c.value("day", -1);
        bool morning = c.value("morning", false);
        bool out = false;
        for (size_t d = 0; d < p.days.size(); ++d) {
            std::vector<Interval> w;
            if (pl.parsed) w = pl.parsed->on(dates[d]);
            else w = {{9 * 60, 18 * 60}};  // unknown hours: assume an ordinary day
            w = clip(w, p.days[d].start, p.days[d].end);
            // On a rainy day the morning preference gives way: indoor places are most of what is left,
            // and keeping them to the morning would leave the afternoon empty.
            if (morning && !rain[d]) w = clip(w, 0, morning_until);
            if (rain[d] && !pl.indoor && !w.empty()) {
                w.clear();
                out = true;
            }
            v.windows.push_back(w);
        }
        nodes.push_back(pl.node);
        place_of.push_back(id);
        rained_out.push_back(out);
        p.visits.push_back(v);
    }
    p.locs = static_cast<int>(nodes.size());
    auto m = city.ch.matrix(nodes, nodes);
    p.travel.resize(m.size());
    for (size_t i = 0; i < m.size(); ++i) p.travel[i] = minutes(m[i]);

    SolverOptions o;
    o.time_limit_ms = req.value("time_limit_ms", 1500.0);
    Solution sol = solve(p, o);

    json days = json::array();
    std::vector<bool> planned(p.visits.size(), false);
    for (size_t d = 0; d < p.days.size(); ++d) {
        DayPlan dp;
        schedule(p, static_cast<int>(d), sol.routes[d], &dp);
        json stops = json::array();
        for (auto& s : dp.stops) {
            if (s.visit < 0) {
                stops.push_back({{"lunch", true}, {"start", hhmm(s.start)}, {"end", hhmm(s.end)}});
                continue;
            }
            planned[s.visit] = true;
            const Place& pl = city.places[place_of[s.visit]];
            stops.push_back({{"place", pl.id}, {"name", pl.name}, {"arrive", hhmm(s.arrive)}, {"start", hhmm(s.start)}, {"end", hhmm(s.end)},
                             {"walk_minutes", s.walk}, {"wait_minutes", s.start - s.arrive}, {"indoor", pl.indoor},
                             {"hours_known", pl.parsed.has_value()}, {"lat", pl.at.lat}, {"lon", pl.at.lon}});
        }
        days.push_back({{"stops", stops}, {"back_at", hhmm(dp.finish)}, {"walking_minutes", dp.walking}, {"value", dp.value}});
    }
    json missed = json::array();
    for (size_t v = 0; v < p.visits.size(); ++v)
        if (p.visits[v].mandatory && !planned[v]) {
            const Place& pl = city.places[place_of[v]];
            bool open_any = false;
            for (auto& w : p.visits[v].windows) open_any |= !w.empty();
            missed.push_back({{"place", pl.id}, {"name", pl.name},
                              {"why", open_any       ? "it does not fit the days with the other rules (walking limit, hours)"
                                      : rained_out[v] ? "it is outdoors, and it rains on the days it is open"
                                                      : "it is closed on all the days"}});
        }
    return {{"days", days}, {"value", sol.value}, {"walking_minutes", sol.walking}, {"missed", missed}, {"notes", notes},
            {"solver", {{"iterations", sol.iterations}, {"ms", sol.ms}, {"candidates", p.visits.size()}}}};
}

}  // namespace atlas
