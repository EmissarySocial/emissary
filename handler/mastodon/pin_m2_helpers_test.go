package mastodon

import (
	"context"
	"embed"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// m2MongoConnection is the local MongoDB replica set that the m2 live tests use
const m2MongoConnection = "mongodb://localhost:27017/?directConnection=true"

// m2Storage is a config.Storage that keeps one configuration in memory and never publishes a change
type m2Storage struct {
	lock   sync.Mutex
	stored config.Config
}

// Subscribe implements config.Storage with a channel that never delivers
func (storage *m2Storage) Subscribe() <-chan config.Config {
	return make(chan config.Config)
}

// Read implements config.Storage, returning the stored configuration
func (storage *m2Storage) Read() (config.Config, error) {
	storage.lock.Lock()
	defer storage.lock.Unlock()
	return storage.stored.Copy(), nil
}

// Write implements config.Storage, replacing the stored configuration unless its revision is stale
func (storage *m2Storage) Write(value config.Config) (config.Config, error) {

	storage.lock.Lock()
	defer storage.lock.Unlock()

	if value.Revision != storage.stored.Revision {
		return config.Config{}, derp.Conflict("m2Storage.Write", "The configuration was changed by another server")
	}

	value.Revision++
	storage.stored = value.Copy()
	return value, nil
}

// Close implements config.Storage; there is no watcher to stop
func (storage *m2Storage) Close() {}

// m2Live is a live server factory that serves one domain from throwaway databases
type m2Live struct {
	server  *server.Factory  // the server factory that every handler closes over
	factory *service.Factory // the factory of the one domain
	host    string           // the hostname of the one domain
	folder  string           // the folder that contains the attachment and export stores
}

// m2NewLive returns a live server with one public domain, or skips the test when no replica set answers
func m2NewLive(t *testing.T) m2Live {
	t.Helper()
	return m2NewLiveAt(t, ".example.com")
}

// m2NewLocalLive returns a live server whose one domain has a loopback hostname, so it may
// send requests to an httptest server on a private address
func m2NewLocalLive(t *testing.T) m2Live {
	t.Helper()
	return m2NewLiveAt(t, ".localhost")
}

// m2NewLiveWithTemplates returns a live server that has loaded the templates in this repository,
// so a Stream's permissions can be checked
func m2NewLiveWithTemplates(t *testing.T) m2Live {
	t.Helper()
	return m2NewLiveAt(t, ".example.com", mapof.String{"adapter": "FILE", "location": "../../_embed/templates"})
}

// m2NewLiveAt returns a live server with one domain whose hostname ends with the given suffix
func m2NewLiveAt(t *testing.T, hostSuffix string, templates ...mapof.String) m2Live {

	t.Helper()

	mongotest.RequireReplicaSet(t, m2MongoConnection)

	suffix := primitive.NewObjectID().Hex()
	commonName := "emissary_m2test_common_" + suffix
	domainName := "emissary_m2test_" + suffix
	folder := t.TempDir()

	domain := config.Domain{
		DomainID:      suffix,
		Label:         "m2 test",
		Hostname:      "m2-" + suffix + hostSuffix,
		ConnectString: m2MongoConnection,
		DatabaseName:  domainName,
		MasterKey:     config.NewMasterKey(),
	}

	// Build a configuration with the given templates, in-folder file stores, and the one domain
	value := config.DefaultConfig()
	value.Templates = sliceof.NewObject[mapof.String]()
	value.Templates = append(value.Templates, templates...)
	value.AttachmentOriginals = mapof.String{"adapter": "FILE", "location": folder + "/attachments"}
	value.AttachmentCache = mapof.String{"adapter": "FILE", "location": folder + "/cache"}
	value.ExportCache = mapof.String{"adapter": "FILE", "location": folder + "/exports"}
	value.ActivityPubCache = mapof.String{"connectString": m2MongoConnection, "database": commonName}
	value.Domains.Put(domain)

	storage := &m2Storage{stored: value.Copy()}

	serverFactory, err := server.NewFactory(storage, value, storage.Subscribe(), embed.FS{})
	require.NoError(t, err)

	factory, err := serverFactory.ByHostname(domain.Hostname)
	require.NoError(t, err)

	// The domain upgrades its database in the background; wait, so nothing outlives the test
	m2WaitForStartup(t)

	// Close the domain and drop both databases when the test ends
	t.Cleanup(func() {

		m2WaitForStartup(t)
		factory.Close()
		serverFactory.Queue().Stop()

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		client, err := mongo.Connect(ctx, options.Client().ApplyURI(m2MongoConnection))

		if err != nil {
			return
		}

		_ = client.Database(commonName).Drop(ctx) // a leftover database is harmless
		_ = client.Database(domainName).Drop(ctx)
		_ = client.Disconnect(ctx)
	})

	return m2Live{server: serverFactory, factory: factory, host: domain.Hostname, folder: folder}
}

// m2WaitForStartup waits for every background upgrade that a domain launched at startup to finish
func m2WaitForStartup(t *testing.T) {

	t.Helper()

	running := func() bool {

		// Grow the buffer until the dump of every goroutine fits
		for buffer := make([]byte, 1<<20); ; buffer = make([]byte, 2*len(buffer)) {
			if size := runtime.Stack(buffer, true); size < len(buffer) {
				return strings.Contains(string(buffer[:size]), "created by github.com/EmissarySocial/emissary/service.(*Domain).Start ")
			}
		}
	}

	require.Eventually(t, func() bool { return !running() }, 60*time.Second, 20*time.Millisecond, "the domain's background upgrade never finished")
}

// m2Session returns a database session on the live domain that ends with the test
func (live m2Live) m2Session(t *testing.T) data.Session {

	t.Helper()

	session, cancel, err := live.factory.Session(time.Minute)
	require.NoError(t, err)
	t.Cleanup(cancel)

	return session
}

// m2NewDisconnectedLive returns a live server whose one domain has lost its database, so every query fails
func m2NewDisconnectedLive(t *testing.T) m2Live {

	t.Helper()

	live := m2NewLive(t)
	live.m2Disconnect(t)

	return live
}

// m2Disconnect closes the domain's database connection, and waits until its queries fail
func (live m2Live) m2Disconnect(t *testing.T) {

	t.Helper()

	live.factory.Close()

	// Close disconnects in the background, so wait until a query fails
	require.Eventually(t, func() bool {

		session, cancel, err := live.factory.Session(time.Second)

		if err != nil {
			return true
		}

		defer cancel()

		_, err = live.factory.Rule().Query(session, exp.All())
		return err != nil
	}, 30*time.Second, 20*time.Millisecond, "the domain database never disconnected")
}

// m2User returns the Authorization of a signed-in User who owns nothing yet
func m2User() model.Authorization {
	return model.Authorization{UserID: primitive.NewObjectID()}
}

// m2Save writes one record straight into a collection of the live domain's database
func (live m2Live) m2Save(t *testing.T, collection string, object data.Object) {

	t.Helper()

	session := live.m2Session(t)
	require.NoError(t, session.Collection(collection).Save(object, "m2 test"))
}

// m2Post saves a public outbox post by a new author, tagged with the given hashtags, and returns it
func (live m2Live) m2Post(t *testing.T, publishDate int64, hashtags ...string) model.Stream {

	t.Helper()

	stream := model.NewStream()
	stream.TemplateID = "outbox-message"
	stream.IsOutbox.Set(true)
	stream.DefaultAllow = model.NewAnonymousPermissions()
	stream.URL = live.factory.Host() + "/" + stream.StreamID.Hex()
	stream.PublishDate = publishDate
	stream.CreateDate = publishDate
	stream.AttributedTo.UserID = primitive.NewObjectID()
	stream.AttributedTo.ProfileURL = live.factory.Host() + "/@" + stream.AttributedTo.UserID.Hex()
	stream.Content.HTML = "<p>post " + stream.StreamID.Hex() + "</p>"

	for _, hashtag := range hashtags {
		stream.Tags = append(stream.Tags, model.Tag{Type: vocab.LinkTypeHashtag, Name: hashtag})
	}

	live.m2Save(t, "Stream", &stream)

	return stream
}

// m2Follow saves a Following from a User to a profile address
func (live m2Live) m2Follow(t *testing.T, userID primitive.ObjectID, profileURL string) {

	t.Helper()

	following := model.NewFollowing()
	following.UserID = userID
	following.ProfileURL = profileURL
	following.URL = profileURL

	live.m2Save(t, "Following", &following)
}

// m2CacheDocument stores a document in the ActivityStream cache, so loading its address needs no network
func (live m2Live) m2CacheDocument(t *testing.T, value map[string]any) {
	t.Helper()
	require.NoError(t, live.factory.ActivityStream().Save(streams.NewDocument(value)))
}

// m2SaveUser stores a User with the given create and update dates (Unix milliseconds), and returns it
func (live m2Live) m2SaveUser(t *testing.T, username string, isPublic bool, createDate int64, updateDate int64) model.User {

	t.Helper()

	user := model.NewUser()
	user.Username = username
	user.DisplayName = "User " + username
	user.IsPublic = isPublic
	user.EmailAddress = username + "@m2.example"
	user.ProfileURL = live.factory.Host() + "/@" + user.UserID.Hex()

	live.m2Save(t, "User", &user)

	// The journal stamps its own dates on a save, so set the wanted ones afterward
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := live.factory.Database().Collection("User").UpdateOne(ctx, bson.M{"_id": user.UserID}, bson.M{"$set": bson.M{"createDate": createDate, "updateDate": updateDate}})
	require.NoError(t, err)

	return user
}
