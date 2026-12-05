"""Event 1057 (Pet Gift) client tables.

I11A_EVENTS_X33_FAMILIES_V1 section 4: the catalogue is generated from the
shipped activity_petgift table plus its gift expansion and the two random drop
groups, so prices, VIP gates, limits, fixed rewards and drop weights are
content of the pinned revision, never server constants.
"""
from __future__ import annotations

from recharge_content import GIFT_EMPTY_COLUMNS

ACTIVITY_ID = 1057
EXPECTED_DAYS = 7
EXPECTED_ROWS = 18
DROP_GROUP_PET_ESSENCE = 9999122
DROP_GROUP_PET_GEAR = 9999128
RATE_TOTAL = 10000
# A pet-gift row may only carry fixed stack items, mana and one drop group.
GIFT_DENIED_COLUMNS = tuple(column for column in GIFT_EMPTY_COLUMNS if column not in ('drops', 'mana'))


def _table(blobs, parse, name):
    return parse(blobs['data/tables/' + name + '.lua'].data)


def _int(value):
    return int(str(value).strip())


def _pipe_ints(value):
    text = str(value).strip()
    if text in ('', '0'):
        return []
    return [int(part) for part in text.split('|')]


def _gift_lines(gift, item_ids):
    for column in GIFT_DENIED_COLUMNS:
        if str(gift.get(column, '')).strip() not in ('', '0'):
            raise ValueError('pet gift ' + gift['id'] + ' carries ' + column)
    ids = _pipe_ints(gift['items'])
    nums = _pipe_ints(gift['item_nums'])
    if len(ids) != len(nums):
        raise ValueError('pet gift ' + gift['id'] + ' item vector drift')
    items = []
    for item_id, item_num in zip(ids, nums):
        if item_id not in item_ids:
            raise ValueError('pet gift ' + gift['id'] + ' references unknown item ' + str(item_id))
        if item_id <= 0 or item_num <= 0:
            raise ValueError('pet gift ' + gift['id'] + ' has a non-positive line')
        items.append(dict(item_id=item_id, item_num=item_num))
    return items, _int(gift['mana'])


def _drop_group(rows, group_id, item_ids):
    entries = []
    for row in rows:
        if _int(row['dropbox_id']) != group_id:
            continue
        item_id = _int(row['item_id'])
        item_num = _int(row['item_num'])
        rate = _int(row['drop_rate'])
        if item_id not in item_ids:
            raise ValueError('drop group ' + str(group_id) + ' references unknown item ' + str(item_id))
        if item_id <= 0 or item_num <= 0 or rate <= 0:
            raise ValueError('drop group ' + str(group_id) + ' has a non-positive entry')
        entries.append(dict(item_id=item_id, item_num=item_num, rate=rate))
    if not entries or sum(entry['rate'] for entry in entries) != RATE_TOTAL:
        raise ValueError('drop group ' + str(group_id) + ' weight drift')
    return dict(group_id=group_id, entries=entries)


def build_petgift(blobs, parse, parse_item):
    activity_row = next((row for row in _table(blobs, parse, 'activity') if _int(row['id']) == ACTIVITY_ID), None)
    if activity_row is None:
        raise ValueError('pet gift activity row missing ' + str(ACTIVITY_ID))
    default_days = _int(activity_row['days'])
    if default_days != EXPECTED_DAYS:
        raise ValueError('pet gift default days drift')
    item_ids = {_int(row['id']) for row in parse_item(blobs['data/tables/item.lua'].data)}
    gift_rows = {_int(row['id']): row for row in _table(blobs, parse, 'gift')}
    dropbox_rows = _table(blobs, parse, 'dropbox')
    source_rows = sorted(_table(blobs, parse, 'activity_petgift'), key=lambda row: _int(row['id']))
    if len(source_rows) != EXPECTED_ROWS:
        raise ValueError('pet gift row census drift')
    rows = []
    groups = []
    for row in source_rows:
        row_id = _int(row['id'])
        gift_id = _int(row['gift_id'])
        gift = gift_rows.get(gift_id)
        if gift is None:
            raise ValueError('pet gift row ' + str(row_id) + ' references missing gift ' + str(gift_id))
        items, mana = _gift_lines(gift, item_ids)
        group_id = _int(gift['drops']) if str(gift['drops']).strip() not in ('', '0') else 0
        if group_id:
            groups.append(_drop_group(dropbox_rows, group_id, item_ids))
        expanded = dict(
            id=row_id,
            gift_id=gift_id,
            discount_price=_int(row['discount_price']),
            vip_req=_int(row['vip']),
            limit=_int(row['buy_limit']),
        )
        if items:
            expanded['items'] = items
        if mana:
            expanded['mana'] = mana
        if group_id:
            expanded['drop_group_id'] = group_id
        rows.append(expanded)
    if [row['id'] for row in rows] != list(range(1, EXPECTED_ROWS + 1)):
        raise ValueError('pet gift id order drift')
    if [group['group_id'] for group in groups] != [DROP_GROUP_PET_ESSENCE, DROP_GROUP_PET_GEAR]:
        raise ValueError('pet gift drop group census drift')
    if rows[0].get('drop_group_id') != DROP_GROUP_PET_ESSENCE or rows[1].get('drop_group_id') != DROP_GROUP_PET_GEAR:
        raise ValueError('pet gift rows 1 and 2 drop groups drift')
    return dict(
        schema_version=1,
        contract_id='I11A_EVENTS_X33_FAMILIES_V1',
        activity_id=ACTIVITY_ID,
        default_days=default_days,
        rows=rows,
        drop_groups=groups,
    )
