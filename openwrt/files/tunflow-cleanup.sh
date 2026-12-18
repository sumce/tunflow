#!/bin/sh
#
# Remove only TunFlow-owned runtime network resources and its temporary
# runtime directories. The user database, /etc/config/tunflow, and downloaded
# core archives under data_dir are intentionally left untouched.

RUNTIME_DIR=""
DATA_DIR=""
if [ -r /lib/functions.sh ]; then
	. /lib/functions.sh
	config_load tunflow 2>/dev/null || true
	config_get RUNTIME_DIR main runtime_dir 2>/dev/null || true
	config_get DATA_DIR main data_dir 2>/dev/null || true
fi
[ -n "$RUNTIME_DIR" ] || RUNTIME_DIR=/tmp/tunflow-runtime
[ -n "$DATA_DIR" ] || DATA_DIR=/srv/tunflow
RUNTIME_DIR=${RUNTIME_DIR%/}
DATA_DIR=${DATA_DIR%/}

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

# An interrupted transition can leave this separate table without a TUN.
if nft list table inet tunflow_guard 2>/dev/null | grep -Eq 'comment "tunflow-guard:if_[0-9a-f]{16}"'; then
	nft delete table inet tunflow_guard 2>/dev/null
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

# A package removal must not leave an unavailable protocol on disk. Keep
# the stable interface, zone membership and references for older versions.
restore_unmanaged_interfaces() (
	pending=$(uci -q changes network) || exit 0
	[ -z "$pending" ] || exit 0
	dir=$(mktemp -d /tmp/tunflow-unregister.XXXXXX) || exit 0
	trap 'rm -rf "$dir"' EXIT
	changed=
	for name in $(uci -q show network | sed -n 's/^network\.\(tf_[0-9a-f]\{8\}\)=interface$/\1/p'); do
		key="network.$name"
		[ "$(uci -q get "$key.proto")" = tunflow ] || continue
		dev="tf${name#tf_}"
		[ "$(uci -q get "$key.device")" = "$dev" ] || continue
		[ ! -e "/sys/class/net/$dev" ] || continue
		id=$(uci -q get "$key.tunflow_id") || continue
		printf '%s\n' "$id" | grep -Eq "^if_${name#tf_}[0-9a-f]{8}$" || continue
		uci -q -t "$dir" set "$key.proto=none" || exit 0
		changed=1
	done
	[ "$changed" = 1 ] || exit 0
	pending=$(uci -q changes network) || exit 0
	[ -z "$pending" ] || exit 0
	uci -q -t "$dir" commit network && ubus call network reload >/dev/null
)

restore_unmanaged_interfaces

# Remove only TunFlow-created temporary directories. Never follow a symlink,
# never operate on a relative or system-level directory, and never overlap the
# persistent data directory (database, configuration and downloaded cores).
cleanup_runtime() {
	[ -n "$RUNTIME_DIR" ] || return 0
	case "$RUNTIME_DIR" in
		/*) ;;
		*) return 0 ;;
	esac
	case "$RUNTIME_DIR" in
		*"/.."|*"/../"*|..|../*) return 0 ;;
	esac
	case "$RUNTIME_DIR" in
		/|/tmp|/var|/srv|/etc|/usr|/root|/home|/overlay) return 0 ;;
	esac
	[ -L "$RUNTIME_DIR" ] && return 0
	if [ -n "$DATA_DIR" ]; then
		case "$RUNTIME_DIR" in
			"$DATA_DIR"|"$DATA_DIR"/*) return 0 ;;
		esac
		case "$DATA_DIR" in
			"$RUNTIME_DIR"/*) return 0 ;;
		esac
	fi
	for sub in cores interfaces node-delay; do
		target="$RUNTIME_DIR/$sub"
		# Never follow a symlink planted in the runtime directory.
		[ -L "$target" ] && continue
		rm -rf "$target"
	done
	rmdir "$RUNTIME_DIR" 2>/dev/null || true
}

cleanup_runtime

exit 0
