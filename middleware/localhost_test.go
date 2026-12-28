package middleware

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// invokeLocalhost runs one GET through the Localhost middleware and reports whether it reached the
// next handler, along with the status code the middleware wrote
func invokeLocalhost(t *testing.T, host string, remoteAddr string) (bool, int) {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, "/config", nil)
	request.Host = host
	request.RemoteAddr = remoteAddr

	recorder := httptest.NewRecorder()
	ctx := echo.New().NewContext(request, recorder)

	passed := false
	next := func(_ echo.Context) error {
		passed = true
		return nil
	}

	err := Localhost()(next)(ctx)
	require.NoError(t, err, "host %q from %q", host, remoteAddr)

	return passed, recorder.Code
}

// TestLocalhost_Admits verifies that "localhost" requests from loopback and private peers pass
func TestLocalhost_Admits(t *testing.T) {

	admit := func(host string, remoteAddr string) {
		t.Helper()
		passed, _ := invokeLocalhost(t, host, remoteAddr)
		require.True(t, passed, "host %q from %q must be admitted", host, remoteAddr)
	}

	// Loopback, in every form net/http can report it
	admit("localhost", "127.0.0.1:4000")
	admit("localhost:8888", "127.0.0.1:4000")
	admit("localhost", "127.8.9.10:4000")
	admit("localhost", "[::1]:4000")
	admit("localhost", "[::ffff:127.0.0.1]:4000")

	// Private peers, which is how Docker delivers a published port
	admit("localhost", "172.17.0.1:4000")
	admit("localhost", "192.168.65.1:4000")
	admit("localhost", "10.0.0.5:4000")
	admit("localhost", "[::ffff:10.0.0.5]:4000")
	admit("localhost", "[fd00::1]:4000")
}

// TestLocalhost_RefusesPublicPeers verifies that a spoofed "localhost" Host from a public peer is refused
func TestLocalhost_RefusesPublicPeers(t *testing.T) {

	refuse := func(remoteAddr string) {
		t.Helper()
		passed, status := invokeLocalhost(t, "localhost", remoteAddr)
		require.False(t, passed, "peer %q must be refused", remoteAddr)
		require.Equal(t, http.StatusNotFound, status, "peer %q", remoteAddr)
	}

	// Public addresses, which is the attack this middleware exists to stop
	refuse("203.0.113.5:4000")
	refuse("8.8.8.8:53")
	refuse("[2001:db8::1]:4000")
	refuse("[::ffff:203.0.113.5]:4000")

	// Non-public but not private: link-local and carrier-grade NAT
	refuse("169.254.1.1:4000")
	refuse("[fe80::1%eth0]:4000")
	refuse("100.64.0.1:4000")

	// Unspecified addresses are neither loopback nor private
	refuse("0.0.0.0:4000")
	refuse("[::]:4000")

	// Addresses that do not parse fail closed
	refuse("")
	refuse("127.0.0.1")
	refuse("::1")
	refuse("localhost:4000")
	refuse("not an address")
	refuse("127.0.0.1:99999")
	refuse("[::1:4000")
	refuse("\xff\xfe:4000")
}

// TestLocalhost_RefusesOtherHosts verifies that any Host but "localhost" is refused, even from loopback
func TestLocalhost_RefusesOtherHosts(t *testing.T) {

	refuse := func(host string) {
		t.Helper()
		passed, status := invokeLocalhost(t, host, "127.0.0.1:4000")
		require.False(t, passed, "host %q must be refused", host)
		require.Equal(t, http.StatusNotFound, status, "host %q", host)
	}

	// DNS rebinding: an attacker's name that resolves to loopback
	refuse("attacker.example")
	refuse("localhost.attacker.example")

	// Other spellings of the local machine are not "localhost"
	refuse("127.0.0.1")
	refuse("127.0.0.1:8888")
	refuse("[::1]:8888")
	refuse("LOCALHOST")
	refuse("emissary.local")
	refuse("")
}

// FuzzIsLocalPeer verifies that any remote address yields an answer without panicking, and that
// only a parseable address is ever admitted
func FuzzIsLocalPeer(f *testing.F) {

	for _, seed := range []string{"127.0.0.1:4000", "[::1]:4000", "172.17.0.1:4000", "203.0.113.5:4000", "", "[fe80::1%eth0]:4000", "\xff:1"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, remoteAddr string) {

		if !isLocalPeer(remoteAddr) {
			return
		}

		addrPort, err := netip.ParseAddrPort(remoteAddr)
		require.NoError(t, err, "admitted %q, which does not parse", remoteAddr)

		addr := addrPort.Addr().Unmap()
		require.True(t, addr.IsLoopback() || addr.IsPrivate(), "admitted %q", remoteAddr)
	})
}
