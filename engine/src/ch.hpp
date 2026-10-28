// Contraction hierarchies (Geisberger et al. 2008): nodes are contracted one by one, least important
// first; when removing a node would break a shortest path between two neighbours, a shortcut edge
// replaces it. A query then only ever climbs the hierarchy, from both ends, and settles a few
// hundred nodes instead of a whole city.
//
// The walking graph is undirected, so one upward graph serves both search directions.
#pragma once

#include <cstdint>
#include <iosfwd>
#include <vector>

#include "graph.hpp"

namespace atlas {

struct UpArc {
    int32_t to;     // a node higher in the order
    Weight w;
    int32_t middle;  // the contracted node a shortcut skips, or -1 for an original edge
};

struct CHStats {
    int64_t shortcuts = 0;
    double seconds = 0;
};

class CH {
public:
    /// Builds the hierarchy. `max_settled` bounds each witness search (more: fewer shortcuts, slower build).
    static CH build(const Graph& g, int max_settled = 500, CHStats* stats = nullptr);

    int32_t nodes() const { return static_cast<int32_t>(rank_.size()); }
    size_t up_arcs() const { return arcs_.size(); }

    /// Shortest walking time between two nodes (kInf if unreachable).
    Weight distance(int32_t s, int32_t t) const;
    /// The node sequence of a shortest path (empty if unreachable).
    std::vector<int32_t> path(int32_t s, int32_t t) const;
    /// Times between every source and every target (row-major), by the bucket method: one upward
    /// search per target, one per source.
    std::vector<Weight> matrix(const std::vector<int32_t>& sources, const std::vector<int32_t>& targets) const;

    void save(std::ostream& out) const;
    static CH load(std::istream& in);

private:
    void upward(int32_t s, std::vector<std::pair<int32_t, Weight>>& settled) const;
    void unpack(int32_t u, int32_t v, std::vector<int32_t>& out) const;
    const UpArc* find(int32_t u, int32_t v) const;

    std::vector<int32_t> rank_;   // contraction order of each node
    std::vector<int32_t> first_;  // upward arcs of each node
    std::vector<UpArc> arcs_;
};

}  // namespace atlas
