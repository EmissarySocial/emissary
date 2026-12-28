package mastodon

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/dataset"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// m1Connection is the local MongoDB replica set that the database-backed tests use
const m1Connection = "mongodb://localhost:27017/?directConnection=true"

// m1Storage is a config.Storage that keeps one configuration in memory
type m1Storage struct {
	value config.Config
}

// Subscribe returns a channel that never delivers an update
func (storage *m1Storage) Subscribe() <-chan config.Config { return make(chan config.Config) }

// Read returns the configuration held in memory
func (storage *m1Storage) Read() (config.Config, error) { return storage.value, nil }

// Write replaces the configuration held in memory
func (storage *m1Storage) Write(value config.Config) (config.Config, error) {
	value.Revision++
	storage.value = value
	return value, nil
}

// Close does nothing, because there is no watcher to stop
func (storage *m1Storage) Close() {}

// m1Site is a server factory serving one domain from a throwaway database
type m1Site struct {
	server   *server.Factory
	factory  *service.Factory
	host     string
	client   *mongo.Client // a direct connection, for wiping and dropping the databases
	database string        // the domain's own database
	folder   string        // where the domain keeps its uploaded files
	destroy  func()        // closes the domain and removes everything the site created
}

// m1DatabaseTests names every top-level test that calls m1NewSite, which is how the shared site
// knows when its last test has finished
var m1DatabaseTests = []string{
	"TestAccountFollowLists", "TestAccountIDs", "TestAccountReads", "TestAccountRelationships", "TestAccountSearch",
	"TestAccountStatuses", "TestBookmarks", "TestConversations", "TestDirectStatus", "TestFeaturedTags", "TestGetMutes",
	"TestGetStreamFromURL", "TestGetTrends", "TestKnownAccounts", "TestListReactors", "TestMapDocumentToAccount",
	"TestMarkers", "TestPatchAccount_UpdateCredentials", "TestPostAccount", "TestProfileImages", "TestRemoteDescendantsOf",
	"TestRemoteThread", "TestSuggestions", "TestTootStream", "TestTootUser", "TestUserCanStream", "TestUtils_NewsItems",
}

// m1Shared holds the one site that the database tests take turns using
var m1Shared struct {
	mutex     sync.Mutex
	site      *m1Site
	remaining int  // tests still expected to ask for the site
	counted   bool // TRUE once remaining has been worked out
}

// m1NewSite returns a site with an empty database, skipping the test when no replica set answers
func m1NewSite(t *testing.T) *m1Site {

	// Starting a domain costs seconds of index building, so one site serves every test in turn and is
	// wiped between them. It is removed when the last test expected to use it finishes; a wrong
	// guess only costs a restart, or one leftover database.

	t.Helper()
	mongotest.RequireReplicaSet(t, m1Connection)

	name, _, _ := strings.Cut(t.Name(), "/")
	require.Contains(t, m1DatabaseTests, name, "add this test to m1DatabaseTests")

	m1Shared.mutex.Lock()
	defer m1Shared.mutex.Unlock()

	// Work out how many tests this run will bring here
	if !m1Shared.counted {
		m1Shared.remaining = m1ExpectedRuns()
		m1Shared.counted = true
	}

	// Start the site, or empty the one the last test left behind
	if m1Shared.site == nil {
		m1Shared.site = m1Boot(t)
	} else {
		m1Shared.site.wipe(t)
	}

	site := m1Shared.site

	// Remove the site after its last test
	t.Cleanup(func() {
		m1Shared.mutex.Lock()
		defer m1Shared.mutex.Unlock()

		m1Shared.remaining--

		if m1Shared.remaining <= 0 {
			site.destroy()
			m1Shared.site = nil
		}
	})

	return site
}

// m1ExpectedRuns returns how many times this run of the test binary will call m1NewSite, or zero
// when that cannot be worked out
func m1ExpectedRuns() int {

	run := m1FlagValue("test.run")
	skip := m1FlagValue("test.skip")

	// RULE: Only the first element of a pattern chooses top-level tests
	run, _, _ = strings.Cut(run, "/")
	runPattern, err := regexp.Compile(run)

	if err != nil {
		return 0
	}

	// A skip pattern with more than one element skips subtests, never a whole test
	var skipPattern *regexp.Regexp

	if skip != "" && !strings.Contains(skip, "/") {
		if skipPattern, err = regexp.Compile(skip); err != nil {
			return 0
		}
	}

	matched := 0

	for _, name := range m1DatabaseTests {

		if !runPattern.MatchString(name) {
			continue
		}

		if skipPattern != nil && skipPattern.MatchString(name) {
			continue
		}

		matched++
	}

	count, err := strconv.Atoi(m1FlagValue("test.count"))

	if err != nil || count < 1 {
		count = 1
	}

	return matched * count
}

// m1FlagValue returns the value of a command-line flag, or "" when the flag does not exist
func m1FlagValue(name string) string {

	if found := flag.Lookup(name); found != nil {
		return found.Value.String()
	}

	return ""
}

// m1Boot starts a server factory with one domain on two throwaway databases
func m1Boot(t *testing.T) *m1Site {

	t.Helper()

	suffix := primitive.NewObjectID().Hex()
	templates, err := filepath.Abs("../../_embed/templates")
	require.NoError(t, err)

	// The site outlives the test that starts it, so its folder cannot be the test's own
	folder, err := os.MkdirTemp("", "emissary-m1-")
	require.NoError(t, err)

	// Describe a server whose files live in a temporary folder and whose data lives in two throwaway databases
	value := config.NewConfig()
	value.Templates = sliceof.Object[mapof.String]{{"adapter": "FILE", "location": templates}}
	value.AttachmentOriginals = mapof.String{"adapter": "FILE", "location": filepath.Join(folder, "originals")}
	value.AttachmentCache = mapof.String{"adapter": "FILE", "location": filepath.Join(folder, "cache")}
	value.ExportCache = mapof.String{"adapter": "FILE", "location": filepath.Join(folder, "exports")}
	value.ActivityPubCache = mapof.String{"connectString": m1Connection, "database": "emissary_m1_common_" + suffix}
	value.DebugLevel = "None"
	value.HTTPPort = 1 // the domain's own address is a closed port, so nothing it fetches from itself reaches a real server
	value.AllowPrivateIPs = true

	domain := config.NewDomain()
	domain.DomainID = suffix
	domain.Hostname = "m1-" + suffix + ".localhost"
	domain.ConnectString = m1Connection
	domain.DatabaseName = "emissary_m1_" + suffix
	value.Domains.Put(domain)

	// Start the server and find its one domain
	serverFactory, err := server.NewFactory(&m1Storage{value: value}, value, make(chan config.Config), embed.FS{})
	require.NoError(t, err)

	factory, err := serverFactory.ByHostname(domain.Hostname)
	require.NoError(t, err)

	// The domain finishes its indexes and relay catalog in the background, so wait for the last of them
	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(m1Connection))
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		count, err := client.Database(domain.DatabaseName).Collection("Relay").CountDocuments(context.Background(), bson.M{})
		return err == nil && count >= int64(len(dataset.Relays()))
	}, 20*time.Second, 10*time.Millisecond, "the domain never finished starting")

	site := &m1Site{server: serverFactory, factory: factory, host: domain.Hostname, client: client, database: domain.DatabaseName, folder: folder}

	// Closing the domain, dropping both databases and removing the folder undoes everything above
	site.destroy = func() {
		factory.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_ = client.Database(domain.DatabaseName).Drop(ctx)            // a leftover database is harmless
		_ = client.Database("emissary_m1_common_" + suffix).Drop(ctx) // and so is this one
		_ = client.Disconnect(ctx)
		_ = os.RemoveAll(folder)
	}

	return site
}

// wipe removes every record the last test left in the domain's database, keeping its indexes
func (site *m1Site) wipe(t *testing.T) {

	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	database := site.client.Database(site.database)
	names, err := database.ListCollectionNames(ctx, bson.M{})
	require.NoError(t, err)

	for _, name := range names {

		// RULE: The Domain record and the relay catalog are written once, when the domain starts
		if name == "Domain" || name == "Relay" || strings.HasPrefix(name, "system.") {
			continue
		}

		_, err := database.Collection(name).DeleteMany(ctx, bson.M{})
		require.NoError(t, err, name)
	}

	// Close the domain to signups again, in case the last test opened it
	session, cancelSession, err := site.factory.Session(time.Minute)
	require.NoError(t, err)
	defer cancelSession()

	domain := model.NewWritableDomain()
	require.NoError(t, site.factory.Domain().Load(session, &domain))

	if domain.RegistrationID != "" {
		domain.RegistrationID = ""
		require.NoError(t, site.factory.Domain().Save(session, &domain, "Reset between tests"))
	}
}

// session returns a database session on the site's domain, released when the test ends
func (site *m1Site) session(t *testing.T) data.Session {

	t.Helper()

	session, cancel, err := site.factory.Session(time.Minute)
	require.NoError(t, err)
	t.Cleanup(cancel)

	return session
}

// m1Save writes a record straight to its collection, skipping the rules of the service that owns it
func m1Save(t *testing.T, session data.Session, collection string, record data.Object) {

	t.Helper()
	require.NoError(t, session.Collection(collection).Save(record, "Seeded by a test"))
}

// user saves a public User through the User service, so it has a real profile address
func (site *m1Site) user(t *testing.T, username string) model.User {

	t.Helper()

	user := model.NewUser()
	user.Username = username
	user.DisplayName = "Display " + username
	user.EmailAddress = username + "@" + site.host
	user.IsPublic = true

	require.NoError(t, site.factory.User().Save(site.session(t), &user, "Seeded by a test"))
	return user
}

// m1Auth returns the Authorization of a signed-in User
func m1Auth(user model.User) model.Authorization {
	return model.Authorization{UserID: user.UserID}
}

// m1Remote is another server's ActivityPub documents, served from this machine
type m1Remote struct {
	server    *httptest.Server
	mutex     sync.Mutex
	documents map[string]map[string]any
	bodies    map[string]string
	hits      map[string]int
}

// m1NewRemote starts a server that answers with the documents given to it, and 404 for anything else
func m1NewRemote(t *testing.T) *m1Remote {

	t.Helper()

	remote := &m1Remote{documents: map[string]map[string]any{}, bodies: map[string]string{}, hits: map[string]int{}}

	remote.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {

		remote.mutex.Lock()
		remote.hits[request.URL.Path]++
		document, found := remote.documents[request.URL.Path]
		body, hasBody := remote.bodies[request.URL.Path]
		remote.mutex.Unlock()

		if hasBody {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(body)) // a write failure only fails the test that reads it
			return
		}

		if !found {
			http.NotFound(writer, request)
			return
		}

		writer.Header().Set("Content-Type", "application/activity+json")
		_ = json.NewEncoder(writer).Encode(document) // a write failure only fails the test that reads it
	}))

	t.Cleanup(remote.server.Close)
	return remote
}

// url returns the full address of a path on the remote server
func (remote *m1Remote) url(path string) string {
	return remote.server.URL + path
}

// put publishes a document at a path, giving it that address as its ID, and returns the address
func (remote *m1Remote) put(path string, document map[string]any) string {

	document["id"] = remote.url(path)
	document["@context"] = "https://www.w3.org/ns/activitystreams"

	remote.mutex.Lock()
	remote.documents[path] = document
	remote.mutex.Unlock()

	return remote.url(path)
}

// actor publishes a Person with empty follower, following and outbox collections, and returns its address
func (remote *m1Remote) actor(name string) string {

	base := "/users/" + name

	remote.put(base+"/followers", map[string]any{"type": "OrderedCollection", "totalItems": 3, "orderedItems": []any{}})
	remote.put(base+"/following", map[string]any{"type": "OrderedCollection", "totalItems": 2, "orderedItems": []any{}})
	remote.put(base+"/outbox", map[string]any{"type": "OrderedCollection", "totalItems": 1, "orderedItems": []any{}})

	return remote.put(base, map[string]any{
		"type":              "Person",
		"preferredUsername": name,
		"name":              "Remote " + name,
		"summary":           "About " + name,
		"url":               remote.url("/@" + name),
		"inbox":             remote.url(base + "/inbox"),
		"outbox":            remote.url(base + "/outbox"),
		"followers":         remote.url(base + "/followers"),
		"following":         remote.url(base + "/following"),
		"published":         "2020-01-02T03:04:05Z",
	})
}

// m1DeadURL is an address on a closed local port, which refuses every connection at once
const m1DeadURL = "http://127.0.0.1:1/users/ghost"

// post publishes a public status through PostStatus, and returns it with the Stream behind it
func (site *m1Site) post(t *testing.T, user model.User, text string, inReplyToID string) (object.Status, model.Stream) {

	t.Helper()

	status, err := PostStatus(site.server)(m1Auth(user), txn.PostStatus{Host: site.host, Status: text, InReplyToID: inReplyToID})
	require.NoError(t, err, m1ErrorText(err))

	streamID, err := primitive.ObjectIDFromHex(status.ID)
	require.NoError(t, err)

	stream := model.NewStream()
	require.NoError(t, site.factory.Stream().LoadByID(site.session(t), streamID, &stream))

	return status, stream
}

// newsItem saves an unread NewsItem for a post in a User's feed
func (site *m1Site) newsItem(t *testing.T, user model.User, postURL string, authorURL string, rank int64) model.NewsItem {

	t.Helper()

	newsItem := model.NewNewsItem()
	newsItem.UserID = user.UserID
	newsItem.URL = postURL
	newsItem.Origin = model.OriginLink{Type: model.OriginTypePrimary, URL: authorURL, Label: "Author"}
	newsItem.Rank = rank
	newsItem.PublishDate = rank

	m1Save(t, site.session(t), "NewsFeed", &newsItem)
	return newsItem
}

// note publishes a Note by an actor on the remote server, and returns its address
func (remote *m1Remote) note(path string, actorURL string, content string, extra map[string]any) string {

	document := map[string]any{
		"type":         "Note",
		"attributedTo": actorURL,
		"content":      content,
		"published":    "2021-02-03T04:05:06Z",
		"to":           []any{"https://www.w3.org/ns/activitystreams#Public"},
	}

	for key, value := range extra {
		document[key] = value
	}

	return remote.put(path, document)
}

// hitCount returns how many requests the remote server has answered for a path
func (remote *m1Remote) hitCount(path string) int {

	remote.mutex.Lock()
	defer remote.mutex.Unlock()

	return remote.hits[path]
}

// deadSession returns a session whose context is already cancelled, so every query on it fails
func (site *m1Site) deadSession(t *testing.T) data.Session {

	t.Helper()

	session, cancel, err := site.factory.Session(time.Minute)
	require.NoError(t, err)
	cancel()

	return session
}

// m1Closed holds the one closed site that every "database is gone" case shares
var m1Closed struct {
	once sync.Once
	site *m1Site
}

// m1ClosedSite returns a site whose domain is registered but whose database connection is closed,
// so that every handler finds the domain and then fails its first query
func m1ClosedSite(t *testing.T) *m1Site {

	t.Helper()
	mongotest.RequireReplicaSet(t, m1Connection)

	// The site outlives the test that builds it, which is safe because a closed site holds nothing open.
	// Only its server factory is kept, so that the domain is still found by hostname.
	m1Closed.once.Do(func() {
		site := m1Boot(t)
		site.factory.Close()

		require.Eventually(t, func() bool {
			session, cancel, err := site.factory.Session(time.Second)

			if err != nil {
				return true
			}

			defer cancel()

			user := model.NewUser()
			err = site.factory.User().LoadByID(session, primitive.NewObjectID(), &user)
			return err != nil && !derp.IsNotFound(err)
		}, 20*time.Second, 10*time.Millisecond, "the closed domain still answers queries")

		// Nothing will be read from this site again, so its databases and folder can go at once
		site.destroy()

		m1Closed.site = site
	})

	require.NotNil(t, m1Closed.site, "the closed site failed to start in an earlier test")
	return m1Closed.site
}

// m1RequireFailure asserts an error whose message chain includes the given text
func m1RequireFailure(t *testing.T, err error, text string) {

	t.Helper()
	require.Error(t, err)
	require.Contains(t, m1ErrorText(err), text)
}

// m1ErrorText returns every message in a wrapped derp error, innermost last
func m1ErrorText(err error) string {

	result := ""

	for ; err != nil; err = errors.Unwrap(err) {
		result += derp.Message(err) + " | " + derp.Location(err) + " | "
	}

	return result
}

// reply publishes a status and then files it as a reply to a parent address, without the fetch that
// the Stream service makes for a real reply
func (site *m1Site) reply(t *testing.T, user model.User, text string, parentURL string) (object.Status, model.Stream) {

	t.Helper()

	_, stream := site.post(t, user, text, "")
	stream.InReplyTo = parentURL
	m1Save(t, site.session(t), "Stream", &stream)

	return tootStream(site.factory, site.session(t), &stream), stream
}

// following saves a Following record straight to the database, so nothing is fetched or sent
func (site *m1Site) following(t *testing.T, user model.User, profileURL string, label string, username string) model.Following {

	t.Helper()

	following := model.NewFollowing()
	following.UserID = user.UserID
	following.URL = profileURL
	following.ProfileURL = profileURL
	following.Label = label
	following.Username = username

	m1Save(t, site.session(t), "Following", &following)
	return following
}

// follower saves an active ActivityPub Follower of a User straight to the database
func (site *m1Site) follower(t *testing.T, user model.User, actorURL string, name string, username string) model.Follower {

	t.Helper()

	follower := model.NewFollower()
	follower.ParentType = model.FollowerTypeUser
	follower.ParentID = user.UserID
	follower.StateID = model.FollowerStateActive
	follower.Method = model.FollowerMethodActivityPub
	follower.Actor = model.PersonLink{Name: name, Username: username, ProfileURL: actorURL}

	m1Save(t, site.session(t), "Follower", &follower)
	return follower
}

// directMessage saves an unread direct-message Notification for a User straight to the database
func (site *m1Site) directMessage(t *testing.T, user model.User, actorURL string, objectURL string, summary string, created int64) model.Notification {

	t.Helper()

	notification := model.NewNotification()
	notification.UserID = user.UserID
	notification.Type = model.NotificationTypeDirect
	notification.Subtype = model.NotificationSubtypePlaintext
	notification.Actor = model.PersonLink{Name: "Sender", ProfileURL: actorURL}
	notification.ObjectURL = objectURL
	notification.ObjectSummary = summary

	// Saved twice, because the first save stamps the create date with the current time
	session := site.session(t)
	m1Save(t, session, "Notification", &notification)
	notification.CreateDate = created
	m1Save(t, session, "Notification", &notification)

	return notification
}

// putJSON publishes a literal JSON body at a path, for answers that are not ActivityPub documents
func (remote *m1Remote) putJSON(path string, body string) {

	remote.mutex.Lock()
	defer remote.mutex.Unlock()

	remote.bodies[path] = body
}

// response saves a like or boost of a post straight to the database, with a known date
func (site *m1Site) response(t *testing.T, responseType string, actorURL string, objectURL string, created int64) model.Response {

	t.Helper()

	response := model.NewResponse()
	response.UserID = primitive.NewObjectID() // the unique index allows one response per User, object and type
	response.Actor = actorURL
	response.Object = objectURL
	response.Type = responseType

	// Saved twice, because the first save stamps the create date with the current time
	session := site.session(t)
	m1Save(t, session, "Response", &response)
	response.CreateDate = created
	m1Save(t, session, "Response", &response)

	return response
}

// token registers an OAuth client and returns a bearer token for a User with the given scopes
func (site *m1Site) token(t *testing.T, user model.User, scope string) string {

	t.Helper()

	session := site.session(t)

	client := model.NewOAuthClient()
	client.Name = "Test Client"
	client.RedirectURIs = []string{"urn:ietf:wg:oauth:2.0:oob"}
	client.Scopes = []string{"read", "read:accounts", "write", "follow", "push"}
	require.NoError(t, site.factory.OAuthClient().Save(session, &client, "Seeded by a test"))

	grant, err := site.factory.OAuthUserToken().CreateFromUser(session, &user, client.ClientID, scope)
	require.NoError(t, err)

	return grant.Token
}

// request builds a request to the site's own hostname, with a bearer token when one is given
func (site *m1Site) request(method string, target string, token string) *http.Request {

	request := httptest.NewRequest(method, target, nil)
	request.Host = site.host

	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request
}
