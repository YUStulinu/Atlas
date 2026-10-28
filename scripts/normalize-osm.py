"""Rewrites Overpass answers so the same query always gives the same bytes.

An answer carries the moment it was made ("osm3s.timestamp_osm_base") and the server's version
("generator"): two downloads of the same dated data differ there, and nowhere else. This keeps the
elements (sorted by type and id) and the date the data is from, in one fixed layout, so a file can
be checked against its SHA-256 pin in data/osm.sha256.

    python scripts/normalize-osm.py DATE FILE...
"""

import json
import sys

ORDER = {"node": 0, "way": 1, "relation": 2}


def normalize(path: str, date: str) -> None:
    with open(path, encoding="utf-8") as f:
        data = json.load(f)
    elements = sorted(data["elements"], key=lambda e: (ORDER.get(e["type"], 3), e["id"]))
    out = {
        "version": data.get("version", 0.6),
        "date": date,
        "copyright": "The data included in this document is from www.openstreetmap.org. "
        "The data is made available under ODbL.",
        "elements": elements,
    }
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        # One element per line: small diffs, and still quick to read.
        f.write("{\n")
        for k in ("version", "date", "copyright"):
            f.write(f"{json.dumps(k)}: {json.dumps(out[k], ensure_ascii=False)},\n")
        f.write('"elements": [\n')
        for i, e in enumerate(elements):
            sep = "," if i + 1 < len(elements) else ""
            f.write(json.dumps(e, ensure_ascii=False, sort_keys=True, separators=(",", ":")) + sep + "\n")
        f.write("]\n}\n")


if __name__ == "__main__":
    if len(sys.argv) < 3:
        sys.exit(__doc__)
    for p in sys.argv[2:]:
        normalize(p, sys.argv[1])
