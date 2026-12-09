"""Event 1042 Launch Carnival (Open Service) client table.

I11A_EVENTS_WAVE_E1_V1 section 2.4: the 105 activity_openserver rows are
content of the pinned revision, not server constants. The row id is the client
task id (day, label, sequence); its reward is the gift row expanded through
item.lua. The builder refuses any gift field this event does not model.
"""
from __future__ import annotations

CONTRACT_ID = "I11A_EVENTS_WAVE_E1_V1"
SCHEMA_VERSION = 1

ACTIVITY_ID = 1042
EXPECTED_ROWS = 105
EXPECTED_DAYS = 7
TYPE_COUNT = 15
GIFT_COLUMNS = {"items", "item_nums", "mana", "crystal", "arena_coin"}
TEXT_COLUMNS = {"id", "desc"}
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


def _gift_lines(gift, items):
    gift_id = _int(gift.get("id"), "gift id")
    for column, value in gift.items():
        if column in GIFT_COLUMNS or column in TEXT_COLUMNS:
            continue
        if str(value).strip() not in ("", "0"):
            raise ValueError("gift " + str(gift_id) + " carries unsupported field " + column)
    item_ids = _pipe_ints(gift.get("items"), "gift " + str(gift_id) + " items")
    item_nums = _pipe_ints(gift.get("item_nums"), "gift " + str(gift_id) + " item_nums")
    if bool(item_ids) != bool(item_nums) or len(item_ids) != len(item_nums):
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
    arena_coin = _int(gift.get("arena_coin"), "gift " + str(gift_id) + " arena_coin")
    if min(mana, crystal, arena_coin) < 0:
        raise ValueError("gift " + str(gift_id) + " has a negative currency")
    if mana > 0:
        lines.append(dict(kind="currency", item_id=0, resource_key="mana", amount=mana))
    if crystal > 0:
        lines.append(dict(kind="currency", item_id=0, resource_key="crystal", amount=crystal))
    if arena_coin > 0:
        lines.append(dict(kind="currency", item_id=0, resource_key="arena_coin", amount=arena_coin))
    if not lines:
        raise ValueError("gift " + str(gift_id) + " has no reward line")
    return lines


def _rows(blobs, parse, gift_rows, items):
    source = parse(blobs["data/tables/activity_openserver.lua"].data)
    if len(source) != EXPECTED_ROWS:
        raise ValueError("activity_openserver row count " + str(len(source)))
    rows = []
    seen = set()
    for raw in source:
        task_id = _int(raw.get("id"), "activity_openserver id")
        kind = _int(raw.get("type"), "activity_openserver " + str(task_id) + " type")
        condition = _int(raw.get("condition"), "activity_openserver " + str(task_id) + " condition")
        start = _int(raw.get("start"), "activity_openserver " + str(task_id) + " start")
        over = _int(raw.get("over"), "activity_openserver " + str(task_id) + " over")
        gift_id = _int(raw.get("reward"), "activity_openserver " + str(task_id) + " reward")
        day = task_id // 1000
        if task_id <= 0 or day < 1 or day > EXPECTED_DAYS or kind < 1 or kind > TYPE_COUNT:
            raise ValueError("activity_openserver id/type out of range: " + str(task_id))
        if condition <= 0 or start < 1 or over < start or over > EXPECTED_DAYS or gift_id <= 0:
            raise ValueError("activity_openserver " + str(task_id) + " field out of range")
        if task_id in seen:
            raise ValueError("duplicate activity_openserver id " + str(task_id))
        seen.add(task_id)
        gift = gift_rows.get(gift_id)
        if gift is None:
            raise ValueError("activity_openserver references missing gift " + str(gift_id))
        rows.append(dict(
            id=task_id,
            type=kind,
            condition=condition,
            day=day,
            start_day=start,
            end_day=over,
            gift_id=gift_id,
            lines=_gift_lines(gift, items),
        ))
    by_type = {kind: 0 for kind in range(1, TYPE_COUNT + 1)}
    by_day = {day: 0 for day in range(1, EXPECTED_DAYS + 1)}
    for row in rows:
        by_type[row["type"]] += 1
        by_day[row["day"]] += 1
    if any(count != EXPECTED_DAYS for count in by_type.values()):
        raise ValueError("activity_openserver type census drift")
    if any(count != TYPE_COUNT for count in by_day.values()):
        raise ValueError("activity_openserver day census drift")
    return rows


def build_openservice(blobs, parse, parse_items):
    gift_rows = {_int(row["id"], "gift id"): row for row in parse(blobs["data/tables/gift.lua"].data)}
    items = {_int(row["id"], "item id"): row for row in parse_items(blobs["data/tables/item.lua"].data)}
    return dict(
        schema_version=SCHEMA_VERSION,
        contract_id=CONTRACT_ID,
        activity_id=ACTIVITY_ID,
        rows=_rows(blobs, parse, gift_rows, items),
    )