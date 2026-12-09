package service

import (
	"context"
	"sync"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	querysync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/benpate/data"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// TestIdentity_LoadOrCreateForUser_TwoServersCreateOne races eight servers that share nothing but the
// database, each signing in one User for the first time, and confirms that idx_Identity_UserID leaves
// one Identity, which every server returns (BUG-314 §8)
func TestIdentity_LoadOrCreateForUser_TwoServersCreateOne(t *testing.T) {

	const servers = 8

	database := newDomainTestDatabase(t)
	require.NoError(t, querysync.Identity(context.Background(), database))

	for round := range 5 {

		user := newOwnerTestUser("alice", "alice@example.com")
		user.MarkEmailVerified()

		sessions := make([]data.Session, servers)
		services := make([]*Identity, servers)

		for index := range servers {
			sessions[index] = newOAuthClientSession(t, database)
			privilegeService := NewPrivilege()
			services[index] = &Identity{privilegeService: &privilegeService, host: "https://a.example"}
		}

		start := make(chan struct{})
		results := make([]model.Identity, servers)
		errors := make([]error, servers)

		var wait sync.WaitGroup

		for index := range servers {
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				results[index], errors[index] = services[index].LoadOrCreateForUser(sessions[index], &user)
			}()
		}

		close(start)
		wait.Wait()

		for index := range servers {
			require.NoError(t, errors[index], "round %d, server %d", round, index)
			require.Equal(t, results[0].IdentityID, results[index].IdentityID, "round %d: every server must return the one stored Identity", round)
		}

		count, err := database.Collection("Identity").CountDocuments(context.Background(), bson.M{"userId": user.UserID})
		require.NoError(t, err)
		require.Equal(t, int64(1), count, "round %d", round)
	}
}
