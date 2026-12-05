package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

// TestWebPush_EndpointIsAllowed_Production confirms the registration guard rejects internal
// endpoints (the SSRF targets from the report) while permitting real push-service hosts.
func TestWebPush_EndpointIsAllowed_Production(t *testing.T) {

	service := &WebPush{allowPrivateIPs: false}

	// Internal / SSRF targets must be rejected.
	require.False(t, service.EndpointIsAllowed("http://169.254.169.254/latest/meta-data/"))
	require.False(t, service.EndpointIsAllowed("http://127.0.0.1:8080/@me"))
	require.False(t, service.EndpointIsAllowed("http://localhost/x"))
	require.False(t, service.EndpointIsAllowed("http://10.0.0.5:27017/"))
	require.False(t, service.EndpointIsAllowed("http://mongo.internal/"))

	// Real push-service endpoints must be allowed.
	require.True(t, service.EndpointIsAllowed("https://fcm.googleapis.com/fcm/send/abc123"))
	require.True(t, service.EndpointIsAllowed("https://updates.push.services.mozilla.com/wpush/v2/xyz"))
}

// TestWebPush_EndpointIsAllowed_DevAllowsAll confirms a local/dev instance keeps its ability to
// reach private addresses (so it can talk to itself), matching ActivityStream.AllowPrivateIPs().
func TestWebPush_EndpointIsAllowed_DevAllowsAll(t *testing.T) {

	service := &WebPush{allowPrivateIPs: true}

	require.True(t, service.EndpointIsAllowed("http://169.254.169.254/latest/meta-data/"))
	require.True(t, service.EndpointIsAllowed("http://127.0.0.1:8080/@me"))
}

// TestVapidSubscriber_IsAlwaysBare confirms every value this function can return is a bare address
//
// webpush-go prepends "mailto:" to any subscriber that does not begin with "https:", so a "mailto:"
// URI double-prefixes inside the signed token and the push service rejects the whole JWT.
func TestVapidSubscriber_IsAlwaysBare(t *testing.T) {

	subscribers := []string{
		vapidSubscriber("owner@example.social", "example.social"), // configured owner
		vapidSubscriber("", "example.social"),                     // derived from hostname
		vapidSubscriber("", "127.0.0.1"),                          // fallback
		vapidSubscriber("not-an-email", "127.0.0.1"),              // invalid owner -> fallback
	}

	for _, subscriber := range subscribers {
		require.NotContains(t, subscriber, "mailto:", "VAPID subscriber must be BARE -- webpush-go adds the scheme")
	}
}

// TestVapidSubscriber_PrefersOwnerEmail confirms the Domain owner's real address wins
func TestVapidSubscriber_PrefersOwnerEmail(t *testing.T) {

	require.Equal(t, "owner@example.social", vapidSubscriber("owner@example.social", "example.social"))

	// Even on a local/dev host, a real configured owner beats the placeholder.
	require.Equal(t, "owner@example.social", vapidSubscriber("owner@example.social", "127.0.0.1"))
}

// TestVapidSubscriber_RejectsUnusableOwnerEmail confirms an empty, malformed, or
// display-name-wrapped owner address falls back instead of being forwarded
func TestVapidSubscriber_RejectsUnusableOwnerEmail(t *testing.T) {

	require.Equal(t, vapidSubscriberFallback, vapidSubscriber("", "127.0.0.1"))
	require.Equal(t, vapidSubscriberFallback, vapidSubscriber("not-an-email", "127.0.0.1"))
	require.Equal(t, vapidSubscriberFallback, vapidSubscriber("Ben <ben@example.social>", "127.0.0.1"))
}

// TestVapidSubscriber_LocalHostsFallBack confirms a local/dev host yields the placeholder rather
// than a contact nobody could reach
func TestVapidSubscriber_LocalHostsFallBack(t *testing.T) {

	require.Equal(t, vapidSubscriberFallback, vapidSubscriber("", "127.0.0.1"))
	require.Equal(t, vapidSubscriberFallback, vapidSubscriber("", "127.0.0.1:8080"))
	require.Equal(t, vapidSubscriberFallback, vapidSubscriber("", "localhost"))
	require.Equal(t, vapidSubscriberFallback, vapidSubscriber("", "localhost:8080"))
	require.Equal(t, vapidSubscriberFallback, vapidSubscriber("", "http://localhost:8080"))

	// A dotless host cannot be an email domain either.
	require.Equal(t, vapidSubscriberFallback, vapidSubscriber("", "intranet"))
}

// TestVapidSubscriber_DerivedFromHostname confirms that with no configured owner, a production
// hostname still yields a plausible contact, and that a port never survives into it
func TestVapidSubscriber_DerivedFromHostname(t *testing.T) {

	require.Equal(t, "admin@example.social", vapidSubscriber("", "example.social"))
	require.Equal(t, "admin@example.social", vapidSubscriber("", "example.social:8443"))
	require.Equal(t, "admin@example.social", vapidSubscriber("", "https://example.social/"))
}

// TestWebPushHTTPClient_BlocksLoopback confirms the delivery-time guard: the production client
// refuses to connect to a loopback address (the authoritative, rebinding-safe backstop), while the
// dev client connects normally.
func TestWebPushHTTPClient_BlocksLoopback(t *testing.T) {

	// A loopback httptest server stands in for any internal target.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	// The guarded (production) client must refuse to connect to the loopback address.
	guarded := webPushHTTPClient(false)
	_, err := guarded.Get(server.URL)
	require.Error(t, err)

	// The unguarded (dev) client connects normally.
	dev := webPushHTTPClient(true)
	response, err := dev.Get(server.URL)
	require.Nil(t, err)
	defer derp.ReportFunc(response.Body.Close)

	require.Equal(t, http.StatusOK, response.StatusCode)
}

// TestWebPush_VapidKeys pins that the keypair is generated once, stored on the Domain record, and
// then read from the cache, and that a keypair already stored is never overwritten (BUG-89).
func TestWebPush_VapidKeys(t *testing.T) {

	t.Run("FirstUseGeneratesAndStores", func(t *testing.T) {

		domainService, session := newTestDomainService(t, "example.com")
		domainService.publish(storeTestDomain(t, session, "example.com"))
		service := WebPush{domainService: domainService}

		public, private, err := service.vapidKeys(session)
		require.NoError(t, err)
		require.NotEmpty(t, public)
		require.NotEmpty(t, private)

		// Both halves reach the database and the cache
		stored := loadStoredDomain(t, session)
		require.Equal(t, public, stored.Data[domainDataVAPIDPublicKey])
		require.Equal(t, private, stored.Data[domainDataVAPIDPrivateKey])
		require.Equal(t, public, domainService.Cached().Data[domainDataVAPIDPublicKey])

		// The second call is served from the cache, with no further write
		publicAgain, privateAgain, err := service.vapidKeys(session)
		require.NoError(t, err)
		require.Equal(t, public, publicAgain)
		require.Equal(t, private, privateAgain)
		require.Equal(t, stored.Revision, loadStoredDomain(t, session).Revision)
	})

	t.Run("StoredKeysWinOverAStaleCache", func(t *testing.T) {

		domainService, session := newTestDomainService(t, "example.com")

		// Another node generated and stored a keypair that this node's cache has not seen
		stored := storeTestDomain(t, session, "example.com")
		stored.Data[domainDataVAPIDPublicKey] = "stored-public"
		stored.Data[domainDataVAPIDPrivateKey] = "stored-private"
		require.NoError(t, session.Collection("Domain").Save(&stored, "Keys"))

		stale := model.NewWritableDomain()
		stale.Hostname = "example.com"
		domainService.publish(stale)

		service := WebPush{domainService: domainService}

		public, private, err := service.vapidKeys(session)
		require.NoError(t, err)
		require.Equal(t, "stored-public", public)
		require.Equal(t, "stored-private", private)
		require.Equal(t, stored.Revision, loadStoredDomain(t, session).Revision)
	})

	t.Run("NilDataMap", func(t *testing.T) {

		domainService, session := newTestDomainService(t, "example.com")

		// A record stored before Data existed decodes with a nil map
		stored := storeTestDomain(t, session, "example.com")
		stored.Data = nil
		require.NoError(t, session.Collection("Domain").Save(&stored, "No data"))
		domainService.publish(stored)

		service := WebPush{domainService: domainService}

		public, _, err := service.vapidKeys(session)
		require.NoError(t, err)
		require.Equal(t, public, loadStoredDomain(t, session).Data[domainDataVAPIDPublicKey])
	})

	t.Run("LoadFails", func(t *testing.T) {

		domainService := NewDomain()
		service := WebPush{domainService: &domainService}

		_, _, err := service.vapidKeys(failingSession{})
		require.Error(t, err)
		require.Empty(t, domainService.Cached().Data)
	})

	t.Run("SaveFails", func(t *testing.T) {

		domainService, session := newTestDomainService(t, "example.com")
		storeTestDomain(t, session, "example.com")
		storeInvalidDomain(t, session)
		before := domainService.Cached()

		service := WebPush{domainService: domainService}

		_, _, err := service.vapidKeys(session)
		require.Error(t, err)
		require.Same(t, before, domainService.Cached())
	})
}

// TestWebPush_StoredVAPIDKeys pins that a keypair counts only when both halves are present
func TestWebPush_StoredVAPIDKeys(t *testing.T) {

	readOnlyDomain := model.NewDomain()

	_, _, ok := storedVAPIDKeys(&readOnlyDomain)
	require.False(t, ok)

	readOnlyDomain.Data[domainDataVAPIDPublicKey] = "public"
	_, _, ok = storedVAPIDKeys(&readOnlyDomain)
	require.False(t, ok)

	readOnlyDomain.Data[domainDataVAPIDPrivateKey] = "private"
	public, private, ok := storedVAPIDKeys(&readOnlyDomain)
	require.True(t, ok)
	require.Equal(t, "public", public)
	require.Equal(t, "private", private)

	// A nil map reads as no keys rather than panicking
	readOnlyDomain.Data = nil
	_, _, ok = storedVAPIDKeys(&readOnlyDomain)
	require.False(t, ok)
}

/******************************************
 * Pinning tests for the rest of webPush.go
 ******************************************/

// svcbErrorBody is a response body whose Close always fails
type svcbErrorBody struct {
	io.Reader
}

// Close returns a synthetic error
func (svcbErrorBody) Close() error {
	return svcbFault
}

// svcbPushService returns a WebPush service on example.com with a stored Domain, and a session that reaches it
func svcbPushService(t *testing.T) (*WebPush, data.Session) {

	t.Helper()

	domainService, session := newTestDomainService(t, "example.com")
	domainService.publish(storeTestDomain(t, session, "example.com"))

	return &WebPush{domainService: domainService, httpClient: webPushHTTPClient(true), hostname: "example.com"}, session
}

// TestWebPush_Lifecycle pins what Refresh reads from the factory, and that only a local hostname may reach private addresses
func TestWebPush_Lifecycle(t *testing.T) {

	require.Equal(t, WebPush{}, NewWebPush())

	// check refreshes a service for one hostname and compares its network policy
	check := func(name string, hostname string, expectPrivate bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			factory := &Factory{}
			factory.config.Hostname = hostname
			factory.config.Owner.EmailAddress = "owner@example.com"

			service := NewWebPush()
			service.Refresh(factory)

			require.Same(t, factory.Domain(), service.domainService)
			require.Equal(t, hostname, service.hostname)
			require.Equal(t, "owner@example.com", service.ownerEmail)
			require.Equal(t, expectPrivate, service.allowPrivateIPs)
			require.NotNil(t, service.httpClient)
			require.Equal(t, webPushTimeout, service.httpClient.Timeout)
			require.Equal(t, expectPrivate, service.httpClient.Transport == nil, "only the guarded client has a transport of its own")
			require.Equal(t, expectPrivate, service.EndpointIsAllowed("http://127.0.0.1/push"))

			before := service
			service.Close()
			require.Equal(t, before, service)
		})
	}

	check("a public hostname is guarded", "example.com", false)
	check("localhost may reach private addresses", "localhost", true)
	check("a .local hostname may reach private addresses", "emissary.local", true)
	check("an empty hostname is guarded", "", false)
}

// TestWebPush_PublicKey pins that the public half of the Domain's keypair is returned, and made on first use
func TestWebPush_PublicKey(t *testing.T) {

	service, session := svcbPushService(t)

	public, err := service.PublicKey(session)
	require.NoError(t, err)
	require.NotEmpty(t, public)
	require.Equal(t, public, loadStoredDomain(t, session).Data[domainDataVAPIDPublicKey])

	// The key is an uncompressed P-256 point: 65 bytes that begin with 0x04
	decoded, err := decodeBase64URL(public)
	require.NoError(t, err)
	require.Len(t, decoded, 65)
	require.Equal(t, byte(0x04), decoded[0])

	again, err := service.PublicKey(session)
	require.NoError(t, err)
	require.Equal(t, public, again)

	t.Run("a Domain that cannot be loaded returns no key", func(t *testing.T) {
		domainService := NewDomain()
		broken := WebPush{domainService: &domainService}

		public, err := broken.PublicKey(failingSession{})
		require.Error(t, err)
		require.Empty(t, public)
	})
}

// TestWebPush_Send pins what a delivery sends, and what it returns for each answer from the push service
func TestWebPush_Send(t *testing.T) {

	client := newTestPushClient(t)

	// newPushServer returns a stand-in push service that answers with the given status and body
	newPushServer := func(t *testing.T, status int, body string, received **http.Request) *httptest.Server {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if received != nil {
				*received = r
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(server.Close)
		return server
	}

	t.Run("a delivery is encrypted, signed, and returns the service's status", func(t *testing.T) {
		service, session := svcbPushService(t)
		service.ownerEmail = "owner@example.com"

		var received *http.Request
		server := newPushServer(t, http.StatusCreated, "", &received)

		status, err := service.Send(session, server.URL+"/push/abc", client.p256dh(), client.authSecret(), []byte(`{"title":"hello"}`))
		require.NoError(t, err)
		require.Equal(t, http.StatusCreated, status)

		require.NotNil(t, received)
		require.Equal(t, http.MethodPost, received.Method)
		require.Equal(t, "/push/abc", received.URL.Path)
		require.Equal(t, "aes128gcm", received.Header.Get("Content-Encoding"))
		require.Equal(t, "3600", received.Header.Get("TTL"))

		// The VAPID token names the public key that the Domain stores, and the owner as its contact
		public, err := service.PublicKey(session)
		require.NoError(t, err)

		authorization := received.Header.Get("Authorization")
		require.True(t, strings.HasPrefix(authorization, "vapid t="), authorization)
		require.True(t, strings.HasSuffix(authorization, ", k="+public), authorization)

		token, _, found := strings.Cut(strings.TrimPrefix(authorization, "vapid t="), ",")
		require.True(t, found)

		vapidKeyBytes, err := decodeBase64URL(public)
		require.NoError(t, err)
		verifyKey, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), vapidKeyBytes)
		require.NoError(t, err)

		parsed, err := jwt.Parse(token, func(*jwt.Token) (any, error) { return verifyKey, nil }, jwt.WithValidMethods([]string{"ES256"}))
		require.NoError(t, err)

		claims, ok := parsed.Claims.(jwt.MapClaims)
		require.True(t, ok)
		require.Equal(t, server.URL, claims["aud"])
		require.Equal(t, "mailto:owner@example.com", claims["sub"], "the scheme is added once, by the library")
	})

	// checkStatus confirms that a status the service answers is returned without an error
	checkStatus := func(name string, status int, body string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			service, session := svcbPushService(t)
			server := newPushServer(t, status, body, nil)

			result, err := service.Send(session, server.URL, client.p256dh(), client.authSecret(), []byte("hello"))
			require.NoError(t, err)
			require.Equal(t, status, result)
		})
	}

	checkStatus("200 is returned", http.StatusOK, "")
	checkStatus("404 is returned for the caller to prune", http.StatusNotFound, "")
	checkStatus("410 is returned for the caller to prune", http.StatusGone, `{"reason":"Unregistered"}`)
	checkStatus("403 with a reason is returned", http.StatusForbidden, `{"reason":"BadJwtToken"}`)
	checkStatus("500 with a body over the logging limit is returned", http.StatusInternalServerError, strings.Repeat("x", webPushErrorBodyMaxLength*4))
	checkStatus("an empty payload is delivered", http.StatusCreated, "")

	t.Run("a Domain that cannot be loaded sends nothing", func(t *testing.T) {
		domainService := NewDomain()
		service := WebPush{domainService: &domainService}

		status, err := service.Send(failingSession{}, "https://push.example.com/abc", client.p256dh(), client.authSecret(), []byte("hello"))
		require.Error(t, err)
		require.Zero(t, status)
	})

	// checkErr confirms that a delivery fails before any status is known
	checkErr := func(name string, mutate func(service *WebPush) (endpoint string, p256dh string, auth string)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			service, session := svcbPushService(t)
			endpoint, p256dh, auth := mutate(service)

			status, err := service.Send(session, endpoint, p256dh, auth, []byte("hello"))
			require.Error(t, err)
			require.Zero(t, status)
		})
	}

	checkErr("a p256dh key that is not base64 is refused", func(*WebPush) (string, string, string) {
		return "https://push.example.com/abc", "!!!not-base64!!!", client.authSecret()
	})

	checkErr("a p256dh key that is not a curve point is refused", func(*WebPush) (string, string, string) {
		return "https://push.example.com/abc", "AAAA", client.authSecret()
	})

	checkErr("an empty p256dh key is refused", func(*WebPush) (string, string, string) {
		return "https://push.example.com/abc", "", client.authSecret()
	})

	checkErr("an auth secret that is not base64 is refused", func(*WebPush) (string, string, string) {
		return "https://push.example.com/abc", client.p256dh(), "!!!not-base64!!!"
	})

	checkErr("an endpoint that is not a URL is refused", func(*WebPush) (string, string, string) {
		return "http://[::1", client.p256dh(), client.authSecret()
	})

	checkErr("an empty endpoint is refused", func(*WebPush) (string, string, string) {
		return "", client.p256dh(), client.authSecret()
	})

	checkErr("a push service that is not listening is an error", func(*WebPush) (string, string, string) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		return server.URL, client.p256dh(), client.authSecret()
	})

	checkErr("a service that was never refreshed falls back to the guarded client", func(service *WebPush) (string, string, string) {
		service.httpClient = nil
		server := newPushServer(t, http.StatusCreated, "", nil)
		return server.URL, client.p256dh(), client.authSecret()
	})

	checkErr("stored keys that are not keys are refused", func(service *WebPush) (string, string, string) {
		writableDomain := model.NewWritableDomain()
		writableDomain.Hostname = "example.com"
		writableDomain.Data[domainDataVAPIDPublicKey] = "not-a-key"
		writableDomain.Data[domainDataVAPIDPrivateKey] = "!!!"
		service.domainService.publish(writableDomain)
		return "https://push.example.com/abc", client.p256dh(), client.authSecret()
	})

	// The "returned no response" branch needs an HTTP client that answers (nil, nil), and
	// *http.Client turns that answer into an error of its own, so the branch cannot be reached.
}

// TestPushResponseStatus pins that the status is returned for every response, and a failed close is reported
func TestPushResponseStatus(t *testing.T) {

	// check compares the status returned for one response, and the errors reported while reading it
	check := func(name string, status int, body io.ReadCloser, expectedReports int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			capture := captureReports(t)
			response := &http.Response{StatusCode: status, Body: body}

			require.Equal(t, status, pushResponseStatus(response, "service.test", "https://push.example.com/abc", "owner@example.com"))
			require.Len(t, capture.reported(), expectedReports)
		})
	}

	check("200", http.StatusOK, io.NopCloser(strings.NewReader("")), 0)
	check("299 is the last success", 299, io.NopCloser(strings.NewReader("ignored")), 0)
	check("199 is a rejection", 199, io.NopCloser(strings.NewReader("early")), 0)
	check("300 is a rejection", 300, io.NopCloser(strings.NewReader("moved")), 0)
	check("a status of zero is a rejection", 0, io.NopCloser(strings.NewReader("")), 0)
	check("a negative status is a rejection", -1, io.NopCloser(strings.NewReader("")), 0)
	check("a body that is not UTF-8", http.StatusForbidden, io.NopCloser(strings.NewReader("\xff\xfe")), 0)
	check("a body that cannot be read", http.StatusForbidden, io.NopCloser(iotest.ErrReader(svcbFault)), 0)
	check("a body that cannot be closed is reported", http.StatusOK, svcbErrorBody{Reader: strings.NewReader("")}, 1)
	check("a rejected body that cannot be closed is reported", http.StatusGone, svcbErrorBody{Reader: strings.NewReader("gone")}, 1)

	t.Run("only the first 1024 bytes of a rejection are read", func(t *testing.T) {
		body := strings.NewReader(strings.Repeat("x", webPushErrorBodyMaxLength+100))
		response := &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(body)}

		require.Equal(t, http.StatusBadRequest, pushResponseStatus(response, "service.test", "", ""))
		require.Equal(t, 100, body.Len())
	})

	t.Run("an accepted body is not read", func(t *testing.T) {
		body := strings.NewReader("unread")
		response := &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(body)}

		require.Equal(t, http.StatusCreated, pushResponseStatus(response, "service.test", "", ""))
		require.Equal(t, 6, body.Len())
	})
}

// TestBlockNonPublicAddress pins which dial addresses the guarded client refuses
func TestBlockNonPublicAddress(t *testing.T) {

	// checkAllowed confirms that a connection to the address may proceed
	checkAllowed := func(name string, address string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.NoError(t, blockNonPublicAddress("tcp", address, nil))
		})
	}

	// checkBlocked confirms that a connection to the address is refused as Forbidden
	checkBlocked := func(name string, address string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := blockNonPublicAddress("tcp", address, nil)
			require.True(t, derp.IsForbidden(err), "%v", err)
		})
	}

	// checkInvalid confirms that an address with no host and port is refused, and not as Forbidden
	checkInvalid := func(name string, address string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := blockNonPublicAddress("tcp", address, nil)
			require.Error(t, err)
			require.False(t, derp.IsForbidden(err))
		})
	}

	checkAllowed("a public IPv4 address", "93.184.216.34:443")
	checkAllowed("a public IPv6 address", "[2606:2800:220:1:248:1893:25c8:1946]:443")

	checkBlocked("IPv4 loopback", "127.0.0.1:443")
	checkBlocked("IPv6 loopback", "[::1]:443")
	checkBlocked("a 10/8 address", "10.0.0.1:80")
	checkBlocked("a 172.16/12 address", "172.16.0.1:80")
	checkBlocked("a 192.168/16 address", "192.168.1.1:80")
	checkBlocked("the cloud metadata address", "169.254.169.254:80")
	checkBlocked("the unspecified address", "0.0.0.0:80")
	checkBlocked("an IPv6 unique local address", "[fd00::1]:443")
	checkBlocked("an IPv6 link-local address", "[fe80::1]:443")
	checkBlocked("an IPv4-mapped loopback address", "[::ffff:127.0.0.1]:443")
	checkBlocked("a hostname, which is never an IP address", "example.com:443")
	checkBlocked("an empty host", ":443")

	checkInvalid("an address with no port", "93.184.216.34")
	checkInvalid("an empty address", "")
	checkInvalid("an IPv6 address with no brackets", "::1:443")
	checkInvalid("an address with two ports", "93.184.216.34:443:443")
}

// TestWebPushHTTPClient pins the shape of the two clients
func TestWebPushHTTPClient(t *testing.T) {

	dev := webPushHTTPClient(true)
	require.Equal(t, webPushTimeout, dev.Timeout)
	require.Nil(t, dev.Transport, "the dev client uses the default transport")

	guarded := webPushHTTPClient(false)
	require.Equal(t, webPushTimeout, guarded.Timeout)

	transport, ok := guarded.Transport.(*http.Transport)
	require.True(t, ok)
	require.NotNil(t, transport.DialContext)
	require.NotSame(t, http.DefaultTransport, transport, "the default transport is cloned, never changed")

	// Each call builds a transport of its own
	require.NotSame(t, guarded.Transport, webPushHTTPClient(false).Transport)

	// The bare-transport fallback runs only when http.DefaultTransport is not an *http.Transport.
	// Swapping that global would race with every other test's requests, so it is not exercised.
}

// TestIsBareEmailAddress pins which values count as an email address and nothing else
func TestIsBareEmailAddress(t *testing.T) {

	// check compares isBareEmailAddress for one value
	check := func(name string, value string, expected bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, isBareEmailAddress(value))
		})
	}

	check("a plain address", "ben@example.com", true)
	check("an address with a plus tag", "ben+push@example.com", true)
	check("an address at a single-label host", "ben@localhost", true)
	check("an address with upper case letters", "Ben@Example.COM", true)

	check("an empty value", "", false)
	check("a display name", "Ben <ben@example.com>", false)
	check("angle brackets alone", "<ben@example.com>", false)
	check("a mailto URI", "mailto:ben@example.com", false)
	check("a leading space", " ben@example.com", false)
	check("a trailing space", "ben@example.com ", false)
	check("no domain", "ben@", false)
	check("no local part", "@example.com", false)
	check("no at sign", "example.com", false)
	check("two addresses", "ben@example.com, sarah@example.com", false)
	check("a line break", "ben@example.com\r\nBcc: x@example.com", false)
	check("a value that is not UTF-8", "\xff@example.com", false)
}

// TestVapidSubscriber_Hostnames pins the contact derived from each shape of hostname
func TestVapidSubscriber_Hostnames(t *testing.T) {

	// check compares the subscriber for one owner address and hostname
	check := func(name string, adminEmail string, hostname string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, vapidSubscriber(adminEmail, hostname))
		})
	}

	check("the owner's address wins over the hostname", "owner@example.org", "example.com", "owner@example.org")
	check("the owner's address wins on a local host", "owner@example.org", "localhost", "owner@example.org")
	check("a port is dropped", "", "example.com:8080", "admin@example.com")
	check("a full URL is reduced to its host", "", "https://example.com/path", "admin@example.com")
	check("an empty hostname falls back", "", "", vapidSubscriberFallback)
	check("a single-label hostname falls back", "", "intranet", vapidSubscriberFallback)
	check("an IP address on a private network falls back", "", "192.168.1.10", vapidSubscriberFallback)
	check("an owner address with a display name is ignored", "Owner <owner@example.org>", "example.com", "admin@example.com")
	check("a mailto owner address is ignored", "mailto:owner@example.org", "example.com", "admin@example.com")
}

// FuzzVapidSubscriber checks that the subscriber is always a bare address, whatever it is derived from
func FuzzVapidSubscriber(f *testing.F) {

	f.Add("owner@example.org", "example.com")
	f.Add("", "example.com:8080")
	f.Add("", "localhost")
	f.Add("mailto:owner@example.org", "https://example.com/path")
	f.Add("Owner <owner@example.org>", "")
	f.Add("\xff", "\xfe.\xfd")

	f.Fuzz(func(t *testing.T, adminEmail string, hostname string) {

		subscriber := vapidSubscriber(adminEmail, hostname)

		require.NotEmpty(t, subscriber)
		require.False(t, strings.HasPrefix(subscriber, "mailto:"), "%q", subscriber)

		if isBareEmailAddress(adminEmail) {
			require.Equal(t, adminEmail, subscriber)
			return
		}

		require.True(t, strings.HasPrefix(subscriber, "admin@"), "%q", subscriber)
	})
}

// FuzzIsBareEmailAddress checks that an accepted value has one at sign's worth of address and no display name
func FuzzIsBareEmailAddress(f *testing.F) {

	f.Add("ben@example.com")
	f.Add("")
	f.Add("Ben <ben@example.com>")
	f.Add("mailto:ben@example.com")
	f.Add(" ben@example.com")
	f.Add("\xff@example.com")

	f.Fuzz(func(t *testing.T, value string) {

		if !isBareEmailAddress(value) {
			return
		}

		require.Contains(t, value, "@")
		require.NotContains(t, value, "<")
		require.Equal(t, strings.TrimSpace(value), value)
	})
}

// FuzzBlockNonPublicAddress checks that loopback is never allowed, and that no address panics
func FuzzBlockNonPublicAddress(f *testing.F) {

	f.Add("93.184.216.34:443")
	f.Add("127.0.0.1:443")
	f.Add("[::1]:443")
	f.Add("")
	f.Add("example.com:443")
	f.Add("\xff:\xfe")

	f.Fuzz(func(t *testing.T, address string) {

		err := blockNonPublicAddress("tcp", address, nil)

		if err != nil {
			return
		}

		// Whatever is allowed is an IP address that is neither loopback nor private
		host, _, splitErr := net.SplitHostPort(address)
		require.NoError(t, splitErr)

		ip := net.ParseIP(host)
		require.NotNil(t, ip, "allowed %q", address)
		require.False(t, ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast(), "allowed %q", address)
	})
}

// FuzzWebPush_EndpointIsAllowed checks that a dev instance allows everything, and no endpoint panics
func FuzzWebPush_EndpointIsAllowed(f *testing.F) {

	f.Add("https://fcm.googleapis.com/fcm/send/abc")
	f.Add("http://127.0.0.1/push")
	f.Add("http://localhost:8080/push")
	f.Add("")
	f.Add("http://[::1")
	f.Add("\xff\xfe")

	production := &WebPush{}
	dev := &WebPush{allowPrivateIPs: true}

	f.Fuzz(func(t *testing.T, endpoint string) {
		require.True(t, dev.EndpointIsAllowed(endpoint))
		_ = production.EndpointIsAllowed(endpoint)
	})
}
