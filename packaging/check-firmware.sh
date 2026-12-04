#!/bin/sh

# Building an offline root does not authorize starting any service there.
if [ "${IPKG_INSTROOT:-/}" != / ]; then
    exit 0
fi

if [ "$(uname -m)" = aarch64 ] &&
   [ "$(cat /tmp/sysinfo/model 2>/dev/null)" = 'GL.iNet GL-MT6000' ] &&
   [ "$(cat /etc/glversion 2>/dev/null)" = 4.11.3 ] &&
   grep -qx "DISTRIB_RELEASE='21.02-SNAPSHOT'" /etc/openwrt_release &&
   grep -qx "DISTRIB_REVISION='r15812+1103-46b6ee7ffc'" /etc/openwrt_release &&
   grep -qx "DISTRIB_TARGET='mediatek/mt7986'" /etc/openwrt_release &&
   grep -qx "DISTRIB_ARCH='aarch64_cortex-a53'" /etc/openwrt_release; then
    exit 0
fi

printf '%s\n' 'This package supports GL-MT6000 firmware 4.11.3 (OpenWrt 21.02-SNAPSHOT, mt7986).' >&2
exit 1
