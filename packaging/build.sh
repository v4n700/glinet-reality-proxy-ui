#!/usr/bin/env bash
set -euo pipefail

repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd "$repo"
version=${1:-0.1.0~preview19-4}
if (( $# > 1 )) || [[ ! $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(~preview[0-9]+)?-[0-9]+$ ]]; then
    printf 'Usage: bash packaging/build.sh [VERSION]\n' >&2
    exit 2
fi

export LC_ALL=C TZ=UTC GOTOOLCHAIN=local
export SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}
# MSYS identifies extensionless ELF files as non-executable. Stage the two
# binaries with an executable suffix and strip that suffix from the tar paths.
export TAR_OPTIONS='--owner=0 --group=0 --numeric-owner --transform=s,[.]glinet-exec[.]exe$,,'
if [[ $(go env GOVERSION) != go1.27.4 ]]; then
    printf 'Use Go 1.27.4 for this build.\n' >&2
    exit 1
fi

out="$repo/out/packaging"
build_name=${PACKAGING_BUILD_NAME:-feed}
if [[ ! $build_name =~ ^[a-z][a-z0-9-]*$ ]]; then
    printf 'Invalid build name.\n' >&2
    exit 2
fi
feed="$out/$build_name/gl-mt6000/4.11.3/aarch64_cortex-a53/$version"
upstream="$out/upstream"
mkdir -p "$upstream" "$(dirname "$feed")"
if [[ -e $feed ]]; then
    printf 'Build output already exists: %s\n' "$feed" >&2
    exit 1
fi

stage=$(mktemp -d "$out/build.XXXXXX")
[[ $stage == "$out"/build.* && -d $stage ]]
trap 'rm -rf -- "$stage"' EXIT
node packaging/provenance.mjs snapshot "$stage/build-inputs.json"

download() {
    local file=$1 url=$2 hash=$3
    if [[ ! -f $file ]]; then
        curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
            --max-time 120 --output "$stage/download" "$url"
        printf '%s  %s\n' "$hash" "$stage/download" | sha256sum --check --status
        mv -- "$stage/download" "$file"
    fi
    printf '%s  %s\n' "$hash" "$file" | sha256sum --check --status
}

openwrt='https://raw.githubusercontent.com/openwrt/openwrt/v21.02.7/scripts'
download "$upstream/ipkg-build" "$openwrt/ipkg-build" \
    bcd0a16a7dfbbbb3a53bff78f8bf5ae6269cb7dcd842ffa9cba5fc7aec361172
download "$upstream/ipkg-make-index.sh" "$openwrt/ipkg-make-index.sh" \
    35e587385a601580d79a1b5cdbb2f591d7b34be9c07e7be36cbb8765a8ef58e6

xray_module=$(node -p 'const x = require("./packaging/xray-source.json"); `${x.module}@${x.moduleVersion}`')
core_version=$(node -p 'require("./packaging/xray-source.json").packageVersion')
xray_hash=$(node -p 'require("./packaging/xray-source.json").binarySha256')
GOWORK=off go mod download -json "$xray_module" > "$stage/xray-module.json"
xray_source=$(node -e '
    const pinned = require("./packaging/xray-source.json");
    const found = JSON.parse(require("node:fs").readFileSync(process.argv[1]));
    if (found.Path !== pinned.module || found.Version !== pinned.moduleVersion ||
        found.Sum !== pinned.sum || found.GoModSum !== pinned.goModSum || !found.Dir) process.exit(1);
    console.log(found.Dir);
' "$stage/xray-module.json")
if command -v cygpath >/dev/null; then xray_source=$(cygpath -u "$xray_source"); fi
GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOARM64=v8.0 go -C "$xray_source" build \
    -mod=readonly -trimpath -buildvcs=false -ldflags '-s -w' -o "$stage/xray" ./main
printf '%s  %s\n' "$xray_hash" "$stage/xray" | sha256sum --check --status

go -C manager mod download
go -C manager mod verify
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOARM64=v8.0 go -C manager build \
    -mod=readonly -trimpath -buildvcs=false -ldflags '-s -w' \
    -o "$stage/reality-subscriptions" .

module_license() {
    local module_dir
    module_dir=$(go -C manager list -m -f '{{.Dir}}' "$1")
    if command -v cygpath >/dev/null; then
        module_dir=$(cygpath -u "$module_dir")
    fi
    install -m 0644 "$module_dir/${3:-LICENSE}" "$2"
}

plugin="$stage/glinet-reality-plugin"
core="$stage/glinet-reality-xray"
mkdir -p "$plugin/CONTROL" "$plugin/usr/libexec/glinet-reality" "$plugin/usr/share/licenses/glinet-reality-plugin" \
    "$core/CONTROL" "$core/usr/libexec/glinet-reality" "$core/usr/share/licenses/glinet-reality-xray" "$stage/feed" \
    "$plugin/etc/init.d" "$plugin/usr/lib/oui-httpd/rpc" "$plugin/usr/share/gl-validator.d" "$plugin/usr/share/oui/menu.d" "$plugin/www/views"
install -m 0755 "$stage/reality-subscriptions" "$plugin/usr/libexec/glinet-reality/reality-subscriptions.glinet-exec.exe"
install -m 0755 "$stage/xray" "$core/usr/libexec/glinet-reality/xray.glinet-exec.exe"
install -m 0755 packaging/check-firmware.sh "$plugin/CONTROL/preinst"
install -m 0755 packaging/check-firmware.sh "$core/CONTROL/preinst"
for hook in postinst prerm postrm; do
    install -m 0755 "packaging/$hook.sh" "$plugin/CONTROL/$hook"
done
install -m 0755 packaging/subscriptions.init.sh "$plugin/etc/init.d/glinet-reality-subscriptions"
install -m 0755 packaging/protection.init.sh "$plugin/etc/init.d/glinet-reality-protection"
install -m 0644 routing/preflight.sh routing/lan-policy.sh routing/preview-dns.json "$plugin/usr/libexec/glinet-reality/"
install -m 0644 lab/flint-lease-clock.sh "$plugin/usr/libexec/glinet-reality/lease-clock.sh"
install -m 0644 lab/flint-lan-policy-lease.sh "$plugin/usr/libexec/glinet-reality/lease.sh"
install -m 0644 oui/menu.json "$plugin/usr/share/oui/menu.d/glinet-reality.json"
# OUI caches the methods for an object for the lifetime of an nginx worker.
# A changed backend must have a new object name even before workers reload.
rpc_object=glinet-reality-$(sha256sum oui/rpc.lua oui/validator.lua | sha256sum | cut -c1-16)
install -m 0644 oui/validator.lua "$plugin/usr/share/gl-validator.d/$rpc_object.lua"
install -m 0644 oui/rpc.lua "$plugin/usr/lib/oui-httpd/rpc/$rpc_object"
install -m 0644 oui/view.css "$plugin/www/views/glinet-reality.css"
stylesheet_version=$(sha256sum oui/view.css | cut -c1-16)
sed -e "s/const rpcObject = 'glinet-reality';/const rpcObject = '$rpc_object';/" \
    -e "s|const viewStylesheet = '/views/glinet-reality.css';|const viewStylesheet = '/views/glinet-reality.css?v=$stylesheet_version';|" \
    oui/view.js > "$stage/view.js"
grep -Fq "const rpcObject = '$rpc_object';" "$stage/view.js"
grep -Fq "const viewStylesheet = '/views/glinet-reality.css?v=$stylesheet_version';" "$stage/view.js"
gzip -n -c "$stage/view.js" > "$plugin/www/views/gl-sdk4-ui-glinet-reality.common.js.gz"

plugin_licenses="$plugin/usr/share/licenses/glinet-reality-plugin"
tr -d '\r' < LICENSE > "$plugin_licenses/GPL-3.0"
tr -d '\r' < THIRD_PARTY_NOTICES.md > "$plugin_licenses/THIRD_PARTY_NOTICES.md"
module_license github.com/yuin/gopher-lua "$plugin_licenses/GopherLua-MIT"
module_license github.com/gofrs/flock "$plugin_licenses/flock-BSD-3-Clause"
module_license golang.org/x/sys "$plugin_licenses/xsys-BSD-3-Clause"
module_license golang.org/x/net "$plugin_licenses/xnet-BSD-3-Clause"
module_license golang.org/x/crypto "$plugin_licenses/xcrypto-BSD-3-Clause"
module_license golang.org/x/text "$plugin_licenses/xtext-BSD-3-Clause"
module_license github.com/quic-go/quic-go "$plugin_licenses/quic-go-MIT"
module_license github.com/quic-go/qpack "$plugin_licenses/qpack-MIT" LICENSE.md
goroot=$(go env GOROOT)
if command -v cygpath >/dev/null; then
    goroot=$(cygpath -u "$goroot")
fi
install -m 0644 "$goroot/LICENSE" "$plugin_licenses/Go-BSD-3-Clause"
install -m 0644 "$xray_source/LICENSE" "$core/usr/share/licenses/glinet-reality-xray/MPL-2.0"

cat > "$plugin/CONTROL/control" <<EOF
Package: glinet-reality-plugin
Version: $version
Architecture: aarch64_cortex-a53
Depends: ca-bundle, gl-oui-rpc, dnsmasq-full, ip-full, ipset, iptables-mod-tproxy, iptables-mod-conntrack-extra, conntrack, flock, nftables-nojson, glinet-reality-xray (= $core_version)
Section: net
License: GPL-3.0-only
Installed-Size: 0
Description: REALITY PROXY for GL.iNet Flint 2 firmware 4.11.3
 Preview release with subscriptions and a time-limited IPv4 tunnel in the GL.iNet admin panel.
EOF
cat > "$core/CONTROL/control" <<EOF
Package: glinet-reality-xray
Version: $core_version
Architecture: aarch64_cortex-a53
Section: net
License: MPL-2.0
Installed-Size: 0
Description: Xray-core for glinet-reality-plugin
 ARM64 executable built from pinned Xray-core source under a private path.
EOF

# The OpenWrt indexer expects the SDK's mkhash, which can be replaced by sha256sum.
mkhash() {
    [[ $# = 2 && $1 = sha256 ]] || return 2
    sha256sum -- "$2" | cut -d ' ' -f 1
}
export -f mkhash
(
    bash "$upstream/ipkg-build" "$plugin" "$stage/feed"
    bash "$upstream/ipkg-build" "$core" "$stage/feed"
    cd "$stage/feed"
    for package in *.ipk; do
        tar -xzOf "$package" ./data.tar.gz | tar -tvzf - | awk '
            $NF == "./usr/libexec/glinet-reality/reality-subscriptions" ||
            $NF == "./usr/libexec/glinet-reality/xray" { found = 1; executable = substr($1, 4, 1) == "x" }
            END { exit !(found && executable) }
        '
    done
    bash "$upstream/ipkg-make-index.sh" . > Packages
    # Match the OpenWrt workaround for older usign SHA-512 padding.
    case $(( (64 + $(stat -c %s Packages)) % 128 )) in
        110|111) printf '\n\n' >> Packages ;;
    esac
    gzip -n -c Packages > Packages.gz
)
node packaging/provenance.mjs create "$stage/feed" "$stage/build-inputs.json"
(
    cd "$stage/feed"
    sha256sum -- *.ipk Packages Packages.gz provenance.json > SHA256SUMS
)
mv -- "$stage/feed" "$feed"
printf 'Feed candidates: %s\n' "$feed"
