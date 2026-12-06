"""Recharge products (I9_COMMERCE_CHARGE_V1 C4/C5), VIP award gifts (C11) and the
VIP window's gift bags (I10 C4A)."""

POLICY = "I10_CHARGE_TAP_V1"
# VipRechargeWindow.lua:412-415 lists the gift-bag tab from records whose
# giftbag.lua page is 2; page 3 is the hero tab (hero entities need their own
# materialization owner, so they stay out).
GIFTBAG_PAGE = 2
# The scalars a gift bag can settle through the resource catalog today: crystal
# and mana are ENABLED_R4 scalar currencies. Any other nonzero gift scalar
# (energy, skin_coin, arena_coin, ...) has no enabled settlement path, so the bag
# fails closed instead of silently dropping part of its reward. (lucky_coin is
# ENABLED_R4 for activity 1055 but no gift bag pays it.)
GIFTBAG_SCALARS = ('crystal', 'mana')
GIFTBAG_OTHER_SCALARS = (
    'energy', 'skin_coin', 'arena_coin', 'march_coin', 'lucky_coin',
    'friendship_coin', 'skin_fragment', 'tutor_coin', 'spirit_energy', 'exp',
    'summon_id', 'equip', 'badge', 'soul', 'ex_badge', 'vip',
)
GIFTBAG_EXPECTED_COUNT = 252
CARD_DAY_KEYS = {1: ('monthly_card_time2', 30), 2: ('season_privilege_card', 90), 3: ('halfyear_privilege_card', 180)}
CARD_BY_MONTH_CARD = {1: "MONTH", 4: "PRIVILEGE", 5: "PRIVILEGE"}
EXPECTED_PRODUCT_IDS = [
    80001001, 80001002, 80001003, 80001004, 80001005, 80001006, 80001007,
    80001010, 80001011, 80001012, 80001013, 80001014, 80001015, 80001021,
    80001022, 80001023, 80001024, 80001025, 80001026, 80001027, 80001028,
    80001029, 80001030,
]


def _int(row, key, minimum=0):
    value = int(row[key] or 0)
    if value < minimum:
        raise ValueError('charge.lua %s below minimum: %r' % (key, row['charge_id']))
    return value


def _pipe_ints(raw):
    return [int(value) for value in raw.split('|') if value != '']


def _card_days_by_type(blobs, parse):
    misc = {row['key']: row['value'] for row in parse(blobs['data/tables/misc.lua'].data)}
    out = {}
    for card_type, (key, expected) in CARD_DAY_KEYS.items():
        raw = misc.get(key)
        if raw is None:
            raise ValueError('misc.lua missing required key %s' % key)
        try:
            days = int(raw)
        except ValueError:
            raise ValueError('misc.lua %s is not an integer: %r' % (key, raw))
        if days != expected:
            raise ValueError('misc.lua %s drift: %r != %d' % (key, raw, expected))
        out[card_type] = days
    return out


def _settleable_scalar(resources):
    return {row['resource_key'] for row in resources
            if row.get('class') == 'SCALAR_CURRENCY' and row.get('settlement_activation') == 'ENABLED_R4'}


def _settleable_items(resources):
    return {int(row['item_id']) for row in resources
            if row.get('class') == 'STACK_ITEM' and row.get('settlement_activation') == 'ENABLED_R4'}


def build_giftbags(blobs, parse, item_types, resources):
    """The VIP window's gift bags: giftbag.lua page-2 rows expanded through gift.lua.

    A bag is trusted only when the whole reward settles through the resource
    catalog (items ENABLED_R4, every scalar ENABLED_R4), its gift carries no
    random drop pool, it has no hero-entity line (-1 needs the hero
    materialization owner), and its advertised diamond equals the gift's crystal
    (15 source rows disagree, so they are nowhere buyable instead of granting a
    different amount than the window shows).
    """
    settleable_items = _settleable_items(resources)
    settleable_scalars = _settleable_scalar(resources)
    gifts = {int(row['id']): row for row in parse(blobs['data/tables/gift.lua'].data)}
    rows = [row for row in parse(blobs['data/tables/giftbag.lua'].data)
            if int(row['page']) == GIFTBAG_PAGE]
    bags = []
    for row in sorted(rows, key=lambda entry: int(entry['charge_id'])):
        charge_id = int(row['charge_id'])
        gift = gifts.get(int(row['gift_id']))
        if gift is None:
            continue
        if gift['drops'] not in ('', '0'):
            continue
        item_ids = _pipe_ints(gift['items'])
        item_nums = _pipe_ints(gift['item_nums'])
        if len(item_ids) != len(item_nums) or any(value <= 0 for value in item_ids + item_nums):
            continue
        if any(item not in settleable_items or item_types.get(item) == -1 for item in item_ids):
            continue
        if _int(gift, 'crystal') != _int(row, 'diamond'):
            continue
        if any(_int(gift, key) for key in GIFTBAG_OTHER_SCALARS):
            continue
        reward = {key: _int(gift, key) for key in GIFTBAG_SCALARS}
        if any(value and key not in settleable_scalars for key, value in reward.items()):
            continue
        if not item_ids and not any(reward.values()):
            continue
        require_charge = int(row['require_charge'] or -1)
        bags.append(dict(id=charge_id, gift_id=int(row['gift_id']),
                         crystal=reward['crystal'], mana=reward['mana'],
                         vip_exp=_int(gift, 'vip_exp'), items=item_ids, item_nums=item_nums,
                         one_shot=row['is_buy_remove'] == '1',
                         require_charge=require_charge if require_charge > 0 else 0))
    if len(bags) != GIFTBAG_EXPECTED_COUNT:
        raise ValueError('giftbag.lua page-2 profile drift: %d != %d' % (len(bags), GIFTBAG_EXPECTED_COUNT))
    known = {bag['id'] for bag in bags}
    missing = sorted({bag['require_charge'] for bag in bags if bag['require_charge'] and bag['require_charge'] not in known})
    if missing:
        raise ValueError('giftbag.lua require_charge chain leaves the catalogue: %r' % missing)
    return bags


def build_charge(blobs, parse, item_types, resources):
    card_days_by_type = _card_days_by_type(blobs, parse)
    rows = sorted(parse(blobs['data/tables/charge.lua'].data), key=lambda row: int(row['charge_id']))
    if [int(row['charge_id']) for row in rows] != EXPECTED_PRODUCT_IDS:
        raise ValueError('charge.lua product profile drift')
    products = []
    for row in rows:
        charge_id = int(row['charge_id'])
        month_card = _int(row, 'month_card')
        card_type = _int(row, 'card_type')
        card = CARD_BY_MONTH_CARD.get(month_card, '')
        if card and card_type not in card_days_by_type:
            raise ValueError('charge.lua card without a duration: %d' % charge_id)
        if not card and card_type != 0:
            raise ValueError('charge.lua duration without a card: %d' % charge_id)
        card_days = card_days_by_type[card_type] if card else 0
        products.append(dict(id=charge_id, diamond=_int(row, 'diamond'), extra_diamond=_int(row, 'extra_diamond'),
                             first_extra_diamond=_int(row, 'first_extra_diamond'), card=card, card_days=card_days))
    by_id = {product['id']: product for product in products}
    month_days, season_days, halfyear_days = card_days_by_type[1], card_days_by_type[2], card_days_by_type[3]
    if by_id[80001001]['card_days'] != month_days or by_id[80001014]['card_days'] != season_days or by_id[80001015]['card_days'] != halfyear_days:
        raise ValueError('charge.lua month card duration drift')
    if by_id[80001010]['card_days'] != month_days or by_id[80001011]['card_days'] != season_days or by_id[80001012]['card_days'] != halfyear_days:
        raise ValueError('charge.lua privilege card duration drift')
    if by_id[80001013]['card'] != 'PRIVILEGE' or by_id[80001013]['card_days'] != by_id[80001010]['card_days']:
        raise ValueError('charge.lua discount privilege card drift')
    if by_id[80001028]['diamond'] or by_id[80001029]['diamond'] or by_id[80001028]['card'] or by_id[80001029]['card']:
        raise ValueError('charge.lua no-reward product drift')
    if sum(1 for product in products if product['card']) != 7:
        raise ValueError('charge.lua card row count drift')

    monthly_privilege = {int(row['id']): row for row in parse(blobs['data/tables/monthly_privilege.lua'].data)}
    if int(monthly_privilege[1]['skill_max']) != 10:
        raise ValueError('monthly_privilege.skill_max drift')

    gifts = {int(row['id']): row for row in parse(blobs['data/tables/gift.lua'].data)}
    vip_rows = sorted(parse(blobs['data/tables/vip.lua'].data), key=lambda row: int(row['id']))
    if [int(row['id']) for row in vip_rows] != list(range(16)):
        raise ValueError('vip.lua level profile drift')
    vip_awards = []
    for row in vip_rows[1:]:
        level = int(row['id'])
        gift_id = int(row['reward_item'])
        gift = gifts.get(gift_id)
        if gift is None:
            raise ValueError('vip.lua reward gift missing: %d' % level)
        items, item_nums = _pipe_ints(gift['items']), _pipe_ints(gift['item_nums'])
        if not items or len(items) != len(item_nums) or any(value <= 0 for value in items + item_nums):
            raise ValueError('vip gift item vector drift: %d' % gift_id)
        crystal = int(gift['crystal'] or 0)
        if crystal < 0:
            raise ValueError('vip gift crystal drift: %d' % gift_id)
        vip_awards.append(dict(level=level, gift_id=gift_id, items=items, item_nums=item_nums, crystal=crystal))
    if len(vip_awards) != 15 or [award['level'] for award in vip_awards] != list(range(1, 16)):
        raise ValueError('vip award level profile drift')
    if sum(1 for award in vip_awards if award['crystal'] > 0) != 15:
        raise ValueError('vip award crystal profile drift')

    return dict(policy=POLICY, privilege_skill_max=int(monthly_privilege[1]['skill_max']),
                products=products, vip_awards=vip_awards,
                giftbags=build_giftbags(blobs, parse, item_types, resources))
