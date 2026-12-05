#!/bin/sh

# Verify the public feed before optionally registering it with Plug-ins.
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077
exec 2>/dev/null

base=https://raw.githubusercontent.com/v4n700/glinet-reality-proxy-ui/refs/heads/opkg/gl-mt6000/4.11.3/aarch64_cortex-a53/
fingerprint=bbbdaca771271111
key_hash=aadaaf521af2036b1d31645341c12079a423d7ea2d7f6241a14a586640413a88 # gitleaks:allow (SHA-256 of the public verification key)
name=glinet-reality-plugin
source_name=glinet_reality
registry=/etc/opkg/customfeeds.conf
mode=${1:-check}

finish() {
    printf 'result=%s\nGLINET_REALITY_OPKG_CHANNEL_END\n' "$1"
    exit 0
}

printf 'GLINET_REALITY_OPKG_CHANNEL_V1\n[status]\n'
opkg list-installed "$name"
opkg list-installed glinet-reality-xray
if [ -e /var/run/glinet-reality/active-lease ]; then printf 'active-lease=present\n'; else printf 'active-lease=absent\n'; fi
if awk -v url="$base" '$1=="src/gz" && ($3==url || $3 "/"==url) { found=1 } END { exit !found }' \
    "$registry"; then printf 'source=registered\n'; else printf 'source=absent\n'; fi
active_key=/etc/opkg/keys/$fingerprint
if [ ! -e "$active_key" ]; then printf 'key=absent\n'
elif [ "$(sha256sum "$active_key" | awk '{print $1}')" = "$key_hash" ]; then printf 'key=registered\n'
else printf 'key=conflict\n'; fi

printf '[feed]\n'
[ "$(cat /tmp/sysinfo/model)" = 'GL.iNet GL-MT6000' ] && [ "$(cat /etc/glversion)" = 4.11.3 ] || finish unsupported-firmware
scratch=$(mktemp -d /tmp/glinet-reality-channel.XXXXXX) || finish workspace-failed
new_key=no new_registry=no new_cache=no committed=no registry_tmp=
cache=/var/opkg-lists/$source_name
cleanup() {
    if [ "$committed" != yes ]; then
        if [ "$new_registry" = yes ] && cmp -s "$registry" "$scratch/registered-feeds"; then
            backup=$(mktemp /etc/opkg/.reality-feed.XXXXXX) &&
                cp -p "$scratch/original-feeds" "$backup" && mv -f "$backup" "$registry" || :
        fi
        if [ "$new_cache" = yes ]; then rm -f -- "$cache" "$cache.sig"; fi
        if [ "$new_key" = yes ] && cmp -s "$scratch/public.key" "$active_key"; then rm -f -- "$active_key"; fi
    fi
    if [ -n "$registry_tmp" ]; then rm -f -- "$registry_tmp"; fi
    rm -rf -- "$scratch"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
mkdir "$scratch/conf.d" "$scratch/keys" "$scratch/lists"
cd "$scratch"
curl -fsS --noproxy '*' --max-time 12 -o public.key "${base}reality-$fingerprint.pub" || finish public-key-unreachable
printf '%s  public.key\n' "$key_hash" | sha256sum -c >/dev/null || finish public-key-mismatch
OPKG_KEYS="$scratch/keys" opkg-key add public.key >/dev/null || finish temporary-key-failed
cat > "$scratch/opkg.conf" <<EOF
dest root /
lists_dir ext $scratch/lists
option check_signature
arch all 1
arch noarch 1
arch aarch64_cortex-a53 10
src/gz glinet_reality_audit $base
EOF

audit_opkg() {
    OPKG_CONF_DIR="$scratch/conf.d" OPKG_KEYS="$scratch/keys" timeout 35 opkg -f "$scratch/opkg.conf" "$@"
}

audit_opkg update > update.log || finish signed-index-failed
grep -q 'Signature check passed' update.log || finish signature-not-confirmed
printf 'signature=accepted\n'
audit_opkg list "$name" | awk -v name="$name" '$1==name && $2=="-" { print "available=" $3 }'
audit_opkg list-upgradable | awk -v name="$name" '$1==name && $2=="-" && $4=="-" { print "upgrade=" $3 " -> " $5 }'
curl -fsS --noproxy '*' --max-time 12 -o Packages "${base}Packages" &&
    curl -fsS --noproxy '*' --max-time 12 -o Packages.sig "${base}Packages.sig" || finish index-unreachable
usign -q -V -m Packages -p public.key -x Packages.sig || finish downloaded-index-signature-failed
sum=$(awk -v name="$name" '
    $1=="Package:" { selected=($2==name) }
    selected && $1=="SHA256sum:" { print $2; exit }
' Packages)
[ "${#sum}" -eq 64 ] || finish package-hash-missing
case "$sum" in *[!0-9a-f]*) finish package-hash-invalid ;; esac
audit_opkg download "$name" > download.log || finish package-download-failed
set -- "$scratch"/glinet-reality-plugin*.ipk
[ "$#" -eq 1 ] && [ -f "$1" ] || finish package-missing
[ "$(sha256sum "$1" | awk '{print $1}')" = "$sum" ] || finish package-hash-mismatch
printf 'package=verified\n'
[ "$mode" = register ] || finish verified

[ ! -e /var/run/glinet-reality/active-lease ] || finish active-trial
[ -f "$registry" ] && [ ! -L "$registry" ] && [ -d /etc/opkg/keys ] && [ -d /var/opkg-lists ] || finish registry-unavailable
grep -Eq '^[[:space:]]*option[[:space:]]+check_signature([[:space:]]|$)' /etc/opkg.conf || finish signature-policy-disabled
if [ -e "$active_key" ] || [ -L "$active_key" ]; then
    [ -f "$active_key" ] && [ ! -L "$active_key" ] && cmp -s public.key "$active_key" || finish key-conflict
fi
if awk -v name="$source_name" -v url="$base" '$1=="src/gz" && ($2==name || $3==url || $3 "/"==url) { found=1 } END { exit !found }' "$registry"; then
    finish existing-source
fi
[ ! -e "$cache" ] && [ ! -L "$cache" ] && [ ! -e "$cache.sig" ] && [ ! -L "$cache.sig" ] || finish existing-cache
cp -p "$registry" original-feeds && cp -p "$registry" registered-feeds || finish registry-backup-failed
printf '\nsrc/gz %s %s\n' "$source_name" "$base" >> registered-feeds || finish registry-stage-failed
if [ ! -e "$active_key" ]; then
    new_key=yes
    OPKG_KEYS=/etc/opkg/keys opkg-key add public.key >/dev/null || finish key-registration-failed
fi
cmp -s public.key "$active_key" || finish installed-key-mismatch
registry_tmp=$(mktemp /etc/opkg/.reality-feed.XXXXXX) || finish registry-temp-failed
cp -p registered-feeds "$registry_tmp" && cmp -s original-feeds "$registry" || finish registry-changed
new_registry=yes
mv -f "$registry_tmp" "$registry" || finish registry-install-failed
registry_tmp=
sed -e 's|^lists_dir .*|lists_dir ext /var/opkg-lists|' \
    -e "s/^src\/gz glinet_reality_audit /src\/gz $source_name /" opkg.conf > active.conf || finish cache-config-failed
new_cache=yes
OPKG_CONF_DIR="$scratch/conf.d" OPKG_KEYS=/etc/opkg/keys timeout 35 opkg -f "$scratch/active.conf" update > active.log || finish registered-index-failed
grep -q 'Signature check passed' active.log || finish registered-signature-not-confirmed
timeout 20 update_plugins_db offline > panel.log || finish plug-ins-index-failed
committed=yes
finish registered
