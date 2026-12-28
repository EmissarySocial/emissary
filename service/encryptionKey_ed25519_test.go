package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/EmissarySocial/hannibal/proof"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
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
// replica set, with the unique index that arbitrates between servers already built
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

// storeLegacyEncryptionKey writes a row as it is stored before its key is sealed: an RSA key in
// plaintext, with no vault.  It returns the row's ID and the key it holds.
func storeLegacyEncryptionKey(t *testing.T, database *mongo.Database, parentType string, parentID primitive.ObjectID) (primitive.ObjectID, *rsa.PrivateKey) {

	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, encryptionKeyBits)
	require.NoError(t, err)

	encryptionKeyID := primitive.NewObjectID()

	_, err = database.Collection("EncryptionKey").InsertOne(context.Background(), bson.M{
		"_id":        encryptionKeyID,
		"parentType": parentType,
		"parentId":   parentID,
		"algorithm":  "RSA",
		"encoding":   "plaintext",
		"publicPEM":  sigs.EncodePublicPEM(privateKey),
		"privatePEM": sigs.EncodePrivatePEM(privateKey),
		"createDate": int64(1),
		"updateDate": int64(1),
		"deleteDate": int64(0),
		"note":       "Created",
		"signature":  int64(1),
	})
	require.NoError(t, err)

	return encryptionKeyID, privateKey
}

// countEncryptionKeys returns the number of rows an actor has, deleted or not
func countEncryptionKeys(t *testing.T, database *mongo.Database, parentID primitive.ObjectID) int64 {

	t.Helper()

	count, err := database.Collection("EncryptionKey").CountDocuments(context.Background(), bson.M{"parentId": parentID})
	require.NoError(t, err)

	return count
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

// TestEncryptionKey_LoadByParentID_ReplicaSet follows a new actor's two keys from their first use
func TestEncryptionKey_LoadByParentID_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)
	userID := primitive.NewObjectID()

	// First use makes the RSA key, sealed from the moment it is made
	rsaRow := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmRSA, &rsaRow))
	require.Equal(t, model.EncryptionKeyAlgorithmRSA, rsaRow.Algorithm)
	require.True(t, rsaRow.IsSealed())
	require.Empty(t, rsaRow.PrivatePEM)

	rsaKey, err := service.GetPrivateKey(&rsaRow)
	require.NoError(t, err)
	require.Equal(t, rsaRow.PublicPEM, sigs.EncodePublicPEM(rsaKey), "the two halves belong together")

	// RULE: The private key is never stored in plaintext
	raw, text := rawEncryptionKey(t, database, rsaRow.EncryptionKeyID)
	require.NotContains(t, text, "PRIVATE KEY")
	require.NotContains(t, text, strings.Split(sigs.EncodePrivatePEM(rsaKey), "\n")[1])
	require.NotContains(t, raw, "privatePEM")
	require.Equal(t, "RSA", raw["algorithm"])
	require.Equal(t, "vault", raw["encoding"])

	// The Ed25519 key is a row of its own
	edRow := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmEd25519, &edRow))
	require.NotEqual(t, rsaRow.EncryptionKeyID, edRow.EncryptionKeyID)
	require.Equal(t, model.EncryptionKeyAlgorithmEd25519, edRow.Algorithm)
	require.True(t, edRow.IsSealed())

	privateKey, err := service.GetEd25519PrivateKey(&edRow)
	require.NoError(t, err)

	publicKey, err := service.GetEd25519PublicKey(&edRow)
	require.NoError(t, err)
	require.True(t, publicKey.Equal(privateKey.Public()))
	require.True(t, ed25519.Verify(publicKey, []byte("message"), ed25519.Sign(privateKey, []byte("message"))))

	_, privatePEM, err := encodeEd25519PEM(publicKey, privateKey)
	require.NoError(t, err)

	_, edText := rawEncryptionKey(t, database, edRow.EncryptionKeyID)
	require.NotContains(t, edText, "PRIVATE KEY")
	require.NotContains(t, edText, strings.Split(privatePEM, "\n")[1])
	require.NotContains(t, edText, string(privateKey.Seed()))

	// Every later use reads the same two rows, and writes nothing
	for _, algorithm := range []string{model.EncryptionKeyAlgorithmRSA, model.EncryptionKeyAlgorithmEd25519} {
		again := model.NewEncryptionKey()
		require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, algorithm, &again))
		require.Contains(t, []primitive.ObjectID{rsaRow.EncryptionKeyID, edRow.EncryptionKeyID}, again.EncryptionKeyID)
		require.Equal(t, algorithm, again.Algorithm)
	}

	_, textAfter := rawEncryptionKey(t, database, rsaRow.EncryptionKeyID)
	require.Equal(t, text, textAfter)
	require.Equal(t, int64(2), countEncryptionKeys(t, database, userID))

	// Another actor gets keys of its own
	streamRow := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeStream, primitive.NewObjectID(), model.EncryptionKeyAlgorithmEd25519, &streamRow))
	require.NotEqual(t, edRow.PublicPEM, streamRow.PublicPEM)

	// An algorithm that is not known makes no key
	unknown := model.NewEncryptionKey()
	require.Error(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, "ROT13", &unknown))
	require.Equal(t, int64(2), countEncryptionKeys(t, database, userID))
}

// TestEncryptionKey_LegacyRow_ReplicaSet confirms that a row written before keys were sealed is
// still the actor's RSA key, and that its Ed25519 key becomes a second row
func TestEncryptionKey_LegacyRow_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)
	userID := primitive.NewObjectID()
	legacyID, legacyKey := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, userID)
	_, stored := rawEncryptionKey(t, database, legacyID)

	// RULE: A plaintext row is still the RSA key, so no second RSA key is made
	rsaRow := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmRSA, &rsaRow))
	require.Equal(t, legacyID, rsaRow.EncryptionKeyID)
	require.False(t, rsaRow.IsSealed())

	privateKey, err := service.GetPrivateKey(&rsaRow)
	require.NoError(t, err)
	require.True(t, legacyKey.Equal(privateKey))

	// The Ed25519 key is a new row, and the old row is not written
	edRow := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmEd25519, &edRow))
	require.NotEqual(t, legacyID, edRow.EncryptionKeyID)

	_, after := rawEncryptionKey(t, database, legacyID)
	require.Equal(t, stored, after)
	require.Equal(t, int64(2), countEncryptionKeys(t, database, userID))
}

// TestEncryptionKey_WrongMasterKey_ReplicaSet confirms that a key which will not open is an
// error, and is never replaced
func TestEncryptionKey_WrongMasterKey_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)
	userID := primitive.NewObjectID()

	for _, algorithm := range []string{model.EncryptionKeyAlgorithmRSA, model.EncryptionKeyAlgorithmEd25519} {

		original := model.NewEncryptionKey()
		require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, algorithm, &original))
		_, stored := rawEncryptionKey(t, database, original.EncryptionKeyID)

		// The same domain, with a different master key in its configuration
		service.masterKey = ed25519OtherMasterKey

		loaded := model.NewEncryptionKey()
		require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, algorithm, &loaded))
		require.Equal(t, original.EncryptionKeyID, loaded.EncryptionKeyID)

		if algorithm == model.EncryptionKeyAlgorithmRSA {
			privateKey, err := service.GetPrivateKey(&loaded)
			require.Error(t, err)
			require.Nil(t, privateKey)
		} else {
			privateKey, err := service.GetEd25519PrivateKey(&loaded)
			require.Error(t, err)
			require.Nil(t, privateKey)
		}

		_, after := rawEncryptionKey(t, database, original.EncryptionKeyID)
		require.Equal(t, stored, after, "the stored key is unchanged")

		service.masterKey = ed25519TestMasterKey
	}

	require.Equal(t, int64(2), countEncryptionKeys(t, database, userID))
}

// TestEncryptionKey_NoMasterKey_ReplicaSet confirms that a domain with no usable master key
// makes no key, and never writes a plaintext one
func TestEncryptionKey_NoMasterKey_ReplicaSet(t *testing.T) {

	for name, masterKey := range map[string]string{"Missing": "", "NotHex": "not-a-key", "TooShort": "0011"} {
		t.Run(name, func(t *testing.T) {

			service, database, session := newEd25519TestService(t, masterKey)
			userID := primitive.NewObjectID()

			// A new actor gets no key of either kind
			for _, algorithm := range []string{model.EncryptionKeyAlgorithmRSA, model.EncryptionKeyAlgorithmEd25519} {
				encryptionKey := model.NewEncryptionKey()
				require.Error(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, algorithm, &encryptionKey))
			}

			require.Zero(t, countEncryptionKeys(t, database, userID))

			// A plaintext key stays where it is, and still signs
			legacyUser := primitive.NewObjectID()
			_, legacyKey := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, legacyUser)

			legacy := model.NewEncryptionKey()
			require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, legacyUser, model.EncryptionKeyAlgorithmRSA, &legacy))

			privateKey, err := service.GetPrivateKey(&legacy)
			require.NoError(t, err)
			require.True(t, legacyKey.Equal(privateKey))

			// The actor document is still served, with its RSA key and no Ed25519 key
			actor := mapof.Any{vocab.PropertyID: "https://example.com/@alice"}
			reports := captureReports(t)
			service.PublishEd25519(session, actor, "https://example.com/@alice", model.EncryptionKeyTypeUser, legacyUser)
			require.NotContains(t, actor, vocab.PropertyAssertionMethod)
			require.Len(t, reports.reported(), 1)
		})
	}
}

// TestEncryptionKey_PublishEd25519_ReplicaSet confirms the Multikey that an actor document carries
func TestEncryptionKey_PublishEd25519_ReplicaSet(t *testing.T) {

	service, _, session := newEd25519TestService(t, ed25519TestMasterKey)
	const actorID = "https://example.com/@alice"

	userID := primitive.NewObjectID()

	// Publishing is a first use, so it makes the key
	actor := mapof.Any{vocab.PropertyID: actorID}
	service.PublishEd25519(session, actor, actorID, model.EncryptionKeyTypeUser, userID)

	encryptionKey := model.NewEncryptionKey()
	require.NoError(t, service.Load(session, encryptionKeyCriteria(model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmEd25519), &encryptionKey))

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

	// RULE: The key published is the key stored, and a second request publishes it again
	publicKey, err := service.GetEd25519PublicKey(&encryptionKey)
	require.NoError(t, err)
	require.Equal(t, proof.EncodeEd25519PublicKey(publicKey), multibase)

	again := mapof.Any{vocab.PropertyID: actorID}
	service.PublishEd25519(session, again, actorID, model.EncryptionKeyTypeUser, userID)
	require.Equal(t, actor[vocab.PropertyAssertionMethod], again[vocab.PropertyAssertionMethod])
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
		encryptionKey.PublicPEM = sigs.EncodePublicPEM(rsaKey)
		_, err := service.GetEd25519PublicKey(&encryptionKey)
		require.Error(t, err)
	})

	t.Run("PublicKeyIsNotAKey", func(t *testing.T) {
		encryptionKey := model.NewEncryptionKey()
		encryptionKey.PublicPEM = "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n"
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
		encryptionKey.Encoding = model.EncryptionKeyEncodingVault
		encryptionKey.Vault.SetString(model.EncryptionKeyVaultPrivateKey, secret)

		privateKey, err := service.GetEd25519PrivateKey(&encryptionKey)
		require.Error(t, err)
		require.Nil(t, privateKey)
		secretcheck.RequireAbsent(t, err, secret)
		secretcheck.RequireAbsent(t, err, "c2VjcmV0LWtleS1ieXRlcw==")
	})

	t.Run("PrivateKeyIsRSA", func(t *testing.T) {
		encryptionKey := model.NewEncryptionKey()
		encryptionKey.Encoding = model.EncryptionKeyEncodingVault
		encryptionKey.Vault.SetString(model.EncryptionKeyVaultPrivateKey, sigs.EncodePrivatePEM(rsaKey))
		_, err := service.GetEd25519PrivateKey(&encryptionKey)
		require.Error(t, err)
	})

	t.Run("RSAPrivateKeyIsNotAKey", func(t *testing.T) {
		const secret = "-----BEGIN RSA PRIVATE KEY-----\nc2VjcmV0LWtleS1ieXRlcw==\n-----END RSA PRIVATE KEY-----\n"

		// A sealed row and a row that is still in plaintext fail the same way
		sealed := model.NewEncryptionKey()
		sealed.Encoding = model.EncryptionKeyEncodingVault
		sealed.Vault.SetString(model.EncryptionKeyVaultPrivateKey, secret)

		plaintext := model.NewEncryptionKey()
		plaintext.Encoding = model.EncryptionKeyEncodingPlaintext
		plaintext.PrivatePEM = secret

		for _, encryptionKey := range []model.EncryptionKey{sealed, plaintext} {
			privateKey, err := service.GetPrivateKey(&encryptionKey)
			require.Error(t, err)
			require.Nil(t, privateKey)
			secretcheck.RequireAbsent(t, err, secret)
			secretcheck.RequireAbsent(t, err, "c2VjcmV0LWtleS1ieXRlcw==")
		}
	})

	t.Run("RSAPrivateKeyIsMissing", func(t *testing.T) {
		encryptionKey := model.NewEncryptionKey()
		privateKey, err := service.GetPrivateKey(&encryptionKey)
		require.Error(t, err)
		require.Nil(t, privateKey)
	})
}

// TestEd25519KeyID confirms the URL an actor's key is published at
func TestEd25519KeyID(t *testing.T) {
	require.Equal(t, "https://example.com/@alice#ed25519-key", Ed25519KeyID("https://example.com/@alice"))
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
	encryptionKey.PublicPEM = publicPEM

	readBack, err := service.GetEd25519PublicKey(&encryptionKey)
	require.NoError(t, err)
	require.Equal(t, publicKey, readBack)

	// A short key can be written, because the encoder does not measure it, but it never reads back
	shortPEM, _, err := encodeEd25519PEM(publicKey[:16], privateKey)
	require.NoError(t, err)

	encryptionKey.PublicPEM = shortPEM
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
		encryptionKey.PublicPEM = stored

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
