package server

import (
	"net/http"

	"github.com/benpate/digital-dome/dome"
)

// NewDigitalDome returns the Digital Dome that guards every domain, with Emissary's logged status
// codes and scored status codes.
func NewDigitalDome(clientIP dome.ClientIPResolver) *dome.Dome {

	return dome.New(
		clientIP, // resolve client IPs using the configured trusted-proxy strategy
		dome.LogStatusCodes(
			http.StatusBadRequest,
			http.StatusNotFound,
			http.StatusMethodNotAllowed,
			http.StatusInternalServerError,
		),
		dome.BlockStatusCodes( // replaces Dome's default list, so 403 is restated here
			http.StatusForbidden,
			http.StatusMethodNotAllowed, // safe only because every GET route also answers HEAD (BUG-143)
		),
	)
}
