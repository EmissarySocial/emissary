package model

/******************************************
 * Relay States
 ******************************************/

// RelayStateOff marks a relay that this domain does not send posts to
const RelayStateOff = "OFF"

// RelayStatePending marks a relay that has been sent a Follow and has not answered it yet
const RelayStatePending = "PENDING"

// RelayStateAccepted marks a relay that accepted this domain's Follow
const RelayStateAccepted = "ACCEPTED"

// RelayStateRejected marks a relay that refused this domain's Follow
const RelayStateRejected = "REJECTED"

/******************************************
 * Relay Catalog Policies
 ******************************************/

// RelayPolicyOpen marks a catalog relay that accepts any server
const RelayPolicyOpen = "open"

// RelayPolicyApproval marks a catalog relay whose operator approves each server by hand
const RelayPolicyApproval = "approval"

// RelayPolicyAllowlist marks a catalog relay whose operator must be asked before subscribing
const RelayPolicyAllowlist = "allowlist"

// RelayPolicyUnknown marks a catalog relay that does not state a policy
const RelayPolicyUnknown = "unknown"
