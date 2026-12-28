package mastodon

import (
	"context"
	"embed"
	"net/http"
	"path/filepath"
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
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// m0Connection is the local MongoDB replica set that the handler tests use
const m0Connection = "mongodb://localhost:27017/?directConnection=true"

// m0Site is one throwaway Domain served by a real server factory
type m0Site struct {
	server  *server.Factory
	factory *service.Factory
	host    string
}

// m0NewSite returns a server factory serving one Domain on throwaway databases, dropped when the test ends
func m0NewSite(t *testing.T) *m0Site {

	t.Helper()

	// RULE: Skip unless the local replica set answers
	mongotest.RequireReplicaSet(t, m0Connection)

	suffix := primitive.NewObjectID().Hex()
	commonName := "emissary_m0test_common_" + suffix
	domainName := "emissary_m0test_" + suffix
	host := "m0-" + suffix + ".example.com"

	// Read the templates from the working tree, because the embedded copy belongs to package main
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	templates := filepath.Join(filepath.Dir(thisFile), "..", "..", "_embed", "templates")

	// Build a configuration with one Domain and no loggers
	configuration := config.NewConfig()
	configuration.Templates = sliceof.Object[mapof.String]{{"adapter": config.FolderAdapterFile, "location": templates}}
	configuration.AttachmentOriginals = mapof.String{"adapter": config.FolderAdapterFile, "location": t.TempDir()}
	configuration.AttachmentCache = mapof.String{"adapter": config.FolderAdapterFile, "location": t.TempDir()}
	configuration.ExportCache = mapof.String{"adapter": config.FolderAdapterFile, "location": t.TempDir()}
	configuration.ActivityPubCache = mapof.String{"connectString": m0Connection, "database": commonName}
	configuration.DebugLevel = "None"
	configuration.Domains.Put(config.Domain{
		DomainID:      suffix,
		Label:         "Pinned Site",
		Hostname:      host,
		ConnectString: m0Connection,
		DatabaseName:  domainName,
		MasterKey:     config.NewMasterKey(),
	})

	// Keep the factory's startup trace out of the test output
	zerolog.SetGlobalLevel(zerolog.Disabled)

	// Start the server factory, which never receives another configuration
	subscription := make(chan config.Config)
	serverFactory, err := server.NewFactory(nil, configuration, subscription, embed.FS{})
	require.NoError(t, err)

	factory, err := serverFactory.ByHostname(host)
	require.NoError(t, err)

	// Wait for the background upgrade that Domain.Start launches
	require.Eventually(t, func() bool { return !m0GoroutineRunning("service.(*Domain).Start") }, 60*time.Second, 20*time.Millisecond)

	// Close the Domain and drop both databases when the test ends
	t.Cleanup(func() {
		close(subscription)
		factory.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		client, err := mongo.Connect(ctx, options.Client().ApplyURI(m0Connection))

		if err != nil {
			return
		}

		_ = client.Database(commonName).Drop(ctx) // A leftover test database is harmless
		_ = client.Database(domainName).Drop(ctx)
		_ = client.Disconnect(ctx)
	})

	return &m0Site{server: serverFactory, factory: factory, host: host}
}

// m0GoroutineRunning reports whether any running goroutine was started by the named function
func m0GoroutineRunning(function string) bool {

	for buffer := make([]byte, 1<<20); ; buffer = make([]byte, 2*len(buffer)) {
		if size := runtime.Stack(buffer, true); size < len(buffer) {
			return strings.Contains(string(buffer[:size]), "created by github.com/EmissarySocial/emissary/"+function+" ")
		}
	}
}

// session returns a database session on the site's Domain, closed when the test ends
func (site *m0Site) session(t *testing.T) data.Session {

	t.Helper()

	session, cancel, err := site.factory.Session(time.Minute)
	require.NoError(t, err)
	t.Cleanup(cancel)

	return session
}

// user saves a new User on the site and returns it with an Authorization for it
func (site *m0Site) user(t *testing.T, username string) (model.User, model.Authorization) {

	t.Helper()

	user := model.NewUser()
	user.DisplayName = strings.ToUpper(username[:1]) + username[1:]
	user.Username = username
	user.EmailAddress = username + "@example.com"
	user.IsPublic = true

	require.NoError(t, site.factory.User().Save(site.session(t), &user, "Created by test"))

	auth := model.NewAuthorization()
	auth.UserID = user.UserID

	return user, auth
}

// m0Document returns a document whose client never reaches the network, so a bare URL in it fails to load
func m0Document(value any) streams.Document {
	return streams.NewDocument(value, streams.WithClient(&fakeClient{}))
}

// insert writes a record straight into a collection, with none of its service's side effects
func (site *m0Site) insert(t *testing.T, collection string, record data.Object) {

	t.Helper()
	require.NoError(t, site.session(t).Collection(collection).Save(record, "Created by test"))
}

// m0UnknownHost is a hostname that no test site serves
const m0UnknownHost = "unknown.test"

// m0RequireMisdirected confirms an error is the 421 that an unserved hostname gets
func m0RequireMisdirected(t *testing.T, err error) {

	t.Helper()
	require.Error(t, err)
	require.Equal(t, http.StatusMisdirectedRequest, derp.ErrorCode(err))
}

// m0Broken is the one site per test binary whose database client has been disconnected
var m0Broken *m0Site

// m0BrokenOnce guards the creation of m0Broken
var m0BrokenOnce sync.Once

// m0BrokenSite returns a served Domain whose every database call fails, though a session still opens
func m0BrokenSite(t *testing.T) *m0Site {

	t.Helper()

	// RULE: Skip unless the local replica set answers, on every call and not only the first
	mongotest.RequireReplicaSet(t, m0Connection)

	m0BrokenOnce.Do(func() {
		site := m0NewSite(t)

		// The databases are dropped when this first test ends, which a disconnected site never notices
		site.factory.StopWatchers()
		require.NoError(t, site.factory.Server().Client().Disconnect(context.Background()))
		m0Broken = site
	})

	require.NotNil(t, m0Broken, "the broken site could not be built")
	return m0Broken
}

// cache stores a document in the ActivityStream cache, so loading its ID never reaches the network
func (site *m0Site) cache(t *testing.T, value map[string]any) {

	t.Helper()
	require.NoError(t, site.factory.ActivityStream().Save(streams.NewDocument(value)))
}

// rule inserts one Rule, a few milliseconds after the last so that create dates never tie
func (site *m0Site) rule(t *testing.T, userID primitive.ObjectID, ruleType string, action string, trigger string) model.Rule {

	t.Helper()

	time.Sleep(3 * time.Millisecond)

	rule := model.NewRule()
	rule.UserID = userID
	rule.Type = ruleType
	rule.Action = action
	rule.Trigger = trigger
	rule.MatchKey = model.RuleMatchKey(ruleType, trigger)

	site.insert(t, "Rule", &rule)
	return rule
}

// post publishes a public status for a User through PostStatus, and returns it
func (site *m0Site) post(t *testing.T, auth model.Authorization, text string) object.Status {

	t.Helper()

	// RULE: Create dates are whole milliseconds, so space the posts apart to keep their order certain
	time.Sleep(3 * time.Millisecond)

	status, err := PostStatus(site.server)(auth, txn.PostStatus{Host: site.host, Status: text})
	require.NoError(t, err)

	return status
}

// actor caches a Person on another server, and returns its ID
func (site *m0Site) actor(t *testing.T, username string) string {

	t.Helper()

	id := "https://other.test/users/" + username

	site.cache(t, map[string]any{
		"id":                id,
		"type":              "Person",
		"preferredUsername": username,
		"name":              strings.ToUpper(username[:1]) + username[1:],
		"url":               "https://other.test/@" + username,
		"published":         "2020-01-02T03:04:05Z",
	})

	return id
}

// note caches a Note on another server, with any extra properties, and returns its ID
func (site *m0Site) note(t *testing.T, name string, authorURL string, content string, extra map[string]any) string {

	t.Helper()

	id := "https://other.test/notes/" + name

	value := map[string]any{
		"id":           id,
		"type":         "Note",
		"attributedTo": authorURL,
		"content":      content,
		"published":    "2021-06-07T08:09:10Z",
		"to":           []any{"https://www.w3.org/ns/activitystreams#Public"},
	}

	for key, extraValue := range extra {
		value[key] = extraValue
	}

	site.cache(t, value)
	return id
}

// newsItem inserts a NewsItem for a post into a User's feed, after any changes the test makes to it
func (site *m0Site) newsItem(t *testing.T, userID primitive.ObjectID, postURL string, originURL string, rank int64, change func(*model.NewsItem)) model.NewsItem {

	t.Helper()

	newsItem := model.NewNewsItem()
	newsItem.UserID = userID
	newsItem.URL = postURL
	newsItem.SocialRole = "Note"
	newsItem.Origin = model.OriginLink{Type: model.OriginTypePrimary, URL: originURL, Label: "Origin Label"}
	newsItem.PublishDate = rank
	newsItem.Rank = rank

	if change != nil {
		change(&newsItem)
	}

	site.insert(t, "NewsFeed", &newsItem)
	return newsItem
}

// m0StatusIDs returns the ID of each status, in order
func m0StatusIDs(statuses []object.Status) []string {

	ids := make([]string, len(statuses))

	for index, status := range statuses {
		ids[index] = status.ID
	}

	return ids
}

// cacheStatus caches a local post's own document under its URL, as another server would read it,
// so that a reply or reaction to it never looks its hostname up
func (site *m0Site) cacheStatus(t *testing.T, status object.Status) {

	t.Helper()

	site.cache(t, map[string]any{
		"id":           status.URI,
		"type":         "Note",
		"attributedTo": status.Account.URL,
		"content":      status.Content,
		"to":           []any{"https://www.w3.org/ns/activitystreams#Public"},
	})
}

// stream loads the Stream behind a status that was posted on the site
func (site *m0Site) stream(t *testing.T, statusID string) model.Stream {

	t.Helper()

	streamID, err := primitive.ObjectIDFromHex(statusID)
	require.NoError(t, err)

	stream := model.NewStream()
	require.NoError(t, site.factory.Stream().LoadByID(site.session(t), streamID, &stream))

	return stream
}
