// The walking network: OSM nodes on walkable ways, edges between consecutive nodes, weighted by the
// time a person takes to walk them (deciseconds).
#pragma once

#include <cmath>
#include <cstdint>
#include <string>
#include <vector>

namespace atlas {

struct LatLon {
    double lat = 0, lon = 0;
};

/// Great-circle distance in metres.
inline double haversine(LatLon a, LatLon b) {
    constexpr double R = 6371008.8, D = 3.14159265358979323846 / 180.0;
    double dlat = (b.lat - a.lat) * D, dlon = (b.lon - a.lon) * D;
    double h = std::sin(dlat / 2) * std::sin(dlat / 2) + std::cos(a.lat * D) * std::cos(b.lat * D) * std::sin(dlon / 2) * std::sin(dlon / 2);
    return 2 * R * std::asin(std::sqrt(h));
}

/// Walking speed on level ground (m/s): 4.7 km/h, a city pace with crossings.
constexpr double kWalkSpeed = 1.3;

/// Weights are integer deciseconds: exact sums, no floating-point drift between algorithms.
using Weight = int32_t;
constexpr Weight kInf = INT32_MAX / 4;

struct Arc {
    int32_t to;
    Weight w;
};

/// An undirected graph in compressed adjacency form (both directions stored).
struct Graph {
    std::vector<LatLon> coord;
    std::vector<int32_t> first;  // first[v]..first[v+1]: arcs of v
    std::vector<Arc> arcs;

    int32_t nodes() const { return static_cast<int32_t>(coord.size()); }
    size_t edges() const { return arcs.size() / 2; }

    /// Builds from an edge list (u, v, w); parallel edges keep the lightest.
    static Graph from_edges(std::vector<LatLon> coord, std::vector<std::tuple<int32_t, int32_t, Weight>> edges);
};

/// Plain Dijkstra from one node: the reference the contraction hierarchy is checked against.
std::vector<Weight> dijkstra(const Graph& g, int32_t source);

/// The largest connected component (as a node mask): places snap only onto it.
std::vector<bool> largest_component(const Graph& g);

}  // namespace atlas
