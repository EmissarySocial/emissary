package mastodon

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// WithTrustedHost returns middleware that sets each request's "Host" header to the hostname that
// the server trusts, so that the handlers open the same domain that the Authorizer checked.
func WithTrustedHost(hostname func(*http.Request) string) echo.MiddlewareFunc {

	return func(next echo.HandlerFunc) echo.HandlerFunc {

		return func(ctx echo.Context) error {

			// toot-echo's WithHost copies X-Forwarded-Host here even when the server does not
			// trust the proxy, so the trusted hostname is written back after it
			request := ctx.Request()
			request.Header.Set("Host", hostname(request))

			// Onward, to the right domain
			return next(ctx)
		}
	}
}
