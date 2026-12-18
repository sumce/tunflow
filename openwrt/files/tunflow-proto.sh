#!/bin/sh
# SPDX-License-Identifier: MIT
# netifd owns the logical interface. TunFlow publishes the observed TUN
# addresses with notify_proto after checking the kernel device and alias.
. /lib/functions.sh
. ../netifd-proto.sh
init_proto "$@"

proto_tunflow_init_config() {
	no_proto_task=1
	no_device_config=1
	proto_config_add_string "tunflow_id"
}

proto_tunflow_setup() {
	local section="$1" dev="$2" tunflow_id short
	json_get_var tunflow_id tunflow_id
	short="$(printf '%.8s' "${tunflow_id#if_}")"
	if [ "$section" != "tf_$short" ] || [ "$dev" != "tf$short" ] ||
	   ! printf '%s\n' "$tunflow_id" | grep -Eq '^if_[0-9a-f]{16}$'; then
		proto_notify_error "$section" "INVALID_TUNFLOW_MAPPING"
		proto_block_restart "$section"
		proto_setup_failed "$section"
		return 1
	fi
	# Leave the interface pending until the controller verifies the link.
	return 0
}

proto_tunflow_teardown() {
	# No addresses, routes or processes belong to this handler.
	return 0
}

add_protocol tunflow
