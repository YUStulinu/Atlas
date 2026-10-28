#include "ch.hpp"

#include <algorithm>
#include <chrono>
#include <istream>
#include <ostream>
#include <queue>
#include <stdexcept>
#include <unordered_map>

namespace atlas {

namespace {

// The graph while it is being contracted: adjacency lists that grow with shortcuts.
struct Work {
    struct E {
        int32_t to;
        Weight w;
        int32_t middle;
    };
    std::vector<std::vector<E>> adj;
    std::vector<bool> done;

    void add(int32_t u, int32_t v, Weight w, int32_t mid) {
        for (auto& e : adj[u])
            if (e.to == v) {
                if (w < e.w) {
                    e.w = w;
                    e.middle = mid;
                    for (auto& f : adj[v])
                        if (f.to == u) {
                            f.w = w;
                            f.middle = mid;
                        }
                }
                return;
            }
        adj[u].push_back({v, w, mid});
        adj[v].push_back({u, w, mid});
    }
};

// A witness search: is there a path from s to t, avoiding `skip`, no longer than `limit`?
// Bounded by settled nodes; reusable scratch space.
struct Witness {
    std::vector<Weight> dist;
    std::vector<int32_t> touched;
    explicit Witness(int32_t n) : dist(n, kInf) {}

    // Distances from s (not through `skip`) to every node within `limit`, at most `max_settled`.
    void run(const Work& g, int32_t s, int32_t skip, Weight limit, int max_settled) {
        for (int32_t v : touched) dist[v] = kInf;
        touched.clear();
        using Item = std::pair<Weight, int32_t>;
        std::priority_queue<Item, std::vector<Item>, std::greater<>> pq;
        dist[s] = 0;
        touched.push_back(s);
        pq.push({0, s});
        int settled = 0;
        while (!pq.empty() && settled < max_settled) {
            auto [d, v] = pq.top();
            pq.pop();
            if (d > dist[v]) continue;
            if (d > limit) break;
            ++settled;
            for (auto& e : g.adj[v]) {
                if (e.to == skip || g.done[e.to]) continue;
                Weight nd = d + e.w;
                if (nd < dist[e.to]) {
                    if (dist[e.to] == kInf) touched.push_back(e.to);
                    dist[e.to] = nd;
                    pq.push({nd, e.to});
                }
            }
        }
    }
};

// The shortcuts contracting v would need (simulate = count only).
int contract(Work& g, Witness& wit, int32_t v, int max_settled, bool simulate, std::vector<std::tuple<int32_t, int32_t, Weight>>* out) {
    std::vector<Work::E> nb;
    for (auto& e : g.adj[v])
        if (!g.done[e.to]) nb.push_back(e);
    int shortcuts = 0;
    for (size_t i = 0; i < nb.size(); ++i) {
        Weight maxw = 0;
        for (size_t j = i + 1; j < nb.size(); ++j) maxw = std::max(maxw, nb[i].w + nb[j].w);
        if (maxw == 0) continue;
        wit.run(g, nb[i].to, v, maxw, max_settled);
        for (size_t j = i + 1; j < nb.size(); ++j) {
            Weight via = nb[i].w + nb[j].w;
            if (wit.dist[nb[j].to] > via) {
                ++shortcuts;
                if (!simulate) out->push_back({nb[i].to, nb[j].to, via});
            }
        }
    }
    return shortcuts;
}

int degree(const Work& g, int32_t v) {
    int d = 0;
    for (auto& e : g.adj[v]) d += !g.done[e.to];
    return d;
}

}  // namespace

CH CH::build(const Graph& graph, int max_settled, CHStats* stats) {
    auto t0 = std::chrono::steady_clock::now();
    int32_t n = graph.nodes();
    Work g;
    g.adj.resize(n);
    g.done.assign(n, false);
    for (int32_t v = 0; v < n; ++v)
        for (int32_t i = graph.first[v]; i < graph.first[v + 1]; ++i) g.adj[v].push_back({graph.arcs[i].to, graph.arcs[i].w, -1});
    Witness wit(n);
    std::vector<int32_t> contracted_nb(n, 0), level(n, 0);
    auto priority = [&](int32_t v) {
        int sc = contract(g, wit, v, max_settled, true, nullptr);
        // Edge difference, neighbours already contracted (spreads contraction), depth.
        return 2 * (sc - degree(g, v)) + contracted_nb[v] + level[v];
    };
    using Item = std::pair<int, int32_t>;
    std::priority_queue<Item, std::vector<Item>, std::greater<>> pq;
    for (int32_t v = 0; v < n; ++v) pq.push({priority(v), v});

    CH ch;
    ch.rank_.assign(n, -1);
    int32_t next = 0;
    int64_t shortcuts = 0;
    std::vector<std::tuple<int32_t, int32_t, Weight>> sc;
    while (!pq.empty()) {
        auto [p, v] = pq.top();
        pq.pop();
        if (g.done[v]) continue;
        // Lazy update: if v's priority went up, put it back.
        int now = priority(v);
        if (!pq.empty() && now > pq.top().first) {
            pq.push({now, v});
            continue;
        }
        sc.clear();
        contract(g, wit, v, max_settled, false, &sc);
        // The middle of each shortcut is v.
        for (auto& [a, b, w] : sc) g.add(a, b, w, v);
        shortcuts += static_cast<int64_t>(sc.size());
        g.done[v] = true;
        ch.rank_[v] = next++;
        for (auto& e : g.adj[v])
            if (!g.done[e.to]) {
                ++contracted_nb[e.to];
                level[e.to] = std::max(level[e.to], level[v] + 1);
            }
    }

    // Upward graph: for each node, the arcs to higher-ranked nodes (original or shortcut).
    ch.first_.assign(n + 1, 0);
    for (int32_t v = 0; v < n; ++v)
        for (auto& e : g.adj[v]) ch.first_[v + 1] += ch.rank_[e.to] > ch.rank_[v];
    for (int32_t v = 0; v < n; ++v) ch.first_[v + 1] += ch.first_[v];
    ch.arcs_.resize(ch.first_[n]);
    std::vector<int32_t> pos(ch.first_.begin(), ch.first_.end() - 1);
    for (int32_t v = 0; v < n; ++v)
        for (auto& e : g.adj[v])
            if (ch.rank_[e.to] > ch.rank_[v]) ch.arcs_[pos[v]++] = {e.to, e.w, e.middle};
    if (stats) {
        stats->shortcuts = shortcuts;
        stats->seconds = std::chrono::duration<double>(std::chrono::steady_clock::now() - t0).count();
    }
    return ch;
}

void CH::upward(int32_t s, std::vector<std::pair<int32_t, Weight>>& settled) const {
    // Small searches: a hash map instead of an n-sized array keeps many-to-many cheap.
    std::unordered_map<int32_t, Weight> dist;
    using Item = std::pair<Weight, int32_t>;
    std::priority_queue<Item, std::vector<Item>, std::greater<>> pq;
    dist[s] = 0;
    pq.push({0, s});
    settled.clear();
    while (!pq.empty()) {
        auto [d, v] = pq.top();
        pq.pop();
        if (d > dist[v]) continue;
        settled.push_back({v, d});
        for (int32_t i = first_[v]; i < first_[v + 1]; ++i) {
            const UpArc& a = arcs_[i];
            Weight nd = d + a.w;
            auto it = dist.find(a.to);
            if (it == dist.end() || nd < it->second) {
                dist[a.to] = nd;
                pq.push({nd, a.to});
            }
        }
    }
}

Weight CH::distance(int32_t s, int32_t t) const {
    if (s == t) return 0;
    std::vector<std::pair<int32_t, Weight>> fs, ts;
    upward(s, fs);
    upward(t, ts);
    std::unordered_map<int32_t, Weight> back(ts.begin(), ts.end());
    Weight best = kInf;
    for (auto& [v, d] : fs) {
        auto it = back.find(v);
        if (it != back.end()) best = std::min(best, d + it->second);
    }
    return best;
}

const UpArc* CH::find(int32_t u, int32_t v) const {
    // The arc between u and v is stored at the lower-ranked end.
    int32_t lo = rank_[u] < rank_[v] ? u : v, hi = lo == u ? v : u;
    const UpArc* best = nullptr;
    for (int32_t i = first_[lo]; i < first_[lo + 1]; ++i)
        if (arcs_[i].to == hi && (!best || arcs_[i].w < best->w)) best = &arcs_[i];
    return best;
}

void CH::unpack(int32_t u, int32_t v, std::vector<int32_t>& out) const {
    const UpArc* a = find(u, v);
    if (!a || a->middle < 0) {
        out.push_back(v);
        return;
    }
    unpack(u, a->middle, out);
    unpack(a->middle, v, out);
}

std::vector<int32_t> CH::path(int32_t s, int32_t t) const {
    if (s == t) return {s};
    // Both upward searches with parents, then unpack the meeting path.
    auto search = [&](int32_t src, std::unordered_map<int32_t, std::pair<Weight, int32_t>>& lab) {
        using Item = std::pair<Weight, int32_t>;
        std::priority_queue<Item, std::vector<Item>, std::greater<>> pq;
        lab[src] = {0, -1};
        pq.push({0, src});
        while (!pq.empty()) {
            auto [d, v] = pq.top();
            pq.pop();
            if (d > lab[v].first) continue;
            for (int32_t i = first_[v]; i < first_[v + 1]; ++i) {
                const UpArc& a = arcs_[i];
                Weight nd = d + a.w;
                auto it = lab.find(a.to);
                if (it == lab.end() || nd < it->second.first) {
                    lab[a.to] = {nd, v};
                    pq.push({nd, a.to});
                }
            }
        }
    };
    std::unordered_map<int32_t, std::pair<Weight, int32_t>> fl, bl;
    search(s, fl);
    search(t, bl);
    Weight best = kInf;
    int32_t meet = -1;
    for (auto& [v, lab] : fl) {
        auto it = bl.find(v);
        if (it != bl.end() && lab.first + it->second.first < best) {
            best = lab.first + it->second.first;
            meet = v;
        }
    }
    if (meet < 0) return {};
    std::vector<int32_t> up;  // s .. meet
    for (int32_t v = meet; v != -1; v = fl[v].second) up.push_back(v);
    std::reverse(up.begin(), up.end());
    std::vector<int32_t> down;  // meet .. t
    for (int32_t v = meet; v != -1; v = bl[v].second) down.push_back(v);
    std::vector<int32_t> hops = up;
    hops.insert(hops.end(), down.begin() + 1, down.end());
    std::vector<int32_t> out = {hops[0]};
    for (size_t i = 1; i < hops.size(); ++i) unpack(hops[i - 1], hops[i], out);
    return out;
}

std::vector<Weight> CH::matrix(const std::vector<int32_t>& sources, const std::vector<int32_t>& targets) const {
    // Buckets: for every node reached by a target's upward search, (target, distance).
    std::unordered_map<int32_t, std::vector<std::pair<int32_t, Weight>>> buckets;
    std::vector<std::pair<int32_t, Weight>> settled;
    for (int32_t j = 0; j < static_cast<int32_t>(targets.size()); ++j) {
        upward(targets[j], settled);
        for (auto& [v, d] : settled) buckets[v].push_back({j, d});
    }
    std::vector<Weight> out(sources.size() * targets.size(), kInf);
    for (size_t i = 0; i < sources.size(); ++i) {
        upward(sources[i], settled);
        Weight* row = &out[i * targets.size()];
        for (auto& [v, d] : settled) {
            auto it = buckets.find(v);
            if (it == buckets.end()) continue;
            for (auto& [j, dt] : it->second) row[j] = std::min(row[j], d + dt);
        }
        for (size_t j = 0; j < targets.size(); ++j)
            if (sources[i] == targets[j]) row[j] = 0;
    }
    return out;
}

namespace {
template <class T>
void put(std::ostream& o, const std::vector<T>& v) {
    uint64_t n = v.size();
    o.write(reinterpret_cast<const char*>(&n), sizeof n);
    o.write(reinterpret_cast<const char*>(v.data()), static_cast<std::streamsize>(n * sizeof(T)));
}
template <class T>
void get(std::istream& i, std::vector<T>& v) {
    uint64_t n = 0;
    i.read(reinterpret_cast<char*>(&n), sizeof n);
    if (!i || n > (1ull << 32)) throw std::runtime_error("corrupt hierarchy file");
    v.resize(n);
    i.read(reinterpret_cast<char*>(v.data()), static_cast<std::streamsize>(n * sizeof(T)));
}
}  // namespace

void CH::save(std::ostream& o) const {
    put(o, rank_);
    put(o, first_);
    put(o, arcs_);
}

CH CH::load(std::istream& in) {
    CH ch;
    get(in, ch.rank_);
    get(in, ch.first_);
    get(in, ch.arcs_);
    return ch;
}

}  // namespace atlas
