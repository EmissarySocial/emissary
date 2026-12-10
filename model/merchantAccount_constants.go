package model

/******************************************
 * Merchant Account States
 ******************************************/

// MerchantAccountStatePending marks an account whose onboarding at the payment provider has not finished
const MerchantAccountStatePending = "PENDING"

// MerchantAccountStateReady marks an account that the payment provider says can take payments
const MerchantAccountStateReady = "READY"
