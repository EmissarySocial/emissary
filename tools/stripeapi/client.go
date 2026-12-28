package stripeapi

// apiBase is the root of every Stripe API call
const apiBase = "https://api.stripe.com"

// production is the client that every exported call uses
var production = client{base: apiBase}

// client is where the account calls send their requests.  Only tests point one anywhere but Stripe.
type client struct {
	base            string // root of the Stripe API
	allowPrivateIPs bool   // lets a test reach a loopback server; never set in production
}

// endpoint returns the full URL of a Stripe API path
func (client client) endpoint(path string) string {

	// A zero-value client still calls the real Stripe API
	if client.base == "" {
		return apiBase + path
	}

	return client.base + path
}
