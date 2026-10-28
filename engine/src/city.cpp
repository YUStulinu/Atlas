#include "city.hpp"

#include <algorithm>
#include <filesystem>
#include <fstream>
#include <map>
#include <nlohmann/json.hpp>
#include <sstream>
#include <stdexcept>
#include <unordered_map>
#include <unordered_set>

namespace atlas {

namespace fs = std::filesystem;
using nlohmann::json;

namespace {

json read_json(const fs::path& p) {
    std::ifstream f(p, std::ios::binary);
    if (!f) throw std::runtime_error("cannot read " + p.string());
    return json::parse(f);
}

// Walking time factors by street type: stairs are slower, big roads mean waiting at crossings.
double factor(const std::string& highway) {
    if (highway == "steps") return 1.6;
    if (highway == "primary" || highway == "secondary" || highway == "primary_link" || highway == "secondary_link") return 1.15;
    if (highway == "tertiary") return 1.05;
    return 1.0;
}

std::string tag(const json& tags, const char* k) {
    auto it = tags.find(k);
    return it != tags.end() && it->is_string() ? it->get<std::string>() : "";
}

}  // namespace

void classify(Place& p, const std::vector<std::pair<std::string, std::string>>& tags) {
    std::map<std::string, std::string> t(tags.begin(), tags.end());
    auto get = [&](const char* k) {
        auto it = t.find(k);
        return it == t.end() ? std::string() : it->second;
    };
    std::string tourism = get("tourism"), historic = get("historic"), amenity = get("amenity"), leisure = get("leisure");
    p.languages = 0;
    for (auto& [k, v] : t)
        if (k.rfind("name:", 0) == 0 && k.size() <= 8) ++p.languages;
    p.kind = "sight";
    struct C {
        const char* cat;
        bool indoor;
        int minutes;
        double base;
    };
    C c{"attraction", false, 30, 3};
    if (amenity == "restaurant" || amenity == "cafe") {
        p.kind = "food";
        c = {amenity == "cafe" ? "cafe" : "restaurant", true, amenity == "cafe" ? 30 : 60, 1};
    } else if (tourism == "museum") c = {"museum", true, 90, 5};
    else if (tourism == "gallery") c = {"gallery", true, 60, 4};
    else if (tourism == "zoo") c = {"zoo", false, 120, 4};
    else if (tourism == "aquarium") c = {"zoo", true, 90, 4};
    else if (tourism == "theme_park") c = {"attraction", false, 150, 3};
    else if (tourism == "viewpoint") c = {"viewpoint", false, 15, 3};
    else if (historic == "castle" || historic == "fort") c = {"castle", true, 75, 5};
    else if (historic == "palace") c = {"palace", true, 45, 4};
    else if (historic == "church" || amenity == "place_of_worship") c = {"church", true, 25, 3};
    else if (historic == "ruins" || historic == "archaeological_site") c = {"ruins", false, 45, 5};
    else if (historic == "monument" || historic == "memorial" || historic == "city_gate" || historic == "tower" || historic == "building")
        c = {"monument", false, 10, 2};
    else if (leisure == "park" || leisure == "garden") c = {"park", false, 40, 3};
    else if (tourism == "attraction") c = {"attraction", false, 30, 4};
    p.category = c.cat;
    p.indoor = c.indoor;
    p.visit_minutes = c.minutes;
    // Fame: famous places are named in many languages and linked to Wikidata/Wikipedia.
    double fame = std::min(p.languages, 12) * 0.4 + (get("wikidata").empty() ? 0 : 1.5) + (get("wikipedia").empty() ? 0 : 1.0) +
                  (get("heritage").empty() ? 0 : 0.5);
    p.value = p.kind == "food" ? 0 : c.base + fame;
    // Big museums take longer.
    if ((p.category == "museum" || p.category == "castle") && p.languages >= 8) p.visit_minutes += 60;
    p.hours = get("opening_hours");
    if (!p.hours.empty()) p.parsed = OpeningHours::parse(p.hours);
    p.fee = get("fee");
    p.wikidata = get("wikidata");
    p.website = get("website").empty() ? get("contact:website") : get("website");
    p.name = get("name");
    p.name_en = get("name:en");
}

City City::build(const std::string& osm_dir, const std::string& id, std::string* report) {
    City city;
    city.id = id;
    // --- streets: merge the tiles (ways and nodes on tile borders appear twice) ---
    std::unordered_map<int64_t, int32_t> node_index;
    std::vector<LatLon> coord;
    std::unordered_set<int64_t> seen_ways;
    std::vector<std::pair<std::vector<int64_t>, std::string>> ways;
    int tiles = 0;
    for (auto& e : fs::directory_iterator(osm_dir)) {
        std::string fn = e.path().filename().string();
        if (fn.rfind(id + "-streets-", 0) != 0 || e.path().extension() != ".json") continue;
        ++tiles;
        json j = read_json(e.path());
        for (auto& el : j["elements"]) {
            if (el["type"] == "node") {
                int64_t nid = el["id"].get<int64_t>();
                if (!node_index.count(nid)) {
                    node_index[nid] = static_cast<int32_t>(coord.size());
                    coord.push_back({el["lat"].get<double>(), el["lon"].get<double>()});
                }
            } else if (el["type"] == "way") {
                int64_t wid = el["id"].get<int64_t>();
                if (!seen_ways.insert(wid).second) continue;
                ways.push_back({el["nodes"].get<std::vector<int64_t>>(), tag(el.value("tags", json::object()), "highway")});
            }
        }
    }
    if (tiles == 0) throw std::runtime_error("no street data for " + id + " in " + osm_dir + " (run scripts/fetch-osm.sh " + id + ")");
    std::vector<std::tuple<int32_t, int32_t, Weight>> edges;
    for (auto& [nodes, highway] : ways) {
        double f = factor(highway);
        for (size_t i = 1; i < nodes.size(); ++i) {
            auto a = node_index.find(nodes[i - 1]), b = node_index.find(nodes[i]);
            if (a == node_index.end() || b == node_index.end()) continue;
            double metres = haversine(coord[a->second], coord[b->second]);
            Weight w = std::max<Weight>(1, static_cast<Weight>(metres / kWalkSpeed * f * 10 + 0.5));
            edges.push_back({a->second, b->second, w});
        }
    }
    city.graph = Graph::from_edges(std::move(coord), std::move(edges));
    CHStats st;
    city.ch = CH::build(city.graph, 500, &st);
    city.index();

    // --- places ---
    // Places come in tiles too; an element on a border appears in two of them.
    std::vector<Place> raw;
    std::unordered_set<std::string> seen_places;
    std::vector<json> place_tiles;
    for (auto& e : fs::directory_iterator(osm_dir)) {
        std::string fn = e.path().filename().string();
        if (fn.rfind(id + "-places", 0) == 0 && e.path().extension() == ".json") place_tiles.push_back(read_json(e.path()));
    }
    if (place_tiles.empty()) throw std::runtime_error("no places for " + id + " in " + osm_dir);
    for (auto& pj : place_tiles)
    for (auto& el : pj["elements"]) {
        if (!seen_places.insert(el["type"].get<std::string>() + std::to_string(el["id"].get<int64_t>())).second) continue;
        Place p;
        p.osm_type = el["type"].get<std::string>();
        p.osm_id = el["id"].get<int64_t>();
        if (el.contains("lat")) p.at = {el["lat"].get<double>(), el["lon"].get<double>()};
        else if (el.contains("center")) p.at = {el["center"]["lat"].get<double>(), el["center"]["lon"].get<double>()};
        else continue;
        std::vector<std::pair<std::string, std::string>> tags;
        const json tj = el.value("tags", json::object());  // a named copy: items() of a temporary would dangle
        for (auto& [k, v] : tj.items())
            if (v.is_string()) tags.push_back({k, v.get<std::string>()});
        classify(p, tags);
        if (p.name.empty()) continue;
        p.node = city.snap(p.at);
        if (p.node < 0) continue;
        raw.push_back(std::move(p));
    }
    // The same place mapped twice (a node and a building, a church as historic and as worship):
    // same name within 150 m, keep the most valuable (then the one with opening hours, then the lowest
    // OpenStreetMap id: the same data always gives the same city); the hours of a dropped copy go to
    // the one kept if it has none.
    std::sort(raw.begin(), raw.end(), [](const Place& a, const Place& b) {
        if (a.value != b.value) return a.value > b.value;
        if (a.parsed.has_value() != b.parsed.has_value()) return a.parsed.has_value();
        if (a.osm_type != b.osm_type) return a.osm_type < b.osm_type;
        return a.osm_id < b.osm_id;
    });
    for (auto& p : raw) {
        Place* dup = nullptr;
        for (auto& q : city.places)
            if (q.kind == p.kind && q.name == p.name && haversine(q.at, p.at) < 150) {
                dup = &q;
                break;
            }
        if (!dup) city.places.push_back(std::move(p));
        else if (!dup->parsed && p.parsed) {
            dup->hours = p.hours;
            dup->parsed = p.parsed;
        }
    }
    for (size_t i = 0; i < city.places.size(); ++i) city.places[i].id = static_cast<int32_t>(i);
    if (report) {
        int sights = 0, with_hours = 0, parsed = 0;
        for (auto& p : city.places)
            if (p.kind == "sight") {
                ++sights;
                with_hours += !p.hours.empty();
                parsed += p.parsed.has_value();
            }
        std::ostringstream r;
        r << "{\"tiles\":" << tiles << ",\"nodes\":" << city.graph.nodes() << ",\"edges\":" << city.graph.edges() << ",\"shortcuts\":" << st.shortcuts
          << ",\"ch_seconds\":" << st.seconds << ",\"places\":" << city.places.size() << ",\"sights\":" << sights
          << ",\"sights_with_hours\":" << with_hours << ",\"hours_parsed\":" << parsed << "}";
        *report = r.str();
    }
    return city;
}

void City::index() {
    usable_ = largest_component(graph);
    double s = 90, w = 180, n = -90, e = -180;
    for (auto& c : graph.coord) {
        s = std::min(s, c.lat);
        n = std::max(n, c.lat);
        w = std::min(w, c.lon);
        e = std::max(e, c.lon);
    }
    grid_lat0_ = s;
    grid_lon0_ = w;
    grid_h_ = static_cast<int>((n - s) / cell_) + 1;
    grid_w_ = static_cast<int>((e - w) / cell_) + 1;
    grid_.assign(static_cast<size_t>(grid_w_) * grid_h_, {});
    for (int32_t v = 0; v < graph.nodes(); ++v) {
        if (!usable_[v]) continue;
        int gy = static_cast<int>((graph.coord[v].lat - s) / cell_), gx = static_cast<int>((graph.coord[v].lon - w) / cell_);
        grid_[static_cast<size_t>(gy) * grid_w_ + gx].push_back(v);
    }
}

int32_t City::snap(LatLon p, double max_m) const {
    int gy = static_cast<int>((p.lat - grid_lat0_) / cell_), gx = static_cast<int>((p.lon - grid_lon0_) / cell_);
    int32_t best = -1;
    double bd = max_m;
    for (int dy = -2; dy <= 2; ++dy)
        for (int dx = -2; dx <= 2; ++dx) {
            int y = gy + dy, x = gx + dx;
            if (y < 0 || x < 0 || y >= grid_h_ || x >= grid_w_) continue;
            for (int32_t v : grid_[static_cast<size_t>(y) * grid_w_ + x]) {
                double d = haversine(p, graph.coord[v]);
                if (d < bd) {
                    bd = d;
                    best = v;
                }
            }
        }
    return best;
}

void City::save(const std::string& dir) const {
    fs::create_directories(dir);
    {
        std::ofstream o(fs::path(dir) / (id + ".graph"), std::ios::binary);
        uint64_t n = graph.coord.size();
        o.write("ATLAS1", 6);
        o.write(reinterpret_cast<const char*>(&n), sizeof n);
        o.write(reinterpret_cast<const char*>(graph.coord.data()), static_cast<std::streamsize>(n * sizeof(LatLon)));
        uint64_t f = graph.first.size(), a = graph.arcs.size();
        o.write(reinterpret_cast<const char*>(&f), sizeof f);
        o.write(reinterpret_cast<const char*>(graph.first.data()), static_cast<std::streamsize>(f * sizeof(int32_t)));
        o.write(reinterpret_cast<const char*>(&a), sizeof a);
        o.write(reinterpret_cast<const char*>(graph.arcs.data()), static_cast<std::streamsize>(a * sizeof(Arc)));
        ch.save(o);
    }
    json arr = json::array();
    for (auto& p : places)
        arr.push_back({{"id", p.id}, {"osm", p.osm_type + "/" + std::to_string(p.osm_id)}, {"name", p.name}, {"name_en", p.name_en},
                       {"lat", p.at.lat}, {"lon", p.at.lon}, {"node", p.node}, {"kind", p.kind}, {"category", p.category},
                       {"indoor", p.indoor}, {"value", p.value}, {"visit_minutes", p.visit_minutes}, {"hours", p.hours},
                       {"hours_known", p.parsed.has_value()}, {"fee", p.fee}, {"wikidata", p.wikidata}, {"website", p.website},
                       {"languages", p.languages}});
    std::ofstream o(fs::path(dir) / (id + ".places.json"), std::ios::binary);
    o << arr.dump(1);
}

City City::load(const std::string& dir, const std::string& id) {
    City city;
    city.id = id;
    std::ifstream in(fs::path(dir) / (id + ".graph"), std::ios::binary);
    if (!in) throw std::runtime_error("no built city " + id + " in " + dir + " (run atlas-engine build " + id + ")");
    char magic[6];
    in.read(magic, 6);
    if (std::string(magic, 6) != "ATLAS1") throw std::runtime_error("not an Atlas graph file");
    uint64_t n = 0, f = 0, a = 0;
    in.read(reinterpret_cast<char*>(&n), sizeof n);
    city.graph.coord.resize(n);
    in.read(reinterpret_cast<char*>(city.graph.coord.data()), static_cast<std::streamsize>(n * sizeof(LatLon)));
    in.read(reinterpret_cast<char*>(&f), sizeof f);
    city.graph.first.resize(f);
    in.read(reinterpret_cast<char*>(city.graph.first.data()), static_cast<std::streamsize>(f * sizeof(int32_t)));
    in.read(reinterpret_cast<char*>(&a), sizeof a);
    city.graph.arcs.resize(a);
    in.read(reinterpret_cast<char*>(city.graph.arcs.data()), static_cast<std::streamsize>(a * sizeof(Arc)));
    city.ch = CH::load(in);
    city.index();
    json arr = read_json(fs::path(dir) / (id + ".places.json"));
    for (auto& j : arr) {
        Place p;
        p.id = j["id"];
        std::string osm = j["osm"];
        p.osm_type = osm.substr(0, osm.find('/'));
        p.osm_id = std::stoll(osm.substr(osm.find('/') + 1));
        p.name = j["name"];
        p.name_en = j["name_en"];
        p.at = {j["lat"], j["lon"]};
        p.node = j["node"];
        p.kind = j["kind"];
        p.category = j["category"];
        p.indoor = j["indoor"];
        p.value = j["value"];
        p.visit_minutes = j["visit_minutes"];
        p.hours = j["hours"];
        if (!p.hours.empty()) p.parsed = OpeningHours::parse(p.hours);
        p.fee = j["fee"];
        p.wikidata = j["wikidata"];
        p.website = j["website"];
        p.languages = j["languages"];
        city.places.push_back(std::move(p));
    }
    return city;
}

}  // namespace atlas
