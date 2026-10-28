// OpenStreetMap opening_hours, the part of the syntax places actually use:
//   "24/7", "Mo-Fr 09:00-18:00", "Tu-Su 09:00-19:00; Mo off", "Mo,We 10:00-12:00,14:00-18:00",
//   "Apr-Oct: Mo-Su 09:00-19:00; Nov-Mar: Mo-Su 09:00-17:00", "sunrise-sunset", "PH off",
//   "Dec 24,31 10:00-14:00; Jan 01 off", "Tu-Fr 17:30-19:30, Su 11:30-13:30", "19:00-26:00", "17:30+".
// Later rules override earlier ones for the days they name (the spec's rule). Anything outside this
// subset makes the whole value "unknown": the planner then assumes daytime hours and says so.
#pragma once

#include <optional>
#include <string>
#include <vector>

namespace atlas {

struct Interval {
    int open, close;  // minutes from midnight; close may exceed 1440 (after midnight)
};

struct Date {
    int year, month, day;  // month 1-12
    int weekday() const;   // 0 = Monday
};

class OpeningHours {
public:
    /// Parses a value; nullopt if it uses syntax outside the supported subset.
    static std::optional<OpeningHours> parse(const std::string& text);
    /// The open intervals on a date.
    std::vector<Interval> on(const Date& d) const;
    bool always_open() const { return always_; }

private:
    struct Rule {
        unsigned months = 0xFFF;           // bit m-1
        unsigned days = 0x7F;              // bit 0 = Monday
        unsigned long long dates = 0;      // specific days of the month (bit d), 0 = any ("Dec 24,31")
        std::vector<Interval> times;
        bool off = false;
        bool additive = false;             // ", Su 10:00-12:00": adds to the day instead of replacing it
    };
    std::vector<Rule> rules_;
    bool always_ = false;
};

}  // namespace atlas
