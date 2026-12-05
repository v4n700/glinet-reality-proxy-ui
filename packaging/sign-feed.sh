#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 3 ]]; then
    printf 'Usage: bash packaging/sign-feed.sh FEED_DIRECTORY USIGN_SECRET_KEY USIGN_PUBLIC_KEY\n' >&2
    exit 2
fi

feed=$(cd -- "$1" && pwd)
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
secret=$(realpath -- "$2")
public=$(realpath -- "$3")
if [[ $secret == "$feed"/* || $public == "$feed"/* ]]; then
    printf 'Keep signing input keys outside the feed directory.\n' >&2
    exit 2
fi

cd "$feed"
sha256sum --check SHA256SUMS
gzip -cd Packages.gz | cmp - Packages
signature=$(mktemp "$feed/.signature.XXXXXX")
provenance_signature="$signature.provenance"
trap 'rm -f -- "$signature" "$provenance_signature"' EXIT
if [[ -f provenance.json ]]; then
    node "$script_dir/provenance.mjs" verify "$feed"
    usign -S -m provenance.json -s "$secret" -x "$provenance_signature"
    usign -V -m provenance.json -p "$public" -x "$provenance_signature"
    chmod 0644 "$provenance_signature"
else
    [[ ${GITHUB_ACTIONS:-} != true ]] || { printf 'Missing build provenance\n' >&2; exit 1; }
fi
usign -S -m Packages -s "$secret" -x "$signature"
usign -V -m Packages -p "$public" -x "$signature"
chmod 0644 "$signature"
if [[ -f "$provenance_signature" ]]; then mv -f -- "$provenance_signature" provenance.json.sig; fi
mv -f -- "$signature" Packages.sig
fingerprint=$(usign -F -p "$public")
install -m 0644 -- "$public" "reality-$fingerprint.pub"
