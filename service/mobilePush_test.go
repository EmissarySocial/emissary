package service

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

// testPushClient is a mobile app's push keys: the private key stays on the device
type testPushClient struct {
	privateKey *ecdh.PrivateKey
	auth       []byte
}

// newTestPushClient generates push keys the way a mobile app does
func newTestPushClient(t *testing.T) testPushClient {
	t.Helper()

	privateKey, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)

	auth := make([]byte, 16)
	_, err = rand.Read(auth)
	require.NoError(t, err)

	return testPushClient{privateKey: privateKey, auth: auth}
}

// p256dh returns the client's public key as clients send it
func (client testPushClient) p256dh() string {
	return base64.RawURLEncoding.EncodeToString(client.privateKey.PublicKey().Bytes())
}

// authSecret returns the client's auth secret as clients send it
func (client testPushClient) authSecret() string {
	return base64.RawURLEncoding.EncodeToString(client.auth)
}

// decrypt reverses aesgcm exactly as Ice Cubes and the official app do (NotificationServiceSupport.swift),
// written out separately so it does not share code with the sender
func (client testPushClient) decrypt(t *testing.T, ciphertext []byte, salt []byte, serverPublic []byte) []byte {
	t.Helper()

	serverKey, err := ecdh.P256().NewPublicKey(serverPublic)
	require.NoError(t, err)

	shared, err := client.privateKey.ECDH(serverKey)
	require.NoError(t, err)

	keyMaterial, err := hkdf.Key(sha256.New, shared, client.auth, "Content-Encoding: auth\x00", 32)
	require.NoError(t, err)

	info := func(contentType string) string {
		clientPublic := client.privateKey.PublicKey().Bytes()
		var result []byte
		result = append(result, "Content-Encoding: "...)
		result = append(result, contentType...)
		result = append(result, 0)
		result = append(result, "P-256"...)
		result = append(result, 0, 0, 65)
		result = append(result, clientPublic...)
		result = append(result, 0, 65)
		result = append(result, serverPublic...)
		return string(result)
	}

	key, err := hkdf.Key(sha256.New, keyMaterial, salt, info("aesgcm"), 16)
	require.NoError(t, err)

	nonce, err := hkdf.Key(sha256.New, keyMaterial, salt, info("nonce"), 12)
	require.NoError(t, err)

	block, err := aes.NewCipher(key)
	require.NoError(t, err)

	gcm, err := cipher.NewGCM(block)
	require.NoError(t, err)

	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	require.NoError(t, err)

	// The first two bytes give the padding length
	paddingLength := int(plaintext[0])*256 + int(plaintext[1])
	return plaintext[2+paddingLength:]
}

// TestEncryptAesgcm_ClientCanDecrypt confirms a mobile app recovers the exact payload
func TestEncryptAesgcm_ClientCanDecrypt(t *testing.T) {

	client := newTestPushClient(t)
	payload := []byte(`{"notification_id":1,"title":"Tester mentioned you","body":"hello"}`)

	ciphertext, salt, serverPublic, err := encryptAesgcm(client.p256dh(), client.authSecret(), payload)
	require.NoError(t, err)
	require.Len(t, salt, 16)
	require.Len(t, serverPublic, 65)

	require.Equal(t, payload, client.decrypt(t, ciphertext, salt, serverPublic))
}

// TestEncryptAesgcm_AcceptsPaddedKeys confirms keys sent with base64 padding still work
func TestEncryptAesgcm_AcceptsPaddedKeys(t *testing.T) {

	client := newTestPushClient(t)
	payload := []byte("padded")

	padded := base64.URLEncoding.EncodeToString(client.privateKey.PublicKey().Bytes())
	paddedAuth := base64.URLEncoding.EncodeToString(client.auth)
	require.True(t, strings.HasSuffix(paddedAuth, "="))

	ciphertext, salt, serverPublic, err := encryptAesgcm(padded, paddedAuth, payload)
	require.NoError(t, err)
	require.Equal(t, payload, client.decrypt(t, ciphertext, salt, serverPublic))
}

// TestEncryptAesgcm_RejectsBadKeys confirms an unusable client key is an error, not a garbled push
func TestEncryptAesgcm_RejectsBadKeys(t *testing.T) {

	client := newTestPushClient(t)

	_, _, _, err := encryptAesgcm("not-a-key", client.authSecret(), []byte("x"))
	require.Error(t, err)

	_, _, _, err = encryptAesgcm(client.p256dh(), "%%%", []byte("x"))
	require.Error(t, err)
}

// TestMobilePush_Send delivers to a stand-in push relay and checks what a relay forwards to the
// device: the aesgcm headers, a valid VAPID token, and a body the client decrypts to the payload
func TestMobilePush_Send(t *testing.T) {

	var received *http.Request
	var receivedBody []byte

	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = r
		receivedBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer relay.Close()

	domainService, session := newTestDomainService(t, "example.com")
	domainService.publish(storeTestDomain(t, session, "example.com"))
	webPush := WebPush{domainService: domainService, httpClient: webPushHTTPClient(true), hostname: "example.com"}
	service := MobilePush{webPush: &webPush}

	public, _, err := webPush.vapidKeys(session)
	require.NoError(t, err)

	client := newTestPushClient(t)
	payload := []byte(`{"notification_id":1792610942703,"title":"Tester mentioned you","body":"hello"}`)

	status, err := service.Send(session, relay.URL+"/push/device-token/demo@example.com", client.p256dh(), client.authSecret(), payload)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, status)
	require.NotNil(t, received)

	require.Equal(t, "aesgcm", received.Header.Get("Content-Encoding"))
	require.Equal(t, "3600", received.Header.Get("TTL"))

	// The salt and server key travel in headers
	salt, err := decodeBase64URL(strings.TrimPrefix(received.Header.Get("Encryption"), "salt="))
	require.NoError(t, err)

	cryptoKey := received.Header.Get("Crypto-Key")
	dh, vapidPublic, found := strings.Cut(cryptoKey, ";p256ecdsa=")
	require.True(t, found, cryptoKey)
	require.Equal(t, public, vapidPublic)

	serverPublic, err := decodeBase64URL(strings.TrimPrefix(dh, "dh="))
	require.NoError(t, err)

	require.Equal(t, payload, client.decrypt(t, receivedBody, salt, serverPublic))

	// The VAPID token is signed by the domain's key and names the relay as its audience
	token := strings.TrimPrefix(received.Header.Get("Authorization"), "WebPush ")
	vapidKeyBytes, err := decodeBase64URL(public)
	require.NoError(t, err)

	verifyKey, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), vapidKeyBytes)
	require.NoError(t, err)

	parsed, err := jwt.Parse(token, func(*jwt.Token) (any, error) { return verifyKey, nil }, jwt.WithValidMethods([]string{"ES256"}))
	require.NoError(t, err)

	claims := parsed.Claims.(jwt.MapClaims)
	require.Equal(t, relay.URL, claims["aud"])
	require.True(t, strings.HasPrefix(claims["sub"].(string), "mailto:"))
}

/******************************************
 * Pinning tests for the rest of mobilePush.go
 ******************************************/

// TestMobilePush_Lifecycle pins that Refresh links the service to the factory's WebPush, and that Close changes nothing
func TestMobilePush_Lifecycle(t *testing.T) {

	factory := &Factory{}

	service := NewMobilePush()
	require.Nil(t, service.webPush)

	service.Refresh(factory)
	require.Same(t, factory.WebPush(), service.webPush)

	service.Close()
	require.Same(t, factory.WebPush(), service.webPush)
}

// TestMobilePush_Send_Failures pins each way a delivery fails before any status is known
func TestMobilePush_Send_Failures(t *testing.T) {

	client := newTestPushClient(t)

	// checkErr confirms that a delivery fails, and returns no status
	checkErr := func(name string, mutate func(webPush *WebPush) (endpoint string, p256dh string, auth string)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			webPush, session := svcbPushService(t)
			service := MobilePush{webPush: webPush}
			endpoint, p256dh, auth := mutate(webPush)

			status, err := service.Send(session, endpoint, p256dh, auth, []byte("hello"))
			require.Error(t, err)
			require.Zero(t, status)
		})
	}

	checkErr("a p256dh key that is not base64 is refused", func(*WebPush) (string, string, string) {
		return "https://push.example.com/abc", "!!!not-base64!!!", client.authSecret()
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

	checkErr("a stored private key that is not a key is refused", func(webPush *WebPush) (string, string, string) {
		writableDomain := model.NewWritableDomain()
		writableDomain.Hostname = "example.com"
		writableDomain.Data[domainDataVAPIDPublicKey] = "not-a-key"
		writableDomain.Data[domainDataVAPIDPrivateKey] = "AAAA"
		webPush.domainService.publish(writableDomain)
		return "https://push.example.com/abc", client.p256dh(), client.authSecret()
	})

	checkErr("a relay that is not listening is an error", func(*WebPush) (string, string, string) {
		relay := httptest.NewServer(http.NotFoundHandler())
		relay.Close()
		return relay.URL, client.p256dh(), client.authSecret()
	})

	checkErr("an endpoint with no scheme cannot be sent", func(*WebPush) (string, string, string) {
		return "", client.p256dh(), client.authSecret()
	})

	checkErr("a WebPush service that was never refreshed falls back to the guarded client", func(webPush *WebPush) (string, string, string) {
		webPush.httpClient = nil
		relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) }))
		t.Cleanup(relay.Close)
		return relay.URL, client.p256dh(), client.authSecret()
	})

	t.Run("a Domain that cannot be loaded sends nothing", func(t *testing.T) {
		domainService := NewDomain()
		service := MobilePush{webPush: &WebPush{domainService: &domainService}}

		status, err := service.Send(failingSession{}, "https://push.example.com/abc", client.p256dh(), client.authSecret(), []byte("hello"))
		require.Error(t, err)
		require.Zero(t, status)
	})

	// The "Creating request" branch cannot be reached: signVAPIDToken has already parsed the same
	// endpoint, and http.NewRequest fails only on a URL that does not parse or a bad method.
}

// TestMobilePush_Send_Statuses pins that a relay's rejection is returned as a status, never as an error
func TestMobilePush_Send_Statuses(t *testing.T) {

	client := newTestPushClient(t)

	// check delivers to a relay that answers with the given status and body
	check := func(name string, status int, body string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(body))
			}))
			t.Cleanup(relay.Close)

			webPush, session := svcbPushService(t)
			service := MobilePush{webPush: webPush}

			result, err := service.Send(session, relay.URL, client.p256dh(), client.authSecret(), nil)
			require.NoError(t, err)
			require.Equal(t, status, result)
		})
	}

	check("200", http.StatusOK, "")
	check("404 for the caller to prune", http.StatusNotFound, "")
	check("410 for the caller to prune", http.StatusGone, `{"reason":"Unregistered"}`)
	check("403 with a reason", http.StatusForbidden, `{"reason":"BadJwtToken"}`)
	check("500", http.StatusInternalServerError, strings.Repeat("x", 4096))
}

// TestMobilePush_Send_Subscriber pins that the VAPID token names the Domain owner, with one mailto scheme
func TestMobilePush_Send_Subscriber(t *testing.T) {

	var authorization string

	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(relay.Close)

	webPush, session := svcbPushService(t)
	webPush.ownerEmail = "owner@example.org"
	service := MobilePush{webPush: webPush}
	client := newTestPushClient(t)

	_, err := service.Send(session, relay.URL, client.p256dh(), client.authSecret(), []byte("hello"))
	require.NoError(t, err)

	claims := jwt.MapClaims{}
	_, _, err = jwt.NewParser().ParseUnverified(strings.TrimPrefix(authorization, "WebPush "), claims)
	require.NoError(t, err)
	require.Equal(t, "mailto:owner@example.org", claims["sub"])
}

// svcbVAPIDPrivateKey returns a new P-256 private key in the raw base64url form that a Domain stores
func svcbVAPIDPrivateKey(t testing.TB) (string, *ecdsa.PublicKey) {

	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	raw, err := key.Bytes()
	require.NoError(t, err)

	return base64.RawURLEncoding.EncodeToString(raw), &key.PublicKey
}

// TestSignVAPIDToken pins the claims of a VAPID token, and each way that signing is refused
func TestSignVAPIDToken(t *testing.T) {

	privateKey, publicKey := svcbVAPIDPrivateKey(t)

	// claimsOf verifies a token against the test key and returns its claims
	claimsOf := func(t *testing.T, token string) jwt.MapClaims {
		t.Helper()
		parsed, err := jwt.Parse(token, func(*jwt.Token) (any, error) { return publicKey, nil }, jwt.WithValidMethods([]string{"ES256"}))
		require.NoError(t, err)
		claims, ok := parsed.Claims.(jwt.MapClaims)
		require.True(t, ok)
		return claims
	}

	// checkAudience compares the audience signed for one endpoint
	checkAudience := func(name string, endpoint string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			token, err := signVAPIDToken(endpoint, "owner@example.org", privateKey)
			require.NoError(t, err)
			require.Equal(t, expected, claimsOf(t, token)["aud"])
		})
	}

	checkAudience("the audience is the endpoint's origin", "https://push.example.com/device/abc?x=1#frag", "https://push.example.com")
	checkAudience("a port is kept", "https://push.example.com:8443/abc", "https://push.example.com:8443")
	checkAudience("a username is dropped", "https://user:pass@push.example.com/abc", "https://push.example.com")
	checkAudience("an upper case scheme is lowered, and the host is kept", "HTTPS://Push.Example.COM/abc", "https://Push.Example.COM")

	// An endpoint with no scheme or host still signs a token, for an audience no service will accept
	checkAudience("an empty endpoint signs for an empty origin", "", "://")
	checkAudience("a bare path signs for an empty origin", "/push/abc", "://")
	checkAudience("a bare hostname signs for an empty origin", "push.example.com", "://")

	t.Run("the token expires in twelve hours, and names the subscriber as a mailto", func(t *testing.T) {
		before := time.Now().Add(mobilePushVAPIDLifetime).Unix()

		token, err := signVAPIDToken("https://push.example.com/abc", "owner@example.org", privateKey)
		require.NoError(t, err)

		claims := claimsOf(t, token)
		require.Equal(t, "mailto:owner@example.org", claims["sub"])

		expires, ok := claims["exp"].(float64)
		require.True(t, ok)
		require.GreaterOrEqual(t, int64(expires), before)
		require.LessOrEqual(t, int64(expires), time.Now().Add(mobilePushVAPIDLifetime).Unix())
	})

	// The scheme is added without a look at the subscriber, so one that has it gets it twice
	t.Run("a subscriber that is already a mailto gets the scheme twice", func(t *testing.T) {
		token, err := signVAPIDToken("https://push.example.com/abc", "mailto:owner@example.org", privateKey)
		require.NoError(t, err)
		require.Equal(t, "mailto:mailto:owner@example.org", claimsOf(t, token)["sub"])
	})

	t.Run("a padded private key is accepted", func(t *testing.T) {
		token, err := signVAPIDToken("https://push.example.com/abc", "owner@example.org", privateKey+"=")
		require.NoError(t, err)
		require.Equal(t, "https://push.example.com", claimsOf(t, token)["aud"])
	})

	// checkErr confirms that signing is refused, with no token returned
	checkErr := func(name string, endpoint string, key string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			token, err := signVAPIDToken(endpoint, "owner@example.org", key)
			require.Error(t, err)
			require.Empty(t, token)
			secretcheck.RequireAbsent(t, err, privateKey)
		})
	}

	checkErr("an endpoint with a bad host is refused", "http://[::1", privateKey)
	checkErr("an endpoint with a bad escape is refused", "https://push.example.com/%zz", privateKey)
	checkErr("an endpoint with a control character is refused", "https://push.example.com/\x7f", privateKey)
	checkErr("a key that is not base64 is refused", "https://push.example.com/abc", "!!!")
	checkErr("an empty key is refused", "https://push.example.com/abc", "")
	checkErr("a key that is too short is refused", "https://push.example.com/abc", "AAAA")
	checkErr("a key of 32 zero bytes is refused", "https://push.example.com/abc", base64.RawURLEncoding.EncodeToString(make([]byte, 32)))
	checkErr("a key that is too long is refused", "https://push.example.com/abc", base64.RawURLEncoding.EncodeToString(make([]byte, 33)))
	checkErr("a key in the standard alphabet is refused", "https://push.example.com/abc", "++++////")

	// The "Signing token" branch cannot be reached: ES256 signing of a parsed P-256 key does not fail.
}

// FuzzSignVAPIDToken checks that any endpoint and subscriber either sign a three-part token or are refused
func FuzzSignVAPIDToken(f *testing.F) {

	privateKey, publicKey := svcbVAPIDPrivateKey(f)

	f.Add("https://push.example.com/device/abc", "owner@example.org", true)
	f.Add("", "", true)
	f.Add("http://[::1", "owner@example.org", true)
	f.Add("https://push.example.com/%zz", "mailto:x", true)
	f.Add("https://push.example.com/abc", "\xff\xfe", false)
	f.Add("\xff", "owner@example.org", false)

	f.Fuzz(func(t *testing.T, endpoint string, subscriber string, validKey bool) {

		key := privateKey

		if !validKey {
			key = subscriber
		}

		token, err := signVAPIDToken(endpoint, subscriber, key)

		if err != nil {
			require.Empty(t, token)
			return
		}

		require.Len(t, strings.Split(token, "."), 3)

		if validKey {
			_, err := jwt.Parse(token, func(*jwt.Token) (any, error) { return publicKey, nil }, jwt.WithValidMethods([]string{"ES256"}))
			require.NoError(t, err)
		}
	})
}

// TestEncryptAesgcm_RejectsWeakAuthSecret refuses an empty or short auth secret, which would make the
// push's key derivable by anyone, and never puts the secret in the error
func TestEncryptAesgcm_RejectsWeakAuthSecret(t *testing.T) {

	client := newTestPushClient(t)

	for name, auth := range map[string]string{
		"Empty":   "",
		"Short":   base64.RawURLEncoding.EncodeToString([]byte("short-secret")),
		"TooLong": base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, err := encryptAesgcm(client.p256dh(), auth, []byte("x"))
			require.Error(t, err)
			if auth != "" {
				require.NotContains(t, derp.Message(err)+fmt.Sprint(err), auth, "the secret stays out of the error")
			}
		})
	}

	// The 16-byte secret a real app sends still works
	_, _, _, err := encryptAesgcm(client.p256dh(), client.authSecret(), []byte("x"))
	require.NoError(t, err)
}
