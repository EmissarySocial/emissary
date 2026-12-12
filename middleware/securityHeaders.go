package middleware

import (
	"github.com/labstack/echo/v4"
	echomw "github.com/labstack/echo/v4/middleware"
)

// SecurityHeaders stamps every response with Emissary's default browser-protection headers.
// A pipeline step such as `set-frame-policy` may replace them before the response is written.
func SecurityHeaders() echo.MiddlewareFunc {

	// RULE: HSTS stays with HttpsRedirect, which exempts local hosts and omits includeSubdomains
	return echomw.SecureWithConfig(echomw.SecureConfig{
		ContentTypeNosniff:    "nosniff",
		XFrameOptions:         "SAMEORIGIN",
		ContentSecurityPolicy: "frame-ancestors 'self'",
		ReferrerPolicy:        "strict-origin-when-cross-origin",
	})
}
