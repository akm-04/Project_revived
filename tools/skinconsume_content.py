"""Event 1149 (Skin Consume / hot-spring skins) client table.

I11A_EVENT_SKINCONSUME_V1 section 3: the catalogue is generated from the shipped
1.631 activity_skin_consume_set table plus its gift expansion, so prices, the
exclusion pairs, VIP gates and rewards are content, never server constants.
"""
from __future__ import annotations

from recharge_content import GIFT_EMPTY_COLUMNS

ACTIVITY_ID = 1149
EXPECTED_DAYS = 3
EXPECTED_ROWS = 3
# gift.lua columns a 1149 gift may carry; the purchase grants stack items only.
GIFT_ITEM_COLUMNS = ('items', 'item_nums')


def _table(blobs, parse, name):
    return parse(blobs['data/tables/' + name + '.lua'].data)


def _int(value):
    return int(str(value).strip())


def _pipe_ints(value):
    text = str(value).strip()
    if text in ('', '0'):
        return []
    return [int(part) for part in text.split('|')]


def _gift_items(gift):
    for column in GIFT_EMPTY_COLUMNS:
        if str(gift.get(column, '')).strip() not in ('', '0'):
            raise ValueError('skin consume gift ' + gift['id'] + ' carries ' + column + ', not stack items')
    ids = _pipe_ints(gift['items'])
    nums = _pipe_ints(gift['item_nums'])
    if not ids or len(ids) != len(nums):
        raise ValueError('skin consume gift ' + gift['id'] + ' item vector drift')
    for item_id, item_num in zip(ids, nums):
        if item_id <= 0 or item_num <= 0:
            raise ValueError('skin consume gift ' + gift['id'] + ' has a non-positive line')
    return [dict(item_id=item_id, item_num=item_num) for item_id, item_num in zip(ids, nums)]


def build_skinconsume(blobs, parse):
    activity_row = next((row for row in _table(blobs, parse, 'activity') if _int(row['id']) == ACTIVITY_ID), None)
    if activity_row is None:
        raise ValueError('skin consume activity row missing ' + str(ACTIVITY_ID))
    default_days = _int(activity_row['days'])
    if default_days != EXPECTED_DAYS:
        raise ValueError('skin consume default days drift')
    gift_rows = {_int(row['id']): row for row in _table(blobs, parse, 'gift')}
    source_rows = sorted(_table(blobs, parse, 'activity_skin_consume_set'), key=lambda row: _int(row['id']))
    if len(source_rows) != EXPECTED_ROWS:
        raise ValueError('skin consume row census drift')
    rows = []
    for row in source_rows:
        row_id = _int(row['id'])
        gift_id = _int(row['gift'])
        gift = gift_rows.get(gift_id)
        if gift is None:
            raise ValueError('skin consume row ' + str(row_id) + ' references missing gift ' + str(gift_id))
        exclude = _pipe_ints(row['exclude'])
        if row_id in exclude or any(excluded <= 0 or excluded > EXPECTED_ROWS for excluded in exclude):
            raise ValueError('skin consume row ' + str(row_id) + ' exclude drift')
        rows.append(dict(
            id=row_id,
            name=str(row['name']),
            consume=_int(row['consume']),
            exclude=exclude,
            gift_id=gift_id,
            vip_limit=_int(row['vip_limit']),
            items=_gift_items(gift),
        ))
    if [row['id'] for row in rows] != list(range(1, EXPECTED_ROWS + 1)):
        raise ValueError('skin consume id order drift')
    return dict(
        schema_version=1,
        contract_id='I11A_EVENT_SKINCONSUME_V1',
        activity_id=ACTIVITY_ID,
        default_days=default_days,
        rows=rows,
    )
