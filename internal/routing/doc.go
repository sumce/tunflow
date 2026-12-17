// Package routing will model and validate TunFlow's traffic routing policy:
// per-interface rules and match criteria, exit policy and proxy group/chain
// selection, and the mapping from those rules to routing tables, marks and
// rule priorities executed by internal/network.
//
// It is a planning placeholder for the v0.1 development baseline. No routing
// rule compilation or validation logic is implemented yet; see
// docs/architecture.md for the intended design.
package routing
