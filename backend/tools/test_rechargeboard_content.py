#!/usr/bin/env python3
from __future__ import annotations

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import generate_builtin_content as gen  # noqa: E402
import rechargeboard_content as board  # noqa: E402

REPO = Path(__file__).resolve().parents[5]
TABLES = REPO / "tmp/virtualclient/src_64/data/tables"


def gift(**fields):
    row = {"id": "90000001", "name": "", "desc": ""}
    row.update(fields)
    return row


def items(*rows):
    return {item_id: {"id": str(item_id), "type": str(item_type)} for item_id, item_type in rows}


class GiftExpansionTests(unittest.TestCase):
    def test_hero_is_item_type_minus_one_only(self) -> None:
        lines = board._gift_lines(
            gift(items="10001007|40001007|50001002", item_nums="1|10|5"),
            items((10001007, -1), (40001007, 3), (50001002, 4)),
        )
        self.assertEqual(lines[0], {"kind": "hero", "item_id": 10001007, "resource_key": "", "amount": 1})
        self.assertEqual(lines[1], {"kind": "item", "item_id": 40001007, "resource_key": "", "amount": 10})
        self.assertEqual(lines[2], {"kind": "item", "item_id": 50001002, "resource_key": "", "amount": 5})

    def test_hero_amount_must_be_one(self) -> None:
        with self.assertRaises(ValueError):
            board._gift_lines(gift(items="10001007", item_nums="2"), items((10001007, -1)))

    def test_mana_and_crystal_are_currency_lines_and_zero_omitted(self) -> None:
        lines = board._gift_lines(
            gift(items="50001013", item_nums="10", mana="20000", crystal="0"),
            items((50001013, 4)),
        )
        self.assertEqual(lines[-1], {"kind": "currency", "item_id": 0, "resource_key": "mana", "amount": 20000})
        self.assertEqual(sum(1 for line in lines if line["kind"] == "currency"), 1)

    def test_unknown_nonzero_gift_field_is_refused(self) -> None:
        for field in ("drops", "energy", "skin_fragment", "vip"):
            with self.subTest(field=field), self.assertRaises(ValueError):
                board._gift_lines(gift(items="50001013", item_nums="10", **{field: "1"}), items((50001013, 4)))

    def test_missing_item_is_refused(self) -> None:
        with self.assertRaises(ValueError):
            board._gift_lines(gift(items="50001013", item_nums="10"), {})

    def test_vector_drift_and_nonpositive_lines_are_refused(self) -> None:
        for gift_row in (
            gift(items="50001013|50001002", item_nums="10"),
            gift(items="50001013", item_nums="0"),
            gift(items="", item_nums=""),
            gift(items="50001013", item_nums="10", mana="-1"),
        ):
            with self.subTest(gift=gift_row["items"]), self.assertRaises(ValueError):
                board._gift_lines(gift_row, items((50001013, 4), (50001002, 4)))

    def test_choose_box_item_is_not_expanded(self) -> None:
        lines = board._gift_lines(gift(items="50001464", item_nums="30"), items((50001464, 4)))
        self.assertEqual(lines, [{"kind": "item", "item_id": 50001464, "resource_key": "", "amount": 30}])


@unittest.skipUnless(TABLES.is_dir(), "virtualclient src_64 tables not present")
class RealSourceCensusTests(unittest.TestCase):
    def setUp(self) -> None:
        self.blobs = {
            "data/tables/" + name + ".lua": type("Blob", (), {"data": (TABLES / (name + ".lua")).read_bytes()})()
            for name in (
                "activity", "gift", "item", "activity_petday", "activity_new_daycharge", "activity_new_charge",
            )
        }
        self.catalog = board.build_rechargeboard(self.blobs, gen.parse_generated_lua_table, gen.parse_encoded_item_table)

    def test_exact_rows_thresholds_and_choice_arity(self) -> None:
        self.assertEqual([activity["activity_id"] for activity in self.catalog["activities"]], [1058, 1072, 1073])
        self.assertEqual([activity["default_days"] for activity in self.catalog["activities"]], [3, 7, 7])
        self.assertEqual(
            [[row["id"] for row in activity["rows"]] for activity in self.catalog["activities"]],
            [[1, 2, 8], [1, 2, 3, 4, 5, 6], list(range(1, 11))],
        )
        self.assertEqual(
            [[row["threshold"] for row in activity["rows"]] for activity in self.catalog["activities"]],
            [[300, 980, 300], [100, 300, 500, 1000, 1500, 2000],
             [300, 980, 1500, 2190, 3690, 6480, 9480, 11800, 12800, 13800]],
        )
        self.assertEqual(
            [[len(row["choices"]) for row in activity["rows"]] for activity in self.catalog["activities"]],
            [[10, 1, 10], [1, 1, 10, 10, 10, 1], [10, 1, 1, 1, 1, 1, 1, 1, 1, 1]],
        )
        self.assertEqual(sum(len(row["choices"]) for a in self.catalog["activities"] for row in a["rows"]), 73)

    def test_1058_sparse_day_and_repeated_choices(self) -> None:
        petday = self.catalog["activities"][0]
        self.assertEqual([row["day"] for row in petday["rows"]], [1, 2, 3])
        self.assertEqual([choice["gift_id"] for choice in petday["rows"][0]["choices"]],
                         [choice["gift_id"] for choice in petday["rows"][2]["choices"]])

    def test_hero_fragment_and_currency_classification(self) -> None:
        petday = self.catalog["activities"][0]
        first = petday["rows"][0]["choices"][0]["lines"]
        self.assertEqual(first[0]["kind"], "hero")
        self.assertEqual(first[0]["item_id"], 10001091)
        self.assertEqual(first[0]["amount"], 1)
        daily = self.catalog["activities"][1]
        cards = daily["rows"][2]["choices"][0]["lines"]
        self.assertTrue(all(line["kind"] == "item" for line in cards if line["item_id"] != 0))
        self.assertEqual(cards[0]["item_id"], 40001007)
        self.assertEqual(cards[0]["amount"], 10)
        self.assertIn({"kind": "currency", "item_id": 0, "resource_key": "mana", "amount": 40000}, cards)

    def test_1072_last_row_has_no_mana_line(self) -> None:
        daily = self.catalog["activities"][1]
        lines = daily["rows"][5]["choices"][0]["lines"]
        self.assertFalse(any(line["kind"] == "currency" for line in lines))
        self.assertEqual([line["amount"] for line in daily["rows"][4]["choices"][0]["lines"] if line["kind"] == "currency"], [100000])

    def test_choose_box_reward_stays_a_stack(self) -> None:
        cumulative = self.catalog["activities"][2]
        lines = cumulative["rows"][7]["choices"][0]["lines"]
        self.assertIn({"kind": "item", "item_id": 50005136, "resource_key": "", "amount": 1}, lines)


if __name__ == "__main__":
    unittest.main()
