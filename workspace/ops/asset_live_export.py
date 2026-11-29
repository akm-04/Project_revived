#!/usr/bin/env python3
"""Export what the device sees from the live OTA releases, for asset-lane tools.

Asset workers may not read test_harness/. This lead tool copies the live code
package's version.json and lazyFile.json and the list of files the package
ships to tmp/asset/live_release/. It also writes res_index.json, which maps every
/res name the client can request ("<basename>.<md5>") to its sidecar path and
whether the server can really serve it (the file exists under the lane root
with that md5). The workshop "device" check reads these files.

    .toolchain/bin/python3 -B ops/asset_live_export.py [--code VERSION] [--assets VERSION]
"""
import argparse
import hashlib
import json
import sys
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
OTA = ROOT / "test_harness/runtime/ota_root"
OUT = ROOT / "tmp/asset/live_release"


def newest(lane, version):
    directory = OTA / "updates" / lane
    if version:
        matches = sorted(directory.glob(f"{version}-*.zip.res.json"))
    else:
        matches = sorted(directory.glob("*.zip.res.json"), key=lambda path: path.stat().st_mtime)
    if not matches:
        sys.exit(f"no {lane} release {version or ''} under {directory}")
    return matches[-1]


def md5_of(path):
    digest = hashlib.md5()
    with open(path, "rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def index_lane(sidecar, root, lane, index):
    entries = json.loads(sidecar.read_text())["entries"]
    for entry in entries:
        name = entry["path"].rsplit("/", 1)[-1] + "." + entry["md5"].lower()
        candidate = Path(root) / entry["path"]
        servable = candidate.is_file() and md5_of(candidate) == entry["md5"].lower()
        index.setdefault(name, []).append({"lane": lane, "path": entry["path"], "size": entry["size"], "servable": servable})
    return len(entries)


def main():
    parser = argparse.ArgumentParser(description="Export the live OTA release view for asset-lane tools.")
    parser.add_argument("--code")
    parser.add_argument("--assets")
    arguments = parser.parse_args()
    settings = json.loads((OTA / "settings.json").read_text())
    code_sidecar = newest("code", arguments.code)
    assets_sidecar = newest("assets", arguments.assets)
    package = Path(str(code_sidecar)[: -len(".res.json")] + ".001")
    OUT.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(package) as archive:
        names = archive.namelist()
        (OUT / "version.json").write_bytes(archive.read("src_64/version.json"))
        (OUT / "lazyFile.json").write_bytes(archive.read("lazyFile.json"))
    (OUT / "package_files.json").write_text(json.dumps(sorted(names), indent=0))
    index = {}
    counts = {
        "code": index_lane(code_sidecar, settings["recovered_res_path"], "code", index),
        "assets": index_lane(assets_sidecar, settings["res_path"], "assets", index),
    }
    (OUT / "res_index.json").write_text(json.dumps(index, sort_keys=True))
    release = {
        "code_release": code_sidecar.name[: -len(".zip.res.json")],
        "assets_release": assets_sidecar.name[: -len(".zip.res.json")],
        "sidecar_rows": counts,
        "unservable": sum(1 for rows in index.values() if not any(row["servable"] for row in rows)),
        "recovered_res_path": settings["recovered_res_path"],
    }
    (OUT / "release.json").write_text(json.dumps(release, indent=1))
    print(json.dumps(release))


if __name__ == "__main__":
    main()
