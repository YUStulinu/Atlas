// The itinerary as a team orienteering problem with time windows (TOPTW): each day is a route that
// starts and ends at the day's base, visits places only while they are open, never walks more than
// the longest allowed leg between two places, takes a lunch break in its window, and fits the day.
// Among all such plans, it collects the most value (and, at equal value, walks least).
//
// Solved by iterated local search (Vansteenwegen, Souffriau, Vanden Berghe, Van Oudheusden, 2009):
// greedy insertion by value² / added time, then "shake" (remove a run of visits from every day) and
// insert again, keeping the best plan. An exact dynamic programme over subsets solves small
// single-day instances, to measure how far the heuristic is from the optimum.
#pragma once

#include <cstdint>
#include <vector>

#include "hours.hpp"

namespace atlas {

struct Visit {
    int loc = 0;       // index into the travel matrix
    int duration = 0;  // minutes
    double value = 0;
    /// Per day: when a visit may run (start >= open, end <= close). Empty: closed that day.
    std::vector<std::vector<Interval>> windows;
    bool mandatory = false;  // must be in the plan if at all possible
    int day = -1;            // fixed to this day, or -1
};

struct Lunch {
    int earliest = -1;  // the break starts between earliest and latest; -1: no lunch
    int latest = -1;
    int minutes = 0;
};

struct Day {
    int start = 9 * 60, end = 19 * 60;  // minutes from midnight
    int start_loc = 0, end_loc = 0;
    Lunch lunch;
    int max_visits = 99;
    bool from_place = false;  // the day resumes at a place already visited: its first walk is limited too
};

struct Problem {
    int locs = 0;
    std::vector<int> travel;  // minutes, locs x locs
    int max_leg = 1 << 20;    // longest walk allowed between two visits (minutes)
    std::vector<Visit> visits;
    std::vector<Day> days;

    int t(int a, int b) const { return travel[static_cast<size_t>(a) * locs + b]; }
};

struct Stop {
    int visit;       // index into Problem::visits, or -1 for lunch
    int arrive;      // minutes
    int start;
    int end;
    int walk;        // minutes walked to get here
};

struct DayPlan {
    std::vector<Stop> stops;
    int finish = 0;  // back at the base
    int walking = 0;
    double value = 0;
};

struct Solution {
    std::vector<std::vector<int>> routes;  // visit indices per day
    double value = 0;
    int walking = 0;
    int iterations = 0;
    double ms = 0;
};

/// Times a route (a sequence of visits on a day); false if it breaks any rule.
bool schedule(const Problem& p, int day, const std::vector<int>& route, DayPlan* out = nullptr);

struct SolverOptions {
    int max_no_improve = 150;
    double time_limit_ms = 1500;
    unsigned seed = 1;
};

Solution solve(const Problem& p, const SolverOptions& o = {});

/// Greedy only (no local search, no shake): the baseline the evaluation compares against.
Solution greedy(const Problem& p);

/// Exact optimum of a single-day problem by dynamic programming over subsets (n <= 18 visits; no lunch).
Solution exact_one_day(const Problem& p);

}  // namespace atlas
