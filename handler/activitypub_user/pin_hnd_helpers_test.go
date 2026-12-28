package activitypub_user

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/exp"
	"github.com/benpate/floodgate"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/steranko"
	"github.com/benpate/turbine/queue"
	"github.com/labstack/echo/v4"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// hndMongoURI is the local MongoDB that these tests use when one answers
const hndMongoURI = "mongodb://localhost:27017/?directConnection=true"

// hndNewSession returns a plain session on a throwaway database, and skips the test when there is no MongoDB
func hndNewSession(t *testing.T) (data.Session, *mongo.Database) {

	t.Helper()

	mongotest.Require(t, hndMongoURI)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(hndMongoURI))
	require.NoError(t, err)

	database := client.Database("emissary_hnd_apu_" + primitive.NewObjectID().Hex())

	ctx, cancel := context.WithCancel(context.Background())

	t.Cleanup(func() {
		cancel()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_ = database.Drop(cleanupCtx)     // A leftover test database is harmless
		_ = client.Disconnect(cleanupCtx) // ...and so is a connection closed by process exit
	})

	session, err := mongodb.NewServer(database).Session(ctx)
	require.NoError(t, err)

	return session, database
}

// hndServer is a server factory that holds one domain, which has no database of its own
type hndServer struct {
	factory        *service.Factory
	carpool        *clients.Carpool
	queue          *queue.Queue
	commonDatabase *mongo.Database
	revived        []string
}

// hndNewFactory returns a domain Factory with every service wired, an empty Template library, and no database
func hndNewFactory(t *testing.T, hostname string) *service.Factory {
	t.Helper()
	return hndNewServer(t, hostname, nil).factory
}

// hndNewServer returns a server factory whose one domain has every service wired, and the given common database
func hndNewServer(t *testing.T, hostname string, commonDatabase *mongo.Database) *hndServer {

	t.Helper()

	server := &hndServer{carpool: clients.NewCarpool(), queue: queue.New(), commonDatabase: commonDatabase}
	t.Cleanup(server.queue.Stop)

	templateService := service.NewTemplate(service.NewFilesystem(nil), nil, nil, nil, nil, nil, nil)

	factory, err := service.NewFactory(server, config.Domain{Hostname: hostname}, "", nil, nil, nil, templateService, nil, nil, afero.NewMemMapFs(), afero.NewMemMapFs(), afero.NewMemMapFs(), nil, nil)
	require.NoError(t, err)
	t.Cleanup(factory.Close)

	server.factory = factory
	return server
}

// RangeDomains walks the one domain
func (server *hndServer) RangeDomains() iter.Seq[*service.Factory] {
	return func(yield func(*service.Factory) bool) { yield(server.factory) }
}

// ByHostname implements service.ServerFactory, resolving every hostname to the one domain
func (server *hndServer) ByHostname(string) (*service.Factory, error) { return server.factory, nil }

// Queue implements service.ServerFactory
func (server *hndServer) Queue() *queue.Queue { return server.queue }

// CommonDatabase implements service.ServerFactory
func (server *hndServer) CommonDatabase() *mongo.Database { return server.commonDatabase }

// Floodgate implements service.ServerFactory, returning a Gate with no records
func (server *hndServer) Floodgate() floodgate.Gate {
	return floodgate.New(floodgate.NewMemoryStore())
}

// Email implements service.ServerFactory; this domain sends no email
func (server *hndServer) Email() *service.ServerEmail { return nil }

// ClientIP implements service.ServerFactory
func (server *hndServer) ClientIP(*http.Request) string { return "" }

// Hostname implements service.ServerFactory
func (server *hndServer) Hostname(*http.Request) string { return server.factory.Hostname() }

// DigitalDome implements service.ServerFactory; this domain has no firewall
func (server *hndServer) DigitalDome() *dome.Dome { return nil }

// Carpool implements service.ServerFactory
func (server *hndServer) Carpool() *clients.Carpool { return server.carpool }

// ReviveHost implements service.ServerFactory, recording the actor whose host was revived
func (server *hndServer) ReviveHost(actorURL string) {
	server.revived = append(server.revived, actorURL)
}

// hndContext returns a steranko Context for one request, and the recorder that holds its response
func hndContext(method string, target string, contentType string, body string) (*steranko.Context, *httptest.ResponseRecorder) {

	request := httptest.NewRequest(method, target, strings.NewReader(body))

	if contentType != "" {
		request.Header.Set(echo.HeaderContentType, contentType)
	}

	recorder := httptest.NewRecorder()

	return &steranko.Context{Context: echo.New().NewContext(request, recorder)}, recorder
}

// errHndForced is the error that a failing collection returns
var errHndForced = errors.New("forced failure")

// hndFailingSession wraps a session, and fails the named operations on the named collections
type hndFailingSession struct {
	data.Session
	failures map[string]bool // keyed "Collection.Operation"
}

// Collection returns the wrapped collection, which fails the operations the session names
func (session hndFailingSession) Collection(name string) data.Collection {
	return hndFailingCollection{Collection: session.Session.Collection(name), name: name, failures: session.failures}
}

// hndFailingCollection wraps a collection, and fails the operations its session names
type hndFailingCollection struct {
	data.Collection
	name     string
	failures map[string]bool
}

// Load fails when the session names "Collection.Load"
func (collection hndFailingCollection) Load(criteria exp.Expression, target data.Object, options ...option.Option) error {

	if collection.failures[collection.name+".Load"] {
		return errHndForced
	}

	return collection.Collection.Load(criteria, target, options...)
}

// Query fails when the session names "Collection.Query"
func (collection hndFailingCollection) Query(target any, criteria exp.Expression, options ...option.Option) error {

	if collection.failures[collection.name+".Query"] {
		return errHndForced
	}

	return collection.Collection.Query(target, criteria, options...)
}

// Save fails when the session names "Collection.Save"
func (collection hndFailingCollection) Save(object data.Object, note string) error {

	if collection.failures[collection.name+".Save"] {
		return errHndForced
	}

	return collection.Collection.Save(object, note)
}

// HardDelete fails when the session names "Collection.HardDelete"
func (collection hndFailingCollection) HardDelete(criteria exp.Expression) error {

	if collection.failures[collection.name+".HardDelete"] {
		return errHndForced
	}

	return collection.Collection.HardDelete(criteria)
}

// hndInboxFixture is one local domain with its own throwaway database, one User, and a remote
// actor whose key is served by a loopback server
type hndInboxFixture struct {
	server     *hndServer
	factory    *service.Factory
	database   *mongo.Database
	session    data.Session
	user       model.User
	remote     *httptest.Server
	privateKey *rsa.PrivateKey
	mutex      sync.Mutex
	requests   []string
	reports    *hndReporter
}

// hndNewInboxFixture starts a domain named "localhost", which may load the remote actor from a loopback address
func hndNewInboxFixture(t *testing.T) *hndInboxFixture {

	t.Helper()

	_, database := hndNewSession(t)

	fixture := &hndInboxFixture{
		server:   &hndServer{carpool: clients.NewCarpool(), queue: queue.New(), commonDatabase: database},
		database: database,
		user:     model.NewUser(),
		reports:  &hndReporter{},
	}

	t.Cleanup(fixture.server.queue.Stop)

	// The key that the remote actor signs with
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	fixture.privateKey = privateKey

	// The remote server publishes one actor, and answers 404 for everything else
	fixture.remote = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {

		fixture.mutex.Lock()
		fixture.requests = append(fixture.requests, request.Method+" "+request.URL.Path)
		fixture.mutex.Unlock()

		if request.URL.Path != "/users/bob" {
			http.NotFound(writer, request)
			return
		}

		writer.Header().Set("Content-Type", "application/activity+json")
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"@context":          "https://www.w3.org/ns/activitystreams",
			"id":                fixture.actorID(),
			"type":              "Person",
			"preferredUsername": "bob",
			"inbox":             fixture.actorID() + "/inbox",
			"publicKey": map[string]any{
				"id":           fixture.actorID() + "#main-key",
				"owner":        fixture.actorID(),
				"publicKeyPem": sigs.EncodePublicPEM(privateKey),
			},
		})
	}))
	t.Cleanup(fixture.remote.Close)

	// The domain owns its database, because the rule gate opens sessions of its own
	templateService := service.NewTemplate(service.NewFilesystem(nil), nil, nil, nil, nil, nil, nil)
	domain := config.Domain{Hostname: "localhost", ConnectString: hndMongoURI, DatabaseName: database.Name()}

	factory, err := service.NewFactory(fixture.server, domain, "", nil, nil, nil, templateService, nil, nil, afero.NewMemMapFs(), afero.NewMemMapFs(), afero.NewMemMapFs(), nil, nil)
	require.NoError(t, err)
	t.Cleanup(factory.Close)

	fixture.server.factory = factory
	fixture.factory = factory

	session, cancel, err := factory.Session(time.Minute)
	require.NoError(t, err)
	t.Cleanup(cancel)
	fixture.session = session

	// The local User that receives every delivery
	fixture.user.Username = "alice"
	fixture.user.ProfileURL = factory.Host() + "/@" + fixture.user.UserID.Hex()

	// Reports are captured last, so the domain's own startup reports stay out of the test
	derp.SetReporters(fixture.reports)
	t.Cleanup(func() { derp.SetReporters() })

	return fixture
}

// actorID returns the remote actor's URL
func (fixture *hndInboxFixture) actorID() string {
	return fixture.remote.URL + "/users/bob"
}

// userURL returns the local User's ActivityPub URL
func (fixture *hndInboxFixture) userURL() string {
	return fixture.factory.Host() + "/@" + fixture.user.UserID.Hex()
}

// directMessage returns a Create of a private Note from the remote actor to the local User
func (fixture *hndInboxFixture) directMessage(activityID string) mapof.Any {

	return mapof.Any{
		"@context":  "https://www.w3.org/ns/activitystreams",
		"id":        fixture.remote.URL + "/activities/" + activityID,
		"type":      "Create",
		"actor":     fixture.actorID(),
		"published": "2026-11-01T12:00:00Z",
		"to":        []any{fixture.userURL()},
		"object": mapof.Any{
			"id":           fixture.remote.URL + "/notes/" + activityID,
			"type":         "Note",
			"attributedTo": fixture.actorID(),
			"content":      "Hello",
			"to":           []any{fixture.userURL()},
		},
	}
}

// deliver posts an activity to the User's inbox, signed by the remote actor unless signed is FALSE
func (fixture *hndInboxFixture) deliver(t *testing.T, session data.Session, activity mapof.Any, signed bool) (error, *httptest.ResponseRecorder) {

	t.Helper()

	body, err := json.Marshal(activity)
	require.NoError(t, err)

	request := httptest.NewRequest(http.MethodPost, fixture.factory.Host()+"/@alice/pub/inbox", strings.NewReader(string(body)))
	request.Header.Set(echo.HeaderContentType, "application/activity+json")

	if signed {
		require.NoError(t, sigs.Sign(request, fixture.actorID()+"#main-key", fixture.privateKey))
	}

	recorder := httptest.NewRecorder()
	ctx := &steranko.Context{Context: echo.New().NewContext(request, recorder)}

	return PostInbox(ctx, fixture.factory, session, &fixture.user), recorder
}

// inbox returns every activity stored in the User's inbox, oldest first
func (fixture *hndInboxFixture) inbox(t *testing.T) []model.InboxActivity {

	t.Helper()

	cursor, err := fixture.database.Collection("Inbox").Find(context.Background(), bson.M{"userId": fixture.user.UserID})
	require.NoError(t, err)

	result := make([]model.InboxActivity, 0)
	require.NoError(t, cursor.All(context.Background(), &result))

	return result
}

// addRule stores a Rule of the User's against the remote actor
func (fixture *hndInboxFixture) addRule(t *testing.T, action string) {

	t.Helper()

	rule := model.NewRule()
	rule.UserID = fixture.user.UserID
	rule.Type = model.RuleTypeActor
	rule.Action = action
	rule.Trigger = fixture.actorID()
	require.NoError(t, fixture.factory.Rule().Save(fixture.session, &rule, "seed"))
}

// context returns a handler Context for the fixture's User, and the recorder behind it
func (fixture *hndInboxFixture) context(session data.Session) (Context, *httptest.ResponseRecorder) {

	ctx, recorder := hndContext(http.MethodPost, "/@alice/pub/inbox", "", "")
	return Context{context: ctx, factory: fixture.factory, session: session, user: &fixture.user}, recorder
}

// hndReporter keeps the errors that derp.Report fans out
type hndReporter struct {
	mutex    sync.Mutex
	reported []error
}

// Report records the error. Implements derp's plugin interface.
func (reporter *hndReporter) Report(err error) {
	reporter.mutex.Lock()
	defer reporter.mutex.Unlock()
	reporter.reported = append(reporter.reported, err)
}

// messages returns the message of every reported error, in order
func (reporter *hndReporter) messages() []string {

	reporter.mutex.Lock()
	defer reporter.mutex.Unlock()

	result := make([]string, 0, len(reporter.reported))

	for _, err := range reporter.reported {
		result = append(result, derp.Message(err))
	}

	return result
}
