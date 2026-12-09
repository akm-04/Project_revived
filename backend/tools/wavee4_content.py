"""Wave E4 purchase-pack client tables (T0070 Leaf B).

I11A_EVENTS_WAVE_E4_V1 section 1.2: the IAP pack catalogue is compiled from the
stock 1.631 tables in the pinned archive. Charge ids, gift ids, prices, per-row
buy limits and diamonds are content, never server constants.

Activity 1044 (VIP weekly crystal pack) is compiled here too because its gifts
belong to the same Wave E4 gift census, even though its runtime child is the
sibling leaf's. 1173's monthly-card gift 90002000 is exported by
generate_builtin_content's explicit gift list, not by this table: no activity
table carries it.
"""
from __future__ import annotations

CONTRACT_ID = "I11A_EVENTS_WAVE_E4_V1"
SCHEMA_VERSION = 1

KIND_VIP_WEEKLY = "vip_weekly"
KIND_IAP_SINGLE = "iap_single"
KIND_IAP_ROWS = "iap_rows"
KIND_IAP_SELECT = "iap_select"
KIND_IAP_COUNT = "iap_count"

# activity_id, source table, kind, default days
ACTIVITIES = (
    (1044, "activity_vipoff", KIND_VIP_WEEKLY, -1),
    (1115, "activity_time_limit", KIND_IAP_SINGLE, 7),
    (1176, "activity_time_limit", KIND_IAP_SINGLE, 7),
    (1191, "activity_time_limit", KIND_IAP_SINGLE, 7),
    (1150, "activity_month_limit", KIND_IAP_ROWS, 3),
    (1172, "activity_month_limit2", KIND_IAP_ROWS, 14),
    (1204, "activity_month_limit3", KIND_IAP_ROWS, 14),
    (1233, "activity_select_gift", KIND_IAP_SELECT, 3),
    (1163, "charge_list", KIND_IAP_COUNT, 7),
)

# The exact rows each table must carry, in client order.
EXPECTED_PACKS = {
    1115: (80003001, 90001676),
    1176: (80003002, 99001008),
    1191: (80003003, 99991038),
    1150: (80005001, 90009601),
    1172: (80007032, 90003022),
    1204: (80007041, 90095001),
    1233: (81006001, 91199400),
}
MONTH_LIMIT_COUNTS = {"activity_month_limit": 4, "activity_month_limit2": 2, "activity_month_limit3": 3}
MONTH_LIMIT_FIRST = {"activity_month_limit": 80005001, "activity_month_limit2": 80007032, "activity_month_limit3": 80007041}
MONTH_LIMIT_GIFT_FIRST = {"activity_month_limit": 90009601, "activity_month_limit2": 90003022, "activity_month_limit3": 90095001}
VIP_WEEK_GIFTS = (
    91990170, 91990171, 91990172, 91990173, 91990174, 91990175, 91990176,
    91990180, 91990181, 91990182, 91990183, 91990184, 91990185,
)
SELECT_GIFTS = ((81006001, 91199400), (81006002, 91199401))
# 1163's two Google-ad gift bags: charge_list.lua rows with activity_id 1163.
# Their gifts carry no crystal and no vip_exp, so the diamonds stay 0 and the
# charge row's vip_exp is the VIP progress the tap adds.
GOOGLE_AD_PACKS = ((80007016, 90009801, 120), (80007017, 90009802, 300))


def _int(value, label):
    text = "" if value is None else str(value).strip()
    if text == "":
        raise ValueError(label + " is empty")
    try:
        number = int(text)
    except ValueError:
        raise ValueError(label + " is not an integer: " + repr(value)) from None
    return number


def _text(row, key, label):
    value = "" if row.get(key) is None else str(row.get(key)).strip()
    if value == "":
        raise ValueError(label + " is empty")
    return value


def _activity_rows(activity_rows):
    rows = {}
    for row in activity_rows:
        rows[_int(row.get("id"), "activity id")] = row
    return rows


def _validate_activity(row, activity_id, default_days):
    if row is None:
        raise ValueError("activity row missing " + str(activity_id))
    days = _int(row.get("days"), "activity " + str(activity_id) + " days")
    if days != default_days:
        raise ValueError("wave e4 default days drift " + str(activity_id))


def _gift_crystal(gifts, gift_id):
    row = gifts.get(gift_id)
    if row is None:
        raise ValueError("pack gift " + str(gift_id) + " is absent from gift.lua")
    return _int(row.get("crystal"), "gift " + str(gift_id) + " crystal")


def _validate_single(source, activity_id):
    rows = [row for row in source if _int(row.get("activity_id"), "activity_time_limit activity_id") == activity_id]
    if len(rows) != 1:
        raise ValueError("activity_time_limit must carry exactly one row for " + str(activity_id))
    charge_id, gift_id = EXPECTED_PACKS[activity_id]
    row = rows[0]
    if _int(row.get("charge_id"), "activity_time_limit charge_id") != charge_id:
        raise ValueError("activity_time_limit charge drift " + str(activity_id))
    if _int(row.get("gift_id"), "activity_time_limit gift") != gift_id:
        raise ValueError("activity_time_limit gift drift " + str(activity_id))
    return dict(charge_id=charge_id, gift_id=gift_id, buy_limit=1,
                price=_text(row, "charge", "activity_time_limit charge"),
                original_price=_text(row, "original_charge", "activity_time_limit original_charge"),
                ios_product_id=_text(row, "ios_product_id", "activity_time_limit ios_product_id"))


def _validate_rows(source, table, activity_id, gifts):
    count = MONTH_LIMIT_COUNTS[table]
    if len(source) != count:
        raise ValueError(table + " row count drift")
    packs = []
    for index, row in enumerate(source):
        charge_id = _int(row.get("charge_id"), table + " charge_id")
        gift_id = _int(row.get("gift_id"), table + " gift")
        if charge_id != MONTH_LIMIT_FIRST[table] + index or gift_id != MONTH_LIMIT_GIFT_FIRST[table] + index:
            raise ValueError(table + " row identity drift at " + str(index + 1))
        if index == 0 and (charge_id, gift_id) != EXPECTED_PACKS[activity_id]:
            raise ValueError(table + " first row is not the activity's first pack")
        diamond = _int(row.get("diamond"), table + " diamond")
        if diamond != _gift_crystal(gifts, gift_id):
            raise ValueError(table + " diamond disagrees with the gift crystal " + str(charge_id))
        buy_limit = _int(row.get("buy_limit"), table + " buy_limit")
        if buy_limit <= 0:
            raise ValueError(table + " buy_limit must be positive " + str(charge_id))
        packs.append(dict(charge_id=charge_id, gift_id=gift_id, diamond=diamond, buy_limit=buy_limit,
                          vip_limit=_int(row.get("vip_limit", "0"), table + " vip_limit"),
                          price=_text(row, "charge", table + " charge"),
                          original_price=_text(row, "original_charge", table + " original_charge"),
                          ios_product_id=_text(row, "ios_product_id", table + " ios_product_id")))
    return packs


def _validate_select(source, gifts):
    if len(source) != len(SELECT_GIFTS):
        raise ValueError("activity_select_gift row count drift")
    packs = []
    for index, row in enumerate(source):
        charge_id, gift_id = SELECT_GIFTS[index]
        if _int(row.get("charge_id"), "activity_select_gift charge_id") != charge_id:
            raise ValueError("activity_select_gift charge drift at " + str(index + 1))
        if _int(row.get("gift_id"), "activity_select_gift gift") != gift_id:
            raise ValueError("activity_select_gift gift drift at " + str(index + 1))
        packs.append(dict(charge_id=charge_id, gift_id=gift_id, diamond=_gift_crystal(gifts, gift_id), buy_limit=1,
                          price=_text(row, "charge", "activity_select_gift charge"),
                          original_price=_text(row, "original_charge", "activity_select_gift original_charge"),
                          ios_product_id=_text(row, "ios_product_id", "activity_select_gift ios_product_id")))
    return packs


def _validate_count(source, gifts):
    rows = [row for row in source if _int(row.get("activity_id"), "charge_list activity_id") == 1163]
    if len(rows) != len(GOOGLE_AD_PACKS):
        raise ValueError("charge_list 1163 row count drift")
    packs = []
    for index, row in enumerate(rows):
        charge_id, gift_id, vip_exp = GOOGLE_AD_PACKS[index]
        if _int(row.get("charge_id"), "charge_list charge_id") != charge_id:
            raise ValueError("charge_list 1163 charge drift at " + str(index + 1))
        if _int(row.get("gift"), "charge_list gift") != gift_id:
            raise ValueError("charge_list 1163 gift drift at " + str(index + 1))
        if _int(row.get("vip_exp"), "charge_list vip_exp") != vip_exp:
            raise ValueError("charge_list 1163 vip_exp drift at " + str(index + 1))
        diamond = _int(row.get("diamond"), "charge_list diamond")
        if diamond != _gift_crystal(gifts, gift_id):
            raise ValueError("charge_list 1163 diamond disagrees with the gift crystal " + str(charge_id))
        packs.append(dict(charge_id=charge_id, gift_id=gift_id, diamond=diamond, vip_exp=vip_exp, buy_limit=1, vip_limit=0,
                          price=_text(row, "charge", "charge_list charge"),
                          original_price=_text(row, "original_charge", "charge_list original_charge"),
                          ios_product_id=_text(row, "ios_product_id", "charge_list ios_product_id")))
    return packs


def _validate_vip(source):
    if len(source) != len(VIP_WEEK_GIFTS):
        raise ValueError("activity_vipoff row count drift")
    rows = []
    for index, row in enumerate(source):
        row_id = _int(row.get("id"), "activity_vipoff id")
        gift_id = _int(row.get("gift_id"), "activity_vipoff gift")
        if row_id != index + 1 or gift_id != VIP_WEEK_GIFTS[index]:
            raise ValueError("activity_vipoff row identity drift at " + str(index + 1))
        if _int(row.get("gift_choice", "0"), "activity_vipoff gift_choice") != 0:
            raise ValueError("activity_vipoff gift_choice drift at " + str(row_id))
        week = 1 if row_id <= 7 else 2
        if _int(row.get("week"), "activity_vipoff week") != week:
            raise ValueError("activity_vipoff week drift at " + str(row_id))
        price = _int(row.get("price"), "activity_vipoff price")
        discount = _int(row.get("discount_price"), "activity_vipoff discount_price")
        buy_limit = _int(row.get("buy_limit"), "activity_vipoff buy_limit")
        if price <= 0 or discount <= 0 or discount > price or buy_limit <= 0:
            raise ValueError("activity_vipoff price drift at " + str(row_id))
        rows.append(dict(id=row_id, gift_id=gift_id, price=price, discount_price=discount, buy_limit=buy_limit,
                         week=week, vip_limit=_int(row.get("vip_limit"), "activity_vipoff vip_limit")))
    return rows


def build_wavee4(blobs, parse, activity_rows, gift_rows):
    rows_by_id = _activity_rows(activity_rows)
    gifts = {}
    for row in gift_rows:
        gifts[_int(row.get("id"), "gift id")] = row
    tables = {}
    for activity_id, table, kind, default_days in ACTIVITIES:
        _validate_activity(rows_by_id.get(activity_id), activity_id, default_days)
        if table not in tables:
            tables[table] = parse(blobs["data/tables/" + table + ".lua"].data)
    activities = []
    for activity_id, table, kind, default_days in ACTIVITIES:
        source = tables[table]
        if kind == KIND_VIP_WEEKLY:
            activities.append(dict(activity_id=activity_id, source_table=table, kind=kind,
                                   default_days=default_days, rows=_validate_vip(source)))
            continue
        if kind == KIND_IAP_SINGLE:
            packs = [_validate_single(source, activity_id)]
        elif kind == KIND_IAP_ROWS:
            packs = _validate_rows(source, table, activity_id, gifts)
        elif kind == KIND_IAP_COUNT:
            packs = _validate_count(source, gifts)
        else:
            packs = _validate_select(source, gifts)
        for pack in packs:
            if kind != KIND_IAP_ROWS:
                pack["diamond"] = _gift_crystal(gifts, pack["gift_id"])
        activities.append(dict(activity_id=activity_id, source_table=table, kind=kind,
                               default_days=default_days, packs=packs))
    return dict(schema_version=SCHEMA_VERSION, contract_id=CONTRACT_ID, activities=activities)
