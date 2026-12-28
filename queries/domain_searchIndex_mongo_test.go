package queries

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestClaimSearchIndex verifies when a rebuild may claim the Domain, and that only the run holding
// the claim may report progress, against a real MongoDB, because the conditional update is the subject
func TestClaimSearchIndex(t *testing.T) {

	session := newFollowersTestSession(t)
	collection := mongoCollection(session.Collection("Domain"))
	require.NotNil(t, collection)

	// The Domain record always has the zero ID, and settings that a claim must not touch
	reset := func(fields bson.M) {
		_, err := collection.DeleteMany(context.Background(), bson.M{})
		require.NoError(t, err)
		fields["_id"] = primitive.NilObjectID
		fields["label"] = "My Site"
		_, err = collection.InsertOne(context.Background(), fields)
		require.NoError(t, err)
	}

	running := func(startDate int64, heartbeatDate int64) model.DomainSearchIndex {
		return model.DomainSearchIndex{
			StateID:       model.DomainSearchIndexStateRunning,
			Phase:         model.DomainSearchIndexPhaseUsers,
			StartDate:     startDate,
			HeartbeatDate: heartbeatDate,
			TotalItems:    10,
		}
	}

	t.Run("a Domain that has never rebuilt", func(t *testing.T) {
		reset(bson.M{})

		domain, err := ClaimSearchIndex(session, running(1000, 1000), 700)
		require.NoError(t, err)
		require.NotNil(t, domain)
		require.Equal(t, int64(1000), domain.SearchIndex.StartDate)
		require.Equal(t, "My Site", domain.Label, "the claim returns the whole Domain")
	})

	t.Run("a rebuild that is still reporting", func(t *testing.T) {
		reset(bson.M{"searchIndex": running(1000, 1000)})

		domain, err := ClaimSearchIndex(session, running(2000, 2000), 900)
		require.NoError(t, err)
		require.Nil(t, domain, "a live rebuild keeps its claim")
	})

	t.Run("a rebuild that went quiet", func(t *testing.T) {
		reset(bson.M{"searchIndex": running(1000, 1000)})

		domain, err := ClaimSearchIndex(session, running(2000, 2000), 1700)
		require.NoError(t, err)
		require.NotNil(t, domain, "a stale rebuild is replaced")

		// The replaced run can no longer report progress
		stale := running(1000, 2100)
		domain, err = SetSearchIndex(session, stale)
		require.NoError(t, err)
		require.Nil(t, domain)

		// ...and the new one can
		current := running(2000, 2100)
		current.CompleteItems = 5
		domain, err = SetSearchIndex(session, current)
		require.NoError(t, err)
		require.NotNil(t, domain)
		require.Equal(t, int64(5), domain.SearchIndex.CompleteItems)
	})

	t.Run("a rebuild that finished", func(t *testing.T) {
		done := running(1000, 1000)
		done.StateID = model.DomainSearchIndexStateDone
		reset(bson.M{"searchIndex": done})

		domain, err := ClaimSearchIndex(session, running(1100, 1100), 900)
		require.NoError(t, err)
		require.NotNil(t, domain, "a finished rebuild never blocks the next one")
	})

	t.Run("two servers claim at once", func(t *testing.T) {
		reset(bson.M{})

		var winners atomic.Int32
		var group sync.WaitGroup

		for index := range 8 {
			group.Add(1)
			go func() {
				defer group.Done()
				domain, err := ClaimSearchIndex(session, running(int64(3000+index), 3000), 2700)
				require.NoError(t, err)
				if domain != nil {
					winners.Add(1)
				}
			}()
		}

		group.Wait()
		require.Equal(t, int32(1), winners.Load(), "exactly one rebuild starts")
	})
}
