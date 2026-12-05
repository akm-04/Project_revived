"""Wave E5 exchange-shop client tables (T0071 leaf B).

I11A_EVENTS_WAVE_E5_V1 section 1.2: the Secret Shop (1180) and Academy
Supermarket (1185) pools, discounts, refresh curve and missions are compiled
from the stock 1.631 tables in the pinned archive, so prices, caps and gifts are
content, never server constants. The 1018/1229 rows are included only to keep the
one Wave E5 catalogue complete; the sibling leaf owns their runtime.
"""
from __future__ import annotations

CONTRACT_ID = "I11A_EVENTS_WAVE_E5_V1"
SCHEMA_VERSION = 1

KIND_SECRET = "secret_shop"
KIND_MARKET = "academy_market"
KIND_POINT = "point_exchange"
KIND_CONTRACT = "contract_exchange"

SECRET_SHOP_ACTIVITY = 1180
ACADEMY_MARKET_ACTIVITY = 1185
POINT_EXCHANGE_ACTIVITY = 1018
CONTRACT_EXCHANGE_ACTIVITY = 1229

SECRET_NORMAL_ROWS = 35
SECRET_LOCKED_ROWS = 29
SECRET_DISCOUNT_ROWS = 4
SECRET_MISSION_ROWS = 6
SECRET_REFRESH_ROWS = 330
MARKET_ITEM_ROWS = 23
MARKET_DISCOUNT_ROWS = 4
POINT_ROWS = 7
POINT_MISSION_ROWS = 5
CONTRACT_ROWS = 8

MISSION_THRESHOLDS = (5, 10, 15, 20, 35, 55)
MISSION_GIFTS = (90002109, 90002110, 90002111, 90002112, 90002113, 90002114)
POINT_GIFTS = (90003004, 90003007, 90003002, 90003005, 90003001, 90003003, 90003006)
POINT_COSTS = (25, 35, 5, 10, 15, 15, 15)
POINT_LIMITS = (1, 1, 0, 0, 0, 0, 0)
POINT_BEGIN_DAYS = (7, 3, 0, 0, 0, 0, 0)
CONTRACT_PARTNERS = tuple(10001001 + index for index in range(8))
CONTRACT_LIMITS = (20, 3, 1, 3, 3, 3, 3, 3)
CONTRACT_SX = (0, 0, 1, 1, 0, 0, 0, 0)
CONTRACT_NORMAL_TICKET = 50005148
CONTRACT_SX_TICKET = 50005149
CONTRACT_RATE = 2
EXPECTED_DAYS = {1180: 7, 1185: 7, 1018: -1, 1229: 7}


def _int(value, label):
    text = "" if value is None else str(value).strip()
    if text == "":
        raise ValueError(label + " is empty")
    try:
        return int(text)
    except ValueError:
        raise ValueError(label + " is not an integer: " + repr(value)) from None


def _pipe(value, label):
    text = "" if value is None else str(value).strip()
    if text == "":
        raise ValueError(label + " is empty")
    return [_int(part, label) for part in text.split("|")]


def _table(blobs, parse, name):
    return parse(blobs["data/tables/" + name + ".lua"].data)


def _activity_days(activity_rows, activity_id):
    for row in activity_rows:
        if _int(row.get("id"), "activity id") == activity_id:
            return _int(row.get("days"), "activity days")
    raise ValueError("activity row missing " + str(activity_id))


def _secret_pool(rows, label):
    if len(rows) != (SECRET_NORMAL_ROWS if label == "normal" else SECRET_LOCKED_ROWS):
        raise ValueError("secret shop " + label + " row count drift")
    pool = []
    seen = set()
    for row in rows:
        item_id = _int(row.get("item_id"), label + " item_id")
        if item_id in seen:
            raise ValueError("secret shop " + label + " duplicate item " + str(item_id))
        seen.add(item_id)
        item = dict(item_id=item_id, name=(row.get("item_name") or "").strip(), num=_int(row.get("num"), label + " num"),
                    type=_int(row.get("type"), label + " type"), price=_int(row.get("price"), label + " price"),
                    discount=_int(row.get("discount"), label + " discount"), rate=_int(row.get("rate"), label + " rate"))
        if item["num"] <= 0 or item["price"] < 0 or item["rate"] <= 0 or item["discount"] < 0:
            raise ValueError("secret shop " + label + " values " + str(item_id))
        pool.append(item)
    return pool


def _secret_discounts(rows):
    if len(rows) != SECRET_DISCOUNT_ROWS:
        raise ValueError("secret shop discount row count drift")
    out = []
    for index, row in enumerate(rows):
        row_id = _int(row.get("id"), "discount id")
        if row_id != index + 1:
            raise ValueError("secret shop discount id drift")
        rates = _pipe(row.get("discount_rate"), "discount_rate")
        if len(rates) != 11 or any(rate < 0 for rate in rates) or sum(rates) <= 0:
            raise ValueError("secret shop discount vector drift " + str(row_id))
        out.append(dict(id=row_id, rates=rates, is_notification=_int(row.get("is_notification", "0"), "is_notification")))
    return out


def _secret_missions(rows):
    if len(rows) != SECRET_MISSION_ROWS:
        raise ValueError("secret shop mission row count drift")
    out = []
    for index, row in enumerate(rows):
        mission_id = _int(row.get("id"), "mission id")
        threshold = _int(row.get("task_num"), "mission task_num")
        gift = _int(row.get("gift"), "mission gift")
        if mission_id != 10001 + index or threshold != MISSION_THRESHOLDS[index] or gift != MISSION_GIFTS[index]:
            raise ValueError("secret shop mission drift at " + str(index + 1))
        out.append(dict(id=mission_id, threshold=threshold, gift_id=gift))
    return out


def _secret_refresh(rows):
    if len(rows) != SECRET_REFRESH_ROWS:
        raise ValueError("refresh_cost row count drift")
    costs = []
    for index, row in enumerate(rows):
        if _int(row.get("id"), "refresh_cost id") != index + 1:
            raise ValueError("refresh_cost id drift")
        cost = _int(row.get("sp_shop_cost"), "sp_shop_cost")
        if cost < 0:
            raise ValueError("sp_shop_cost negative")
        costs.append(cost)
    return costs


def _secret_shop(blobs, parse, activity_rows):
    normal = _table(blobs, parse, "activity_sp_shop_normal")
    locked = _table(blobs, parse, "activity_sp_shop_locked")
    discounts = _table(blobs, parse, "activity_sp_shop_discount")
    missions = _table(blobs, parse, "activity_sp_shop_mission")
    refresh = _table(blobs, parse, "refresh_cost")
    return dict(activity_id=SECRET_SHOP_ACTIVITY, kind=KIND_SECRET,
                default_days=_activity_days(activity_rows, SECRET_SHOP_ACTIVITY),
                normal_pool=_secret_pool(normal, "normal"), locked_pool=_secret_pool(locked, "locked"),
                discounts=_secret_discounts(discounts), missions=_secret_missions(missions),
                refresh_costs=_secret_refresh(refresh))


def _market_items(rows, item_types):
    if len(rows) != MARKET_ITEM_ROWS:
        raise ValueError("activity_market_item row count drift")
    items = []
    for index, row in enumerate(rows):
        slot = _int(row.get("id"), "market slot")
        if slot != index + 1:
            raise ValueError("activity_market_item id drift")
        item_id = _int(row.get("item_id"), "market item_id")
        item = dict(id=slot, item_id=item_id, name=(row.get("name") or "").strip(),
                    num=_int(row.get("num"), "market num"), price=_int(row.get("price"), "market price"),
                    personal_limit=_int(row.get("personal_limit_num"), "market personal_limit_num"),
                    allserver_limit=_int(row.get("allserver_limit_num"), "market allserver_limit_num"),
                    hero=item_types.get(item_id) == -1)
        if item["item_id"] <= 0 or item["num"] <= 0 or item["price"] <= 0 or item["personal_limit"] < -1 or item["allserver_limit"] < -1:
            raise ValueError("activity_market_item values " + str(slot))
        items.append(item)
    return items


def _market_discounts(rows):
    if len(rows) != MARKET_DISCOUNT_ROWS:
        raise ValueError("activity_market_discount row count drift")
    out = []
    for index, row in enumerate(rows):
        tier = dict(id=_int(row.get("id"), "market discount id"), limit=_int(row.get("discount_limit"), "discount_limit"),
                    num=_int(row.get("discount_num"), "discount_num"))
        if tier["id"] != index + 1 or tier["limit"] <= 0 or tier["num"] < 0:
            raise ValueError("activity_market_discount drift")
        out.append(tier)
    return out


def _academy_market(blobs, parse, activity_rows, item_types):
    return dict(activity_id=ACADEMY_MARKET_ACTIVITY, kind=KIND_MARKET,
                default_days=_activity_days(activity_rows, ACADEMY_MARKET_ACTIVITY),
                items=_market_items(_table(blobs, parse, "activity_market_item"), item_types),
                market_discounts=_market_discounts(_table(blobs, parse, "activity_market_discount")))


def _point_exchange(blobs, parse, activity_rows):
    rows = _table(blobs, parse, "activity_integral")
    if len(rows) != POINT_ROWS:
        raise ValueError("activity_integral row count drift")
    point_rows = []
    for index, row in enumerate(rows):
        row_id = 10001 + index
        record = dict(id=_int(row.get("id"), "integral id"), gift_id=_int(row.get("gift"), "integral gift"),
                      points=_int(row.get("integral"), "integral cost"), limit=_int(row.get("exchange_limit"), "exchange_limit"),
                      begin_day=_int(row.get("begin_day"), "begin_day"))
        if record["id"] != row_id or record["gift_id"] != POINT_GIFTS[index] or record["points"] != POINT_COSTS[index] or \
                record["limit"] != POINT_LIMITS[index] or record["begin_day"] != POINT_BEGIN_DAYS[index]:
            raise ValueError("activity_integral drift at " + str(row_id))
        point_rows.append(record)
    missions = _table(blobs, parse, "activity_mission")
    if len(missions) != POINT_MISSION_ROWS:
        raise ValueError("activity_mission row count drift")
    point_missions = []
    for index, row in enumerate(missions):
        mission_id = 10001 + index
        record = dict(id=_int(row.get("id"), "mission id"), target=_int(row.get("task_num"), "mission task_num"),
                      points=_int(row.get("integral"), "mission integral"))
        if record["id"] != mission_id or record["points"] != 5:
            raise ValueError("activity_mission drift at " + str(mission_id))
        point_missions.append(record)
    return dict(activity_id=POINT_EXCHANGE_ACTIVITY, kind=KIND_POINT,
                default_days=_activity_days(activity_rows, POINT_EXCHANGE_ACTIVITY),
                point_rows=point_rows, point_missions=point_missions)


def _contract_exchange(blobs, parse, activity_rows):
    rows = _table(blobs, parse, "activity_de_exchange")
    if len(rows) != CONTRACT_ROWS:
        raise ValueError("activity_de_exchange row count drift")
    contract_rows = []
    for index, row in enumerate(rows):
        record = dict(id=_int(row.get("id"), "de exchange id"), partner_id=_int(row.get("partner_id"), "partner_id"),
                      limit=_int(row.get("limit_times"), "limit_times"), is_sx=_int(row.get("is_sx"), "is_sx"))
        if record["id"] != index + 1 or record["partner_id"] != CONTRACT_PARTNERS[index] or \
                record["limit"] != CONTRACT_LIMITS[index] or record["is_sx"] != CONTRACT_SX[index]:
            raise ValueError("activity_de_exchange drift at " + str(index + 1))
        record["ticket_id"] = CONTRACT_SX_TICKET if record["is_sx"] else CONTRACT_NORMAL_TICKET
        record["rate"] = CONTRACT_RATE
        contract_rows.append(record)
    return dict(activity_id=CONTRACT_EXCHANGE_ACTIVITY, kind=KIND_CONTRACT,
                default_days=_activity_days(activity_rows, CONTRACT_EXCHANGE_ACTIVITY),
                contract_rows=contract_rows)


def build_wavee5(blobs, parse, activity_rows, item_types):
    activities = [
        _secret_shop(blobs, parse, activity_rows),
        _academy_market(blobs, parse, activity_rows, item_types),
        _point_exchange(blobs, parse, activity_rows),
        _contract_exchange(blobs, parse, activity_rows),
    ]
    for activity in activities:
        if activity["default_days"] != EXPECTED_DAYS[activity["activity_id"]]:
            raise ValueError("wave e5 default days drift " + str(activity["activity_id"]))
    return dict(schema_version=SCHEMA_VERSION, contract_id=CONTRACT_ID, activities=activities)
