package mastodon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/floodgate"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// searchTestServer is a ServerFactory with one domain, a cache of its own, and a queue that runs nothing
type searchTestServer struct {
	factory *service.Factory
	common  *mongo.Database
	carpool *clients.Carpool
	queue   *queue.Queue
}

// ByHostname returns the only domain
func (server *searchTestServer) ByHostname(string) (*service.Factory, error) {
	return server.factory, nil
}

// Email returns nothing, because a search sends no mail
func (server *searchTestServer) Email() *service.ServerEmail { return nil }

// ClientIP returns nothing, because a search does not ask for it
func (server *searchTestServer) ClientIP(*http.Request) string { return "" }

// Hostname returns nothing, because a search does not ask for it
func (server *searchTestServer) Hostname(*http.Request) string { return "" }

// DigitalDome returns nothing, because a search does not ask for it
func (server *searchTestServer) DigitalDome() *dome.Dome { return nil }

// Carpool returns the Carpool that merges concurrent fetches
func (server *searchTestServer) Carpool() *clients.Carpool { return server.carpool }

// Queue returns a queue that drops every task
func (server *searchTestServer) Queue() *queue.Queue { return server.queue }

// CommonDatabase returns the test's own cache database
func (server *searchTestServer) CommonDatabase() *mongo.Database { return server.common }

// Floodgate returns a circuit breaker that remembers nothing between tests
func (server *searchTestServer) Floodgate() floodgate.Gate {
	return floodgate.New(floodgate.NewMemoryStore())
}

// ReviveHost does nothing, because a search receives no requests from other servers
func (server *searchTestServer) ReviveHost(string) {}

// newSearchTestFactory builds a domain at localhost, with throwaway databases and one signed-in User
func newSearchTestFactory(t *testing.T) (*service.Factory, data.Session, model.Authorization) {

	t.Helper()
	mongotest.Require(t, directMessagesTestConnection)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(directMessagesTestConnection))
	require.NoError(t, err)

	// Use databases of its own, and clean them up afterward
	name := "emissary-test-" + primitive.NewObjectID().Hex()
	common := client.Database(name + "-cache")

	t.Cleanup(func() {
		require.NoError(t, client.Database(name).Drop(context.Background()))
		require.NoError(t, common.Drop(context.Background()))
		require.NoError(t, client.Disconnect(context.Background()))
	})

	// Build the domain
	server := &searchTestServer{
		common:  common,
		carpool: clients.NewCarpool(),
		queue:   queue.New(queue.WithBufferSize(64), queue.WithPreProcessor(func(*queue.Task) error { return nil })),
	}

	domain := config.Domain{
		Hostname:      "localhost",
		ConnectString: directMessagesTestConnection,
		DatabaseName:  name,
		MasterKey:     "00000000000000000000000000000000",
	}
	files := afero.NewMemMapFs()

	factory, err := service.NewFactory(server, domain, "", nil, nil, newSearchTemplates(t), nil, nil, files, files, files, nil, nil)
	require.NoError(t, err)
	t.Cleanup(factory.Close)

	if factory.Database() == nil {
		require.NoError(t, factory.Refresh(domain, files, files))
	}

	server.factory = factory

	session, err := factory.Server().Session(context.Background())
	require.NoError(t, err)

	authorization := model.NewAuthorization()
	authorization.UserID = primitive.NewObjectID()

	// Open for business
	return factory, session, authorization
}

// newSearchTemplates loads one Template, "test-note", whose posts everyone may view
func newSearchTemplates(t *testing.T) *service.Template {

	t.Helper()

	// Write its definition where the service can load it
	folder := t.TempDir()
	definition := `{
		templateId: "test-note", templateRole: "test-note", socialRole: "Note", model: "Stream", label: "Note", category: "Special"
		containedBy: ["outbox"], schema: {type: "object", properties: {}}
		states: {default: {label: "Default"}}
		actions: {view: {roles: ["anonymous"], steps: [{do: "view-html"}]}}
	}`

	require.NoError(t, os.Mkdir(filepath.Join(folder, "test-note"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(folder, "test-note", "template.hjson"), []byte(definition), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(folder, "test-note", "view.html"), []byte("<p>view</p>"), 0o600))

	filesystem := service.NewFilesystem(nil)
	location := mapof.String{"adapter": config.FolderAdapterFile, "location": folder}

	// Themes are loaded along with Templates, even when there are none
	themes := service.NewTheme(nil, nil, nil)
	return service.NewTemplate(filesystem, nil, nil, &themes, nil, nil, []mapof.String{location})
}

// saveSearchBlock saves a User's block on one person
func saveSearchBlock(t *testing.T, session data.Session, userID primitive.ObjectID, profileURL string) {

	t.Helper()

	rule := model.NewRule()
	rule.UserID = userID
	rule.Type = model.RuleTypeActor
	rule.Action = model.RuleActionBlock
	rule.Trigger = profileURL
	rule.MatchKey = model.RuleTypeActor + ":" + profileURL

	require.NoError(t, session.Collection("Rule").Save(&rule, "test"))
}

// newSearchRemote starts another server with one person, Ann, and one post. Each request first calls wait.
func newSearchRemote(t *testing.T, wait func()) (string, string) {

	t.Helper()

	var server *httptest.Server

	server = httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {

		wait()

		documents := map[string]map[string]any{
			"/ann": {
				"@context":                      vocab.ContextTypeActivityStreams,
				vocab.PropertyID:                server.URL + "/ann",
				vocab.PropertyType:              vocab.ActorTypePerson,
				vocab.PropertyPreferredUsername: "ann",
				vocab.PropertyName:              "Ann Remote",
				vocab.PropertyURL:               server.URL + "/ann",
			},
			"/notes/1": {
				"@context":                 vocab.ContextTypeActivityStreams,
				vocab.PropertyID:           server.URL + "/notes/1",
				vocab.PropertyType:         vocab.ObjectTypeNote,
				vocab.PropertyAttributedTo: server.URL + "/ann",
				vocab.PropertyContent:      "Hello from afar",
				vocab.PropertyTo:           vocab.NamespaceActivityStreamsPublic,
			},
		}

		// A handle is looked up here first, to learn the address of its profile
		if request.URL.Path == "/.well-known/webfinger" {
			response.Header().Set("Content-Type", "application/jrd+json")
			_ = json.NewEncoder(response).Encode(map[string]any{ // A failed write fails the test that reads it
				"subject": request.URL.Query().Get("resource"),
				"links":   []map[string]any{{"rel": "self", "type": vocab.ContentTypeActivityPub, "href": server.URL + "/ann"}},
			})
			return
		}

		document, found := documents[request.URL.Path]

		if !found {
			http.NotFound(response, request)
			return
		}

		response.Header().Set("Content-Type", vocab.ContentTypeActivityPub)
		_ = json.NewEncoder(response).Encode(document) // A failed write fails the test that reads it
	}))

	t.Cleanup(server.Close)
	return server.URL + "/ann", server.URL + "/notes/1"
}

// TestSearchPeople_ExactMatchIsNeverCutOff confirms that a person is found by their whole username or
// name, even when more people than a search may read come before them
func TestSearchPeople_ExactMatchIsNeverCutOff(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)

	save := func(username string, name string) {
		following := model.NewFollowing()
		following.UserID = authorization.UserID
		following.Username = username
		following.Label = name
		following.ProfileURL = "https://remote.example/" + username
		require.NoError(t, session.Collection("Following").Save(&following, "test"))
	}

	// The exact matches are saved last, behind a full scan of partial ones
	for index := range service.PeopleSearchScan + 5 {
		save(fmt.Sprintf("@ann%d@remote.example", index), fmt.Sprintf("Ann Number %d", index))
	}

	save("@Ann@remote.example", "Somebody")
	save("@other@remote.example", "ANN")

	people, err := factory.User().SearchPeople(session, authorization.UserID, "ann", false)
	require.NoError(t, err)
	require.Len(t, people, service.PeopleSearchScan+2)
	require.ElementsMatch(t,
		[]string{"@Ann@remote.example", "@other@remote.example"},
		[]string{people[0].Username, people[1].Username},
	)
}

// TestSearchPeople_Blocked confirms that a blocked person is hidden from the User who blocked them, and
// from nobody else
func TestSearchPeople_Blocked(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)
	const ann = "https://remote.example/ann"

	require.NoError(t, factory.ActivityStream().Save(streams.NewDocument(map[string]any{
		vocab.PropertyID:                ann,
		vocab.PropertyType:              vocab.ActorTypePerson,
		vocab.PropertyPreferredUsername: "ann",
		vocab.PropertyName:              "Ann Remote",
	})))

	count := func(authorization model.Authorization) int {
		people, err := factory.User().SearchPeople(session, authorization.UserID, "ann", false)
		require.NoError(t, err)
		return len(people)
	}

	// Ann is found until she is blocked
	require.Equal(t, 1, count(authorization))
	saveSearchBlock(t, session, authorization.UserID, ann)
	require.Equal(t, 0, count(authorization))

	// Another User still finds her
	bob := model.NewAuthorization()
	bob.UserID = primitive.NewObjectID()
	require.Equal(t, 1, count(bob))

	// A signed-out visitor sees only people on this server
	require.Equal(t, 0, count(model.NewAuthorization()))
}

// TestResolveOneAccount confirms who may look up a person on another server, and that a block hides them
func TestResolveOneAccount(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)
	ann, _ := newSearchRemote(t, func() {})

	handle := "ann@" + strings.TrimSuffix(strings.TrimPrefix(ann, "http://"), "/ann")

	// Look her up by her handle and by her address, which must agree
	resolve := func(authorization model.Authorization, allowed bool) bool {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		_, byHandle := resolveOneAccount(ctx, factory, session, authorization, "localhost", handle, allowed)
		_, byAddress := resolveOneAccount(ctx, factory, session, authorization, "localhost", ann, allowed)
		require.Equal(t, byHandle, byAddress)
		return byHandle
	}

	// Nothing is fetched for a signed-out visitor, or unless the app asks
	require.False(t, resolve(model.NewAuthorization(), true))
	require.False(t, resolve(authorization, false))

	// Ann is found until she is blocked
	require.True(t, resolve(authorization, true))
	saveSearchBlock(t, session, authorization.UserID, ann)
	require.False(t, resolve(authorization, true))
}

// TestResolveOneAccount_LocalBlocked confirms that a block also hides a person on this server
func TestResolveOneAccount_LocalBlocked(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)

	carol := model.NewUser()
	carol.Username = "carol"
	carol.DisplayName = "Carol"
	carol.IsPublic = true
	carol.ProfileURL = factory.Host() + "/@" + carol.UserID.Hex()
	require.NoError(t, session.Collection("User").Save(&carol, "test"))

	resolve := func() bool {
		_, found := resolveOneAccount(t.Context(), factory, session, authorization, "localhost", "carol@localhost", false)
		return found
	}

	require.True(t, resolve())
	saveSearchBlock(t, session, authorization.UserID, carol.ProfileURL)
	require.False(t, resolve())
}

// TestResolveOneStatus confirms that a pasted link opens its post, unless its author is blocked
func TestResolveOneStatus(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)
	ann, note := newSearchRemote(t, func() {})

	resolve := func(authorization model.Authorization, link string) (string, bool) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		status, found := resolveOneStatus(ctx, factory, authorization, link)
		return status.URI, found
	}

	// The post is found by its link
	found, ok := resolve(authorization, note)
	require.True(t, ok)
	require.Equal(t, note, found)

	// Nothing else is: no signed-out visitor, profile, missing page, or plain words
	_, ok = resolve(model.NewAuthorization(), note)
	require.False(t, ok, "signed out")

	for _, link := range []string{ann, note + "404", "hello world"} {
		_, ok = resolve(authorization, link)
		require.False(t, ok, link)
	}

	// Blocking its author hides the post
	saveSearchBlock(t, session, authorization.UserID, ann)
	_, ok = resolve(authorization, note)
	require.False(t, ok, "blocked")
}

// TestResolveOneAccount_SlowServer confirms that a slow server does not hold up a search, and that the
// person is there for a later one
func TestResolveOneAccount_SlowServer(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)
	release := make(chan struct{})
	ann, _ := newSearchRemote(t, func() { <-release })

	// The search answers while the other server is still thinking
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, found := resolveOneAccount(ctx, factory, session, authorization, "localhost", ann, true)
	elapsed := time.Since(start)
	close(release)
	require.False(t, found)
	require.Less(t, elapsed, 5*time.Second)

	// Once the other server replies, Ann is saved, and is found by name
	require.Eventually(t, func() bool {
		people, err := factory.User().SearchPeople(session, authorization.UserID, "ann", false)
		return err == nil && len(people) == 1 && people[0].ProfileURL == ann
	}, 20*time.Second, 50*time.Millisecond)
}
