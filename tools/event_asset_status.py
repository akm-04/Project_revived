#!/usr/bin/env python3
"""Write internal/content/events/asset_status.json from the x43 event asset summary.

The operator Events page shows "assets x of y" per activity from this file
(OPERATOR_GUI_REDESIGN_G39_G46.md, G40). Regenerate after an asset publish:
  .toolchain/bin/python3 -B work/asset_experimental/x43-event-asset-gaps/event_asset_gaps.py
  .toolchain/bin/python3 -B work/backend_i11a/tools/event_asset_status.py <EVENT_ASSET_SUMMARY.csv>
"""
import csv
import json
import sys
from pathlib import Path

OUTPUT = Path(__file__).resolve().parent.parent / "internal/content/events/asset_status.json"


def build(summary_path):
    activities = {}
    with open(summary_path, newline="", encoding="utf-8") as handle:
        for row in csv.DictReader(handle):
            counts = {key: int(row[key]) for key in ("referenced", "on_device", "apk", "accepted_unpublished", "missing", "dynamic")}
            activities[row["id"]] = {
                "referenced": counts["referenced"],
                "available": counts["on_device"] + counts["apk"],
                "needs_publish": counts["accepted_unpublished"],
                "missing": counts["missing"],
                "dynamic": counts["dynamic"],
                "verdict": row["verdict"],
            }
    return {"source": "x43 event_asset_gaps EVENT_ASSET_SUMMARY.csv", "activities": dict(sorted(activities.items(), key=lambda item: int(item[0])))}


def main(argv):
    if len(argv) != 2:
        print(__doc__)
        return 2
    document = build(argv[1])
    for entry in document["activities"].values():
        assert entry["available"] + entry["needs_publish"] + entry["missing"] <= entry["referenced"] + entry["dynamic"]
    OUTPUT.write_text(json.dumps(document, indent=1, ensure_ascii=False) + "\n", encoding="utf-8")
    print(f"wrote {OUTPUT} ({len(document['activities'])} activities)")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
