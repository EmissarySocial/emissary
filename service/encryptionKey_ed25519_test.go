package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"sync"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/hannibal/sigs"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// ed25519TestMasterKey is a Domain master key for these tests: 32 bytes, in hex
const ed25519TestMasterKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

// ed25519OtherMasterKey is a second, different master key
const ed25519OtherMasterKey = "ffeeddccbbaa99887766554433221100ffeeddccbbaa99887766554433221100"

// newEd25519TestService returns an EncryptionKey service on a throwaway database in the local
// replica set, because the conditional $set that stores a key needs a real MongoDB
func newEd25519TestService(t *testing.T, masterKey string) (*EncryptionKey, *mongo.Database, data.Session) {

	t.Helper()

	database := newDomainTestDatabase(t)
	session, err := mongodb.NewServer(database).Session(context.Background())
	require.NoError(t, err)

	service := NewEncryptionKey()
	service.host = "https://example.com"
	service.masterKey = masterKey

	return &service, database, session
}

// storeLegacyEncryptionKey writes a row as it was stored before Ed25519 keys: an RSA key and nothing else
func storeLegacyEncryptionKey(t *testing.T, database *mongo.Database, parentType string, parentID primitive.ObjectID) primitive.ObjectID {

	t.Helper()

	session, err := mongodb.NewServer(database).Session(context.Background())
	require.NoError(t, err)

	// Make the row as the service does, then take away the two fields that older rows never had
	service := NewEncryptionKey()
	encryptionKey, err := service.Create(session, parentType, parentID)
	require.NoError(t, err)

	_, err = database.Collection("EncryptionKey").UpdateOne(
		context.Background(),
		bson.M{"_id": encryptionKey.EncryptionKeyID},
		bson.M{"$unset": bson.M{"vault": "", "ed25519PublicKey": ""}},
	)
	require.NoError(t, err)

	return encryptionKey.EncryptionKeyID
}

// rawEncryptionKey returns a stored row as raw BSON, and as the text of everything in it
func rawEncryptionKey(t *testing.T, database *mongo.Database, encryptionKeyID primitive.ObjectID) (bson.M, string) {

	t.Helper()

	// RULE: Read the text from an ordered document, because a map's order changes between reads
	ordered := bson.D{}
	require.NoError(t, database.Collection("EncryptionKey").FindOne(context.Background(), bson.M{"_id": encryptionKeyID}).Decode(&ordered))

	text, err := bson.MarshalExtJSON(ordered, false, false)
	require.NoError(t, err)

	result := bson.M{}
	require.NoError(t, bson.UnmarshalExtJSON(text, false, &result))

	return result, string(text)
}

// TestEncryptionKey_LoadEd25519_ReplicaSet follows one actor's key from its first use
func TestEncryptionKey_LoadEd25519_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)
	userID := primitive.NewObjectID()
	encryptionKeyID := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, userID)

	// First use makes the key, on the row the actor already has
	first := model.NewEncryptionKey()
	require.NoError(t, service.LoadEd25519(session, model.EncryptionKeyTypeUser, userID, &first))
	require.Equal(t, encryptionKeyID, first.EncryptionKeyID)
	require.True(t, first.HasEd25519())
	require.NotEmpty(t, first.PrivatePEM, "the RSA key is untouched")

	// The two halves belong together, and sign
	privateKey, err := service.GetEd25519PrivateKey(&first)
	require.NoError(t, err)

	publicKey, err := service.GetEd25519PublicKey(&first)
	require.NoError(t, err)
	require.True(t, publicKey.Equal(privateKey.Public()))
	require.True(t, ed25519.Verify(publicKey, []byte("message"), ed25519.Sign(privateKey, []byte("message"))))

	// RULE: The private key is never stored in plaintext
	_, privatePEM, err := encodeEd25519PEM(publicKey, privateKey)
	require.NoError(t, err)

	raw, text := rawEncryptionKey(t, database, encryptionKeyID)
	require.NotContains(t, text, "BEGIN PRIVATE KEY", "no PKCS #8 key is stored in the clear")
	require.NotContains(t, text, strings.Split(privatePEM, "\n")[1])
	require.NotContains(t, text, string(privateKey.Seed()))
	require.Equal(t, first.Ed25519PublicKey, raw["ed25519PublicKey"])

	// Every later use reads the same key, and writes nothing
	second := model.NewEncryptionKey()
	require.NoError(t, service.LoadEd25519(session, model.EncryptionKeyTypeUser, userID, &second))
	require.Equal(t, first.Ed25519PublicKey, second.Ed25519PublicKey)

	_, textAfter := rawEncryptionKey(t, database, encryptionKeyID)
	require.Equal(t, text, textAfter)

	// A new actor gets its row and both keys at once
	streamKey := model.NewEncryptionKey()
	require.NoError(t, service.LoadEd25519(session, model.EncryptionKeyTypeStream, primitive.NewObjectID(), &streamKey))
	require.True(t, streamKey.HasEd25519())
	require.NotEqual(t, first.Ed25519PublicKey, streamKey.Ed25519PublicKey)
}

// TestEncryptionKey_Ed25519_NeverReplaced_ReplicaSet confirms that a second write changes nothing
func TestEncryptionKey_Ed25519_NeverReplaced_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)
	userID := primitive.NewObjectID()
	encryptionKeyID := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, userID)

	require.NoError(t, service.createEd25519(session, encryptionKeyID))
	_, stored := rawEncryptionKey(t, database, encryptionKeyID)

	// A server that read the row before the key existed makes its own, and its write matches nothing
	require.NoError(t, service.createEd25519(session, encryptionKeyID))
	_, after := rawEncryptionKey(t, database, encryptionKeyID)
	require.Equal(t, stored, after)

	// A stale copy is brought up to the stored key, not given a new one
	stale := model.NewEncryptionKey()
	stale.EncryptionKeyID = encryptionKeyID
	require.NoError(t, service.EnsureEd25519(session, &stale))

	fresh := model.NewEncryptionKey()
	require.NoError(t, service.LoadEd25519(session, model.EncryptionKeyTypeUser, userID, &fresh))
	require.Equal(t, fresh.Ed25519PublicKey, stale.Ed25519PublicKey)
}

// TestEncryptionKey_Ed25519_TwoServers_ReplicaSet confirms that servers which share nothing but
// the database, and make a key for one actor at the same moment, all end up with one key
func TestEncryptionKey_Ed25519_TwoServers_ReplicaSet(t *testing.T) {

	firstService, database, _ := newEd25519TestService(t, ed25519TestMasterKey)
	userID := primitive.NewObjectID()
	storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, userID)

	const servers = 8
	publicKeys := make([]string, servers)
	errs := make([]error, servers)

	var group sync.WaitGroup

	for index := range servers {
		group.Go(func() {

			// Each server has its own service and its own session
			service := NewEncryptionKey()
			service.host = firstService.host
			service.masterKey = firstService.masterKey

			session, err := mongodb.NewServer(database).Session(context.Background())

			if err != nil {
				errs[index] = err
				return
			}

			encryptionKey := model.NewEncryptionKey()
			errs[index] = service.LoadEd25519(session, model.EncryptionKeyTypeUser, userID, &encryptionKey)
			publicKeys[index] = encryptionKey.Ed25519PublicKey
		})
	}

	group.Wait()

	for index := range servers {
		require.NoError(t, errs[index])
		require.NotEmpty(t, publicKeys[index])
		require.Equal(t, publicKeys[0], publicKeys[index])
	}
}

// TestEncryptionKey_Ed25519_WrongMasterKey_ReplicaSet confirms that a key which will not open is
// an error, and never a reason to make a new one
func TestEncryptionKey_Ed25519_WrongMasterKey_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)
	userID := primitive.NewObjectID()
	encryptionKeyID := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, userID)

	original := model.NewEncryptionKey()
	require.NoError(t, service.LoadEd25519(session, model.EncryptionKeyTypeUser, userID, &original))
	_, stored := rawEncryptionKey(t, database, encryptionKeyID)

	// The same database, read by a server whose configuration holds another master key
	service.masterKey = ed25519OtherMasterKey

	loaded := model.NewEncryptionKey()
	require.NoError(t, service.LoadEd25519(session, model.EncryptionKeyTypeUser, userID, &loaded))
	require.Equal(t, original.Ed25519PublicKey, loaded.Ed25519PublicKey)

	privateKey, err := service.GetEd25519PrivateKey(&loaded)
	require.Error(t, err)
	require.Nil(t, privateKey)

	_, after := rawEncryptionKey(t, database, encryptionKeyID)
	require.Equal(t, stored, after, "the stored key is unchanged")
}

// TestEncryptionKey_Ed25519_NoMasterKey_ReplicaSet confirms that a domain with no usable master
// key gets no key at all, and no plaintext one
func TestEncryptionKey_Ed25519_NoMasterKey_ReplicaSet(t *testing.T) {

	for name, masterKey := range map[string]string{"Missing": "", "NotHex": "not-a-key", "TooShort": "0011"} {
		t.Run(name, func(t *testing.T) {

			service, database, session := newEd25519TestService(t, masterKey)
			userID := primitive.NewObjectID()
			encryptionKeyID := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, userID)
			_, stored := rawEncryptionKey(t, database, encryptionKeyID)

			encryptionKey := model.NewEncryptionKey()
			require.Error(t, service.LoadEd25519(session, model.EncryptionKeyTypeUser, userID, &encryptionKey))
			require.False(t, encryptionKey.HasEd25519())

			_, after := rawEncryptionKey(t, database, encryptionKeyID)
			require.Equal(t, stored, after, "nothing was written")

			// The actor document is still served, with its RSA key and no Ed25519 key
			actor := mapof.Any{vocab.PropertyID: "https://example.com/@alice"}
			reports := captureReports(t)
			service.PublishEd25519(session, actor, "https://example.com/@alice", &encryptionKey)
			require.NotContains(t, actor, vocab.PropertyAssertionMethod)
			require.Len(t, reports.reported(), 1)
		})
	}
}

// TestEncryptionKey_PublishEd25519_ReplicaSet confirms the Multikey that an actor document carries
func TestEncryptionKey_PublishEd25519_ReplicaSet(t *testing.T) {

	service, _, session := newEd25519TestService(t, ed25519TestMasterKey)
	const actorID = "https://example.com/@alice"

	encryptionKey := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, primitive.NewObjectID(), &encryptionKey))
	require.False(t, encryptionKey.HasEd25519())

	// Publishing is a first use, so it makes the key
	actor := mapof.Any{vocab.PropertyID: actorID}
	service.PublishEd25519(session, actor, actorID, &encryptionKey)
	require.True(t, encryptionKey.HasEd25519())

	assertionMethod, isList := actor[vocab.PropertyAssertionMethod].([]any)
	require.True(t, isList)
	require.Len(t, assertionMethod, 1)

	// RULE: Mastodon reads an inline Multikey only in this shape
	multikey, isMap := assertionMethod[0].(mapof.Any)
	require.True(t, isMap)
	require.Equal(t, actorID+"#ed25519-key", multikey[vocab.PropertyID])
	require.Equal(t, "Multikey", multikey[vocab.PropertyType])
	require.Equal(t, actorID, multikey[vocab.PropertyController])
	require.Len(t, multikey, 4)

	// An Ed25519 key in multibase is `z6Mk` and 44 more characters
	multibase, isString := multikey[vocab.PropertyPublicKeyMultibase].(string)
	require.True(t, isString)
	require.True(t, strings.HasPrefix(multibase, "z6Mk"))
	require.Len(t, multibase, 48)
}

// TestEncryptionKey_Ed25519_ReadErrors confirms that a row with no key, or the wrong kind, is an
// error that names the row and carries no key
func TestEncryptionKey_Ed25519_ReadErrors(t *testing.T) {

	service := NewEncryptionKey()
	service.masterKey = ed25519TestMasterKey

	rsaKey, err := rsa.GenerateKey(rand.Reader, encryptionKeyBits)
	require.NoError(t, err)

	t.Run("NoPublicKey", func(t *testing.T) {
		encryptionKey := model.NewEncryptionKey()
		publicKey, err := service.GetEd25519PublicKey(&encryptionKey)
		require.Error(t, err)
		require.Nil(t, publicKey)

		assertionMethod, err := service.AssertionMethod("https://example.com/@alice", &encryptionKey)
		require.Error(t, err)
		require.Nil(t, assertionMethod)
	})

	t.Run("PublicKeyIsRSA", func(t *testing.T) {
		encryptionKey := model.NewEncryptionKey()
		encryptionKey.Ed25519PublicKey = sigs.EncodePublicPEM(rsaKey)
		_, err := service.GetEd25519PublicKey(&encryptionKey)
		require.Error(t, err)
	})

	t.Run("PublicKeyIsNotAKey", func(t *testing.T) {
		encryptionKey := model.NewEncryptionKey()
		encryptionKey.Ed25519PublicKey = "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n"
		_, err := service.GetEd25519PublicKey(&encryptionKey)
		require.Error(t, err)
	})

	t.Run("NoPrivateKey", func(t *testing.T) {
		encryptionKey := model.NewEncryptionKey()
		privateKey, err := service.GetEd25519PrivateKey(&encryptionKey)
		require.Error(t, err)
		require.Nil(t, privateKey)
	})

	t.Run("PrivateKeyIsNotAKey", func(t *testing.T) {
		const secret = "-----BEGIN PRIVATE KEY-----\nc2VjcmV0LWtleS1ieXRlcw==\n-----END PRIVATE KEY-----\n"

		encryptionKey := model.NewEncryptionKey()
		encryptionKey.Vault.SetString(model.EncryptionKeyVaultEd25519PrivateKey, secret)

		privateKey, err := service.GetEd25519PrivateKey(&encryptionKey)
		require.Error(t, err)
		require.Nil(t, privateKey)
		secretcheck.RequireAbsent(t, err, secret)
		secretcheck.RequireAbsent(t, err, "c2VjcmV0LWtleS1ieXRlcw==")
	})

	t.Run("PrivateKeyIsRSA", func(t *testing.T) {
		encryptionKey := model.NewEncryptionKey()
		encryptionKey.Vault.SetString(model.EncryptionKeyVaultEd25519PrivateKey, sigs.EncodePrivatePEM(rsaKey))
		_, err := service.GetEd25519PrivateKey(&encryptionKey)
		require.Error(t, err)
	})
}

// TestEd25519KeyID confirms the URL an actor's key is published at
func TestEd25519KeyID(t *testing.T) {
	require.Equal(t, "https://example.com/@alice#ed25519-key", Ed25519KeyID("https://example.com/@alice"))
}

// TestEncryptionKey_Ed25519_AfterWholeRowSave_ReplicaSet confirms that a row from before Ed25519
// keys can still be given one after it has been loaded and saved whole
func TestEncryptionKey_Ed25519_AfterWholeRowSave_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)
	userID := primitive.NewObjectID()
	storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, userID)

	// The row has no vault, so it decodes with one that holds no maps
	legacy := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, &legacy))
	require.NoError(t, service.Save(session, &legacy, "saved whole"))

	encryptionKey := model.NewEncryptionKey()
	require.NoError(t, service.LoadEd25519(session, model.EncryptionKeyTypeUser, userID, &encryptionKey))
	require.True(t, encryptionKey.HasEd25519())

	_, err := service.GetEd25519PrivateKey(&encryptionKey)
	require.NoError(t, err)
}

// TestEncodeEd25519PEM confirms that a key pair written as PEM reads back as the same pair,
// through the same readers that the service uses
func TestEncodeEd25519PEM(t *testing.T) {

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	publicPEM, privatePEM, err := encodeEd25519PEM(publicKey, privateKey)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(publicPEM, "-----BEGIN PUBLIC KEY-----"))
	require.True(t, strings.HasPrefix(privatePEM, "-----BEGIN PRIVATE KEY-----"))

	service := NewEncryptionKey()
	encryptionKey := model.NewEncryptionKey()
	encryptionKey.Ed25519PublicKey = publicPEM

	readBack, err := service.GetEd25519PublicKey(&encryptionKey)
	require.NoError(t, err)
	require.Equal(t, publicKey, readBack)

	// A short key can be written, because the encoder does not measure it, but it never reads back
	shortPEM, _, err := encodeEd25519PEM(publicKey[:16], privateKey)
	require.NoError(t, err)

	encryptionKey.Ed25519PublicKey = shortPEM
	readBack, err = service.GetEd25519PublicKey(&encryptionKey)
	require.Error(t, err)
	require.Nil(t, readBack)
}

// FuzzEncryptionKey_GetEd25519PublicKey confirms that no stored value makes the public-key
// reader or the actor-document builder panic, and that whatever they return is a whole key
func FuzzEncryptionKey_GetEd25519PublicKey(f *testing.F) {

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(f, err)
	publicPEM, privatePEM, err := encodeEd25519PEM(publicKey, privateKey)
	require.NoError(f, err)

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(f, err)

	f.Add(publicPEM)
	f.Add(privatePEM)
	f.Add(sigs.EncodePublicPEM(rsaKey))
	f.Add("")
	f.Add("-----BEGIN PUBLIC KEY-----\n-----END PUBLIC KEY-----\n")
	f.Add("-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n")
	f.Add(strings.Replace(publicPEM, "PUBLIC KEY", "CERTIFICATE", 2))

	service := NewEncryptionKey()

	f.Fuzz(func(t *testing.T, stored string) {

		encryptionKey := model.NewEncryptionKey()
		encryptionKey.Ed25519PublicKey = stored

		readBack, err := service.GetEd25519PublicKey(&encryptionKey)
		assertionMethod, assertionErr := service.AssertionMethod("https://example.com/@alice", &encryptionKey)

		// RULE: The two agree, and a value that is not a whole Ed25519 key publishes nothing
		if err != nil {
			require.Nil(t, readBack)
			require.Error(t, assertionErr)
			require.Nil(t, assertionMethod)
			return
		}

		require.Len(t, readBack, ed25519.PublicKeySize)
		require.NoError(t, assertionErr)
		require.Len(t, assertionMethod, 1)

		multikey, isMap := assertionMethod[0].(mapof.Any)
		require.True(t, isMap)
		require.Equal(t, "https://example.com/@alice#ed25519-key", multikey[vocab.PropertyID])
		require.Equal(t, "https://example.com/@alice", multikey[vocab.PropertyController])
		require.NotEmpty(t, multikey[vocab.PropertyPublicKeyMultibase])
	})
}
