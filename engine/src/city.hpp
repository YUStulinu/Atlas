// A city: the walking graph with its contraction hierarchy, and the places worth visiting, each
// snapped to the nearest walkable node. Built once from the OpenStreetMap download.
#pragma once

#include <cstdint>
#include <optional>
#include <string>
#include <vector>

#include "ch.hpp"
#include "graph.hpp"
#include "hours.hpp"

namespace atlas {

struct Place {
    int32_t id = 0;        // index in the city's list
    int64_t osm_id = 0;
    std::string osm_type;  // node, way, relation
    std::string name;
    std::string name_en;
    LatLon at;
    int32_t node = -1;     // nearest walkable node
    std::string kind;      // sight or food
    std::string category;  // museum, gallery, church, ruins, palace, castle, viewpoint, attraction, park, monument, zoo, restaurant, cafe
    bool indoor = false;
    double value = 0;      // how much a visit is worth to a typical visitor
    int visit_minutes = 0;
    std::string hours;     // the opening_hours tag as written
    std::optional<OpeningHours> parsed;
    std::string fee;       // yes, no, or empty (unknown)
    std::string wikidata;
    std::string website;
    int languages = 0;     // how many name:xx translations it has (a sign of fame)
};

struct City {
    std::string id;
    Graph graph;
    CH ch;
    std::vector<Place> places;

    /// Builds from data/osm/<id>-streets-*.json and <id>-places.json.
    static City build(const std::string& osm_dir, const std::string& id, std::string* report = nullptr);
    void save(const std::string& dir) const;
    static City load(const std::string& dir, const std::string& id);

    /// The walkable node nearest to a point (within max_m metres), or -1.
    int32_t snap(LatLon p, double max_m = 300) const;

private:
    void index();
    std::vector<std::vector<int32_t>> grid_;
    double grid_lat0_ = 0, grid_lon0_ = 0, cell_ = 0.002;
    int grid_w_ = 0, grid_h_ = 0;
    std::vector<bool> usable_;  // in the largest connected component
};

/// Category, indoor/outdoor, visit time and value from OSM tags (exposed for tests).
void classify(Place& p, const std::vector<std::pair<std::string, std::string>>& tags);

}  // namespace atlas
