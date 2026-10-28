#include "graph.hpp"

#include <algorithm>
#include <queue>
#include <tuple>

namespace atlas {

Graph Graph::from_edges(std::vector<LatLon> coord, std::vector<std::tuple<int32_t, int32_t, Weight>> edges) {
    for (auto& [u, v, w] : edges)
        if (u > v) std::swap(u, v);
    std::sort(edges.begin(), edges.end());
    // Parallel edges: keep the lightest; self-loops go.
    std::vector<std::tuple<int32_t, int32_t, Weight>> uniq;
    for (auto& e : edges) {
        auto [u, v, w] = e;
        if (u == v) continue;
        if (!uniq.empty() && std::get<0>(uniq.back()) == u && std::get<1>(uniq.back()) == v) continue;  // sorted: lightest first
        uniq.push_back(e);
    }
    Graph g;
    g.coord = std::move(coord);
    int32_t n = g.nodes();
    std::vector<int32_t> deg(n + 1, 0);
    for (auto& [u, v, w] : uniq) {
        ++deg[u];
        ++deg[v];
    }
    g.first.assign(n + 1, 0);
    for (int32_t i = 0; i < n; ++i) g.first[i + 1] = g.first[i] + deg[i];
    g.arcs.resize(g.first[n]);
    std::vector<int32_t> pos(g.first.begin(), g.first.end() - 1);
    for (auto& [u, v, w] : uniq) {
        g.arcs[pos[u]++] = {v, w};
        g.arcs[pos[v]++] = {u, w};
    }
    return g;
}

std::vector<Weight> dijkstra(const Graph& g, int32_t s) {
    std::vector<Weight> d(g.nodes(), kInf);
    using Item = std::pair<Weight, int32_t>;
    std::priority_queue<Item, std::vector<Item>, std::greater<>> pq;
    d[s] = 0;
    pq.push({0, s});
    while (!pq.empty()) {
        auto [dv, v] = pq.top();
        pq.pop();
        if (dv > d[v]) continue;
        for (int32_t i = g.first[v]; i < g.first[v + 1]; ++i) {
            const Arc& a = g.arcs[i];
            if (dv + a.w < d[a.to]) {
                d[a.to] = dv + a.w;
                pq.push({d[a.to], a.to});
            }
        }
    }
    return d;
}

std::vector<bool> largest_component(const Graph& g) {
    int32_t n = g.nodes();
    std::vector<int32_t> comp(n, -1);
    std::vector<int32_t> size;
    std::vector<int32_t> stack;
    for (int32_t s = 0; s < n; ++s) {
        if (comp[s] >= 0) continue;
        int32_t c = static_cast<int32_t>(size.size());
        size.push_back(0);
        stack.push_back(s);
        comp[s] = c;
        while (!stack.empty()) {
            int32_t v = stack.back();
            stack.pop_back();
            ++size[c];
            for (int32_t i = g.first[v]; i < g.first[v + 1]; ++i)
                if (comp[g.arcs[i].to] < 0) {
                    comp[g.arcs[i].to] = c;
                    stack.push_back(g.arcs[i].to);
                }
        }
    }
    int32_t best = static_cast<int32_t>(std::max_element(size.begin(), size.end()) - size.begin());
    std::vector<bool> mask(n);
    for (int32_t v = 0; v < n; ++v) mask[v] = comp[v] == best;
    return mask;
}

}  // namespace atlas
