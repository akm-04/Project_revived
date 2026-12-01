#!/usr/bin/env python3
"""Tests for the APK repack writer, the origin guards and the change verifier.

Synthetic zips only: no stock APK and no Java are needed.

  .toolchain/bin/python3 -B tools/apk_repack/test_apk_repack.py
"""

import sys
import tempfile
import unittest
import zipfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import apk_repack as repack

STOCK_TIME = (1981, 1, 1, 1, 1, 2)


def build_stock_zip(path: Path, extra_members=()) -> list[tuple[str, bytes]]:
    entries = [
        ("AndroidManifest.xml", b"manifest" * 10),
        ("assets/src_64/UpdateScene.lua", b"local a = \"http://119.81.215.217:9000/center/v1\"\n"),
        ("assets/src_64/data/tables/misc.lua", b"local b = \"http://203.74.199.17:9000/api/v1\"\n"),
        ("assets/res/images/startup.png", b"\x89PNG stock picture"),
        ("classes.dex", b"dex\n036\0stock-dex"),
        ("resources.arsc", b"arsc-table-stock"),
        ("META-INF/androidx.core_core.version", b"1.0.0"),
        ("META-INF/MANIFEST.MF", b"Manifest-Version: 1.0\n"),
        ("META-INF/BNDLTOOL.SF", b"Signature-Version: 1.0\n"),
        ("META-INF/BNDLTOOL.RSA", b"pkcs7"),
        ("lib/arm64-v8a/libcocos2dlua.so", b"\x7fELF" + b"\0" * 20),
    ]
    entries.extend(extra_members)
    with zipfile.ZipFile(path, "w") as archive:
        for name, content in entries:
            info = zipfile.ZipInfo(name, date_time=STOCK_TIME)
            info.compress_type = zipfile.ZIP_STORED if name in ("resources.arsc", "META-INF/androidx.core_core.version") else zipfile.ZIP_DEFLATED
            archive.writestr(info, content)
    return entries


class WriterTests(unittest.TestCase):
    def setUp(self) -> None:
        self.directory = tempfile.TemporaryDirectory()
        self.root = Path(self.directory.name)
        self.stock_path = self.root / "stock.apk"
        build_stock_zip(self.stock_path)
        self.stock_members = repack.read_members(self.stock_path)

    def tearDown(self) -> None:
        self.directory.cleanup()

    def test_replaces_only_named_members_and_keeps_the_rest(self) -> None:
        replacements = {
            "assets/src_64/UpdateScene.lua": b"patched lua",
            "classes.dex": b"dex\n036\0patched-dex",
        }
        output = self.root / "out.apk"
        kept = [member for member in self.stock_members if not repack.is_signature_member(member.name)]
        repack.write_apk(output, kept, replacements)

        built = repack.read_members(output)
        self.assertEqual([member.name for member in built], [member.name for member in kept])
        self.assertEqual([name for name, _ in build_stock_zip(self.root / "again.apk")
                          if not repack.is_signature_member(name)], [member.name for member in built])

        stock = {member.name: member for member in self.stock_members}
        for member in built:
            if member.name in replacements:
                self.assertEqual(member.content(), replacements[member.name])
                continue
            original = stock[member.name]
            self.assertEqual(member.compressed(), original.compressed(), member.name)
            self.assertEqual(member.crc, original.crc, member.name)
            self.assertEqual(member.method, original.method, member.name)
            self.assertEqual((member.dos_time, member.dos_date), (original.dos_time, original.dos_date))

    def test_signature_members_are_dropped_and_version_markers_kept(self) -> None:
        kept = [member for member in self.stock_members if not repack.is_signature_member(member.name)]
        names = {member.name for member in kept}
        self.assertFalse({"META-INF/MANIFEST.MF", "META-INF/BNDLTOOL.SF", "META-INF/BNDLTOOL.RSA"} & names)
        self.assertIn("META-INF/androidx.core_core.version", names)

    def test_output_is_deterministic(self) -> None:
        replacements = {"classes.dex": b"dex\n036\0patched-dex" * 100}
        kept = [member for member in self.stock_members if not repack.is_signature_member(member.name)]
        first = self.root / "first.apk"
        second = self.root / "second.apk"
        repack.write_apk(first, kept, replacements)
        repack.write_apk(second, kept, replacements)
        self.assertEqual(repack.sha256_file(first), repack.sha256_file(second))

    def test_unexpected_change_is_refused(self) -> None:
        kept = [member for member in self.stock_members if not repack.is_signature_member(member.name)]
        output = self.root / "out.apk"
        repack.write_apk(output, kept, {
            "assets/src_64/UpdateScene.lua": b"patched lua",
            "assets/res/images/startup.png": b"unplanned picture",
        })
        with self.assertRaises(repack.BuildError):
            repack.diff_members(
                self.stock_members, repack.read_members(output),
                {"assets/src_64/UpdateScene.lua"},
                {member.name for member in self.stock_members if repack.is_signature_member(member.name)},
                set(),
            )

    def test_missing_expected_change_is_refused(self) -> None:
        kept = [member for member in self.stock_members if not repack.is_signature_member(member.name)]
        output = self.root / "out.apk"
        repack.write_apk(output, kept, {})
        with self.assertRaises(repack.BuildError):
            repack.diff_members(
                self.stock_members, repack.read_members(output), {"classes.dex"},
                {member.name for member in self.stock_members if repack.is_signature_member(member.name)}, set(),
            )

    def test_accepted_change_reports_the_table(self) -> None:
        kept = [member for member in self.stock_members if not repack.is_signature_member(member.name)]
        output = self.root / "out.apk"
        repack.write_apk(output, kept, {"classes.dex": b"dex\n036\0patched-dex"})
        changed, removed, added = repack.diff_members(
            self.stock_members, repack.read_members(output), {"classes.dex"},
            {member.name for member in self.stock_members if repack.is_signature_member(member.name)}, set(),
        )
        self.assertEqual([entry[0] for entry in changed], ["classes.dex"])
        self.assertEqual(len(removed), 3)
        self.assertEqual(added, [])


class GuardTests(unittest.TestCase):
    def test_lua_render_replaces_every_stock_origin(self) -> None:
        source = (b"a=\"http://119.81.215.217:9000/center/v1\"\n"
                  b"b=\"http://119.81.215.217:9000/api/v1\"\n"
                  b"c=\"http://xuemeien.carolgames.com:9000\"\n")
        rendered = repack.render_lua_member(source, b"http://192.168.1.50:18853", "UpdateScene.lua")
        self.assertNotIn(b"119.81.215.217", rendered)
        self.assertNotIn(b"xuemeien", rendered)
        self.assertEqual(rendered.count(b"http://192.168.1.50:18853"), 3)

    def test_lua_render_refuses_a_changed_stock_origin(self) -> None:
        with self.assertRaises(repack.BuildError):
            repack.render_lua_member(b"nothing here", b"http://host", "UpdateScene.lua")

    def test_lua_render_refuses_a_partial_origin_set(self) -> None:
        with self.assertRaises(repack.BuildError):
            repack.render_lua_member(b"http://203.74.199.17:9000", b"http://host", "UpdateScene.lua")

    def test_lua_render_is_escape_safe(self) -> None:
        source = (b"a=\"http://119.81.215.217:9000/center/v1\"\n"
                  b"b=\"http://119.81.215.217:9000/api/v1\"\n"
                  b"c=\"http://xuemeien.carolgames.com:9000\"\n")
        origin = b"https://engine.example.com/a&b#c\\d"
        rendered = repack.render_lua_member(source, origin, "UpdateScene.lua")
        self.assertIn(origin, rendered)
        self.assertEqual(rendered.count(origin), 3)

    def test_constant_smali_replaces_both_schemes(self) -> None:
        text = 'const-string v0, "https://mhome.carolgames.com/"\nconst-string v1, "http://mhome.carolgames.com/"\n'
        patched = repack.patch_constant_smali(text, "http://10.0.2.2:18855/")
        self.assertEqual(patched.count("http://10.0.2.2:18855/"), 2)
        self.assertNotIn("mhome.carolgames.com", patched)

    def test_constant_smali_refuses_a_missing_literal(self) -> None:
        with self.assertRaises(repack.BuildError):
            repack.patch_constant_smali("no literal", "http://10.0.2.2:18855/")

    def test_google_dns_is_rewritten_to_the_host(self) -> None:
        text = (".method public static getGoogleDNS()Ljava/lang/String;\n    .registers 3\n\n"
                "    invoke-static {}\n\n    move-result-object v0\n\n    return-object v0\n.end method\n")
        patched = repack.patch_google_dns(text, "10.0.2.2")
        self.assertIn('const-string v0, "10.0.2.2"', patched)
        self.assertIn(".registers 1", patched)
        self.assertEqual(patched.count(".end method"), 1)
        self.assertEqual(repack.patch_google_dns(patched, "10.0.2.2"), patched)

    def test_google_dns_refuses_a_missing_method(self) -> None:
        with self.assertRaises(repack.BuildError):
            repack.patch_google_dns("no method", "10.0.2.2")


class OriginTests(unittest.TestCase):
    def test_engine_must_not_end_with_a_slash(self) -> None:
        with self.assertRaises(repack.BuildError):
            repack.validate_origins("http://host:18853/", "http://host:18855/", False)

    def test_sdk_must_end_with_a_slash(self) -> None:
        with self.assertRaises(repack.BuildError):
            repack.validate_origins("http://host:18853", "http://host:18855", False)

    def test_emulator_host_needs_the_flag(self) -> None:
        with self.assertRaises(repack.BuildError):
            repack.validate_origins("http://10.0.2.2:18853", "http://10.0.2.2:18855/", False)
        self.assertEqual(
            repack.validate_origins("http://10.0.2.2:18853", "http://10.0.2.2:18855/", True), "10.0.2.2",
        )

    def test_host_is_extracted_from_the_sdk_origin(self) -> None:
        self.assertEqual(repack.validate_origins("https://engine.example.com", "https://sdk.example.com/", False),
                         "sdk.example.com")


if __name__ == "__main__":
    unittest.main(verbosity=2)
