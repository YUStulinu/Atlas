// atlas-engine: the routing and planning engine.
//
//   atlas-engine build <city> [--osm data/osm] [--out data/cities]   prepare a city (graph, hierarchy, places)
//   atlas-engine serve [--cities data/cities]                         JSON requests on stdin, one per line
//   atlas-engine bench-routing <city> [--pairs N]                     the hierarchy against plain Dijkstra
//   atlas-engine bench-solver <city> [--instances N]                   the planner against the exact optimum
//
// serve: each line is {"id":..., "op":"plan"|"route"|"info", "city":..., ...}; each answer is one line
// {"id":..., "ok":true, "result":...} or {"id":..., "ok":false, "error":"..."}.
#include <chrono>
#include <cstdio>
#include <iostream>
#include <map>
#include <memory>
#include <nlohmann/json.hpp>
#include <random>
#include <string>

#include "bench.hpp"
#include "city.hpp"
#include "plan.hpp"

using namespace atlas;
using nlohmann::json;

static std::string arg(int argc, char** argv, const std::string& name, const std::string& def) {
    for (int i = 1; i + 1 < argc; ++i)
        if (argv[i] == name) return argv[i + 1];
    return def;
}

int main(int argc, char** argv) {
    std::ios::sync_with_stdio(false);
    if (argc < 2) {
        std::fprintf(stderr, "usage: atlas-engine build|serve|bench-routing|bench-solver ...\n");
        return 2;
    }
    std::string cmd = argv[1];
    std::string cities = arg(argc, argv, "--cities", arg(argc, argv, "--out", "data/cities"));
    try {
        if (cmd == "build" && argc >= 3) {
            std::string report;
            auto t0 = std::chrono::steady_clock::now();
            City c = City::build(arg(argc, argv, "--osm", "data/osm"), argv[2], &report);
            c.save(cities);
            double s = std::chrono::duration<double>(std::chrono::steady_clock::now() - t0).count();
            json r = json::parse(report);
            r["city"] = argv[2];
            r["seconds"] = s;
            std::printf("%s\n", r.dump().c_str());
            return 0;
        }
        if (cmd == "bench-routing" && argc >= 3) {
            City c = City::load(cities, argv[2]);
            std::printf("%s\n", bench_routing(c, std::stoi(arg(argc, argv, "--pairs", "1000"))).dump().c_str());
            return 0;
        }
        if (cmd == "bench-solver" && argc >= 3) {
            City c = City::load(cities, argv[2]);
            std::printf("%s\n", bench_solver(c, std::stoi(arg(argc, argv, "--instances", "50"))).dump().c_str());
            return 0;
        }
        if (cmd == "serve") {
            std::map<std::string, std::unique_ptr<City>> loaded;
            auto city = [&](const std::string& id) -> const City& {
                auto it = loaded.find(id);
                if (it == loaded.end()) it = loaded.emplace(id, std::make_unique<City>(City::load(cities, id))).first;
                return *it->second;
            };
            std::string line;
            while (std::getline(std::cin, line)) {
                if (line.empty()) continue;
                json out;
                try {
                    json req = json::parse(line);
                    out["id"] = req.value("id", json());
                    std::string op = req.value("op", "");
                    const City& c = city(req.at("city").get<std::string>());
                    if (op == "plan") out["result"] = plan(c, req);
                    else if (op == "route") {
                        auto f = req.at("from"), t = req.at("to");
                        out["result"] = route(c, {f[0], f[1]}, {t[0], t[1]});
                    } else if (op == "info") {
                        out["result"] = {{"nodes", c.graph.nodes()}, {"edges", c.graph.edges()}, {"up_arcs", c.ch.up_arcs()},
                                         {"places", c.places.size()}};
                    } else {
                        throw std::runtime_error("unknown op " + op);
                    }
                    out["ok"] = true;
                } catch (const std::exception& e) {
                    out["ok"] = false;
                    out["error"] = e.what();
                }
                std::cout << out.dump() << "\n" << std::flush;
            }
            return 0;
        }
    } catch (const std::exception& e) {
        std::fprintf(stderr, "error: %s\n", e.what());
        return 1;
    }
    std::fprintf(stderr, "unknown command\n");
    return 2;
}
