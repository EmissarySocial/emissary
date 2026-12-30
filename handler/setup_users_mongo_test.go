package handler

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/mediaserver"
	"github.com/benpate/turbine/queue"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// setupUsersServer is an hndServer with a common database
type setupUsersServer struct {
	*hndServer
	common *mongo.Database
}

// CommonDatabase implements service.ServerFactory
func (server *setupUsersServer) CommonDatabase() *mongo.Database { return server.common }

// newSetupUsersFactory returns a domain on the local replica set, whose queue is never started, as in
// the setup console
func newSetupUsersFactory(t *testing.T) (*service.Factory, data.Session) {

	t.Helper()

	templates := service.NewTemplate(service.NewFilesystem(nil), nil, nil, nil, nil, nil, nil)
	themes := service.NewTheme(templates, nil, nil)
	return newReplicaSetFactory(t, hndLibrary{templates: templates, themes: &themes})
}

// hndLibrary holds the services that a server loads once, and shares with every domain
type hndLibrary struct {
	content      *service.Content
	registration *service.Registration
	templates    *service.Template
	themes       *service.Theme
	widgets      *service.Widget
	attachments  afero.Fs                      // Holds the original files; a new, empty filesystem if nil
	working      *mediaserver.WorkingDirectory // Holds the copies that are served; no file can be served if nil
}

// newReplicaSetFactory returns a domain on the local replica set that uses the provided library
func newReplicaSetFactory(t *testing.T, library hndLibrary) (*service.Factory, data.Session) {

	t.Helper()

	if library.attachments == nil {
		library.attachments = afero.NewMemMapFs()
	}

	mongotest.RequireReplicaSet(t, hndMongoURI)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(hndMongoURI))
	require.NoError(t, err)

	suffix := primitive.NewObjectID().Hex()
	domainDatabase := "emissary_hnd_setup_" + suffix

	server := &setupUsersServer{
		hndServer: &hndServer{carpool: clients.NewCarpool(), queue: queue.New()},
		common:    client.Database("emissary_hnd_setup_common_" + suffix),
	}

	domain := config.Domain{
		DomainID:      primitive.NewObjectID().Hex(),
		Hostname:      "localhost",
		ConnectString: hndMongoURI,
		DatabaseName:  domainDatabase,
		MasterKey:     config.NewMasterKey(),
	}

	factory, err := service.NewFactory(server, domain, "", library.content, library.registration, library.templates, library.themes, library.widgets, library.attachments, afero.NewMemMapFs(), afero.NewMemMapFs(), nil, library.working)
	require.NoError(t, err)

	server.factory = factory

	t.Cleanup(func() {
		server.queue.Stop() // Releases any publisher that is still waiting
		factory.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Database(domainDatabase).Drop(ctx) // A leftover test database is harmless
		_ = server.common.Drop(ctx)
		_ = client.Disconnect(ctx)
	})

	session, err := factory.Server().Session(context.Background())
	require.NoError(t, err)

	// Building an index conflicts with a transaction, so wait for the last thing the domain writes
	require.Eventually(t, func() bool {
		relays, err := session.Collection("Relay").Count(exp.All())
		return (err == nil) && (relays > 0)
	}, 60*time.Second, 50*time.Millisecond, "the domain finishes starting")

	return factory, session
}

// TestDeleteSetupUser confirms that the setup console deletes a User with more Followers than its
// queue can hold, where one task for each Follower would wait forever
func TestDeleteSetupUser(t *testing.T) {

	const followers = 40

	factory, session := newSetupUsersFactory(t)

	user := model.NewUser()
	user.Username = "sarah"
	user.IsOwner = true
	user.ProfileURL = "http://localhost/@sarah"
	require.NoError(t, session.Collection("User").Save(&user, "seed"))

	for index := range followers {
		follower := model.NewFollower()
		follower.ParentID = user.UserID
		follower.ParentType = model.FollowerTypeUser
		follower.Actor.ProfileURL = fmt.Sprintf("https://remote.example/followers/%d", index)
		require.NoError(t, session.Collection("Follower").Save(&follower, "seed"))
	}

	// Delete the User, and give up if it never returns
	result := make(chan error, 1)

	go func() {
		result <- deleteSetupUser(context.Background(), factory, user.UserID.Hex())
	}()

	select {
	case err := <-result:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		require.FailNow(t, "the deletion waits on a queue that nothing empties")
	}

	// The User and their Followers are gone
	deleted := model.NewUser()
	require.NoError(t, session.Collection("User").Load(exp.Equal("_id", user.UserID), &deleted))
	require.NotZero(t, deleted.DeleteDate)

	remaining, err := session.Collection("Follower").Count(exp.Equal("parentId", user.UserID).AndEqual("deleteDate", 0))
	require.NoError(t, err)
	require.Zero(t, remaining)

	// A User who does not exist is still reported as missing
	err = deleteSetupUser(context.Background(), factory, primitive.NewObjectID().Hex())
	require.True(t, derp.IsNotFound(err), "%v", err)
}
