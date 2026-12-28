package service

import (
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/camper"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// newTestPrivateKeyPEM returns a fresh RSA private key and its PEM encoding
func newTestPrivateKeyPEM(t *testing.T) (*rsa.PrivateKey, string) {

	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, encryptionKeyBits)
	require.NoError(t, err)

	return privateKey, sigs.EncodePrivatePEM(privateKey)
}

// TestDomain_PrivateKey pins that the key is generated once, stored on the Domain record, and then
// read from the cache, and that a key already stored is never overwritten (BUG-41's shape).
func TestDomain_PrivateKey(t *testing.T) {

	t.Run("FirstUseGeneratesAndStores", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		service.publish(storeTestDomain(t, session, "example.com"))

		privateKey, err := service.PrivateKey(session)
		require.NoError(t, err)
		require.NotNil(t, privateKey)

		// The key reaches the database and the cache
		stored := loadStoredDomain(t, session)
		require.Equal(t, sigs.EncodePrivatePEM(privateKey), stored.PrivateKey)
		require.Equal(t, stored.PrivateKey, service.Cached().PrivateKey)

		// The second call is served from the cache, with no further write
		again, err := service.PrivateKey(session)
		require.NoError(t, err)
		require.True(t, privateKey.Equal(again))
		require.Equal(t, stored.Revision, loadStoredDomain(t, session).Revision)
	})

	t.Run("StoredKeyWinsOverAStaleCache", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")

		// Another node generated and stored a key that this node's cache has not seen
		expected, pem := newTestPrivateKeyPEM(t)
		stored := storeTestDomain(t, session, "example.com")
		stored.PrivateKey = pem
		require.NoError(t, session.Collection("Domain").Save(&stored, "Key"))

		stale := model.NewWritableDomain()
		stale.Hostname = "example.com"
		service.publish(stale)

		privateKey, err := service.PrivateKey(session)
		require.NoError(t, err)
		require.True(t, expected.Equal(privateKey))
		require.Equal(t, stored.Revision, loadStoredDomain(t, session).Revision)
	})

	t.Run("CorruptKeyIsReplaced", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")

		stored := storeTestDomain(t, session, "example.com")
		stored.PrivateKey = "not a PEM"
		require.NoError(t, session.Collection("Domain").Save(&stored, "Corrupt"))
		service.publish(stored)

		privateKey, err := service.PrivateKey(session)
		require.NoError(t, err)
		require.Equal(t, sigs.EncodePrivatePEM(privateKey), loadStoredDomain(t, session).PrivateKey)
	})

	t.Run("LoadFails", func(t *testing.T) {

		service := NewDomain()

		_, err := service.PrivateKey(failingSession{})
		require.Error(t, err)
		require.Empty(t, service.Cached().PrivateKey)
	})

	t.Run("SaveFails", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		storeTestDomain(t, session, "example.com")
		storeInvalidDomain(t, session)
		before := service.Cached()

		_, err := service.PrivateKey(session)
		require.Error(t, err)
		require.Same(t, before, service.Cached())
	})
}

// TestDecodeDomainPrivateKey pins what counts as a usable stored key
func TestDecodeDomainPrivateKey(t *testing.T) {

	t.Run("Empty", func(t *testing.T) {
		_, ok := decodeDomainPrivateKey("")
		require.False(t, ok)
	})

	t.Run("Garbage", func(t *testing.T) {
		_, ok := decodeDomainPrivateKey("not a PEM")
		require.False(t, ok)
	})

	t.Run("RSA", func(t *testing.T) {
		expected, pem := newTestPrivateKeyPEM(t)
		privateKey, ok := decodeDomainPrivateKey(pem)
		require.True(t, ok)
		require.True(t, expected.Equal(privateKey))
	})
}

// TestDomain_WebFinger_AnnounceIntent confirms that the Domain's service Actor publishes its Announce intent beside the others.
func TestDomain_WebFinger_AnnounceIntent(t *testing.T) {

	service := newTestDomainWithHost("https://example.com", "example.com")

	resource := service.WebFinger()

	link := resource.FindLink(camper.IntentTypeAnnounce)
	require.Equal(t, "https://example.com/@me/intent/announce?object={object}&on-success={on-success}&on-cancel={on-cancel}", link.Template)
	require.Equal(t, "acct:application@example.com", resource.Subject)
}

// TestDomain_GetJSONLD_SharedInbox confirms that the Application actor names its own inbox as its shared inbox
func TestDomain_GetJSONLD_SharedInbox(t *testing.T) {

	service, session := newTestDomainService(t, "example.com")
	service.setHost("https://example.com")
	service.publish(storeTestDomain(t, session, "example.com"))

	actor, err := service.GetJSONLD(session)
	require.NoError(t, err)

	// Relays read `endpoints.sharedInbox`, and it must be the inbox that records their answer
	endpoints := actor.GetMap(vocab.PropertyEndpoints)
	require.Equal(t, "https://example.com/@application/inbox", endpoints.GetString(vocab.EndpointSharedInbox))
	require.Equal(t, actor.GetString(vocab.PropertyInbox), endpoints.GetString(vocab.EndpointSharedInbox))
}

// TestDomain_GetJSONLD_Icon publishes the Application actor's icon and image as Image objects
func TestDomain_GetJSONLD_Icon(t *testing.T) {

	service, session := newTestDomainService(t, "example.com")
	service.setHost("https://example.com")
	service.publish(storeTestDomain(t, session, "example.com"))

	actor, err := service.GetJSONLD(session)
	require.NoError(t, err)

	for _, property := range []string{vocab.PropertyIcon, vocab.PropertyImage} {
		image := actor.GetMap(property)
		require.Equal(t, vocab.ObjectTypeImage, image.GetString(vocab.PropertyType), property)
		require.Equal(t, "https://example.com/.themes/global/resources/emissary/Emissary-Icon-Black.svg", image.GetString(vocab.PropertyURL), property)
	}
}

// TestDomain_PublicKeyPEM publishes the domain's public key in SPKI ("PUBLIC KEY") format
func TestDomain_PublicKeyPEM(t *testing.T) {

	service, session := newTestDomainService(t, "example.com")
	service.publish(storeTestDomain(t, session, "example.com"))

	privateKey, err := service.PrivateKey(session)
	require.NoError(t, err)

	publicKeyPEM, err := service.PublicKeyPEM(session)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(publicKeyPEM, "-----BEGIN PUBLIC KEY-----\n"), publicKeyPEM)

	// Our own signature checks read it back as the same key
	publicKey, err := sigs.DecodePublicPEM(publicKeyPEM)
	require.NoError(t, err)
	require.True(t, privateKey.PublicKey.Equal(publicKey))
}
