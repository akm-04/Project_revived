#!/usr/bin/env python3
"""Export what the device sees from the live OTA releases, for asset-lane tools.

Asset workers may not read test_harness/. This lead tool copies the live code
package's version.json and lazyFile.json and the list of files the package
ships to tmp/asset/live_release/. It also writes res_index.json, which maps every
/res name the client can request ("<basename>.<md5>") to its sidecar path and
whether the server can really serve it (the file exists under the lane root
with that md5). The workshop "device" check reads these files.

    .toolchain/bin/python3 -B ops/asset_live_export.py [--code VERSION] [--assets VERSION] [--device]

--device also unpacks both packages into tmp/asset/live_release/device/ (code
layer rebuilt each run, assets layer cached per release) and writes
device/device.json for the served-view vshot (x41). That is the phone's file
system after a fresh install: APK plus installed packages, nothing from the repo.
"""
import argparse
import hashlib
import io
import json
import shutil
import sys
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
OTA = ROOT / "test_harness/runtime/ota_root"
OUT = ROOT / "tmp/asset/live_release"
APK_ASSETS = ROOT / "inputs/Recovered_assets/New_Client/APK_1.631.0/assets"
DEFAULT_RES_URL = "http://127.0.0.1:18956/res/"


class MultiPartFile(io.RawIOBase):
    """The split package parts (.zip.001, .zip.002, ...) read as one seekable file."""

    def __init__(self, parts):
        self.parts = [(part, part.stat().st_size) for part in parts]
        self.size = sum(size for _, size in self.parts)
        self.position = 0

    def readable(self):
        return True

    def seekable(self):
        return True

    def tell(self):
        return self.position

    def seek(self, offset, whence=io.SEEK_SET):
        base = {io.SEEK_SET: 0, io.SEEK_CUR: self.position, io.SEEK_END: self.size}[whence]
        self.position = max(0, base + offset)
        return self.position

    def readinto(self, buffer):
        wanted = len(buffer)
        written = 0
        start = 0
        for part, size in self.parts:
            if written >= wanted:
                break
            end = start + size
            if self.position < end:
                with open(part, "rb") as handle:
                    handle.seek(self.position - start)
                    chunk = handle.read(min(wanted - written, end - self.position))
                buffer[written:written + len(chunk)] = chunk
                written += len(chunk)
                self.position += len(chunk)
            start = end
        return written


def package_archive(sidecar):
    stem = str(sidecar)[: -len(".res.json")]
    parts = sorted(Path(stem).parent.glob(Path(stem).name + ".[0-9][0-9][0-9]"))
    if not parts:
        sys.exit(f"no package parts for {sidecar.name}")
    return zipfile.ZipFile(io.BufferedReader(MultiPartFile(parts), buffer_size=1 << 20))


def extract_safely(archive, target):
    for member in archive.infolist():
        name = member.filename
        if name.startswith("/") or ".." in Path(name).parts:
            sys.exit(f"refusing package member {name!r}")
    archive.extractall(target)


def export_device(code_sidecar, assets_sidecar, release, res_url):
    device = OUT / "device"
    device.mkdir(parents=True, exist_ok=True)
    code_layer = device / "code"
    shutil.rmtree(code_layer, ignore_errors=True)
    with package_archive(code_sidecar) as archive:
        extract_safely(archive, code_layer)
    assets_name = "assets-" + release["assets_release"]
    assets_layer = device / assets_name
    if not (assets_layer / ".complete").is_file():
        shutil.rmtree(assets_layer, ignore_errors=True)
        with package_archive(assets_sidecar) as archive:
            extract_safely(archive, assets_layer)
        (assets_layer / ".complete").write_text(release["assets_release"] + "\n")
    for stale in device.glob("assets-*"):
        if stale.name != assets_name:
            shutil.rmtree(stale)
    layout = {
        "code_release": release["code_release"],
        "assets_release": release["assets_release"],
        "layers": ["code", assets_name],
        "apk": str(APK_ASSETS),
        "res_url": res_url,
    }
    (device / "device.json").write_text(json.dumps(layout, indent=1) + "\n")
    return layout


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
    parser.add_argument("--device", action="store_true", help="also unpack the phone file system for vshot-served")
    parser.add_argument("--res-url", default=DEFAULT_RES_URL, help="loopback /res/ base the served vshot downloads from")
    arguments = parser.parse_args()
    settings = json.loads((OTA / "settings.json").read_text())
    code_sidecar = newest("code", arguments.code)
    assets_sidecar = newest("assets", arguments.assets)
    OUT.mkdir(parents=True, exist_ok=True)
    with package_archive(code_sidecar) as archive:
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
    if arguments.device:
        release["device"] = export_device(code_sidecar, assets_sidecar, release, arguments.res_url)
    print(json.dumps(release))


if __name__ == "__main__":
    main()
