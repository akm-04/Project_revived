"""Event 1200 (account seven-day login) client table.

I11A_EVENTS_WAVE_E1_V1 section 2.3: the seven login rows come from
activity_seven_day.lua and their rewards from gift.lua plus item.lua
expansion. The source row id is the login day; the gift id is content, never a
server constant. Only item.lua type -1 is an acquired hero.
"""
from __future__ import annotations

from sevenlogin_content import _gift_lines


def _int(value):
    return int(str(value).strip())

ACTIVITY_ID = 1200
DAY_COUNT = 7
EXPECTED_GIFT_IDS = tuple(range(91199131, 91199138))
HERO_DAY = 6


def build_newsevenlogin(blobs, parse, parse_items):
    gift_rows = {_int(row["id"]): row for row in parse(blobs["data/tables/gift.lua"].data)}
    items = {_int(row["id"]): row for row in parse_items(blobs["data/tables/item.lua"].data)}
    source = parse(blobs["data/tables/activity_seven_day.lua"].data)
    ids = [_int(row.get("id")) for row in source]
    if len(ids) != DAY_COUNT or tuple(ids) != tuple(range(1, DAY_COUNT + 1)):
        raise ValueError("activity_seven_day row id profile drift")
    rows = []
    for raw, day in zip(source, ids):
        gift_id = _int(raw.get("award_gift_id"))
        if gift_id != EXPECTED_GIFT_IDS[day - 1]:
            raise ValueError("activity_seven_day gift drift at day " + str(day))
        gift = gift_rows.get(gift_id)
        if gift is None:
            raise ValueError("activity_seven_day references missing gift " + str(gift_id))
        lines = _gift_lines(gift, items)
        heroes = [line for line in lines if line["kind"] == "hero"]
        if (day == HERO_DAY) != (len(heroes) == 1):
            raise ValueError("activity_seven_day hero profile drift at day " + str(day))
        rows.append(dict(day=day, gift_id=gift_id, lines=lines))
    return dict(
        schema_version=1,
        contract_id="I11A_EVENTS_WAVE_E1_V1",
        activity_id=ACTIVITY_ID,
        rows=rows,
    )
