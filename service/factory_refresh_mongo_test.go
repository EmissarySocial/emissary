package service

import (
	"context"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/benpate/turbine/queue"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// refreshTestConnection is the local replica set that these tests run against
const refreshTestConnection = "mongodb://localhost:27017/?directConnection=true"

// TestFactory_Refresh_FailedStartKeepsDomain confirms that a reload whose domain cannot start puts
// back the Domain record it had, instead of leaving a blank one until the next restart
func TestFactory_Refresh_FailedStartKeepsDomain(t *testing.T) {

	// Step 1: Connect to the local replica set, with throwaway databases that are dropped afterward
	mongotest.RequireReplicaSet(t, refreshTestConnection)
	ctx := context.Background()

	client, err := mongo.Connect(ctx, options.Client().ApplyURI(refreshTestConnection))
	require.NoError(t, err)

	suffix := primitive.NewObjectID().Hex()
	goodDatabase := "emissary_refreshtest_good_" + suffix
	badDatabase := "emissary_refreshtest_bad_" + suffix
	common := client.Database("emissary_refreshtest_common_" + suffix)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Database(goodDatabase).Drop(ctx) // A leftover test database is harmless
		_ = client.Database(badDatabase).Drop(ctx)
		_ = common.Drop(ctx)
		_ = client.Disconnect(ctx)
	})

	// Step 2: Start a domain on a good database, which stores and caches its Domain record
	serverFactory := &lifecycleServerFactory{database: common, queue: queue.New(queue.WithBufferSize(64))}
	good := config.Domain{Hostname: "localhost", Label: "Old Label", ConnectString: refreshTestConnection, DatabaseName: goodDatabase}

	factory, err := NewFactory(serverFactory, good, "", nil, nil, nil, nil, nil, afero.NewMemMapFs(), afero.NewMemMapFs(), afero.NewMemMapFs(), nil, nil)
	require.NoError(t, err)
	t.Cleanup(factory.Close)

	require.Equal(t, "Old Label", factory.Domain().Cached().Label, "the started domain has a cached record")

	// Step 3: Store a Domain record that cannot be read in another database
	_, err = client.Database(badDatabase).Collection("Domain").InsertOne(ctx, bson.M{"label": bson.M{"not": "a string"}})
	require.NoError(t, err)

	// Step 4: Reload onto that database. The domain cannot start, so the reload is rolled back
	bad := good
	bad.DatabaseName = badDatabase
	require.Error(t, factory.Refresh(bad, afero.NewMemMapFs(), afero.NewMemMapFs()))

	// Step 5: The domain still has its old configuration, and its old record
	require.Equal(t, goodDatabase, factory.Config().DatabaseName)
	require.Equal(t, "Old Label", factory.Domain().Cached().Label, "the cached Domain record is put back")

	// Same as it ever was
}
