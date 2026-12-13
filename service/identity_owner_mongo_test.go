package service

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	querysync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/benpate/data"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestIdentity_LoadOrCreateForUser_TwoServersCreateOne races eight servers that sign in one User for the
// first time, and confirms that idx_Identity_UserID leaves one Identity, which every server returns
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

// TestIdentity_LoadOrCreateForUser_TwoServersKeepPrivileges races eight servers that sign in one User for
// the first time, and confirms that the User's Privilege ends on the one stored Identity
func TestIdentity_LoadOrCreateForUser_TwoServersKeepPrivileges(t *testing.T) {

	const servers = 8

	database := newDomainTestDatabase(t)
	require.NoError(t, querysync.Identity(context.Background(), database))

	for round := range 10 {

		// Each round has its own address, because an address another User's Identity holds is left out
		emailAddress := "alice" + strconv.Itoa(round) + "@example.com"
		user := newOwnerTestUser("alice"+strconv.Itoa(round), emailAddress)
		user.MarkEmailVerified()

		// A stored Privilege has a CreateDate, or its next save would try to insert it again
		privilege := model.NewPrivilege()
		privilege.UserID = primitive.NewObjectID()
		privilege.CircleID = primitive.NewObjectID()
		privilege.Name = "Paid Circle"
		privilege.IdentifierType = model.IdentifierTypeEmail
		privilege.IdentifierValue = emailAddress
		privilege.CreateDate = time.Now().UnixMilli()

		_, err := database.Collection("Privilege").InsertOne(context.Background(), privilege)
		require.NoError(t, err)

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
		}

		// The Privilege names the stored Identity, and the stored Identity lists the Privilege's Circle
		stored := model.NewPrivilege()
		require.NoError(t, database.Collection("Privilege").FindOne(context.Background(), bson.M{"_id": privilege.PrivilegeID}).Decode(&stored))
		require.Equal(t, results[0].IdentityID, stored.IdentityID, "round %d: the Privilege must name the stored Identity", round)

		identity := model.NewIdentity()
		require.NoError(t, database.Collection("Identity").FindOne(context.Background(), bson.M{"userId": user.UserID}).Decode(&identity))
		require.Contains(t, identity.PrivilegeIDs, privilege.CircleID, "round %d: the stored Identity must list the Privilege's Circle", round)
	}
}
