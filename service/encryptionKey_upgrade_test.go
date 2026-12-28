package service

import (
	"context"
	"crypto/rsa"
	"strings"
	"sync"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/sigs"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestEncryptionKey_SealPrivateKeys_ReplicaSet confirms that every plaintext key is moved into
// its Vault unchanged, and that a second run finds nothing to do
func TestEncryptionKey_SealPrivateKeys_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)

	firstUser := primitive.NewObjectID()
	secondUser := primitive.NewObjectID()
	firstID, firstKey := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, firstUser)
	secondID, secondKey := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeStream, secondUser)

	// A key that is sealed already is left alone
	sealed, err := service.Create(session, model.EncryptionKeyTypeUser, primitive.NewObjectID(), model.EncryptionKeyAlgorithmRSA)
	require.NoError(t, err)
	_, sealedText := rawEncryptionKey(t, database, sealed.EncryptionKeyID)

	count, err := service.SealPrivateKeys(session)
	require.NoError(t, err)
	require.Equal(t, 2, count)

	for encryptionKeyID, original := range map[primitive.ObjectID]*rsa.PrivateKey{firstID: firstKey, secondID: secondKey} {

		// RULE: No plaintext copy is left behind
		raw, text := rawEncryptionKey(t, database, encryptionKeyID)
		require.NotContains(t, text, "PRIVATE KEY")
		require.NotContains(t, text, strings.Split(sigs.EncodePrivatePEM(original), "\n")[1])
		require.NotContains(t, raw, "privatePEM")
		require.Equal(t, "RSA", raw["algorithm"])
		require.Equal(t, "vault", raw["encoding"])
		require.Equal(t, sigs.EncodePublicPEM(original), raw["publicPEM"], "the public key is the one other servers hold")

		// RULE: The sealed key is the same key
		loaded := model.NewEncryptionKey()
		require.NoError(t, service.Load(session, exp.Equal("_id", encryptionKeyID), &loaded))

		opened, err := service.GetPrivateKey(&loaded)
		require.NoError(t, err)
		require.True(t, original.Equal(opened))
	}

	// The actor's key still loads as the row it always was
	loaded := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, firstUser, model.EncryptionKeyAlgorithmRSA, &loaded))
	require.Equal(t, firstID, loaded.EncryptionKeyID)

	// A second run changes nothing
	_, firstText := rawEncryptionKey(t, database, firstID)

	count, err = service.SealPrivateKeys(session)
	require.NoError(t, err)
	require.Zero(t, count)

	_, firstTextAfter := rawEncryptionKey(t, database, firstID)
	require.Equal(t, firstText, firstTextAfter)

	_, sealedTextAfter := rawEncryptionKey(t, database, sealed.EncryptionKeyID)
	require.Equal(t, sealedText, sealedTextAfter)
}

// TestEncryptionKey_SealPrivateKeys_BrokenRow_ReplicaSet confirms that a row with no private key
// is reported and left as it was, and does not stop the rows after it
func TestEncryptionKey_SealPrivateKeys_BrokenRow_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)

	brokenID, _ := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, primitive.NewObjectID())
	_, err := database.Collection("EncryptionKey").UpdateOne(context.Background(), bson.M{"_id": brokenID}, bson.M{"$unset": bson.M{"privatePEM": ""}})
	require.NoError(t, err)
	_, brokenText := rawEncryptionKey(t, database, brokenID)

	goodID, _ := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, primitive.NewObjectID())

	reports := captureReports(t)
	count, err := service.SealPrivateKeys(session)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Len(t, reports.reported(), 1)

	_, brokenTextAfter := rawEncryptionKey(t, database, brokenID)
	require.Equal(t, brokenText, brokenTextAfter)

	raw, _ := rawEncryptionKey(t, database, goodID)
	require.Equal(t, "vault", raw["encoding"])
}

// TestEncryptionKey_SealPrivateKeys_NoMasterKey_ReplicaSet confirms that a domain with no usable
// master key seals nothing, and leaves each plaintext key as it was
func TestEncryptionKey_SealPrivateKeys_NoMasterKey_ReplicaSet(t *testing.T) {

	for name, masterKey := range map[string]string{"Missing": "", "NotHex": "not-a-key", "TooShort": "0011"} {
		t.Run(name, func(t *testing.T) {

			service, database, session := newEd25519TestService(t, masterKey)
			legacyID, _ := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, primitive.NewObjectID())
			_, stored := rawEncryptionKey(t, database, legacyID)

			count, err := service.SealPrivateKeys(session)
			require.Error(t, err)
			require.Zero(t, count)

			_, after := rawEncryptionKey(t, database, legacyID)
			require.Equal(t, stored, after, "nothing was written")
		})
	}
}

// TestEncryptionKey_RemoveDuplicates_ReplicaSet confirms that the repair leaves an actor the
// oldest key of each algorithm, and that the actor's key then loads as that one
func TestEncryptionKey_RemoveDuplicates_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)
	userID := primitive.NewObjectID()

	// Two servers each made an RSA row, before the index existed
	first, err := service.Create(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmRSA)
	require.NoError(t, err)

	_, err = service.Create(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmRSA)
	require.NoError(t, err)

	// The actor's Ed25519 key is no duplicate of its RSA key
	edRow, err := service.Create(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmEd25519)
	require.NoError(t, err)

	// A plaintext row is an RSA key, so a newer RSA row beside it is a duplicate
	legacyUser := primitive.NewObjectID()
	legacyID, _ := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, legacyUser)

	_, err = service.Create(session, model.EncryptionKeyTypeUser, legacyUser, model.EncryptionKeyAlgorithmRSA)
	require.NoError(t, err)

	count, err := service.RemoveDuplicates(session)
	require.NoError(t, err)
	require.Equal(t, 2, count)

	loaded := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmRSA, &loaded))
	require.Equal(t, first.EncryptionKeyID, loaded.EncryptionKeyID)
	require.Equal(t, first.PublicPEM, loaded.PublicPEM)

	loaded = model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmEd25519, &loaded))
	require.Equal(t, edRow.EncryptionKeyID, loaded.EncryptionKeyID)

	loaded = model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, legacyUser, model.EncryptionKeyAlgorithmRSA, &loaded))
	require.Equal(t, legacyID, loaded.EncryptionKeyID)
}

// TestEncryptionKey_TwoServers_ReplicaSet confirms that servers which share nothing but the
// database, and meet a new actor at the same moment, all end up with one row for each algorithm
func TestEncryptionKey_TwoServers_ReplicaSet(t *testing.T) {

	repair, database, session := newEd25519TestService(t, ed25519TestMasterKey)

	// The repair builds the unique index, which is what arbitrates between the servers
	count, err := repair.RemoveDuplicates(session)
	require.NoError(t, err)
	require.Zero(t, count)

	userID := primitive.NewObjectID()

	for _, algorithm := range []string{model.EncryptionKeyAlgorithmRSA, model.EncryptionKeyAlgorithmEd25519} {

		const servers = 8
		keyIDs := make([]primitive.ObjectID, servers)
		publicKeys := make([]string, servers)
		errs := make([]error, servers)

		var group sync.WaitGroup

		for index := range servers {
			group.Go(func() {

				// Each server has its own service and its own session
				service := NewEncryptionKey()
				service.masterKey = ed25519TestMasterKey

				session, err := mongodb.NewServer(database).Session(context.Background())

				if err != nil {
					errs[index] = err
					return
				}

				encryptionKey := model.NewEncryptionKey()
				errs[index] = service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, algorithm, &encryptionKey)
				keyIDs[index] = encryptionKey.EncryptionKeyID
				publicKeys[index] = encryptionKey.PublicPEM
			})
		}

		group.Wait()

		for index := range servers {
			require.NoError(t, errs[index], algorithm)
			require.Equal(t, keyIDs[0], keyIDs[index], algorithm)
			require.Equal(t, publicKeys[0], publicKeys[index], algorithm)
		}
	}

	require.Equal(t, int64(2), countEncryptionKeys(t, database, userID))
}

// TestEncryptionKey_SealPrivateKeys_UnnamedKey_ReplicaSet confirms that a key the database upgrade
// has not named yet is left exactly as it was, and is sealed once it has its algorithm
func TestEncryptionKey_SealPrivateKeys_UnnamedKey_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)
	collection := database.Collection("EncryptionKey")
	userID := primitive.NewObjectID()

	// A row as an older server wrote it: no algorithm at all
	unnamedID, original := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, userID)
	_, err := collection.UpdateOne(context.Background(), bson.M{"_id": unnamedID}, bson.M{"$unset": bson.M{"algorithm": ""}})
	require.NoError(t, err)
	_, stored := rawEncryptionKey(t, database, unnamedID)

	// RULE: Sealing never touches it, so no save can write an empty algorithm over a named one
	count, err := service.SealPrivateKeys(session)
	require.NoError(t, err)
	require.Zero(t, count)

	_, after := rawEncryptionKey(t, database, unnamedID)
	require.Equal(t, stored, after, "nothing was written")

	// The same holds for a key whose algorithm is stored as an empty string
	_, err = collection.UpdateOne(context.Background(), bson.M{"_id": unnamedID}, bson.M{"$set": bson.M{"algorithm": ""}})
	require.NoError(t, err)

	count, err = service.SealPrivateKeys(session)
	require.NoError(t, err)
	require.Zero(t, count)

	// Once the database upgrade names it, the next run seals it
	_, err = collection.UpdateOne(context.Background(), bson.M{"_id": unnamedID}, bson.M{"$set": bson.M{"algorithm": "RSA"}})
	require.NoError(t, err)

	count, err = service.SealPrivateKeys(session)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	loaded := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmRSA, &loaded))
	require.Equal(t, unnamedID, loaded.EncryptionKeyID)
	require.True(t, loaded.IsSealed())

	opened, err := service.GetPrivateKey(&loaded)
	require.NoError(t, err)
	require.True(t, original.Equal(opened))
}

// TestEncryptionKey_SealStored_StaleCopy_ReplicaSet confirms that a copy loaded before the database
// upgrade named its key is refused, and does not write its empty algorithm over the stored one
func TestEncryptionKey_SealStored_StaleCopy_ReplicaSet(t *testing.T) {

	service, database, session := newEd25519TestService(t, ed25519TestMasterKey)
	collection := database.Collection("EncryptionKey")
	userID := primitive.NewObjectID()

	// One server loads the key while it still has no algorithm
	keyID, _ := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, userID)
	_, err := collection.UpdateOne(context.Background(), bson.M{"_id": keyID}, bson.M{"$unset": bson.M{"algorithm": ""}})
	require.NoError(t, err)

	stale := model.NewEncryptionKey()
	require.NoError(t, service.Load(session, exp.Equal("_id", keyID), &stale))
	require.Empty(t, stale.Algorithm)

	// The database upgrade names the key in the meantime
	_, err = collection.UpdateOne(context.Background(), bson.M{"_id": keyID}, bson.M{"$set": bson.M{"algorithm": "RSA"}})
	require.NoError(t, err)
	_, named := rawEncryptionKey(t, database, keyID)

	// RULE: The stale copy is refused by the sealing helper, and by Save itself
	require.Error(t, service.sealStored(session, &stale))
	require.Error(t, service.Save(session, &stale, "stale"))

	raw, after := rawEncryptionKey(t, database, keyID)
	require.Equal(t, named, after, "nothing was written")
	require.Equal(t, "RSA", raw["algorithm"])

	// The actor still has its one RSA key, and no second one is made
	loaded := model.NewEncryptionKey()
	require.NoError(t, service.LoadByParentID(session, model.EncryptionKeyTypeUser, userID, model.EncryptionKeyAlgorithmRSA, &loaded))
	require.Equal(t, keyID, loaded.EncryptionKeyID)
	require.Equal(t, int64(1), countEncryptionKeys(t, database, userID))
}

// TestEncryptionKey_SealPrivateKeys_OutOfTime_ReplicaSet confirms that a run whose time is up
// returns an error, so that the task is run again, and does not report success
func TestEncryptionKey_SealPrivateKeys_OutOfTime_ReplicaSet(t *testing.T) {

	service, database, _ := newEd25519TestService(t, ed25519TestMasterKey)
	keyID, _ := storeLegacyEncryptionKey(t, database, model.EncryptionKeyTypeUser, primitive.NewObjectID())
	_, stored := rawEncryptionKey(t, database, keyID)

	// A session whose context is already cancelled
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	session, err := mongodb.NewServer(database).Session(ctx)
	require.NoError(t, err)
	t.Cleanup(session.Close)

	count, err := service.SealPrivateKeys(session)
	require.Error(t, err)
	require.Zero(t, count)

	_, after := rawEncryptionKey(t, database, keyID)
	require.Equal(t, stored, after, "nothing was written")
}
