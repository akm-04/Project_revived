#!/usr/bin/env python3
from __future__ import annotations

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import generate_event_recycle_catalog as catalog  # noqa: E402

CLIENT_ROOT = catalog.default_client_root()


@unittest.skipUnless((CLIENT_ROOT / catalog.ACTIVITY_TABLE).is_file(), "virtualclient src_64 tables not present")
class RealSourceRecycleTests(unittest.TestCase):
    def test_shipped_catalog_passes_check(self) -> None:
        self.assertEqual(catalog.main(["--client-root", str(CLIENT_ROOT), "--check"]), 0)

    def test_1177_uses_8000_and_1144_is_excluded(self) -> None:
        built = catalog.build_catalog(CLIENT_ROOT)
        activities = {entry["activity_id"]: entry for entry in built["activities"]}
        self.assertEqual(len(activities), 34)
        self.assertEqual(built["excluded_activity_ids"], [1144])
        frosted = activities[1177]
        self.assertEqual(
            [(item["item_id"], item["currency"], item["price"]) for item in frosted["items"]],
            [(50001692 + index, "mana", 8000) for index in range(5)],
        )

    def test_builder_refuses_conflicting_duplicate_item(self) -> None:
        # The shipped table must not silently accept two prices for one item.
        rows = [
            {"act_id": "1177", "recycled_item": "50001692", "eco_type": "1", "recycle_price": "8000"},
            {"act_id": "1177", "recycled_item": "50001692", "eco_type": "1", "recycle_price": "8888"},
        ]
        activities = {1177: {"id": "1177", "need_recycle": "1", "name": "Frost Adventure"}}
        self.assertRaises(catalog.CompileError, catalog.collect_items, rows, activities)

    def test_builder_refuses_unknown_activity(self) -> None:
        rows = [{"act_id": "9999", "recycled_item": "50001692", "eco_type": "1", "recycle_price": "8000"}]
        activities = {1177: {"id": "1177", "need_recycle": "1", "name": "Frost Adventure"}}
        self.assertRaises(catalog.CompileError, catalog.collect_items, rows, activities)

    def test_builder_refuses_non_positive_price(self) -> None:
        for price in ("0", "-1", ""):
            rows = [{"act_id": "1177", "recycled_item": "50001692", "eco_type": "1", "recycle_price": price}]
            activities = {1177: {"id": "1177", "need_recycle": "1", "name": "Frost Adventure"}}
            self.assertRaises(catalog.CompileError, catalog.collect_items, rows, activities)

    def test_builder_refuses_unknown_eco_type(self) -> None:
        rows = [{"act_id": "1177", "recycled_item": "50001692", "eco_type": "9", "recycle_price": "8000"}]
        activities = {1177: {"id": "1177", "need_recycle": "1", "name": "Frost Adventure"}}
        self.assertRaises(catalog.CompileError, catalog.collect_items, rows, activities)

    def test_builder_validates_excluded_rows(self) -> None:
        activities = {1144: {"id": "1144", "need_recycle": "0", "name": "No Recycle"}}
        for row in (
            {"act_id": "1144", "recycled_item": "50001692", "eco_type": "1", "recycle_price": "0"},
            {"act_id": "1144", "recycled_item": "50001692", "eco_type": "9", "recycle_price": "8000"},
            {"act_id": "1144", "recycled_item": "0", "eco_type": "1", "recycle_price": "8000"},
        ):
            self.assertRaises(catalog.CompileError, catalog.collect_items, [row], activities)


if __name__ == "__main__":
    unittest.main()
