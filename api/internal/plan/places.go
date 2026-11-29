package plan

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

type Place struct {
	ID           int     `json:"id"`
	OSM          string  `json:"osm"`
	Name         string  `json:"name"`
	NameEn       string  `json:"name_en"`
	Lat          float64 `json:"lat"`
	Lon          float64 `json:"lon"`
	Kind         string  `json:"kind"`
	Category     string  `json:"category"`
	Indoor       bool    `json:"indoor"`
	Value        float64 `json:"value"`
	VisitMinutes int     `json:"visit_minutes"`
	Hours        string  `json:"hours"`
	HoursKnown   bool    `json:"hours_known"`
	Fee          string  `json:"fee"`
	Wikidata     string  `json:"wikidata"`
	Website      string  `json:"website"`
	Languages    int     `json:"languages"`
}

type City struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Timezone string     `json:"timezone"`
	BBox     [4]float64 `json:"bbox"`
	Center   [2]float64 `json:"center"`
	Places   []Place    `json:"-"`
}

// LoadCities reads data/cities.json and each built city's places.
func LoadCities(dataDir string) (map[string]*City, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, "cities.json"))
	if err != nil {
		return nil, err
	}
	var raw map[string]*City
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	out := map[string]*City{}
	for id, c := range raw {
		c.ID = id
		pb, err := os.ReadFile(filepath.Join(dataDir, "cities", id+".places.json"))
		if err != nil {
			continue // not built yet
		}
		if err := json.Unmarshal(pb, &c.Places); err != nil {
			return nil, fmt.Errorf("%s places: %w", id, err)
		}
		out[id] = c
	}
	return out, nil
}

// fold lowercases and removes accents and punctuation: "Basilica di San Pietro" ~ "basilica di san pietro".
func fold(s string) string {
	var b strings.Builder
	// Letters NFD does not split: "Sacré-Cœur" ~ "sacre coeur", "Straße" ~ "strasse".
	s = strings.NewReplacer("œ", "oe", "Œ", "oe", "æ", "ae", "Æ", "ae", "ß", "ss").Replace(s)
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// Well-known names travellers use that OSM spells differently.
var aliases = map[string]string{
	"colosseum":                "colosseo",
	"coliseum":                 "colosseo",
	"vatican museums":          "musei vaticani",
	"muzeele vaticanului":      "musei vaticani",
	"st peter s":               "basilica di san pietro",
	"saint peter s":            "basilica di san pietro",
	"st peters basilica":       "basilica di san pietro",
	"bazilica sf petru":        "basilica di san pietro",
	"trevi fountain":           "fontana di trevi",
	"fantana di trevi":         "fontana di trevi",
	"pantheon":                 "pantheon",
	"spanish steps":            "scalinata della trinita dei monti",
	"forum":                    "forum romanum",
	"roman forum":              "forum romanum",
	"forumul roman":            "forum romanum",
	"palace of the parliament": "palatul parlamentului",
	"casa poporului":           "palatul parlamentului",
	"romanian athenaeum":       "ateneul roman",
	"gradina cismigiu":         "parcul cismigiu",
	// The other prepared cities: the English names travellers use for the main sights.
	"louvre":                    "musee du louvre",
	"louvre museum":             "musee du louvre",
	"notre dame":                "cathedrale notre dame de paris",
	"notre dame de paris":       "cathedrale notre dame de paris",
	"notre dame cathedral":      "cathedrale notre dame de paris",
	"sacre coeur":               "basilique du sacre coeur",
	"sagrada familia":           "basilica de la sagrada familia",
	"barcelona cathedral":       "catedral de la santa creu i santa eulalia",
	"st stephen s cathedral":    "stephansdom",
	"saint stephen s cathedral": "stephansdom",
	"st stephens cathedral":     "stephansdom",
	"duomo":                     "cattedrale di santa maria del fiore",
	"florence cathedral":        "cattedrale di santa maria del fiore",
	"duomo di firenze":          "cattedrale di santa maria del fiore",
	"accademia":                 "galleria dell accademia",
	"accademia gallery":         "galleria dell accademia",
	"holocaust memorial":        "denkmal fur die ermordeten juden europas",
	"thyssen museum":            "museo thyssen bornemisza",
	"thyssen bornemisza museum": "museo thyssen bornemisza",
	"st vitus cathedral":        "katedrala svateho vita vaclava a vojtecha",
	"saint vitus cathedral":     "katedrala svateho vita vaclava a vojtecha",
}

// Find matches a name as a person writes it to the city's best-matching place: exact (folded)
// name or English name first, then all words contained, the most valuable first.
func (c *City) Find(name string) *Place {
	if p := c.find(fold(name)); p != nil {
		return p
	}
	// Romanian adds the article to the name: "Pantheonul" (-> Pantheon), "Ateneului" (-> Ateneul).
	for _, sufs := range [][]string{{"ului", "ul"}, {"ui"}, {"lui"}} {
		words := strings.Fields(fold(name))
		changed := false
		for i, w := range words {
			for _, suf := range sufs {
				if len(w) > len(suf)+3 && strings.HasSuffix(w, suf) {
					words[i], changed = strings.TrimSuffix(w, suf), true
					break
				}
			}
		}
		if changed {
			if p := c.find(strings.Join(words, " ")); p != nil {
				return p
			}
		}
	}
	return nil
}

func (c *City) find(q string) *Place {
	if a, ok := aliases[q]; ok {
		q = a
	}
	if q == "" {
		return nil
	}
	var best *Place
	score := 0.0
	words := strings.Fields(q)
	for i := range c.Places {
		p := &c.Places[i]
		n, e := fold(p.Name), fold(p.NameEn)
		s := 0.0
		switch {
		case n == q || e == q:
			s = 1000
		case containsAll(n, words) || containsAll(e, words):
			// The closer in length the name that matched, the better ("Forum Romanum" over "Santi
			// Luca e Martina al Foro Romano" for "foro romano"... when both contain the words).
			extra := math.Inf(1)
			if containsAll(n, words) {
				extra = math.Abs(float64(len(n) - len(q)))
			}
			if containsAll(e, words) {
				extra = math.Min(extra, math.Abs(float64(len(e)-len(q))))
			}
			s = 100 - extra*0.5
		default:
			continue
		}
		s += p.Value
		if p.Kind == "food" {
			s -= 50
		}
		if s > score {
			score, best = s, p
		}
	}
	return best
}

func containsAll(hay string, words []string) bool {
	if hay == "" {
		return false
	}
	hw := " " + hay + " "
	for _, w := range words {
		if !strings.Contains(hw, " "+w+" ") {
			return false
		}
	}
	return true
}

// metres between two points
func distance(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371008.8
	d := math.Pi / 180
	dlat, dlon := (lat2-lat1)*d, (lon2-lon1)*d
	h := math.Sin(dlat/2)*math.Sin(dlat/2) + math.Cos(lat1*d)*math.Cos(lat2*d)*math.Sin(dlon/2)*math.Sin(dlon/2)
	return 2 * R * math.Asin(math.Sqrt(h))
}
