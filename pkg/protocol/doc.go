// Package protocol holds the decisions of the workspace protocol as pure
// functions of plain data: no storage, no keys, no clock, no I/O. Devices,
// bundles and revisions are opaque strings and every output is sorted, so the
// same input always gives the same answer on every device, and a test (or a
// trace from the formal model) can build inputs directly.
//
// The app gathers what a decision needs from storage and the device's keys,
// asks this package, and carries out the answer.
package protocol
