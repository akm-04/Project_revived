"""Event 1100 (Lucky Wheel-Solar) client tables.

I11A_EVENTS_X33_FAMILIES_V1 section 5: the immutable catalogue is generated from
the shipped wheel slots, shop rows, summon row 25 and the two dropbox pools, so
prices, rates and rewards are content of the pinned revision, never server
constants.
"""
from __future__ import annotations

ACTIVITY_ID = 1100
EXPECTED_DAYS = 7
EXPECTED_SLOTS = 14
EXPECTED_SHOP = 8
EXPECTED_NORMAL = 13
EXPECTED_RARE = 1
SUMMON_ROW = 25
TICKET_ITEM = 50005076
ESSENCE_ITEM = 200001002
NORMAL_DROPBOX = 580026
RARE_DROPBOX = 580025
RATE_STEP = 150
RATE_SCALE = 10000
SUMMON_SPECIAL = 10
RARE_SLOT = 12


def _table(blobs, parse, name):
    return parse(blobs['data/tables/' + name + '.lua'].data)


def _int(value):
    return int(str(value).strip())


def _pipe_ints(value):
    return [int(part) for part in str(value).strip().split('|')]


def build_solarwheel(blobs, parse):
    activity_row = next((row for row in _table(blobs, parse, 'activity') if _int(row['id']) == ACTIVITY_ID), None)
    if activity_row is None:
        raise ValueError('solar wheel activity row missing ' + str(ACTIVITY_ID))
    default_days = _int(activity_row['days'])
    if default_days != EXPECTED_DAYS:
        raise ValueError('solar wheel default days drift')

    slots = []
    source_slots = sorted(_table(blobs, parse, 'activity_square_turntable2'), key=lambda row: _int(row['id']))
    if len(source_slots) != EXPECTED_SLOTS:
        raise ValueError('solar wheel slot census drift')
    rare = 0
    for row in source_slots:
        slot_id = _int(row['id'])
        is_rare = _int(row['is_valua']) != 0
        if is_rare:
            rare += 1
            if slot_id != RARE_SLOT or _int(row['item_id']) != ESSENCE_ITEM or _int(row['item_numb']) != 1:
                raise ValueError('solar wheel rare slot drift')
        slots.append(dict(
            id=slot_id,
            item_id=_int(row['item_id']),
            name=str(row['name']),
            item_num=_int(row['item_numb']),
            is_rare=is_rare,
            x=_int(row['x']),
            y=_int(row['y']),
        ))
    if rare != 1 or [slot['id'] for slot in slots] != list(range(1, EXPECTED_SLOTS + 1)):
        raise ValueError('solar wheel rare slot count/id order drift')

    shop = []
    source_shop = sorted(_table(blobs, parse, 'activity_square_turntable2_shop'), key=lambda row: _int(row['id']))
    if len(source_shop) != EXPECTED_SHOP:
        raise ValueError('solar wheel shop census drift')
    for row in source_shop:
        shop.append(dict(
            id=_int(row['id']),
            item_id=_int(row['item_id']),
            item_num=_int(row['item_num']),
            vip=_int(row['vip']),
            cost=_int(row['cost']),
            times=_int(row['times']),
        ))
    if [row['id'] for row in shop] != list(range(1, EXPECTED_SHOP + 1)):
        raise ValueError('solar wheel shop id order drift')

    summon_row = next((row for row in _table(blobs, parse, 'summon') if _int(row['id']) == SUMMON_ROW), None)
    if summon_row is None:
        raise ValueError('solar wheel summon row missing')
    costs = _pipe_ints(summon_row['summon_cost'])
    counts = _pipe_ints(summon_row['summon_num'])
    if len(costs) != 4 or len(counts) != 4:
        raise ValueError('solar wheel summon vector drift')
    if _int(summon_row['dropbox']) != NORMAL_DROPBOX or _int(summon_row['super_dropbox']) != RARE_DROPBOX:
        raise ValueError('solar wheel summon dropbox drift')
    if _int(summon_row['rate_step']) != RATE_STEP or _int(summon_row['summon_special']) != SUMMON_SPECIAL:
        raise ValueError('solar wheel summon luck policy drift')
    if _int(summon_row['is_reset']) != 1:
        raise ValueError('solar wheel summon reset flag drift')

    normal_pool = _pool(_table(blobs, parse, 'dropbox'), NORMAL_DROPBOX, EXPECTED_NORMAL)
    rare_pool = _pool(_table(blobs, parse, 'dropbox'), RARE_DROPBOX, EXPECTED_RARE)
    if sum(outcome['rate'] for outcome in normal_pool) != RATE_SCALE:
        raise ValueError('solar wheel normal pool rate total drift')
    if sum(outcome['rate'] for outcome in rare_pool) != RATE_SCALE:
        raise ValueError('solar wheel rare pool rate total drift')
    if rare_pool[0]['item_id'] != ESSENCE_ITEM or rare_pool[0]['item_num'] != 1:
        raise ValueError('solar wheel rare pool essence drift')

    return dict(
        schema_version=1,
        contract_id='I11A_EVENTS_X33_FAMILIES_V1',
        policy_id='I11A_EVENT_SOLARWHEEL_POLICY_V1',
        policy_version=1,
        activity_id=ACTIVITY_ID,
        default_days=default_days,
        ticket_item_id=TICKET_ITEM,
        essence_item_id=ESSENCE_ITEM,
        slots=slots,
        normal_pool=normal_pool,
        rare_pool=rare_pool,
        shop=shop,
        summon=dict(
            costs=costs,
            counts=counts,
            normal_dropbox=NORMAL_DROPBOX,
            rare_dropbox=RARE_DROPBOX,
            rate_step=RATE_STEP,
            summon_special=SUMMON_SPECIAL,
            is_reset=True,
        ),
    )


def _pool(rows, dropbox_id, expected):
    outcomes = []
    for row in sorted(rows, key=lambda item: _int(item['id'])):
        if _int(row['dropbox_id']) != dropbox_id:
            continue
        if _int(row['roll_type']) != 1:
            raise ValueError('solar wheel dropbox ' + str(dropbox_id) + ' roll_type drift')
        outcomes.append(dict(
            id=_int(row['id']),
            item_id=_int(row['item_id']),
            item_num=_int(row['item_num']),
            rate=_int(row['drop_rate']),
        ))
    if len(outcomes) != expected:
        raise ValueError('solar wheel dropbox ' + str(dropbox_id) + ' census drift')
    return outcomes
