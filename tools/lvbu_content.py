"""Event 1083 (Kratos/Lvbu festival) client tables; I11A_EVENT_LVBU_V1 §1."""
from __future__ import annotations

ACTIVITY_ID = 1083
CAMPAIGN_NODES = 55
SHOP_ITEM_ROWS = 23
EXCHANGE_ROWS = 14
MILESTONE_ROWS = 5
RANK_AWARD_ROWS = 16
MISC_PREFIXES = ('lvbu_', 'lvlingqi_', 'activity_lvbu_')


def _table(blobs, parse, name):
    return parse(blobs['data/tables/' + name + '.lua'].data)


def _int(value):
    return int(str(value).strip())


def _pipe_ints(value):
    text = str(value).strip()
    if text in ('', '0'):
        return []
    return [int(part) for part in text.split('|')]


def _gift_row(row):
    items = []
    if row['items'] not in ('', '0'):
        ids = _pipe_ints(row['items'])
        nums = _pipe_ints(row['item_nums'])
        if len(ids) != len(nums):
            raise ValueError('lvbu gift item vector drift ' + row['id'])
        items = [dict(item_id=item_id, item_num=num) for item_id, num in zip(ids, nums)]
    out = dict(
        id=_int(row['id']),
        items=items,
        drops=_int(row['drops'] or 0),
        crystal=_int(row['crystal'] or 0),
        mana=_int(row['mana'] or 0),
        energy=_int(row['energy'] or 0),
        lucky_coin=_int(row['lucky_coin'] or 0),
        arena_coin=_int(row['arena_coin'] or 0),
        march_coin=_int(row['march_coin'] or 0),
        friendship_coin=_int(row['friendship_coin'] or 0),
        skin_fragment=_int(row['skin_fragment'] or 0),
        summon_id=_int(row['summon_id'] or 0),
        equip=row['equip'] if row['equip'] not in ('0', None) else '',
        exp=_int(row['exp'] or 0),
        badge=_int(row['badge'] or 0),
        soul=_int(row['soul'] or 0),
        vip=_int(row['vip'] or 0),
        ex_badge=_int(row['ex_badge'] or 0),
        tutor_coin=_int(row['tutor_coin'] or 0),
        skin_coin=_int(row['skin_coin'] or 0),
        spirit_energy=_int(row['spirit_energy'] or 0),
    )
    return {key: value for key, value in out.items() if value not in (0, [], '') or key == 'id'}


def build_lvbu(blobs, parse):
    campaign = []
    for row in sorted(_table(blobs, parse, 'activity_lvbu_campaign'), key=lambda row: _int(row['id'])):
        campaign.append(dict(id=_int(row['id']), type=_int(row['type']), event_id=_int(row['event_id']),
                             x=_int(row['x']), y=_int(row['y']), next_id=_int(row['next_id'])))
    if [node['id'] for node in campaign] != list(range(CAMPAIGN_NODES)):
        raise ValueError('lvbu campaign census drift')
    for index, node in enumerate(campaign):
        want = -1 if index == CAMPAIGN_NODES - 1 else index + 1
        if node['next_id'] != want:
            raise ValueError('lvbu campaign chain drift')

    events = []
    for row in sorted(_table(blobs, parse, 'activity_lvbu_event'), key=lambda row: _int(row['id'])):
        events.append(dict(id=_int(row['id']), event_id=_int(row['event_id']), rate=_int(row['rate']),
                           story=_int(row['story']), dollars=_int(row['dollars']), walk=_int(row['walk'])))
    event_ids = {row['event_id'] for row in events}
    for node in campaign:
        if node['event_id'] != 0 and node['event_id'] not in event_ids:
            raise ValueError('lvbu campaign event without row ' + str(node['event_id']))

    shop_items = []
    for row in sorted(_table(blobs, parse, 'activity_lvbu_shop_item'), key=lambda row: _int(row['id'])):
        shop_items.append(dict(id=_int(row['id']), gift_id=_int(row['gift_id']), sell_price=_int(row['sell_price']),
                               show_item=_int(row['show_item']), special=_int(row['is_special']) == 1, unlock=row['unlock']))
    if len(shop_items) != SHOP_ITEM_ROWS:
        raise ValueError('lvbu shop census drift')

    def stages(name):
        out = []
        for row in sorted(_table(blobs, parse, name), key=lambda row: _int(row['id'])):
            out.append(dict(id=_int(row['id']), buy_limit=_int(row['buy_limit']), star=_int(row['star']),
                            awaken_times=_int(row['awaken_times']), price=_int(row['price'])))
        return out

    fengxian = stages('activity_lvbu_shop_fengxian')
    lvbusp = stages('activity_lvbu_shop_lvbusp')
    if len(fengxian) != 4 or len(lvbusp) != 2:
        raise ValueError('lvbu stage census drift')

    exchange = []
    for row in sorted(_table(blobs, parse, 'activity_lvbu_exchange'), key=lambda row: _int(row['id'])):
        exchange.append(dict(id=_int(row['id']), gift_id=_int(row['gift']), num=_int(row['num']),
                             vip=_int(row['vip']), cost=_int(row['cost']), limit=_int(row['limit'])))
    if len(exchange) != EXCHANGE_ROWS:
        raise ValueError('lvbu exchange census drift')

    milestones = []
    for row in sorted(_table(blobs, parse, 'activity_lvbu_raffle_gift'), key=lambda row: _int(row['id'])):
        milestones.append(dict(id=_int(row['id']), raffle_times=_int(row['raffle_times']), item_id=_int(row['item_id']),
                               gift_id=_int(row['gift_id']), item_num=_int(row['item_numb'])))
    if len(milestones) != MILESTONE_ROWS:
        raise ValueError('lvbu milestone census drift')

    match = []
    for row in sorted(_table(blobs, parse, 'activity_lvbu_match'), key=lambda row: _int(row['id'])):
        match.append(dict(id=_int(row['id']), name=row['name'], dollars=_int(row['dollars']), point=_int(row['point'])))
    if [row['id'] for row in match] != list(range(9)):
        raise ValueError('lvbu match census drift')

    rank_awards = []
    for row in sorted(_table(blobs, parse, 'activity_lvbu_award'), key=lambda row: _int(row['id'])):
        bounds = _pipe_ints(row['range'])
        if len(bounds) != 2:
            raise ValueError('lvbu rank range drift')
        item_ids = _pipe_ints(row['item'])
        item_nums = _pipe_ints(row['item_num'])
        if len(item_ids) != len(item_nums):
            raise ValueError('lvbu rank item vector drift')
        rank_awards.append(dict(id=_int(row['id']), range=bounds, diamond=_int(row['diamond']),
                                items=[dict(item_id=item_id, item_num=num) for item_id, num in zip(item_ids, item_nums)]))
    if len(rank_awards) != RANK_AWARD_ROWS:
        raise ValueError('lvbu rank award census drift')

    summon = []
    for row in _table(blobs, parse, 'summon'):
        kind = _int(row['id'])
        if kind not in (21, 22):
            continue
        crystal = _pipe_ints(row['summon_cost'])
        draws = _pipe_ints(row['summon_num'])
        if len(crystal) != len(draws):
            raise ValueError('lvbu summon ladder drift ' + str(kind))
        summon.append(dict(type=kind, name=row['backup'], cost_type=_int(row['cost_type']), crystal=crystal, draws=draws,
                           dropbox=_int(row['dropbox']), super_dropbox=_int(row['super_dropbox']),
                           special_dropbox=_int(row['special_dropbox']), rate_bottom=_int(row['rate_bottom']),
                           rate_step=str(row['rate_step']).strip(), summon_special=_int(row['summon_special'])))
    if [row['type'] for row in summon] != [21, 22]:
        raise ValueError('lvbu summon census drift')

    misc = {}
    for row in _table(blobs, parse, 'misc'):
        if str(row['key']).startswith(MISC_PREFIXES):
            misc[row['key']] = str(row['value'])
    required_misc = (
        'lvbu_repair_dollar', 'lvbu_walk_total', 'lvbu_walk_once', 'lvbu_hero_numb', 'lvbu_hero_time',
        'lvbu_win_most', 'lvbu_false_numb', 'lvbu_cost_once', 'lvbu_cost_five', 'lvbu_luck_once',
        'lvbu_luck_max', 'lvbu_walk_buy', 'lvbu_team_free', 'lvbu_team_change', 'lvbu_match_charge',
        'lvbu_broken_card', 'lvbu_match_ticket', 'lvbu_partner_id', 'lvlingqi_partner_id', 'lvbu_vip_limit',
        'lvbu_card_campaign', 'lvbu_start_team', 'activity_lvbu_shop_fengxian_item_id',
        'activity_lvbu_fengxian_add_rate', 'activity_lvbu_up_add_rate', 'lvbu_up_table_id',
        'activity_lvbu_shop_lvbusp_item_id', 'lvbu_announce_id', 'lvbu_rank_frame', 'lvbu_top_frame',
        'lvbu_reward_rank', 'lvbu_exchange_item',
    )
    for key in required_misc:
        if key not in misc:
            raise ValueError('lvbu misc key missing ' + key)
    if misc['lvbu_walk_total'] != '10' or misc['lvbu_team_free'] != '1':
        raise ValueError('lvbu daily counter drift')

    team_select = []
    for row in sorted(_table(blobs, parse, 'activity_lvbu_team_select'), key=lambda row: _int(row['id'])):
        team_select.append(dict(id=_int(row['id']), drop_id=_int(row['drop_id']), weight=_int(row['drop_weight'])))
    team_hero = []
    for row in sorted(_table(blobs, parse, 'activity_lvbu_team_hero'), key=lambda row: _int(row['id'])):
        team_hero.append(dict(id=_int(row['id']), drop_id=_int(row['drop_id']),
                              hero_id=_int(row['hero_id']), weight=_int(row['drop_weight'])))
    if len(team_select) != 2 or len(team_hero) < 15:
        raise ValueError('lvbu team pool census drift')
    pools = {row['drop_id'] for row in team_select}
    if any(row['drop_id'] not in pools for row in team_hero):
        raise ValueError('lvbu team hero pool drift')

    gift_rows = {_int(row['id']): row for row in _table(blobs, parse, 'gift')}
    referenced_gifts = sorted({row['gift_id'] for row in shop_items} | {row['gift_id'] for row in exchange} |
                              {row['gift_id'] for row in milestones})
    gifts = []
    for gift_id in referenced_gifts:
        row = gift_rows.get(gift_id)
        if row is None:
            raise ValueError('lvbu gift missing ' + str(gift_id))
        gifts.append(_gift_row(row))

    dropbox_rows = _table(blobs, parse, 'dropbox')
    by_dropbox = {}
    for row in dropbox_rows:
        by_dropbox.setdefault(_int(row['dropbox_id']), []).append(row)
    referenced_dropboxes = set()
    for row in summon:
        referenced_dropboxes.update((row['dropbox'], row['super_dropbox'], row['special_dropbox']))
    for gift in gifts:
        if gift.get('drops'):
            referenced_dropboxes.add(gift['drops'])
    dropboxes = {}
    for dropbox_id in sorted(referenced_dropboxes):
        rows = sorted(by_dropbox.get(dropbox_id, []), key=lambda row: _int(row['id']))
        if not rows:
            raise ValueError('lvbu dropbox missing ' + str(dropbox_id))
        dropboxes[str(dropbox_id)] = [dict(id=_int(row['id']), item_id=_int(row['item_id']),
                                          item_num=_int(row['item_num']), rate=_int(row['drop_rate'])) for row in rows]

    activity_row = next((row for row in _table(blobs, parse, 'activity') if _int(row['id']) == ACTIVITY_ID), None)
    if activity_row is None:
        raise ValueError('lvbu activity row missing')
    default_days = _int(activity_row['days'])

    return dict(
        schema_version=1,
        contract_id='I11A_EVENT_LVBU_V1',
        policy_id='I11A_EVENT_LVBU_POLICY_V1',
        policy_version=2,
        activity_id=ACTIVITY_ID,
        default_days=default_days,
        campaign=campaign,
        events=events,
        shop_items=shop_items,
        fengxian=fengxian,
        lvbusp=lvbusp,
        exchange=exchange,
        milestones=milestones,
        match=match,
        rank_awards=rank_awards,
        summon=summon,
        misc=misc,
        team_select=team_select,
        team_hero=team_hero,
        gifts=gifts,
        dropboxes=dropboxes,
    )
