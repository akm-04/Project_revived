"""Wave E2 recharge and spend reward client tables (T0068 Leaf A).

I11A_EVENTS_WAVE_E2_V1 section 1: the tier catalogue is compiled from the stock
1.631 tables in the pinned archive. Thresholds and gift ids are content, never
server constants. Activity 1131 reads activity_consume2 through
Activity1131.lua:62 even though its activity.lua row names
ActivityConsumeTable_kr; src_64 ships no ActivityConsumeTable_kr wrapper, so the
table the window actually reads wins. Activity 1035 has no tier table: its one
gift comes from the activity.lua row and its 980-diamond threshold is the
client literal Activities.lua:3.
"""
from __future__ import annotations

CONTRACT_ID = "I11A_EVENTS_WAVE_E2_V1"
SCHEMA_VERSION = 1

# activity_id, source table, kind, spend/charge resource, default days, tier count
ACTIVITIES = (
    (1022, "activity_charge", "charge", "crystal", 3, 5),
    (1208, "activity_charge2", "charge", "crystal", 7, 10),
    (1023, "activity_consume", "spend", "crystal", 3, 5),
    (1131, "activity_consume2", "spend", "crystal", 3, 10),
    (1209, "activity_consume2", "spend", "crystal", 7, 10),
    (1224, "activity_consume_item", "spend", "item:50001317", 3, 7),
    (1074, "activity_new_consume", "spend", "crystal", 7, 7),
)
CUMULATIVE_ACTIVITY_ID = 1035
CUMULATIVE_THRESHOLD = 980
CUMULATIVE_GIFT_ID = 90001067
CUMULATIVE_DAYS = -1
THRESHOLD_COLUMNS = ("recharge", "consume")


def _int(value, label):
    text = "" if value is None else str(value).strip()
    if text == "":
        raise ValueError(label + " is empty")
    try:
        number = int(text)
    except ValueError:
        raise ValueError(label + " is not an integer: " + repr(value)) from None
    return number


def _activity_rows(activity_rows):
    rows = {}
    for row in activity_rows:
        rows[_int(row.get("id"), "activity id")] = row
    return rows


def _validate_activity(row, activity_id, default_days):
    if row is None:
        raise ValueError("activity row missing " + str(activity_id))
    days = _int(row.get("days"), "activity " + str(activity_id) + " days")
    if days != default_days:
        raise ValueError("wave e2 default days drift " + str(activity_id))


def build_wavee2(blobs, parse, activity_rows):
    rows_by_id = _activity_rows(activity_rows)
    activities = []
    for activity_id, table, kind, resource, default_days, tier_count in ACTIVITIES:
        _validate_activity(rows_by_id.get(activity_id), activity_id, default_days)
        source = parse(blobs["data/tables/" + table + ".lua"].data)
        tiers = []
        for index, row in enumerate(source, start=1):
            row_id = _int(row.get("id"), table + " id")
            if row_id != index:
                raise ValueError(table + " row ids are not contiguous from 1")
            threshold = None
            for column in THRESHOLD_COLUMNS:
                if column in row:
                    threshold = _int(row.get(column), table + " threshold")
                    break
            if threshold is None or threshold <= 0:
                raise ValueError(table + " row " + str(row_id) + " has no threshold")
            gift_id = _int(row.get("gift"), table + " gift")
            if gift_id <= 0:
                raise ValueError(table + " row " + str(row_id) + " has no gift")
            tiers.append(dict(id=row_id, threshold=threshold, gift_id=gift_id))
        if len(tiers) != tier_count:
            raise ValueError(table + " tier count drift")
        activities.append(dict(activity_id=activity_id, source_table=table, kind=kind,
                               resource=resource, default_days=default_days, tiers=tiers))
    cumulative = rows_by_id.get(CUMULATIVE_ACTIVITY_ID)
    _validate_activity(cumulative, CUMULATIVE_ACTIVITY_ID, CUMULATIVE_DAYS)
    if _int(cumulative.get("gift"), "activity 1035 gift") != CUMULATIVE_GIFT_ID:
        raise ValueError("activity 1035 gift drift")
    activities.append(dict(activity_id=CUMULATIVE_ACTIVITY_ID, source_table="activity",
                           kind="lifetime_charge", resource="crystal", default_days=CUMULATIVE_DAYS,
                           tiers=[dict(id=1, threshold=CUMULATIVE_THRESHOLD, gift_id=CUMULATIVE_GIFT_ID)]))
    return dict(schema_version=SCHEMA_VERSION, contract_id=CONTRACT_ID, activities=activities)
