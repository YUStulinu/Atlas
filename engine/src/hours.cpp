#include "hours.hpp"

#include <algorithm>
#include <cctype>
#include <cstring>

namespace atlas {

int Date::weekday() const {
    // Sakamoto's method; 0 = Sunday, shifted to 0 = Monday.
    static const int t[] = {0, 3, 2, 5, 0, 3, 5, 1, 4, 6, 2, 4};
    int y = year - (month < 3);
    int w = (y + y / 4 - y / 100 + y / 400 + t[month - 1] + day) % 7;
    return (w + 6) % 7;
}

namespace {

const char* kDays[] = {"mo", "tu", "we", "th", "fr", "sa", "su"};
const char* kMonths[] = {"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"};

struct Cursor {
    std::string s;
    size_t i = 0;
    void space() {
        while (i < s.size() && s[i] == ' ') ++i;
    }
    bool eat(const char* w) {
        space();
        size_t n = std::strlen(w);
        if (s.compare(i, n, w) == 0) {
            i += n;
            return true;
        }
        return false;
    }
    bool done() {
        space();
        return i >= s.size();
    }
    bool digit(size_t k) const { return k < s.size() && std::isdigit(static_cast<unsigned char>(s[k])); }
    int word(const char* const* list, int count, int len) {
        space();
        for (int k = 0; k < count; ++k)
            if (s.compare(i, len, list[k]) == 0 && (i + len >= s.size() || !std::isalpha(static_cast<unsigned char>(s[i + len])))) {
                i += len;
                return k;
            }
        return -1;
    }
    int number() {
        space();
        if (!digit(i)) return -1;
        int v = 0;
        while (digit(i)) v = v * 10 + (s[i++] - '0');
        return v;
    }
    // "9:30", "09:30", "26:00" (past midnight), "sunrise", "sunset".
    int time() {
        space();
        if (eat("sunrise")) return 7 * 60;  // without coordinates and a date: a typical European day
        if (eat("sunset")) return 19 * 60;
        size_t at = i;
        int h = number();
        if (h < 0 || h > 48 || i >= s.size() || s[i] != ':') {
            i = at;
            return -1;
        }
        ++i;
        if (!digit(i) || !digit(i + 1)) {
            i = at;
            return -1;
        }
        int m = (s[i] - '0') * 10 + (s[i + 1] - '0');
        i += 2;
        if (m > 59) {
            i = at;
            return -1;
        }
        return h * 60 + m;
    }
};

// "Mo-Fr,Su" -> bits
bool day_list(Cursor& c, unsigned& out) {
    out = 0;
    do {
        int a = c.word(kDays, 7, 2);
        if (a < 0) return false;
        int b = a;
        if (c.eat("-")) {
            b = c.word(kDays, 7, 2);
            if (b < 0) return false;
        }
        for (int d = a;; d = (d + 1) % 7) {
            out |= 1u << d;
            if (d == b) break;
        }
    } while (c.eat(","));
    return true;
}

// A day group after a comma ("..., Su 11:00-13:00") starts here?
bool next_is_days(Cursor& c) {
    size_t at = c.i;
    bool yes = c.word(kDays, 7, 2) >= 0;
    c.i = at;
    return yes;
}

}  // namespace

std::optional<OpeningHours> OpeningHours::parse(const std::string& text) {
    std::string lower;
    for (char ch : text) lower += static_cast<char>(std::tolower(static_cast<unsigned char>(ch)));
    OpeningHours oh;
    // Rules are separated by ";" (and the "||" fallback, treated the same).
    std::vector<std::string> parts;
    std::string cur;
    for (size_t i = 0; i < lower.size(); ++i) {
        if (lower[i] == ';' || (lower[i] == '|' && i + 1 < lower.size() && lower[i + 1] == '|')) {
            parts.push_back(cur);
            cur.clear();
            if (lower[i] == '|') ++i;
        } else {
            cur += lower[i];
        }
    }
    parts.push_back(cur);
    for (auto& part : parts) {
        Cursor c{part, 0};
        if (c.done()) continue;
        if (c.eat("24/7")) {
            if (!c.done()) return std::nullopt;
            oh.rules_.push_back({0xFFF, 0x7F, {}, {{0, 1440}}, false, false});
            continue;
        }
        // Public holidays: we do not know the calendar, so "PH ..." rules are skipped; "PH," before
        // a day list is dropped.
        {
            size_t at = c.i;
            if (c.eat("ph")) {
                if (!c.eat(",")) continue;
            } else {
                c.i = at;
            }
        }
        bool additive = false;
        for (;;) {
            Rule r;
            r.additive = additive;
            // Months: "Apr-Oct:" or specific dates "Dec 24,31" / "Apr 18-20" / "Jan 01".
            {
                size_t at = c.i;
                int m = c.word(kMonths, 12, 3);
                if (m >= 0) {
                    size_t at2 = c.i;
                    int d = c.number();
                    if (d >= 1 && d <= 31) {
                        // Specific dates in month m.
                        r.months = 1u << m;
                        unsigned long long dm = 0;
                        int a = d;
                        for (;;) {
                            int b = a;
                            if (c.eat("-")) {
                                b = c.number();
                                if (b < a || b > 31) return std::nullopt;
                            }
                            for (int x = a; x <= b; ++x) dm |= 1ull << x;
                            size_t at3 = c.i;
                            if (c.eat(",")) {
                                int nx = c.number();
                                if (nx >= 1 && nx <= 31 && !(c.i < c.s.size() && c.s[c.i] == ':')) {
                                    a = nx;
                                    continue;
                                }
                            }
                            c.i = at3;
                            break;
                        }
                        r.dates = dm;
                    } else {
                        c.i = at2;
                        unsigned months = 1u << m;
                        int b = m;
                        if (c.eat("-")) {
                            b = c.word(kMonths, 12, 3);
                            if (b < 0) return std::nullopt;
                            months = 0;
                            for (int x = m;; x = (x + 1) % 12) {
                                months |= 1u << x;
                                if (x == b) break;
                            }
                        }
                        while (c.eat(",")) {
                            int x = c.word(kMonths, 12, 3);
                            if (x < 0) return std::nullopt;
                            months |= 1u << x;
                        }
                        r.months = months;
                        c.eat(":");
                    }
                } else {
                    c.i = at;
                }
            }
            // Optional days (", PH" after them is ignored).
            {
                size_t at = c.i;
                unsigned days;
                if (day_list(c, days)) {
                    r.days = days;
                    size_t at2 = c.i;
                    if (!(c.eat(",") && c.eat("ph"))) c.i = at2;
                } else {
                    c.i = at;
                }
            }
            if (c.eat("off") || c.eat("closed")) {
                r.off = true;
            } else if (c.eat("open")) {
                r.times.push_back({0, 1440});
            } else {
                // Times: "09:00-13:00,14:00-18:00", "17:30+" (open end: until midnight).
                do {
                    int a = c.time();
                    if (a < 0) return std::nullopt;
                    int b;
                    if (c.eat("+")) b = 1440;
                    else {
                        if (!c.eat("-")) return std::nullopt;
                        b = c.time();
                        if (b < 0) return std::nullopt;
                    }
                    if (b <= a) b += 1440;  // past midnight
                    r.times.push_back({a, b});
                    size_t at = c.i;
                    if (!c.eat(",")) break;
                    if (next_is_days(c)) {
                        c.i = at;
                        break;
                    }
                    c.i = at;
                    c.eat(",");
                } while (true);
            }
            oh.rules_.push_back(r);
            // ", Su 10:00-12:00": another group of the same rule, added to the days it names;
            // ", Dec 25 off": another rule written with a comma instead of a semicolon.
            size_t at = c.i;
            if (c.eat(",")) {
                if (next_is_days(c)) {
                    additive = true;
                    continue;
                }
                size_t at2 = c.i;
                bool month = c.word(kMonths, 12, 3) >= 0;
                c.i = at2;
                if (month) {
                    additive = false;
                    continue;
                }
            }
            c.i = at;
            break;
        }
        if (!c.done()) return std::nullopt;
    }
    if (oh.rules_.empty()) return std::nullopt;
    const Rule& f = oh.rules_[0];
    oh.always_ = oh.rules_.size() == 1 && f.days == 0x7F && f.months == 0xFFF && !f.dates && !f.off && f.times.size() == 1 &&
                 f.times[0].open == 0 && f.times[0].close >= 1440;
    return oh;
}

std::vector<Interval> OpeningHours::on(const Date& d) const {
    std::vector<Interval> out;
    bool set = false;
    for (const Rule& r : rules_) {
        if (!(r.months & (1u << (d.month - 1))) || !(r.days & (1u << d.weekday()))) continue;
        if (r.dates && !(r.dates & (1ull << d.day))) continue;
        // A later rule for the same day replaces the earlier one; an additive group adds to it.
        if (r.additive && !r.off) out.insert(out.end(), r.times.begin(), r.times.end());
        else out = r.off ? std::vector<Interval>{} : r.times;
        set = true;
    }
    if (!set) return {};
    std::sort(out.begin(), out.end(), [](const Interval& a, const Interval& b) { return a.open < b.open; });
    return out;
}

}  // namespace atlas
