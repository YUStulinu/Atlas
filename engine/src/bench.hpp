// Measurements of the engine on a real city: the hierarchy against plain Dijkstra (exactness and
// speed), and the planner against the exact optimum (small single days) and against greedy only.
#pragma once

#include <nlohmann/json.hpp>

#include "city.hpp"

namespace atlas {

nlohmann::json bench_routing(const City& city, int pairs, unsigned seed = 7);
nlohmann::json bench_solver(const City& city, int instances, unsigned seed = 11);

}  // namespace atlas
