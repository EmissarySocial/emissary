// Package stripeapi is a small, direct client for the Stripe REST API.
//
// It covers the handful of resources Emissary uses -- connected accounts and their onboarding
// links, checkout sessions, customers, prices, and subscriptions -- and returns Stripe's own typed values.  Every call takes the
// restricted API key and the connected account id explicitly, so nothing here holds
// credentials or reaches for ambient configuration.
//
// ConnectedAccount produces the remote.Option that scopes a request to a merchant's account
// under Stripe Connect.  Omitting it silently addresses the platform account instead, which
// is why it is a required argument rather than a default.
//
// APIVersion asks Stripe to answer in the version that stripe-go's structs describe.  Every
// call sends it, because Stripe otherwise uses the account's own default version.
//
// Connected accounts are created through Accounts v2 (AccountCreateV2, AccountLinkCreateV2), which sends
// APIVersionV2 instead, because stripe-go's version predates it.  AccountCreate and AccountLinkCreate are
// Accounts v1, for platforms that Stripe keeps off v2 (IsAccountsV2Blocked) and accounts created before.
// Account reads both kinds through v1.
//
// Every account call keeps Stripe's reason for a refusal as an APIError, which ErrorCode reads.
//
// ConstructEvent and ParseEventObject verify an inbound webhook event and read the few fields of
// its object that every API version shares, since a webhook endpoint keeps the version it was created with.
package stripeapi
