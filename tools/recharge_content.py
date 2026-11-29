"""Events 1102 (Mi Zhu's Treasure Bowl) and 1103 (Goddess Strategy Path) client tables.

I11A_EVENT_RECHARGE_V1 section 2: the recharge-board catalogue is generated from the
shipped 1.631 tables plus their gift expansion, so thresholds and rewards are content,
never server constants (the 1.164.0 client ships different thresholds for the same rows).
"""
from __future__ import annotations

ACTIVITY_IDS = 1102, 1103
# gift.lua columns a recharge-board gift may carry; the boards grant stack items only.
GIFT_ITEM_COLUMNS = ('items', 'item_nums')
GIFT_EMPTY_COLUMNS = ('drops', 'crystal', 'mana', 'energy', 'vip_exp', 'arena_coin', 'march_coin', 'lucky_coin',
                      'friendship_coin', 'skin_fragment', 'summon_id', 'summon_init_time', 'equip', 'exp', 'badge',
                      'soul', 'vip', 'ex_badge', 'tutor_coin', 'skin_coin', 'spirit_energy')
EXPECTED_ROWS = {1102: (13, 7, 6), 1103: (14, 5, 9)}
EXPECTED_DAYS = {1102: 2, 1103: 3}


def _table(blobs, parse, name):
    return parse(blobs['data/tables/' + name + '.lua'].data)


def _int(value):
    return int(str(value).strip())


def _pipe_ints(value):
    text = str(value).strip()
    if text in ('', '0'):
        return []
    return [int(part) for part in text.split('|')]


def _gift_items(row):
    for column in GIFT_EMPTY_COLUMNS:
        if str(row.get(column, '')).strip() not in ('', '0'):
            raise ValueError('recharge gift ' + row['id'] + ' carries ' + column + ', not stack items')
    ids = _pipe_ints(row['items'])
    nums = _pipe_ints(row['item_nums'])
    if not ids or len(ids) != len(nums):
        raise ValueError('recharge gift ' + row['id'] + ' item vector drift')
    for item_id, item_num in zip(ids, nums):
        if item_id <= 0 or item_num <= 0:
            raise ValueError('recharge gift ' + row['id'] + ' has a non-positive line')
    return [dict(item_id=item_id, item_num=item_num) for item_id, item_num in zip(ids, nums)]


def _catalog_rows(blobs, parse, table, gift_rows):
    rows = []
    for row in sorted(_table(blobs, parse, table), key=lambda row: _int(row['id'])):
        gift_id = _int(row['gift'])
        gift = gift_rows.get(gift_id)
        if gift is None:
            raise ValueError(table + ' references missing gift ' + str(gift_id))
        rows.append(dict(
            id=_int(row['id']),
            type=_int(row['type']),
            threshold=_int(row['recharge']),
            point=_int(row.get('get_point') or 0),
            gift_id=gift_id,
            items=_gift_items(gift),
        ))
    return rows


def _check_activity(activity_id, rows):
    expected_rows, expected_first, expected_second = EXPECTED_ROWS[activity_id]
    if len(rows) != expected_rows:
        raise ValueError('recharge row census drift ' + str(activity_id))
    counts = {1: 0, 2: 0}
    last_threshold = {1: 0, 2: 0}
    for row in rows:
        if row['type'] not in counts:
            raise ValueError('recharge row type drift ' + str(activity_id))
        if row['threshold'] <= last_threshold[row['type']]:
            raise ValueError('recharge threshold order drift ' + str(activity_id))
        last_threshold[row['type']] = row['threshold']
        counts[row['type']] += 1
    if counts[1] != expected_first or counts[2] != expected_second:
        raise ValueError('recharge type census drift ' + str(activity_id))


def build_recharge(blobs, parse):
    gift_rows = {_int(row['id']): row for row in _table(blobs, parse, 'gift')}
    activities = []
    for activity_id in ACTIVITY_IDS:
        activity_row = next((row for row in _table(blobs, parse, 'activity') if _int(row['id']) == activity_id), None)
        if activity_row is None:
            raise ValueError('recharge activity row missing ' + str(activity_id))
        default_days = _int(activity_row['days'])
        if default_days != EXPECTED_DAYS[activity_id]:
            raise ValueError('recharge default days drift ' + str(activity_id))
        table = 'activity_mizhu_treasure' if activity_id == 1102 else 'activity_goddess_strategy'
        rows = _catalog_rows(blobs, parse, table, gift_rows)
        _check_activity(activity_id, rows)
        activities.append(dict(activity_id=activity_id, default_days=default_days, rows=rows))
    return dict(schema_version=1, contract_id='I11A_EVENT_RECHARGE_V1', activities=activities)
