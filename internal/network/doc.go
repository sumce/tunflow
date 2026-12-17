// Package network will own the Linux network state managed by TunFlow:
// TUN device addresses and links, policy routing tables and rules, nftables
// rules that coexist with firewall4, and the netifd/ubus/UCI interactions
// needed to discover LAN/WAN interfaces.
//
// It is a planning placeholder for the v0.1 development baseline. No netlink,
// nftables or routing logic is implemented yet; see docs/architecture.md
// ("Network Manager") for the intended design.
package network
