package plan

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // time zones without the system's database (Windows)
)

// ICS writes the itinerary as an iCalendar file: one event per visit and per lunch, in UTC (every
// calendar program reads it the same way).
func ICS(it *Itinerary, city *City) (string, error) {
	loc, err := time.LoadLocation(city.Timezone)
	if err != nil {
		return "", err
	}
	esc := func(s string) string {
		r := strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\n", `\n`)
		return r.Replace(s)
	}
	var b strings.Builder
	w := func(s string) { b.WriteString(s + "\r\n") }
	w("BEGIN:VCALENDAR")
	w("VERSION:2.0")
	w("PRODID:-//Atlas//Trip planner//EN")
	w("CALSCALE:GREGORIAN")
	w("X-WR-CALNAME:" + esc("Atlas — "+city.Name))
	stamp := time.Now().UTC().Format("20060102T150405Z")
	for di, d := range it.Days {
		for si, s := range d.Stops {
			start, err1 := time.ParseInLocation("2006-01-02 15:04", d.Date+" "+s.Stop.Start, loc)
			end, err2 := time.ParseInLocation("2006-01-02 15:04", d.Date+" "+s.Stop.End, loc)
			if err1 != nil || err2 != nil {
				continue
			}
			title, where := s.Name, s.Name
			desc := ""
			if s.Lunch {
				title = "Lunch"
				if s.Restaurant != nil {
					title += " — " + s.Restaurant.Name
					where = s.Restaurant.Name
				}
			} else {
				if s.WalkMinutes > 0 {
					desc = fmt.Sprintf("%d minutes on foot from the previous stop.", s.WalkMinutes)
				}
				if s.Hours != "" {
					desc += " Opening hours: " + s.Hours + "."
				}
			}
			w("BEGIN:VEVENT")
			w(fmt.Sprintf("UID:%s-%d-%d@atlas", it.ID, di, si))
			w("DTSTAMP:" + stamp)
			w("DTSTART:" + start.UTC().Format("20060102T150405Z"))
			w("DTEND:" + end.UTC().Format("20060102T150405Z"))
			w("SUMMARY:" + esc(title))
			if where != "" {
				w("LOCATION:" + esc(where))
			}
			if !s.Lunch {
				w(fmt.Sprintf("GEO:%.6f;%.6f", s.Lat, s.Lon))
			}
			if strings.TrimSpace(desc) != "" {
				w("DESCRIPTION:" + esc(strings.TrimSpace(desc)))
			}
			w("END:VEVENT")
		}
	}
	w("END:VCALENDAR")
	return b.String(), nil
}
