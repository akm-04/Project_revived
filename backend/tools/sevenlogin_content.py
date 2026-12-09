"""Event 1003 New Server Seven-Day Login client table.

I11A_EVENT_SEVENLOGIN_V1: the seven login rows come from activity_week.lua and
their rewards from gift.lua plus item.lua expansion. The source row id is the
login day; the gift id is content, never a server constant. Only item.lua type
-1 is an acquired hero. Days 2-7 carry exactly 88 crystal, day 1 none, and only
day 3 grants a hero (the shipped 1.631 table). Unknown nonzero gift fields are
refused instead of silently dropped.
"""
from __future__ import annotations

CONTRACT_ID = "I11A_EVENT_SEVENLOGIN_V1"
SCHEMA_VERSION = 1

ACTIVITY_ID = 1003
DAY_COUNT = 7
EXPECTED_GIFT_IDS = tuple(range(90001005, 90001012))
REWARD_COLUMNS = {"items", "item_nums", "mana", "crystal"}
TEXT_COLUMNS = {"id", "desc"}
HERO_ITEM_TYPE = -1
DAY_ROW_COLUMNS = {"gift_tip", "gift_icon", "glow_item"}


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


def _gift_lines(gift, items):
    gift_id = _int(gift.get("id"), "gift id")
    for column, value in gift.items():
        if column in REWARD_COLUMNS or column in TEXT_COLUMNS:
            continue
        if str(value).strip() not in ("", "0"):
            raise ValueError("gift " + str(gift_id) + " carries unsupported field " + column)
    item_ids = _pipe_ints(gift.get("items"), "gift " + str(gift_id) + " items")
    item_nums = _pipe_ints(gift.get("item_nums"), "gift " + str(gift_id) + " item_nums")
    if not item_ids or len(item_ids) != len(item_nums):
        raise ValueError("gift " + str(gift_id) + " item vector drift")
    lines = []
    for item_id, amount in zip(item_ids, item_nums):
        if item_id <= 0 or amount <= 0:
            raise ValueError("gift " + str(gift_id) + " has a non-positive line")
        item = items.get(item_id)
        if item is None:
            raise ValueError("gift " + str(gift_id) + " references missing item " + str(item_id))
        item_type = _int(item.get("type"), "item " + str(item_id) + " type")
        if item_type == HERO_ITEM_TYPE:
            if amount != 1:
                raise ValueError("gift " + str(gift_id) + " acquires hero " + str(item_id) + " with amount " + str(amount))
            lines.append(dict(kind="hero", item_id=item_id, resource_key="", amount=1))
        else:
            lines.append(dict(kind="item", item_id=item_id, resource_key="", amount=amount))
    mana = _int(gift.get("mana"), "gift " + str(gift_id) + " mana")
    crystal = _int(gift.get("crystal"), "gift " + str(gift_id) + " crystal")
    if mana < 0 or crystal < 0:
        raise ValueError("gift " + str(gift_id) + " has a negative currency")
    if mana > 0:
        lines.append(dict(kind="currency", item_id=0, resource_key="mana", amount=mana))
    if crystal > 0:
        lines.append(dict(kind="currency", item_id=0, resource_key="crystal", amount=crystal))
    if not lines:
        raise ValueError("gift " + str(gift_id) + " has no reward line")
    return lines


def _day_rows(blobs, parse, gift_rows, items):
    source = parse(blobs["data/tables/activity_week.lua"].data)
    ids = [_int(row.get("id"), "activity_week id") for row in source]
    if len(ids) != DAY_COUNT or tuple(ids) != tuple(range(1, DAY_COUNT + 1)):
        raise ValueError("activity_week row id profile drift")
    rows = []
    for raw, day in zip(source, ids):
        gift_id = _int(raw.get("gift"), "activity_week " + str(day) + " gift")
        if gift_id != EXPECTED_GIFT_IDS[day - 1]:
            raise ValueError("activity_week gift drift at day " + str(day))
        for column in DAY_ROW_COLUMNS:
            if str(raw.get(column, "")).strip() not in ("", "0"):
                raise ValueError("activity_week " + str(day) + " carries unsupported field " + column)
        gift = gift_rows.get(gift_id)
        if gift is None:
            raise ValueError("activity_week references missing gift " + str(gift_id))
        lines = _gift_lines(gift, items)
        crystals = [line for line in lines if line["kind"] == "currency" and line["resource_key"] == "crystal"]
        if day == 1 and crystals:
            raise ValueError("day 1 must not grant crystal")
        if day > 1 and (len(crystals) != 1 or crystals[0]["amount"] != 88):
            raise ValueError("day " + str(day) + " crystal profile drift")
        heroes = [line for line in lines if line["kind"] == "hero"]
        if (day == 3) != (len(heroes) == 1):
            raise ValueError("day " + str(day) + " hero profile drift")
        rows.append(dict(day=day, gift_id=gift_id, lines=lines))
    return rows


def build_sevenlogin(blobs, parse, parse_items):
    gift_rows = {_int(row["id"], "gift id"): row for row in parse(blobs["data/tables/gift.lua"].data)}
    items = {_int(row["id"], "item id"): row for row in parse_items(blobs["data/tables/item.lua"].data)}
    return dict(
        schema_version=SCHEMA_VERSION,
        contract_id=CONTRACT_ID,
        activity_id=ACTIVITY_ID,
        rows=_day_rows(blobs, parse, gift_rows, items),
    )
