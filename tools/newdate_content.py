"""Events 1107 and 1126 (partner-dating seven-day logins) client tables.

I11A_EVENTS_WAVE_E1_V1 section 2.3: the catalogue is generated from the shipped
activity_week_new / activity_week_new2 rows, their gift expansion, the
activity.lua row profile and the presenting-partner / rechoose misc keys. The
selected partner, the rechoose price and every reward line are content of the
pinned revision, never server constants.
"""
from __future__ import annotations

from sevenlogin_content import REWARD_COLUMNS, TEXT_COLUMNS


def _int(value):
    return int(str(value).strip())


def _pipe_ints(value):
    text = str(value).strip()
    if text in ("", "0"):
        return []
    return [int(part) for part in text.split("|")]

ACTIVITY_IDS = (1107, 1126)
DAY_COUNT = 7
EXPECTED_GIFT_IDS = {
    1107: tuple(range(90001650, 90001657)),
    1126: tuple(range(90001723, 90001730)),
}
EXPECTED_SCROLL = {
    1107: (0, 0, 0, 0, 0, 0, 0),
    1126: (0, 0, -1, 10, 20, 20, 50),
}
PARTNER_KEY = {
    1107: "activity_week_present_partner",
    1126: "activity_week2_present_partner",
}
EXPECTED_PARTNERS = {
    1107: (10001018, 10001015, 10001017, 10001014, 10001009, 10001038),
    1126: (10001012, 10001027, 10001017, 10001014, 10001025, 10001066),
}
GIFT_TABLE = {1107: "activity_week_new", 1126: "activity_week_new2"}


def _gift_lines_or_empty(gift, items):
    """Expand one table gift; 1107 day 7 ships an empty gift and is allowed."""
    for column, value in gift.items():
        if column in REWARD_COLUMNS or column in TEXT_COLUMNS:
            continue
        if str(value).strip() not in ("", "0"):
            raise ValueError("gift " + gift["id"] + " carries unsupported field " + column)
    item_ids = _pipe_ints(gift.get("items"))
    item_nums = _pipe_ints(gift.get("item_nums"))
    mana = _int(gift.get("mana"))
    crystal = _int(gift.get("crystal"))
    if not item_ids and not mana and not crystal:
        return []
    lines = []
    if len(item_ids) != len(item_nums):
        raise ValueError("gift " + gift["id"] + " item vector drift")
    for item_id, amount in zip(item_ids, item_nums):
        if item_id <= 0 or amount <= 0:
            raise ValueError("gift " + gift["id"] + " has a non-positive line")
        item = items.get(item_id)
        if item is None:
            raise ValueError("gift " + gift["id"] + " references missing item " + str(item_id))
        if _int(item.get("type")) == -1:
            if amount != 1:
                raise ValueError("gift " + gift["id"] + " acquires hero " + str(item_id) + " with amount " + str(amount))
            lines.append(dict(kind="hero", item_id=item_id, resource_key="", amount=1))
        else:
            lines.append(dict(kind="item", item_id=item_id, resource_key="", amount=amount))
    if mana > 0:
        lines.append(dict(kind="currency", item_id=0, resource_key="mana", amount=mana))
    if crystal > 0:
        lines.append(dict(kind="currency", item_id=0, resource_key="crystal", amount=crystal))
    return lines


def _misc(blobs, parse):
    return {row["key"]: row.get("value", "") for row in parse(blobs["data/tables/misc.lua"].data)}


def build_newdate(blobs, parse, parse_items):
    gift_rows = {_int(row["id"]): row for row in parse(blobs["data/tables/gift.lua"].data)}
    items = {_int(row["id"]): row for row in parse_items(blobs["data/tables/item.lua"].data)}
    activity_rows = {_int(row["id"]): row for row in parse(blobs["data/tables/activity.lua"].data)}
    misc = _misc(blobs, parse)
    rechoose_cost = _int(misc.get("activity_week_rechoose_cost", "0"))
    activities = []
    for activity_id in ACTIVITY_IDS:
        activity_row = activity_rows.get(activity_id)
        if activity_row is None:
            raise ValueError("dating activity row missing " + str(activity_id))
        if _int(activity_row["days"]) != -1 or _int(activity_row["level_req"]) != 1:
            raise ValueError("dating activity profile drift " + str(activity_id))
        partners = _pipe_ints(misc.get(PARTNER_KEY[activity_id], ""))
        if tuple(partners) != EXPECTED_PARTNERS[activity_id]:
            raise ValueError("dating partner list drift " + str(activity_id))
        source = sorted(parse(blobs["data/tables/" + GIFT_TABLE[activity_id] + ".lua"].data), key=lambda row: _int(row["id"]))
        if [_int(row["id"]) for row in source] != list(range(1, DAY_COUNT + 1)):
            raise ValueError("dating row id profile drift " + str(activity_id))
        rows = []
        for raw, day in zip(source, range(1, DAY_COUNT + 1)):
            gift_id = _int(raw["gift"])
            if gift_id != EXPECTED_GIFT_IDS[activity_id][day - 1]:
                raise ValueError("dating gift drift " + str(activity_id) + " day " + str(day))
            scroll = _int(raw["scroll_num"]) if activity_id == 1126 else 0
            if scroll != EXPECTED_SCROLL[activity_id][day - 1]:
                raise ValueError("dating scroll drift " + str(activity_id) + " day " + str(day))
            gift = gift_rows.get(gift_id)
            if gift is None:
                raise ValueError("dating gift missing " + str(gift_id))
            lines = _gift_lines_or_empty(gift, items)
            if not lines and not (activity_id == 1107 and day == DAY_COUNT):
                raise ValueError("dating gift " + str(gift_id) + " has no reward line")
            rows.append(dict(day=day, gift_id=gift_id, scroll_num=scroll, lines=lines))
        cost = rechoose_cost if activity_id == 1107 else 0
        activities.append(dict(
            activity_id=activity_id,
            default_days=-1,
            rechoose_cost=cost,
            present_partners=list(partners),
            rows=rows,
        ))
    return dict(
        schema_version=1,
        contract_id="I11A_EVENTS_WAVE_E1_V1",
        activities=activities,
    )
