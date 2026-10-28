// From a planning request (days, base, constraints, candidate places) to a solved itinerary: the
// windows come from opening hours and the request's rules, the travel times from the hierarchy.
#pragma once

#include <nlohmann/json.hpp>

#include "city.hpp"
#include "solver.hpp"

namespace atlas {

/// Request:
/// { "days": [{"date":"2026-11-03","start":"09:00","end":"19:00","base":[lat,lon],"rain":false,
///             "lunch":{"from":"12:30","to":"14:00","minutes":60}}],
///   "max_leg": 20, "morning_until": "13:00",
///   "candidates": [{"place":12,"value":7.5,"mandatory":false,"day":-1,"morning":true,"minutes":90}],
///   "time_limit_ms": 1500 }
/// Response: per day the stops (times, walking), the plan's value, unmet mandatory places, notes.
nlohmann::json plan(const City& city, const nlohmann::json& request);

/// The walking route between two points: coordinates and minutes.
nlohmann::json route(const City& city, LatLon from, LatLon to);

int parse_hhmm(const std::string& s);
std::string hhmm(int minutes);

}  // namespace atlas
