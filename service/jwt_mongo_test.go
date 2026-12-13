package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	querysync "github.com/EmissarySocial/emissary/queries/sync"
	mongodb "github.com/benpate/data-mongo"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// jwtRaceTrials is how many times two servers race to create the day's first key
const jwtRaceTrials = 200

// TestJWT_TwoServersStoreOneKey verifies that two servers creating the day's key at once
// end with one stored key, which both of them sign and verify with
func TestJWT_TwoServersStoreOneKey(t *testing.T) {

	database := newDomainTestDatabase(t)
	ctx := context.Background()
	keyName := time.Now().Format(jwtKeyDateFormat)

	// The unique index is what arbitrates between the servers
	require.NoError(t, querysync.JWT(ctx, database))

	for range jwtRaceTrials {

		// Each trial starts with nothing stored, and two servers with nothing cached
		_, err := database.Collection("JWT").DeleteMany(ctx, bson.M{"keyName": keyName})
		require.NoError(t, err)

		serverA := newTestJWT(mongodb.NewServer(database))
		serverB := newTestJWT(mongodb.NewServer(database))

		// Release both servers at the same moment
		start := make(chan struct{})
		values := make([]any, 2)
		errs := make([]error, 2)

		var waitGroup sync.WaitGroup

		for index, server := range []*JWT{&serverA, &serverB} {
			waitGroup.Go(func() {
				<-start
				_, values[index], errs[index] = server.GetCurrentKey()
			})
		}

		close(start)
		waitGroup.Wait()

		require.NoError(t, errs[0])
		require.NoError(t, errs[1])
		require.Equal(t, values[0], values[1], "both servers must use the same key")

		// The database holds one key under that name
		count, err := database.Collection("JWT").CountDocuments(ctx, bson.M{"keyName": keyName})
		require.NoError(t, err)
		require.Equal(t, int64(1), count)

		// Each server verifies the other's tokens
		tokenA, err := serverA.NewToken(jwt.MapClaims{"sub": "a"})
		require.NoError(t, err)
		require.NoError(t, serverB.ParseToken(tokenA, &jwt.MapClaims{}))

		tokenB, err := serverB.NewToken(jwt.MapClaims{"sub": "b"})
		require.NoError(t, err)
		require.NoError(t, serverA.ParseToken(tokenB, &jwt.MapClaims{}))
	}
}

// TestJWT_StoredKeyHoldsNoSecret verifies, in the raw document MongoDB stores, that a key's secret appears nowhere
func TestJWT_StoredKeyHoldsNoSecret(t *testing.T) {

	database := newDomainTestDatabase(t)
	ctx := context.Background()

	require.NoError(t, querysync.JWT(ctx, database))

	service := newTestJWT(mongodb.NewServer(database))
	keyName, value, err := service.GetCurrentKey()
	require.NoError(t, err)

	secret, isBytes := value.([]byte)
	require.True(t, isBytes)

	raw, err := database.Collection("JWT").FindOne(ctx, bson.M{"keyName": keyName}).Raw()
	require.NoError(t, err)

	require.False(t, bytes.Contains(raw, secret), "the raw secret must not be stored")
	require.False(t, bytes.Contains(raw, []byte(hex.EncodeToString(secret))), "the hex secret must not be stored")
	require.Equal(t, model.JWTKeyAlgorithmVault, raw.Lookup("algorithm").StringValue())
	require.NotZero(t, raw.Lookup("keyDate").Int64())
}

// TestJWT_PurgeExpiredKeys verifies that the daily purge deletes only daily keys past retention
func TestJWT_PurgeExpiredKeys(t *testing.T) {

	database := newDomainTestDatabase(t)
	ctx := context.Background()

	require.NoError(t, querysync.JWT(ctx, database))

	service := newTestJWT(mongodb.NewServer(database))
	secret := []byte("any secret will do")

	keyDates := map[string]time.Time{
		"today":         time.Now(),
		"insideWindow":  time.Now().Add(-jwtKeyRetention + time.Hour),
		"outsideWindow": time.Now().Add(-jwtKeyRetention - time.Hour),
		"ancient":       time.Now().AddDate(-2, 0, 0),
	}

	for keyName, keyDate := range keyDates {
		_, err := service.store(keyName, secret, keyDate.UnixMilli())
		require.NoError(t, err)
	}

	// The permanent key is older than any daily key, and still stays
	_, err := service.store(model.JWTKeyNameAPI, secret, time.Now().AddDate(-3, 0, 0).UnixMilli())
	require.NoError(t, err)

	require.NoError(t, service.PurgeExpiredKeys(ctx))

	remaining, err := database.Collection("JWT").Distinct(ctx, "keyName", bson.M{})
	require.NoError(t, err)
	require.ElementsMatch(t, []any{"today", "insideWindow", model.JWTKeyNameAPI}, remaining)
}
