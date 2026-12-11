package service

import "github.com/EmissarySocial/emissary/model"

// CheckoutStatusGranted means that this call created the Privilege that a checkout paid for
const CheckoutStatusGranted = "GRANTED"

// CheckoutStatusExisting means that an earlier call already created the Privilege that a checkout paid for
const CheckoutStatusExisting = "EXISTING"

// CheckoutStatusPending means that the buyer finished checkout, but the payment has not cleared yet
const CheckoutStatusPending = "PENDING"

// CheckoutStatusRevoked means that the Privilege a checkout paid for was granted, then revoked
const CheckoutStatusRevoked = "REVOKED"

// CheckoutResult reports what a completed checkout did, and the Privilege it concerns
type CheckoutResult struct {
	Status    string          // One of the CheckoutStatus constants
	Privilege model.Privilege // The Privilege, unless the Status is PENDING
}

// IsGranted returns TRUE if this checkout's Privilege exists and is live
func (result CheckoutResult) IsGranted() bool {
	return (result.Status == CheckoutStatusGranted) || (result.Status == CheckoutStatusExisting)
}
