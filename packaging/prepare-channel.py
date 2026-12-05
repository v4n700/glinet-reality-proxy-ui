#!/usr/bin/env python3
"""Prepare a new signed-channel staging directory from a verified release."""

import argparse
import gzip
import hashlib
import json
import re
import shutil
from pathlib import Path


ARCHITECTURE = "aarch64_cortex-a53"
PACKAGE_VERSIONS = {
    "glinet-reality-plugin": re.compile(r"[0-9]+\.[0-9]+\.[0-9]+(?:~preview[0-9]+)?-[0-9]+"),
    "glinet-reality-xray": re.compile(r"[0-9]+\.[0-9]+\.[0-9]+(?:\+git\.[0-9]{8}\.[0-9a-f]{7,40})?-[0-9]+"),
}


def sha256(path):
    with path.open("rb") as file:
        return hashlib.file_digest(file, "sha256").hexdigest()


def prepare(release, staging):
    if staging.exists():
        raise ValueError("staging directory must be new")

    original = (release / "Packages").read_bytes()
    if gzip.decompress((release / "Packages.gz").read_bytes()) != original:
        raise ValueError("compressed index does not match Packages")
    key, = release.glob("reality-*.pub")
    index = []
    files = {}
    versions = {}
    for stanza in original.decode("utf-8").strip().split("\n\n"):
        lines = stanza.splitlines()
        fields = dict(line.split(": ", 1) for line in lines if line and not line[0].isspace())
        name, version = fields["Package"], fields["Version"]
        version_pattern = PACKAGE_VERSIONS.get(name)
        if version_pattern is None or name in versions or not version_pattern.fullmatch(version):
            raise ValueError("unexpected package or version")
        if fields["Architecture"] != ARCHITECTURE:
            raise ValueError("unexpected package architecture")
        if fields["Filename"] != name + ".ipk" or lines.count("Filename: " + fields["Filename"]) != 1:
            raise ValueError("unexpected release asset filename")
        source = release / fields["Filename"]
        if source.stat().st_size != int(fields["Size"]) or sha256(source) != fields["SHA256sum"]:
            raise ValueError("package bytes do not match the release index")
        filename = f"{name}_{version.replace('~', '-')}_{ARCHITECTURE}.ipk"
        files[filename] = source
        versions[name] = version
        lines[lines.index("Filename: " + fields["Filename"])] = "Filename: " + filename
        index.append("\n".join(lines))
    if versions.keys() != PACKAGE_VERSIONS.keys():
        raise ValueError("both packages are required")

    catalog = json.loads((release / "versions.json").read_bytes())
    if (catalog["model"], catalog["firmware"], catalog["architecture"]) != ("GL-MT6000", "4.11.3", ARCHITECTURE):
        raise ValueError("unexpected release target")
    original_hash = hashlib.sha256(original).hexdigest()
    if not any(item["version"] == versions["glinet-reality-plugin"] and item["indexSha256"] == original_hash
               for item in catalog["versions"]):
        raise ValueError("release catalog does not match the original index")

    staging.mkdir(parents=True)
    for filename, source in files.items():
        shutil.copyfile(source, staging / filename)
    wire = ("\n\n".join(index) + "\n\n").encode("utf-8")
    (staging / "Packages").write_bytes(wire)
    (staging / "Packages.gz").write_bytes(gzip.compress(wire, mtime=0))
    names = [*sorted(files), "Packages", "Packages.gz"]
    (staging / "SHA256SUMS").write_bytes(
        "".join(f"{sha256(staging / name)}  {name}\n" for name in names).encode("ascii")
    )
    for source in (key, release / "versions.json", release / "versions.json.sig"):
        shutil.copyfile(source, staging / source.name)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("release", type=Path, help="versioned release with verified signatures")
    parser.add_argument("staging", type=Path, help="new directory for the unsigned channel index")
    args = parser.parse_args()
    prepare(args.release, args.staging)
