"""Events 1058, 1072 and 1073 recharge-board client tables.

I11A_RECHARGEBOARD_CONTENT_V1 B1: the board catalogue is generated from the
shipped 1.631 tables plus their gift and item expansion. Thresholds, choice
positions and rewards are content, never server constants. The source gift
vector position is the choice; 1058 rows 1 and 8 repeat the same ten gift ids,
so choices are not required to be globally unique.

Only item.lua type -1 is an acquired hero. Card and fragment items stay stack
items even when their name matches a hero. Mana and crystal are scalar currency
lines. Unknown nonzero gift fields (random drop pools included) are refused
instead of silently dropped.
"""
from __future__ import annotations

CONTRACT_ID = "I11A_RECHARGEBOARD_CONTENT_V1"
SCHEMA_VERSION = 1

ACTIVITY_IDS = (1058, 1072, 1073)
ACTIVITY_TABLES = {
    1058: "activity_petday",
    1072: "activity_new_daycharge",
    1073: "activity_new_charge",
}
EXPECTED_DAYS = {1058: 3, 1072: 7, 1073: 7}
# activity: ordered (row id, source day, threshold, choice arity)
EXPECTED_ROWS = {
    1058: ((1, 1, 300, 10), (2, 2, 980, 1), (8, 3, 300, 10)),
    1072: ((1, 0, 100, 1), (2, 0, 300, 1), (3, 0, 500, 10), (4, 0, 1000, 10), (5, 0, 1500, 10), (6, 0, 2000, 1)),
    1073: ((1, 0, 300, 10), (2, 0, 980, 1), (3, 0, 1500, 1), (4, 0, 2190, 1), (5, 0, 3690, 1),
           (6, 0, 6480, 1), (7, 0, 9480, 1), (8, 0, 11800, 1), (9, 0, 12800, 1), (10, 0, 13800, 1)),
}
THRESHOLD_COLUMN = {1058: "recharge", 1072: "charge", 1073: "charge"}
REWARD_COLUMNS = {"items", "item_nums", "mana", "crystal"}
TEXT_COLUMNS = {"id", "name", "desc"}
HERO_ITEM_TYPE = -1


def _int(value, label):
    text = "" if value is None else str(value).strip()
    if text == "":
        return 0
    try:
        return int(text)
    except ValueError:
        raise ValueError(label + " is not an integer: " + repr(value)) from None


def _pipe_ints(value, label):
    text = str(value).strip()
    if text in ("", "0"):
        return []
    parts = [part.strip() for part in text.split("|")]
    if any(part == "" for part in parts):
        raise ValueError(label + " has an empty vector element")
    try:
        return [int(part) for part in parts]
    except ValueError:
        raise ValueError(label + " is not an integer vector: " + repr(value)) from None


def _table(blobs, parse, name):
    return parse(blobs["data/tables/" + name + ".lua"].data)


def _gift_lines(gift, items):
    for column, value in gift.items():
        if column in REWARD_COLUMNS or column in TEXT_COLUMNS:
            continue
        if str(value).strip() not in ("", "0"):
            raise ValueError("gift " + str(gift.get("id")) + " carries unsupported field " + column)
    item_ids = _pipe_ints(gift.get("items"), "gift " + str(gift.get("id")) + " items")
    item_nums = _pipe_ints(gift.get("item_nums"), "gift " + str(gift.get("id")) + " item_nums")
    if not item_ids or len(item_ids) != len(item_nums):
        raise ValueError("gift " + str(gift.get("id")) + " item vector drift")
    lines = []
    for item_id, amount in zip(item_ids, item_nums):
        if item_id <= 0 or amount <= 0:
            raise ValueError("gift " + str(gift.get("id")) + " has a non-positive line")
        item = items.get(item_id)
        if item is None:
            raise ValueError("gift " + str(gift.get("id")) + " references missing item " + str(item_id))
        item_type = _int(item.get("type"), "item " + str(item_id) + " type")
        if item_type == HERO_ITEM_TYPE:
            if amount != 1:
                raise ValueError("gift " + str(gift.get("id")) + " acquires hero " + str(item_id) + " with amount " + str(amount))
            lines.append(dict(kind="hero", item_id=item_id, resource_key="", amount=1))
        else:
            lines.append(dict(kind="item", item_id=item_id, resource_key="", amount=amount))
    mana = _int(gift.get("mana"), "gift " + str(gift.get("id")) + " mana")
    crystal = _int(gift.get("crystal"), "gift " + str(gift.get("id")) + " crystal")
    if mana < 0 or crystal < 0:
        raise ValueError("gift " + str(gift.get("id")) + " has a negative currency")
    if mana > 0:
        lines.append(dict(kind="currency", item_id=0, resource_key="mana", amount=mana))
    if crystal > 0:
        lines.append(dict(kind="currency", item_id=0, resource_key="crystal", amount=crystal))
    if not lines:
        raise ValueError("gift " + str(gift.get("id")) + " has no reward line")
    return lines


def _activity_days(activity_rows, activity_id):
    row = activity_rows.get(activity_id)
    if row is None:
        raise ValueError("rechargeboard activity row missing " + str(activity_id))
    days = _int(row.get("days"), "activity " + str(activity_id) + " days")
    if days != EXPECTED_DAYS[activity_id]:
        raise ValueError("rechargeboard default days drift " + str(activity_id))
    return days


def _rows(blobs, parse, activity_id, gift_rows, items):
    table = ACTIVITY_TABLES[activity_id]
    source = _table(blobs, parse, table)
    ids = [_int(row.get("id"), table + " id") for row in source]
    if len(ids) != len(set(ids)):
        raise ValueError(table + " has duplicate row ids")
    expected = EXPECTED_ROWS[activity_id]
    if tuple(ids) != tuple(row[0] for row in expected):
        raise ValueError(table + " row id profile drift")
    rows = []
    for raw, (row_id, day, threshold, arity) in zip(source, expected):
        got_threshold = _int(raw.get(THRESHOLD_COLUMN[activity_id]), table + " " + str(row_id) + " threshold")
        got_day = _int(raw.get("day"), table + " " + str(row_id) + " day")
        if got_threshold != threshold:
            raise ValueError(table + " threshold drift at row " + str(row_id))
        if got_day != day:
            raise ValueError(table + " day drift at row " + str(row_id))
        gift_ids = _pipe_ints(raw.get("gift"), table + " " + str(row_id) + " gift")
        if len(gift_ids) != arity:
            raise ValueError(table + " choice arity drift at row " + str(row_id))
        choices = []
        for gift_id in gift_ids:
            gift = gift_rows.get(gift_id)
            if gift is None:
                raise ValueError(table + " references missing gift " + str(gift_id))
            choices.append(dict(gift_id=gift_id, lines=_gift_lines(gift, items)))
        rows.append(dict(id=row_id, day=got_day, threshold=got_threshold, choices=choices))
    return rows


def build_rechargeboard(blobs, parse, parse_items):
    activity_rows = {}
    for row in _table(blobs, parse, "activity"):
        activity_id = _int(row.get("id"), "activity id")
        if activity_id in ACTIVITY_IDS:
            activity_rows[activity_id] = row
    gift_rows = {_int(row["id"], "gift id"): row for row in _table(blobs, parse, "gift")}
    items = {_int(row["id"], "item id"): row for row in parse_items(blobs["data/tables/item.lua"].data)}
    activities = []
    for activity_id in ACTIVITY_IDS:
        default_days = _activity_days(activity_rows, activity_id)
        activities.append(dict(
            activity_id=activity_id,
            default_days=default_days,
            rows=_rows(blobs, parse, activity_id, gift_rows, items),
        ))
    return dict(schema_version=SCHEMA_VERSION, contract_id=CONTRACT_ID, activities=activities)
