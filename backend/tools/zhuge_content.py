"""Event 1109 (KongMing's Forest) client tables; I11A_EVENT_ZHUGE_V1 §1."""
from __future__ import annotations

import re

ACTIVITY_ID = 1109
DEFAULT_DAYS = 9
LEVEL_REQUIREMENT = 10

SHOP_ITEM_OVERLAY_ID = 30
SHOP_ITEM_OVERLAY_GIFT = 90009206
SHOP_ITEM_OVERLAY_PRICE = 3
SHOP_ITEM_OVERLAY_ITEM = 60001129
SHOP_ITEM_OVERLAY_NUM = 10

MISC_KEYS = (
    'activity_zhuge_skip_1', 'activity_zhuge_skip_2', 'zhuge_block_max_num', 'zhuge_block_min_num',
    'zhuge_box_part_item', 'zhuge_forest_bag_max_num', 'zhuge_forest_cost', 'zhuge_forest_helper_cost',
    'zhuge_forest_helper_pet_cost', 'zhuge_forest_map_param1', 'zhuge_forest_map_param2',
    'zhuge_forest_partner_num', 'zhuge_forest_pet_num', 'zhuge_forest_sweep_base_num',
    'zhuge_forest_sweep_gift', 'zhuge_forest_sweep_gift1', 'zhuge_forest_sweep_gift2',
    'zhuge_forest_sweep_gift3', 'zhuge_max_energy', 'zhuge_note_charge', 'zhuge_recover_energy',
    'zhuge_recover_energy_cost', 'zhuge_recover_energy_item', 'zhuge_teleport_battle',
    'zhuge_teleport_gift', 'zhuge_teleport_hp', 'zhuge_teleport_item', 'zhuge_teleport_max_damage',
)

STRING_RE = re.compile(r'"((?:[^"\\]|\\.)*)"')


def _int(value):
    return int(str(value or '0').strip() or '0')


def _pipe_ints(value):
    text = str(value or '').strip()
    if text in ('', '0'):
        return []
    return [int(part) for part in text.split('|')]


def _table(blobs, parse, name):
    return parse(blobs['data/tables/' + name + '.lua'].data)


def _positional_rows(blobs, name):
    """Rows as value lists for a generated table whose header has duplicate or empty keys."""
    text = blobs['data/tables/' + name + '.lua'].data.decode('utf-8-sig')
    match = re.search(r'rows\s*=\s*\{(.*)\}\s*\}\s*$', text, re.S)
    if not match:
        raise ValueError(name + ' rows block missing')
    out = []
    for block in re.finditer(r'\{(.*?)\n\t\t\}', match.group(1), re.S):
        out.append([_unescape(value) for value in STRING_RE.findall(block.group(1))])
    return out


def _unescape(value):
    return value.replace('\\"', '"').replace('\\\\', '\\')


def _gift_row(row):
    items = []
    item_ids = _pipe_ints(row.get('items'))
    item_nums = _pipe_ints(row.get('item_nums'))
    if len(item_ids) != len(item_nums):
        raise ValueError('zhuge gift item vector drift ' + row['id'])
    for item_id, item_num in zip(item_ids, item_nums):
        items.append(dict(item_id=item_id, item_num=item_num))
    return dict(id=_int(row['id']), items=items, drops=_int(row.get('drops')))


def build_zhuge(blobs, parse, parse_indexed, indexed_field):
    partners = []
    keys, partner_rows = parse_indexed(blobs['data/tables/partner.lua'].data)
    sx_ids = set()
    for base_id, values in partner_rows.items():
        if indexed_field(keys, values, 'is_sx', row_id=base_id) == '1':
            sx_ids.add(int(base_id))
    for row in _table(blobs, parse, 'zhuge_partner'):
        base_id = _int(row['id'])
        partners.append(dict(id=base_id, awaken_id=_int(row['awaken_table_id']),
                             skill_id=_int(row['zhuge_skill']), sx=base_id in sx_ids))
    partners.sort(key=lambda row: row['id'])
    if len(partners) != 216:
        raise ValueError('zhuge partner census drift')

    pets = []
    for row in _table(blobs, parse, 'zhuge_pet'):
        pets.append(dict(id=_int(row['id']), awaken_id=_int(row['awaken_table_id'])))
    pets.sort(key=lambda row: row['id'])
    if len(pets) != 16:
        raise ValueError('zhuge pet census drift')

    skills = []
    for row in _table(blobs, parse, 'zhuge_skill'):
        skills.append(dict(id=_int(row['id']), type=_int(row['type']), num=_int(row['num'])))
    skills.sort(key=lambda row: row['id'])
    if len(skills) != 14:
        raise ValueError('zhuge skill census drift')

    block = None
    for row in _table(blobs, parse, 'zhuge_block_point'):
        block = dict(range=_int(row['range']), points=_pipe_ints(row['point']), rates=_pipe_ints(row['rate']))
    if block is None or len(block['points']) != 7 or len(block['rates']) != 7:
        raise ValueError('zhuge block point drift')

    maze_events = []
    for row in _table(blobs, parse, 'zhuge_maze_event'):
        dialogs = _pipe_ints(row['dialog'])
        if len(dialogs) != 2:
            raise ValueError('zhuge maze event dialog pair drift')
        maze_events.append(dict(id=_int(row['id']), rate=_int(row['rate']), dialogs=dialogs))
    maze_events.sort(key=lambda row: row['id'])
    if len(maze_events) != 36 or sum(row['rate'] for row in maze_events) != 10000:
        raise ValueError('zhuge maze event census drift')

    dialogs = []
    for row in _table(blobs, parse, 'zhuge_event_dialog'):
        dialogs.append(dict(id=_int(row['id']), next=_pipe_ints(row['next']),
                            coin_rates=_pipe_ints(row['coin_rate']), result_type=_int(row['result_type']),
                            result_num=_int(row['result_num']), skill_type=_int(row['skill_type'])))
    dialogs.sort(key=lambda row: row['id'])
    dialog_ids = {row['id'] for row in dialogs}
    if len(dialogs) != 115:
        raise ValueError('zhuge event dialog census drift')
    for event in maze_events:
        for dialog_id in event['dialogs']:
            if dialog_id not in dialog_ids:
                raise ValueError('zhuge maze event dialog missing ' + str(dialog_id))
    for row in dialogs:
        branch = row['next'] and row['next'][0] != -1
        if branch and len(row['next']) != len(row['coin_rates']):
            raise ValueError('zhuge event dialog branch vector drift ' + str(row['id']))
        for next_id in row['next']:
            if next_id != -1 and next_id not in dialog_ids:
                raise ValueError('zhuge event dialog next missing ' + str(next_id))

    notes = []
    for row in _table(blobs, parse, 'zhuge_note'):
        notes.append(dict(id=_int(row['id']), type=_int(row['type']), rate=_int(row['rate']),
                          gift_ids=_pipe_ints(row['gift'])))
    notes.sort(key=lambda row: row['id'])
    if len(notes) != 96:
        raise ValueError('zhuge note census drift')

    note_missions = []
    for row in _table(blobs, parse, 'zhuge_note_mission'):
        req = _pipe_ints(row['req'])
        if len(req) != DEFAULT_DAYS:
            raise ValueError('zhuge note mission day columns ' + row['id'])
        note_missions.append(dict(id=_int(row['id']), req=req, is_add_up=_int(row['is_add_up']) == 1))
    note_missions.sort(key=lambda row: row['id'])
    if len(note_missions) != 10:
        raise ValueError('zhuge note mission census drift')

    shop = []
    for row in _table(blobs, parse, 'zhuge_shop'):
        shop.append(dict(id=_int(row['id']), cost=_int(row['cost']), types=_pipe_ints(row['type']),
                         values=[str(value) for value in str(row['value']).split('|')]))
    shop.sort(key=lambda row: row['id'])
    if len(shop) != 6:
        raise ValueError('zhuge shop census drift')

    shop_items = []
    for values in _positional_rows(blobs, 'zhuge_shop_item'):
        if len(values) < 8:
            raise ValueError('zhuge shop item row too short')
        shop_items.append(dict(id=_int(values[0]), gift_id=_int(values[2]), price=_int(values[3]),
                               buy_limit=_int(values[4]), type=_int(values[5]), condition=_int(values[6] or 0)))
    shop_items.sort(key=lambda row: row['id'])
    if len(shop_items) != 29:
        raise ValueError('zhuge shop item census drift')

    # §7 owner overlay: the Azure Shard exchange gains row 30, 10 x Dot of
    # Bamboo Stick for 3 shards, no condition, unlimited. The client draws the
    # row from its own table, so the same row ships as a silent OTA table patch.
    shop_item_overlay = dict(id=SHOP_ITEM_OVERLAY_ID, gift_id=SHOP_ITEM_OVERLAY_GIFT,
                             price=SHOP_ITEM_OVERLAY_PRICE, buy_limit=-1, type=1, condition=0)
    shop_items.append(shop_item_overlay)

    sweep_events = []
    for row in _table(blobs, parse, 'zhuge_sweep_event'):
        sweep_events.append(dict(id=_int(row['id']), type=_int(row['type']), rate=_int(row['rate']),
                                 is_obtain_item=_int(row['is_obtain_item']) == 1))
    sweep_events.sort(key=lambda row: row['id'])
    if len(sweep_events) != 14:
        raise ValueError('zhuge sweep event census drift')

    sweep_costs = []
    for row in _table(blobs, parse, 'zhuge_sweep_explore_cost'):
        sweep_costs.append(dict(id=_int(row['id']), range=_int(row['range']), cost=_int(row['cost'])))
    sweep_costs.sort(key=lambda row: row['id'])
    if len(sweep_costs) != 7:
        raise ValueError('zhuge sweep cost census drift')

    summons = []
    for row in _table(blobs, parse, 'summon'):
        kind = _int(row['id'])
        if kind not in (26, 27, 32):
            continue
        summons.append(dict(type=kind, name=row['backup'], cost_type=_int(row['cost_type']),
                            summon_item=_int(row['summon_item']), summon_nums=_pipe_ints(row['summon_num']),
                            normal_pool=_int(row['dropbox']), super_pool=_int(row['super_dropbox']),
                            special_pool=_int(row['special_dropbox']), rate_step=_int(row['rate_step'])))
    summons.sort(key=lambda row: row['type'])
    if [row['type'] for row in summons] != [26, 27, 32]:
        raise ValueError('zhuge summon census drift')

    misc = {}
    for row in _table(blobs, parse, 'misc'):
        if row['key'] in MISC_KEYS:
            misc[row['key']] = str(row['value'])
    for key in MISC_KEYS:
        if key not in misc:
            raise ValueError('zhuge misc key missing ' + key)
    if misc['zhuge_max_energy'] != '30' or misc['zhuge_recover_energy'] != '20' or misc['zhuge_block_min_num'] != '40' or misc['zhuge_block_max_num'] != '40':
        raise ValueError('zhuge daily counter drift')

    activity_row = next(row for row in _table(blobs, parse, 'activity') if _int(row['id']) == ACTIVITY_ID)
    if _int(activity_row['days']) != DEFAULT_DAYS or _int(activity_row['level_req']) != LEVEL_REQUIREMENT:
        raise ValueError('zhuge activity row drift')

    gift_rows = {_int(row['id']): row for row in _table(blobs, parse, 'gift')}
    referenced_gifts = set()
    for note in notes:
        referenced_gifts.update(note['gift_ids'])
    for key in ('zhuge_forest_sweep_gift', 'zhuge_forest_sweep_gift1', 'zhuge_forest_sweep_gift2', 'zhuge_forest_sweep_gift3', 'zhuge_teleport_gift'):
        referenced_gifts.add(_int(misc[key]))
    for item in shop_items:
        if item['gift_id'] != SHOP_ITEM_OVERLAY_GIFT:
            referenced_gifts.add(item['gift_id'])
    for dialog in dialogs:
        if dialog['result_type'] == 4:
            referenced_gifts.add(dialog['result_num'])
    gifts = []
    for gift_id in sorted(referenced_gifts):
        row = gift_rows.get(gift_id)
        if row is None:
            raise ValueError('zhuge gift missing ' + str(gift_id))
        gifts.append(_gift_row(row))
    gifts.append(dict(id=SHOP_ITEM_OVERLAY_GIFT,
                      items=[dict(item_id=SHOP_ITEM_OVERLAY_ITEM, item_num=SHOP_ITEM_OVERLAY_NUM)], drops=0))
    gifts.sort(key=lambda gift: gift['id'])

    dropbox_rows = _table(blobs, parse, 'dropbox')
    by_dropbox = {}
    for row in dropbox_rows:
        by_dropbox.setdefault(_int(row['dropbox_id']), []).append(row)
    referenced_dropboxes = set()
    for summon in summons:
        referenced_dropboxes.update((summon['normal_pool'], summon['super_pool']))
    for gift in gifts:
        if gift['drops']:
            referenced_dropboxes.add(gift['drops'])
    dropboxes = {}
    for dropbox_id in sorted(referenced_dropboxes):
        rows = sorted(by_dropbox.get(dropbox_id, []), key=lambda row: _int(row['id']))
        if not rows:
            raise ValueError('zhuge dropbox missing ' + str(dropbox_id))
        dropboxes[str(dropbox_id)] = [dict(id=_int(row['id']), item_id=_int(row['item_id']),
                                          item_num=_int(row['item_num']), rate=_int(row['drop_rate'])) for row in rows]

    # §7 owner overlay: Dot of Bamboo Stick joins the white-I normal pool at a
    # 30% share. weight = round(base total x 3/7) makes it 30% of the new pool.
    overlay_pool = 580032
    base_total = sum(row['rate'] for row in dropboxes[str(overlay_pool)])
    overlay_weight = round(base_total * 3 / 7)
    overlays = [dict(dropbox=overlay_pool, item_id=60001129, item_num=3, weight=overlay_weight, base_total=base_total)]
    next_id = max(row['id'] for row in dropboxes[str(overlay_pool)]) + 1
    dropboxes[str(overlay_pool)].append(dict(id=next_id, item_id=60001129, item_num=3, rate=overlay_weight))

    return dict(
        schema_version=1,
        contract_id='I11A_EVENT_ZHUGE_V1',
        policy_id='I11A_EVENT_ZHUGE_POLICY_V1',
        policy_version=1,
        activity_id=ACTIVITY_ID,
        default_days=DEFAULT_DAYS,
        level_requirement=LEVEL_REQUIREMENT,
        partners=partners,
        pets=pets,
        skills=skills,
        block=block,
        maze_events=maze_events,
        dialogs=dialogs,
        notes=notes,
        note_missions=note_missions,
        shop=shop,
        shop_items=shop_items,
        shop_item_overlays=[shop_item_overlay],
        sweep_events=sweep_events,
        sweep_costs=sweep_costs,
        summons=summons,
        misc=misc,
        gifts=gifts,
        dropboxes=dropboxes,
        box_overlays=overlays,
    )
