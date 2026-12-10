package service

import (
	"context"
	"sync"
	"testing"
	"time"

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
