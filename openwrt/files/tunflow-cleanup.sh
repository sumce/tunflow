#!/bin/sh
#
# Remove only TunFlow-owned runtime network resources. The user database under
# data_dir and /etc/config/tunflow are intentionally left untouched.

# fw4 rules are identified by TunFlow's own comment marker.
for chain in forward input; do
	nft -a list chain inet fw4 "$chain" 2>/dev/null |
		grep 'comment "tunflow"' |
		while IFS= read -r line; do
			handle=$(printf '%s\n' "$line" | sed -n 's/.*# handle \([0-9][0-9]*\).*/\1/p')
			[ -n "$handle" ] && nft delete rule inet fw4 "$chain" handle "$handle" 2>/dev/null
		done
done

# Remove the private nft table only when it carries the TunFlow marker.
if nft list table inet tunflow 2>/dev/null | grep -q 'comment "tunflow"'; then
	nft delete table inet tunflow 2>/dev/null
fi

# Remove only the exact policy rule installed by TunFlow.
ip -4 rule del fwmark 0x1001/0x1001 lookup 2001 pref 9000 2>/dev/null

# Remove TunFlow route/TUN pairs identified by the netdev ownership alias.
for alias_file in /sys/class/net/*/ifalias; do
	[ -r "$alias_file" ] || continue
	alias=$(cat "$alias_file" 2>/dev/null) || continue
	case "$alias" in
		tunflow:*)
			dev=${alias_file%/ifalias}
			dev=${dev##*/}
			ip -4 route del default dev "$dev" table 2001 proto 200 2>/dev/null
			ip link delete dev "$dev" 2>/dev/null
			;;
	esac
done

exit 0
