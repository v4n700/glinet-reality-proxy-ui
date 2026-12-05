#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 3 ]]; then
    printf 'Usage: bash packaging/catalog.sh VERSION_DIRECTORY USIGN_SECRET_KEY USIGN_PUBLIC_KEY\n' >&2
    exit 2
fi

base=$(cd -- "$1" && pwd)
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
secret=$(realpath -- "$2")
public=$(realpath -- "$3")
if [[ $secret == "$base"/* || $public == "$base"/* ]]; then
    printf 'Keep signing input keys outside the version directory.\n' >&2
    exit 2
fi
export LC_ALL=C
cd "$base"
catalog=$(mktemp "$base/.versions.XXXXXX")
signature="$catalog.sig"
trap 'rm -f -- "$catalog" "$signature"' EXIT

{
    printf '{\n  "model": "GL-MT6000",\n  "firmware": "4.11.3",\n  "architecture": "aarch64_cortex-a53",\n  "versions": ['
    separator=''
    for path in */; do
        version=${path%/}
        [[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(~preview[0-9]+)?-[0-9]+$ && -f $path/Packages.sig ]] || continue
        (
            cd "$path"
            usign -V -q -m Packages -p "$public" -x Packages.sig
            sha256sum --check --status SHA256SUMS
            gzip -cd Packages.gz | cmp - Packages
            if [[ -f provenance.json || -f provenance.json.sig ]]; then
                usign -V -q -m provenance.json -p "$public" -x provenance.json.sig
                node "$script_dir/provenance.mjs" verify .
            fi
        )
        index_hash=$(sha256sum -- "$path/Packages" | cut -d ' ' -f 1)
        printf '%s\n    {"version": "%s", "feed": "%s/", "indexSha256": "%s"' "$separator" "$version" "$version" "$index_hash"
        if [[ -f $path/provenance.json ]]; then
            printf ', "provenanceSha256": "%s"' "$(sha256sum -- "$path/provenance.json" | cut -d ' ' -f 1)"
        fi
        printf '}'
        separator=,
    done
    [[ -n $separator ]] || { printf 'No signed versions found.\n' >&2; exit 1; }
    printf '\n  ]\n}\n'
} > "$catalog"

usign -S -m "$catalog" -s "$secret" -x "$signature"
usign -V -m "$catalog" -p "$public" -x "$signature"
chmod 0644 "$catalog" "$signature"
mv -f -- "$catalog" versions.json
mv -f -- "$signature" versions.json.sig
