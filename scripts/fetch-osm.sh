#!/usr/bin/env bash
# Downloads a city's OpenStreetMap data as it was on a fixed date (Overpass "attic" queries), so the
# same command always gives the same data: the walkable street network and the places worth visiting.
#   scripts/fetch-osm.sh <city>|all          (the cities of data/cities.json)
# The city's bounding box (data/cities.json) is fetched in tiles of 0.02 degrees (a dated query over a
# whole city times out on the public servers), politely, one at a time. Ways crossing tile borders
# come twice; the engine merges them by id. Each answer is normalised (scripts/normalize-osm.py)
# and checked against data/osm.sha256.
# The data is © OpenStreetMap contributors, under the ODbL.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
out="$root/data/osm"
mkdir -p "$out"
DATE="2026-10-01T00:00:00Z"
UA="Atlas/0.1 (https://github.com/YUStulinu/Atlas)"
SERVERS=("https://maps.mail.ru/osm/tools/overpass/api/interpreter" "https://overpass-api.de/api/interpreter" "https://overpass.private.coffee/api/interpreter")
# A Python that runs (on Windows "python3" may be the Store's placeholder, which only prints a hint).
PY=""
for c in python3 python; do
  if "$c" -c "" >/dev/null 2>&1; then PY="$c"; break; fi
done
[ -n "$PY" ] || { echo "Python 3 is needed" >&2; exit 1; }

known() { grep -q "  $1\$" "$root/data/osm.sha256" 2>/dev/null; }
check() { (cd "$out" && grep "  $1\$" "$root/data/osm.sha256" | sha256sum -c - >/dev/null 2>&1); }

query() { # file query
  local f="$1"
  if [ -f "$out/$f" ] && known "$f" && check "$f"; then return; fi
  local wait=15
  for attempt in 1 2 3 4 5 6; do
    for s in "${SERVERS[@]}"; do
      if curl -fsS -A "$UA" --data-urlencode "data=$2" "$s" -o "$out/$f.part" 2>/dev/null && head -c 300 "$out/$f.part" | grep -q '"elements"' \
         && ! tail -c 2000 "$out/$f.part" | grep -q '"remark"'; then
        # The answer carries the moment it was made and the server's version: drop them (and sort
        # the elements), so the same dated query always gives the same bytes.
        "$PY" "$root/scripts/normalize-osm.py" "$DATE" "$out/$f.part"
        mv "$out/$f.part" "$out/$f"
        if known "$f"; then
          check "$f" || { echo "checksum mismatch: $f (the servers returned different data)" >&2; exit 1; }
        else
          # First download: pin it (the file is then checked on every later run).
          (cd "$out" && sha256sum "$f" | sed 's/ \*/  /') | tee -a "$root/data/osm.sha256"
        fi
        sleep 5
        return
      fi
    done
    echo "  $f: servers busy, retrying in ${wait}s" >&2
    sleep "$wait"
    wait=$((wait * 2))
  done
  echo "could not fetch $f" >&2
  exit 1
}

city() {
  read -r s w n e < <("$PY" -c "import json,sys; print(*json.load(open(sys.argv[1]))[sys.argv[2]]['bbox'])" "$root/data/cities.json" "$1")
  local tiles; tiles="$("$PY" -c "
import sys
s,w,n,e=map(float,sys.argv[1:5]); st=0.02
i=0; lat=s
while lat < n-1e-9:
    lon=w; j=0
    while lon < e-1e-9:
        print(f'{i}_{j} {lat:.3f},{lon:.3f},{min(lat+st,n):.3f},{min(lon+st,e):.3f}'); lon+=st; j+=1
    lat+=st; i+=1
" "$s" "$w" "$n" "$e")"
  local count; count=$(echo "$tiles" | wc -l)
  local k=0
  while read -r id box; do
    k=$((k + 1))
    echo "$1: tile $k/$count"
    # Ways a person may walk: no motorways, no private or foot=no; nodes only as coordinates.
    query "$1-streets-$id.json" "[out:json][timeout:900][date:\"$DATE\"];
way[highway][highway!~\"^(motorway|motorway_link|trunk|trunk_link|construction|proposed|raceway|bus_guideway|busway|abandoned|platform)$\"][access!~\"^(private|no)$\"][foot!~\"^(no|private)$\"]($box)->.w;
.w out body qt;
node(w.w);
out skel qt;"
    # Places worth a visit, with their opening hours, fees and links; restaurants and cafés for lunch.
    query "$1-places-$id.json" "[out:json][timeout:900][date:\"$DATE\"];
(
  nwr[tourism~\"^(museum|attraction|gallery|viewpoint|zoo|aquarium|theme_park)$\"][name]($box);
  nwr[historic~\"^(monument|memorial|castle|ruins|archaeological_site|church|palace|city_gate|fort|tower|building)$\"][name]($box);
  nwr[amenity=place_of_worship][name][wikidata]($box);
  nwr[leisure~\"^(park|garden)$\"][name]($box);
  nwr[amenity~\"^(restaurant|cafe)$\"][name]($box);
);
out center tags qt;"
  done <<< "$tiles"
}

case "${1:-all}" in
  all) for c in $("$PY" -c "import json,sys; sys.stdout.write(' '.join(json.load(open(sys.argv[1]))))" "$root/data/cities.json"); do city "$c"; done ;;
  *) city "$1" ;;
esac
echo "OpenStreetMap data in $out"
