package middleware

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/labstack/echo/v4"
)

// Localhost is a middleware that admits only requests addressed to exactly "localhost",
// arriving from a loopback or private network address. Every other request receives a 404.
func Localhost() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {

		return func(ctx echo.Context) error {

			// RULE: The request must name exactly "localhost", which refuses DNS rebinding
			hostname, _, _ := strings.Cut(ctx.Request().Host, ":")

			if hostname != "localhost" {
				return ctx.NoContent(http.StatusNotFound)
			}

			// RULE: The peer must be loopback or private, because any client can write the Host header.
			// Private addresses are allowed because Docker delivers a published port from its gateway.
			if !isLocalPeer(ctx.Request().RemoteAddr) {
				return ctx.NoContent(http.StatusNotFound)
			}

			return next(ctx)
		}
	}
}

// isLocalPeer returns TRUE if a connection's remote address is a loopback or private IP address.
// An address that cannot be parsed is not local.
func isLocalPeer(remoteAddr string) bool {

	// Parse the "ip:port" form that net/http writes into Request.RemoteAddr
	addrPort, err := netip.ParseAddrPort(remoteAddr)

	if err != nil {
		return false
	}

	// Compare IPv4 peers that arrive on an IPv6 socket in their IPv4 form
	addr := addrPort.Addr().Unmap()

	if addr.IsLoopback() {
		return true
	}

	return addr.IsPrivate()
}
