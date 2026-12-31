package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/httpcache"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	emissarytemplates "github.com/EmissarySocial/emissary/tools/templates"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/floodgate"
	"github.com/davidscottmills/goeditorjs"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readpref"
	"golang.org/x/crypto/bcrypt"
)

/******************************************
 * Password Policy
 *
 * The password chain (primary selection, rehash flagging, truncation,
 * fuzz) is tested in steranko, where the PasswordService lives.  These
 * tests pin the POLICY that Factory.Steranko configures, through the
 * real factory wiring, so a config change cannot slip through unseen.
 * Hashing never touches the database, so a zero Factory and a nil
 * session are safe.
 ******************************************/

// TestSteranko_SetPassword_StoresBCrypt12 pins that a User can only ever receive a bcrypt hash at
// cost 12, never a plaintext password (CWE-256; see AGENTS.md).
func TestSteranko_SetPassword_StoresBCrypt12(t *testing.T) {

	factory := Factory{}
	steranko := factory.Steranko(nil)

	user := model.NewUser()
	require.Nil(t, steranko.SetPassword(&user, "TestPass123!"))

	require.NotEqual(t, "TestPass123!", user.Password)
	require.Nil(t, bcrypt.CompareHashAndPassword([]byte(user.Password), []byte("TestPass123!")))

	cost, err := bcrypt.Cost([]byte(user.Password))
	require.Nil(t, err, "stored password must be a bcrypt hash: %q", user.Password)
	require.Equal(t, 12, cost)
}

// TestSteranko_PlaintextFallback pins that a legacy plaintext password still verifies, and is
// flagged for re-hashing, so that pre-hashing accounts can sign in.
func TestSteranko_PlaintextFallback(t *testing.T) {

	// When the plaintext-password migration ships, the fallback leaves Factory.Steranko and this
	// test must be DELETED deliberately.
	factory := Factory{}
	steranko := factory.Steranko(nil)

	ok, rehash := steranko.ComparePassword("legacy-password", "legacy-password")
	require.True(t, ok)
	require.True(t, rehash, "plaintext matches must be flagged for upgrade")
}

// TestSteranko_StoredHashIsNotAPassword pins that a User's stored hash, typed in as the password,
// never matches through the real wiring, while the password itself still does (BUG-006026).
func TestSteranko_StoredHashIsNotAPassword(t *testing.T) {

	factory := Factory{}
	steranko := factory.Steranko(nil)

	// check stores one password, then types its hash in as the password
	check := func(name string, password string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			user := model.NewUser()
			require.Nil(t, steranko.SetPassword(&user, password))

			ok, rehash := steranko.ComparePassword(user.Password, user.Password)
			require.False(t, ok, "the stored hash must not work as the password")
			require.False(t, rehash)

			ok, rehash = steranko.ComparePassword(password, user.Password)
			require.True(t, ok, "the password itself must still work")
			require.False(t, rehash)
		})
	}

	check("ordinary", "TestPass123!")
	check("looks like a hash", "$2a$12$")
	check("72 bytes", strings.Repeat("a", 72))
}

// TestSteranko_StoredHashAtAnotherCostIsNotAPassword pins that a hash stored before a cost change
// is still refused when typed in as the password, even though its real password is flagged for re-hashing.
func TestSteranko_StoredHashAtAnotherCostIsNotAPassword(t *testing.T) {

	factory := Factory{}
	steranko := factory.Steranko(nil)

	stored, err := bcrypt.GenerateFromPassword([]byte("TestPass123!"), bcrypt.MinCost)
	require.Nil(t, err)

	ok, _ := steranko.ComparePassword(string(stored), string(stored))
	require.False(t, ok, "the stored hash must not work as the password")

	ok, rehash := steranko.ComparePassword("TestPass123!", string(stored))
	require.True(t, ok)
	require.True(t, rehash, "a hash at another cost must be flagged for re-hashing at cost 12")
}

// TestSteranko_EmptyPasswordNeverMatches pins that an empty password matches nothing, whether the
// User has no stored password, or a stored hash of the empty string.
func TestSteranko_EmptyPasswordNeverMatches(t *testing.T) {

	factory := Factory{}
	steranko := factory.Steranko(nil)

	blank, err := bcrypt.GenerateFromPassword([]byte(""), bcrypt.MinCost)
	require.Nil(t, err)

	// check confirms that one stored value refuses an empty password
	check := func(name string, stored string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			ok, rehash := steranko.ComparePassword("", stored)
			require.False(t, ok)
			require.False(t, rehash)
		})
	}

	check("nothing stored", "")
	check("bcrypt of the empty string", string(blank))
	check("legacy plaintext", "legacy-password")
}

/******************************************
 * Lifecycle
 *
 * Refresh itself needs a fully wired server factory and a replica set,
 * so its WatchDomain wiring is untested here; queries tests WatchDomain.
 ******************************************/

// TestShouldStartDomainService pins when Refresh restarts the Domain service: on a rename as well
// as a reconnect, but never before a database exists.
func TestShouldStartDomainService(t *testing.T) {

	configured := config.Domain{
		ConnectString: "mongodb://localhost:27017",
		DatabaseName:  "emissary_localhost",
	}

	testCases := []struct {
		name               string
		newConfig          config.Domain
		hasDatabaseChanged bool
		hasHostnameChanged bool
		expected           bool
	}{
		{"NothingChanged", configured, false, false, false},
		{"DatabaseChanged", configured, true, false, true},
		{"HostnameChanged", configured, false, true, true},
		{"BothChanged", configured, true, true, true},

		// Setup mode: the domain is renamed before its database is configured, so there is
		// nothing to open a session on and Start must be skipped.
		{"HostnameChangedWithNoConnectString", config.Domain{DatabaseName: "emissary"}, false, true, false},
		{"HostnameChangedWithNoDatabaseName", config.Domain{ConnectString: "mongodb://localhost:27017"}, false, true, false},
		{"HostnameChangedWithNoDatabaseAtAll", config.Domain{}, false, true, false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			result := shouldStartDomainService(testCase.newConfig, testCase.hasDatabaseChanged, testCase.hasHostnameChanged)
			require.Equal(t, testCase.expected, result)
		})
	}
}

// TestFactory_StopWatchers pins that the change stream watchers a factory starts can be stopped,
// since they never stop on their own.
func TestFactory_StopWatchers(t *testing.T) {

	t.Run("ZeroFactory", func(t *testing.T) {
		factory := Factory{}
		require.NotPanics(t, factory.StopWatchers)
	})

	t.Run("CancelsTheContext", func(t *testing.T) {
		factory := Factory{}
		ctx := factory.newRefreshContext()

		factory.StopWatchers()

		require.Error(t, ctx.Err())
		require.NotPanics(t, factory.StopWatchers)
	})

	t.Run("NewContextStopsTheOldOne", func(t *testing.T) {
		factory := Factory{}
		first := factory.newRefreshContext()
		second := factory.newRefreshContext()

		require.Error(t, first.Err())
		require.Nil(t, second.Err())
	})
}

// newClosableFactory returns a factory holding everything Close releases: a broker, a lazy database
// client that never contacts a server, and a JWT service whose cache is already in use.
func newClosableFactory(t *testing.T) *Factory {

	t.Helper()

	jwtService := newTestJWT(nil)
	jwtService.cacheKey("cached-key", []byte("cached-value"), time.Now().UnixMilli())

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(lazyConnection))
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = client.Disconnect(context.Background()) // Close may already have disconnected it
	})

	factory := &Factory{
		jwtService:       &jwtService,
		server:           mongodb.NewServer(client.Database("closable")),
		sseUpdateChannel: make(chan realtime.Message, 1),
	}

	factory.realtimeBroker = realtime.NewBroker(factory.sseUpdateChannel)
	return factory
}

// lazyConnection names a closed port.  mongo.Connect never contacts it, and Ping on a
// disconnected client fails before server selection, so no test here needs a MongoDB server.
const lazyConnection = "mongodb://127.0.0.1:59996/?directConnection=true&serverSelectionTimeoutMS=200"

// countGoroutinesStartedBy returns how many running goroutines the named function started
func countGoroutinesStartedBy(function string) int {

	// Grow the buffer until the dump of every goroutine fits
	for buffer := make([]byte, 1<<20); ; buffer = make([]byte, 2*len(buffer)) {
		if size := runtime.Stack(buffer, true); size < len(buffer) {
			return strings.Count(string(buffer[:size]), "created by github.com/EmissarySocial/emissary/"+function+" ")
		}
	}
}

// waitForBrokersToStop waits for every broker that an earlier test closed to exit, because
// Broker.Close returns before its goroutine does
func waitForBrokersToStop(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { return countGoroutinesStartedBy("realtime.NewBroker") == 0 }, 5*time.Second, 10*time.Millisecond, "an earlier test left a realtime broker running")
}

// requireEventuallyDisconnected waits for the client to be disconnected, which Close does in the background
func requireEventuallyDisconnected(t *testing.T, client *mongo.Client) {
	t.Helper()
	require.Eventually(t, func() bool {
		return errors.Is(client.Ping(context.Background(), readpref.Primary()), mongo.ErrClientDisconnected)
	}, 5*time.Second, 10*time.Millisecond, "the database client was never disconnected")
}

// TestFactory_Close pins that Close releases everything the factory owns, and nothing it shares
func TestFactory_Close(t *testing.T) {

	t.Run("StopsTheWatchers", func(t *testing.T) {
		factory := newClosableFactory(t)
		watchers := factory.newRefreshContext()

		factory.Close()

		require.Error(t, watchers.Err())
	})

	t.Run("StopsTheBroker", func(t *testing.T) {
		waitForBrokersToStop(t)
		factory := newClosableFactory(t)
		require.Equal(t, 1, countGoroutinesStartedBy("realtime.NewBroker"))

		factory.Close()

		require.Eventually(t, func() bool { return countGoroutinesStartedBy("realtime.NewBroker") == 0 }, 5*time.Second, 10*time.Millisecond)
	})

	t.Run("DisconnectsTheDatabase", func(t *testing.T) {
		factory := newClosableFactory(t)

		factory.Close()

		requireEventuallyDisconnected(t, factory.server.Client())
	})

	t.Run("LeavesTheSSEChannelOpen", func(t *testing.T) {
		factory := newClosableFactory(t)

		factory.Close()

		// A request still in progress may send after Close, and must not panic
		require.NotPanics(t, func() { factory.sseUpdateChannel <- realtime.NewMessage_Updated(primitive.NewObjectID()) })
	})

	t.Run("LeavesTheJWTServiceUsable", func(t *testing.T) {
		factory := newClosableFactory(t)

		factory.Close()

		value, found := factory.jwtService.cache.Load("cached-key")
		require.True(t, found, "a request still in progress may verify a token after Close")
		require.Equal(t, []byte("cached-value"), value.secret)
	})

	t.Run("IsSafeToCallTwice", func(t *testing.T) {
		factory := newClosableFactory(t)

		factory.Close()

		require.NotPanics(t, factory.Close)
	})

	t.Run("ZeroFactory", func(t *testing.T) {
		factory := Factory{}
		require.NotPanics(t, factory.Close)
	})
}

// TestDisconnectDatabase pins that a factory that never connected closes without error
func TestDisconnectDatabase(t *testing.T) {

	t.Run("NeverConnected", func(t *testing.T) {
		require.NotPanics(t, func() { disconnectDatabase(mongodb.Server{}) })
	})

	t.Run("Connected", func(t *testing.T) {
		client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(lazyConnection))
		require.NoError(t, err)

		disconnectDatabase(mongodb.NewServer(client.Database("disconnect")))

		require.ErrorIs(t, client.Ping(context.Background(), readpref.Primary()), mongo.ErrClientDisconnected)
	})
}

/******************************************
 * Pinning tests for the rest of factory.go
 ******************************************/

// svcbServerFactory is a ServerFactory that records what a domain Factory passes through to it
type svcbServerFactory struct {
	lifecycleServerFactory
	email      *ServerEmail
	carpool    *clients.Carpool
	gate       floodgate.Gate
	dome       *dome.Dome
	revived    []string
	clientIPs  []string
	hostHeader string
}

// Email returns this stub's server email service
func (factory *svcbServerFactory) Email() *ServerEmail {
	return factory.email
}

// ClientIP records the request's remote address, and answers with a fixed address
func (factory *svcbServerFactory) ClientIP(request *http.Request) string {
	factory.clientIPs = append(factory.clientIPs, request.RemoteAddr)
	return "203.0.113.7"
}

// Hostname answers with this stub's fixed host
func (factory *svcbServerFactory) Hostname(*http.Request) string {
	return factory.hostHeader
}

// DigitalDome returns this stub's Dome
func (factory *svcbServerFactory) DigitalDome() *dome.Dome {
	return factory.dome
}

// Carpool returns this stub's one Carpool
func (factory *svcbServerFactory) Carpool() *clients.Carpool {
	return factory.carpool
}

// Floodgate returns this stub's one Gate
func (factory *svcbServerFactory) Floodgate() floodgate.Gate {
	return factory.gate
}

// ReviveHost records the actor URL
func (factory *svcbServerFactory) ReviveHost(actorURL string) {
	factory.revived = append(factory.revived, actorURL)
}

// svcbFactoryTest is a Factory built by NewFactory, and everything that was handed to it
type svcbFactoryTest struct {
	factory       *Factory
	serverFactory *svcbServerFactory
	content       *Content
	registration  *Registration
	template      *Template
	theme         *Theme
	widget        *Widget
	originals     afero.Fs
	cache         afero.Fs
	exports       afero.Fs
	httpCache     *httpcache.HTTPCache
}

// svcbNewFactoryTest builds a Factory for the domain configuration through NewFactory, and closes it when the test ends
func svcbNewFactoryTest(t *testing.T, domain config.Domain) (svcbFactoryTest, error) {

	t.Helper()

	funcMap := emissarytemplates.FuncMap(nullIconProvider{})

	content := NewContent(goeditorjs.NewHTMLEngine())
	registration := NewRegistration(funcMap)
	theme := NewTheme(nil, nil, funcMap)
	widget := NewWidget(funcMap)

	test := svcbFactoryTest{
		serverFactory: &svcbServerFactory{
			carpool:    clients.NewCarpool(),
			gate:       floodgate.New(floodgate.NewMemoryStore()),
			email:      &ServerEmail{},
			hostHeader: "forwarded.example",
		},
		content:      &content,
		registration: &registration,
		template:     &Template{},
		theme:        &theme,
		widget:       &widget,
		originals:    afero.NewMemMapFs(),
		cache:        afero.NewMemMapFs(),
		exports:      afero.NewMemMapFs(),
		httpCache:    &httpcache.HTTPCache{},
	}

	factory, err := NewFactory(test.serverFactory, domain, ":8080", test.content, test.registration, test.template, test.theme, test.widget, test.originals, test.cache, test.exports, test.httpCache, nil)

	if err != nil {
		return test, err
	}

	t.Cleanup(factory.Close)
	test.factory = factory

	return test, nil
}

// TestNewFactory_NoDatabase pins the Factory that NewFactory builds for a domain with no database configured
func TestNewFactory_NoDatabase(t *testing.T) {

	domain := config.Domain{Hostname: "example.com", MasterKey: "0123456789abcdef", Label: "Example"}
	domain.Owner.EmailAddress = "owner@example.com"

	test, err := svcbNewFactoryTest(t, domain)
	require.NoError(t, err)
	factory := test.factory

	t.Run("the domain's own values", func(t *testing.T) {
		require.Equal(t, "0.9.0", factory.Version())
		require.Equal(t, "example.com", factory.ID())
		require.Equal(t, "example.com", factory.Hostname())
		require.Equal(t, "https://example.com:8080", factory.Host())
		require.False(t, factory.IsLocalhost())
		require.Equal(t, domain, factory.Config())
		require.Equal(t, "0123456789abcdef", factory.MasterKey())
		require.False(t, factory.MarkForDeletion)
	})

	t.Run("no database is connected, and no watcher is started", func(t *testing.T) {
		require.Nil(t, factory.Server().Client())
		require.Nil(t, factory.Database())
		require.Nil(t, factory.refreshContext)
		require.Nil(t, factory.CommonDatabase().Client())
	})

	t.Run("the services handed in are handed back, and never copied", func(t *testing.T) {
		require.Same(t, test.content, factory.Content())
		require.Same(t, test.registration, factory.Registration())
		require.Same(t, test.template, factory.Template())
		require.Same(t, test.theme, factory.Theme())
		require.Same(t, test.widget, factory.Widget())
		require.Same(t, test.httpCache, factory.HTTPCache())
	})

	t.Run("every domain service is the Factory's own, at a stable address", func(t *testing.T) {
		require.Same(t, &factory.activityStream, factory.ActivityStream())
		require.Same(t, &factory.annotationService, factory.Annotation())
		require.Same(t, &factory.attachmentService, factory.Attachment())
		require.Same(t, &factory.bookmarkService, factory.Bookmark())
		require.Same(t, &factory.circleService, factory.Circle())
		require.Same(t, &factory.collectionService, factory.Collection())
		require.Same(t, &factory.collectionItemService, factory.CollectionItem())
		require.Same(t, &factory.connectionService, factory.Connection())
		require.Same(t, &factory.domainService, factory.Domain())
		require.Same(t, &factory.emailService, factory.Email())
		require.Same(t, &factory.encryptionKeyService, factory.EncryptionKey())
		require.Same(t, &factory.folderService, factory.Folder())
		require.Same(t, &factory.followerService, factory.Follower())
		require.Same(t, &factory.followingService, factory.Following())
		require.Same(t, &factory.groupService, factory.Group())
		require.NotNil(t, factory.JWT())
		require.Same(t, factory.jwtService, factory.JWT())
		require.Same(t, &factory.identityService, factory.Identity())
		require.Same(t, &factory.importService, factory.Import())
		require.Same(t, &factory.importItemService, factory.ImportItem())
		require.Same(t, &factory.inboxService, factory.Inbox())
		require.Same(t, &factory.keyPackageService, factory.KeyPackage())
		require.Same(t, &factory.locatorService, factory.Locator())
		require.Same(t, &factory.merchantAccountService, factory.MerchantAccount())
		require.Same(t, &factory.mobilePushService, factory.MobilePush())
		require.Same(t, &factory.newsFeedService, factory.NewsFeed())
		require.Same(t, &factory.notificationService, factory.Notification())
		require.Same(t, &factory.oauthClient, factory.OAuthClient())
		require.Same(t, &factory.oauthUserToken, factory.OAuthUserToken())
		require.Same(t, &factory.objectService, factory.Object())
		require.Same(t, &factory.outboxService, factory.Outbox())
		require.Same(t, &factory.outbox2Service, factory.Outbox2())
		require.Same(t, &factory.permissionService, factory.Permission())
		require.Same(t, &factory.privilegeService, factory.Privilege())
		require.Same(t, &factory.productService, factory.Product())
		require.Same(t, &factory.providerService, factory.Provider())
		require.Same(t, &factory.pushSubscriptionService, factory.PushSubscription())
		require.Same(t, &factory.relayService, factory.Relay())
		require.Same(t, &factory.responseService, factory.Response())
		require.Same(t, &factory.ruleService, factory.Rule())
		require.Same(t, &factory.ruleSuppressionService, factory.RuleSuppression())
		require.Same(t, &factory.searchDomainService, factory.SearchDomain())
		require.Same(t, &factory.searchQueryService, factory.SearchQuery())
		require.Same(t, &factory.searchResultService, factory.SearchResult())
		require.Same(t, &factory.searchTagService, factory.SearchTag())
		require.Same(t, &factory.streamService, factory.Stream())
		require.Same(t, &factory.streamArchiveService, factory.StreamArchive())
		require.Same(t, &factory.streamDraftService, factory.StreamDraft())
		require.Same(t, &factory.streamSourceService, factory.StreamSource())
		require.Same(t, &factory.userService, factory.User())
		require.Same(t, &factory.userConnectionService, factory.UserConnection())
		require.Same(t, &factory.webPushService, factory.WebPush())
	})

	t.Run("the first Refresh has linked the services to each other", func(t *testing.T) {
		require.Equal(t, "https://example.com:8080", factory.Object().host)
		require.Same(t, factory.Folder(), factory.NewsFeed().folderService)
		require.Same(t, factory.NewsFeed(), factory.Folder().newsFeedService)
		require.Same(t, factory.WebPush(), factory.MobilePush().webPush)
		require.Equal(t, "owner@example.com", factory.WebPush().ownerEmail)
		require.Equal(t, "example.com", factory.SearchTag().host)
		require.NotNil(t, factory.Response().loadDocument)
	})

	t.Run("the realtime broker reads the Factory's own update channel", func(t *testing.T) {
		require.NotNil(t, factory.RealtimeBroker())
		require.Same(t, factory.realtimeBroker, factory.RealtimeBroker())
		require.Equal(t, 256, cap(factory.SSEUpdateChannel()))
		require.Equal(t, factory.sseUpdateChannel, factory.SSEUpdateChannel())
	})

	t.Run("server-level resources are read through the server factory on every call", func(t *testing.T) {
		require.Same(t, test.serverFactory.email, factory.ServerEmail())
		require.Same(t, test.serverFactory.carpool, factory.Carpool())
		require.Nil(t, factory.DigitalDome())
		require.Nil(t, factory.Queue())
		require.NotNil(t, factory.Floodgate())

		request := httptest.NewRequest(http.MethodGet, "https://example.com/inbox", nil)
		request.RemoteAddr = "198.51.100.9:4444"

		require.Equal(t, "203.0.113.7", factory.ClientIP(request))
		require.Equal(t, []string{"198.51.100.9:4444"}, test.serverFactory.clientIPs)
		require.Equal(t, "forwarded.example", factory.RequestHostname(request))

		factory.ReviveHost("https://remote.example/@alice")
		factory.ReviveHost("")
		require.Equal(t, []string{"https://remote.example/@alice", ""}, test.serverFactory.revived)

		// A replaced resource is seen on the very next call
		replacement := &ServerEmail{}
		test.serverFactory.email = replacement
		require.Same(t, replacement, factory.ServerEmail())
	})

	t.Run("services that are built on demand are new on every call", func(t *testing.T) {
		require.NotSame(t, factory.Export(), factory.Export())
		require.NotSame(t, factory.RSS(), factory.RSS())
		require.NotNil(t, factory.FuncMap()["icon"])
		require.Equal(t, Icons{}, factory.Icons())

		require.NotPanics(t, func() {
			_ = factory.LinkPreview()
			_ = factory.GeocodeAddress()
			_ = factory.GeocodeAutocomplete()
			_ = factory.GeocodeNetwork()
			_ = factory.GeocodeTiles()
			_ = factory.GeocodeTimezone()
			_ = factory.Camper()
			_ = factory.MediaServer()
			_ = factory.SendLocator(nil)
			_ = factory.SterankoUserService(nil)
			_ = factory.SterankoSigninService()
			_ = factory.LookupProvider(httptest.NewRequest(http.MethodGet, "/", nil), nil, primitive.NewObjectID())
		})

		require.NotNil(t, factory.Steranko(nil))
		require.NotNil(t, factory.ImportableLocator())
	})

	t.Run("attachments are stored in a folder named for the domain", func(t *testing.T) {
		require.NoError(t, afero.WriteFile(factory.AttachmentOriginals(), "original.bin", []byte("original"), 0600))
		require.NoError(t, afero.WriteFile(factory.AttachmentCache(), "cached.bin", []byte("cached"), 0600))

		original, err := afero.ReadFile(test.originals, "example.com/original.bin")
		require.NoError(t, err)
		require.Equal(t, "original", string(original))

		cached, err := afero.ReadFile(test.cache, "example.com/cached.bin")
		require.NoError(t, err)
		require.Equal(t, "cached", string(cached))
	})

	t.Run("a session can be made with no database, and reaches nothing", func(t *testing.T) {
		session, cancel, err := factory.Session(time.Second)
		defer cancel()

		require.NoError(t, err)
		require.NotNil(t, session)

		// The "session is nil" branch cannot be reached: data-mongo returns a struct, never nil.
	})
}

// TestNewFactory_Localhost pins the protocol and the network policy of a domain on a local hostname
func TestNewFactory_Localhost(t *testing.T) {

	test, err := svcbNewFactoryTest(t, config.Domain{Hostname: "localhost"})
	require.NoError(t, err)

	require.True(t, test.factory.IsLocalhost())
	require.Equal(t, "http://localhost:8080", test.factory.Host())
	require.True(t, test.factory.ActivityStream().AllowPrivateIPs())
	require.True(t, test.factory.WebPush().allowPrivateIPs)
}

// TestNewFactory_Failures pins that a Factory whose first Refresh fails is closed, and is not returned
func TestNewFactory_Failures(t *testing.T) {

	t.Run("a connect string that is not a MongoDB address", func(t *testing.T) {
		waitForBrokersToStop(t)

		test, err := svcbNewFactoryTest(t, config.Domain{Hostname: "example.com", ConnectString: "not-a-connect-string", DatabaseName: "emissary", MasterKey: "s3cr3t-master-key"})
		require.Error(t, err)
		require.Nil(t, test.factory)
		secretcheck.RequireAbsent(t, err, "s3cr3t-master-key")
		secretcheck.RequireAbsent(t, err, "not-a-connect-string")

		require.Eventually(t, func() bool { return countGoroutinesStartedBy("realtime.NewBroker") == 0 }, 5*time.Second, 10*time.Millisecond, "the failed Factory's broker must be stopped")
	})

	t.Run("a database server that does not answer", func(t *testing.T) {
		test, err := svcbNewFactoryTest(t, config.Domain{Hostname: "example.com", ConnectString: lazyConnection, DatabaseName: "emissary"})
		require.Error(t, err)
		require.Nil(t, test.factory)
	})
}

// TestFactory_Refresh_NoDatabase pins a reload of a domain that still has no database
func TestFactory_Refresh_NoDatabase(t *testing.T) {

	test, err := svcbNewFactoryTest(t, config.Domain{Hostname: "example.com"})
	require.NoError(t, err)
	factory := test.factory

	newOriginals := afero.NewMemMapFs()
	newCache := afero.NewMemMapFs()

	renamed := config.Domain{Hostname: "renamed.example", Label: "Renamed"}
	renamed.Owner.EmailAddress = "new-owner@example.com"

	require.NoError(t, factory.Refresh(renamed, newOriginals, newCache))

	// The new configuration reaches the Factory and every service that copied a value from it
	require.Equal(t, "renamed.example", factory.Hostname())
	require.Equal(t, renamed, factory.Config())
	require.Equal(t, "https://renamed.example:8080", factory.Object().host)
	require.Equal(t, "renamed.example", factory.SearchTag().host)
	require.Equal(t, "new-owner@example.com", factory.WebPush().ownerEmail)

	// The new folders are used, under the new hostname
	require.NoError(t, afero.WriteFile(factory.AttachmentOriginals(), "file.bin", []byte("x"), 0600))
	exists, err := afero.Exists(newOriginals, "renamed.example/file.bin")
	require.NoError(t, err)
	require.True(t, exists)

	// With no database, the rename starts no Domain service and no watcher
	require.Nil(t, factory.refreshContext)
	require.Nil(t, factory.Server().Client())

	// A configuration with only half of a database is not a database
	require.NoError(t, factory.Refresh(config.Domain{Hostname: "renamed.example", ConnectString: lazyConnection}, newOriginals, newCache))
	require.NoError(t, factory.Refresh(config.Domain{Hostname: "renamed.example", DatabaseName: "emissary"}, newOriginals, newCache))
	require.Nil(t, factory.Server().Client())
}

// TestFactory_DBConfigChanged pins when a new configuration means a reconnect
func TestFactory_DBConfigChanged(t *testing.T) {

	// check compares the answer for a Factory running one configuration that is handed another
	check := func(name string, current config.Domain, next config.Domain, expected bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			factory := Factory{config: current}
			require.Equal(t, expected, factory.dbConfigChanged(next))
		})
	}

	connected := config.Domain{ConnectString: "mongodb://localhost:27017", DatabaseName: "emissary"}

	check("the same database is no change", connected, connected, false)
	check("a first database is a change", config.Domain{}, connected, true)
	check("a new connect string is a change", connected, config.Domain{ConnectString: "mongodb://elsewhere:27017", DatabaseName: "emissary"}, true)
	check("a new database name is a change", connected, config.Domain{ConnectString: "mongodb://localhost:27017", DatabaseName: "other"}, true)
	check("a connect string in another case is a change", connected, config.Domain{ConnectString: "MONGODB://localhost:27017", DatabaseName: "emissary"}, true)
	check("a new hostname alone is no change", connected, config.Domain{Hostname: "renamed.example", ConnectString: "mongodb://localhost:27017", DatabaseName: "emissary"}, false)

	// A configuration that drops its database keeps the old connection
	check("a missing connect string is no change", connected, config.Domain{DatabaseName: "emissary"}, false)
	check("a missing database name is no change", connected, config.Domain{ConnectString: "mongodb://localhost:27017"}, false)
	check("an empty configuration is no change", connected, config.Domain{}, false)
	check("two empty configurations are no change", config.Domain{}, config.Domain{}, false)
}

// TestFactory_GetSubFolder pins that a folder that cannot be made is reported, and a filesystem is still returned
func TestFactory_GetSubFolder(t *testing.T) {

	factory := &Factory{}

	t.Run("the folder is made on first use, and every path stays inside it", func(t *testing.T) {
		base := afero.NewMemMapFs()
		folder := factory.getSubFolder(base, "example.com")

		isDirectory, err := afero.IsDir(base, "example.com")
		require.NoError(t, err)
		require.True(t, isDirectory)

		require.NoError(t, afero.WriteFile(folder, "a/b.txt", []byte("x"), 0600))
		exists, err := afero.Exists(base, "example.com/a/b.txt")
		require.NoError(t, err)
		require.True(t, exists)

		// A path that climbs out of the folder is refused
		require.Error(t, afero.WriteFile(folder, "../escaped.txt", []byte("x"), 0600))
		exists, err = afero.Exists(base, "escaped.txt")
		require.NoError(t, err)
		require.False(t, exists)
	})

	t.Run("a folder that already exists is not an error", func(t *testing.T) {
		capture := captureReports(t)
		base := afero.NewMemMapFs()

		factory.getSubFolder(base, "example.com")
		factory.getSubFolder(base, "example.com")
		require.Empty(t, capture.reported())
	})

	t.Run("a folder that cannot be made is reported", func(t *testing.T) {
		capture := captureReports(t)

		folder := factory.getSubFolder(afero.NewReadOnlyFs(afero.NewMemMapFs()), "example.com")
		require.NotNil(t, folder)
		require.Len(t, capture.reported(), 1)
	})

	t.Run("an empty path is the base folder itself", func(t *testing.T) {
		base := afero.NewMemMapFs()
		folder := factory.getSubFolder(base, "")

		require.NoError(t, afero.WriteFile(folder, "file.txt", []byte("x"), 0600))
		exists, err := afero.Exists(base, "file.txt")
		require.NoError(t, err)
		require.True(t, exists)
	})
}

// TestFactory_Model_Edges pins the ModelService found for each model name
func TestFactory_Model_Edges(t *testing.T) {

	factory := &Factory{}

	// check confirms that a name resolves to the expected service
	check := func(name string, modelName string, expected ModelService) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			service, err := factory.Model(modelName)
			require.NoError(t, err)
			require.Same(t, expected, service)
		})
	}

	check("activity is the NewsFeed", "activity", factory.NewsFeed())
	check("annotation", "annotation", factory.Annotation())
	check("circle", "circle", factory.Circle())
	check("collection", "collection", factory.Collection())
	check("folder", "folder", factory.Folder())
	check("follower", "follower", factory.Follower())
	check("following", "following", factory.Following())
	check("identity", "identity", factory.Identity())
	check("privilege", "privilege", factory.Privilege())
	check("stream", "stream", factory.Stream())
	check("user", "user", factory.User())
	check("names are matched without regard to case", "STREAM", factory.Stream())
	check("mixed case", "Follower", factory.Follower())
	check("keyPackage", "keyPackage", factory.KeyPackage())
	check("keyPackage in lower case", "keypackage", factory.KeyPackage())
	check("merchantAccount", "merchantAccount", factory.MerchantAccount())
	check("userConnection", "userConnection", factory.UserConnection())
	check("oauthUserToken", "oauthUserToken", factory.OAuthUserToken())

	// checkUnknown confirms that a name resolves to no service
	checkUnknown := func(name string, modelName string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			service, err := factory.Model(modelName)
			require.True(t, derp.IsInternal(err), "%v", err)
			require.Nil(t, service)
		})
	}

	checkUnknown("an empty name", "")
	checkUnknown("an unknown name", "widget")
	checkUnknown("a name with a trailing space", "stream ")
	checkUnknown("a plural", "streams")
	checkUnknown("a name that is not UTF-8", "\xff\xfe")
}

// TestFactory_ModelService pins the service that manages each kind of model object
func TestFactory_ModelService(t *testing.T) {

	factory := &Factory{}

	// check confirms that an object is managed by the expected service
	check := func(name string, object data.Object, expected ModelService) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Same(t, expected, factory.ModelService(object))
		})
	}

	check("Annotation", &model.Annotation{}, factory.Annotation())
	check("Circle", &model.Circle{}, factory.Circle())
	check("CollectionItem", &model.CollectionItem{}, factory.CollectionItem())
	check("Folder", &model.Folder{}, factory.Folder())
	check("Follower", &model.Follower{}, factory.Follower())
	check("Following", &model.Following{}, factory.Following())
	check("Identity", &model.Identity{}, factory.Identity())
	check("Import", &model.Import{}, factory.Import())
	check("ImportItem", &model.ImportItem{}, factory.ImportItem())
	check("KeyPackage", &model.KeyPackage{}, factory.KeyPackage())
	check("MerchantAccount", &model.MerchantAccount{}, factory.MerchantAccount())
	check("UserConnection", &model.UserConnection{}, factory.UserConnection())
	check("NewsItem", &model.NewsItem{}, factory.NewsFeed())
	check("OAuthUserToken", &model.OAuthUserToken{}, factory.OAuthUserToken())
	check("Response", &model.Response{}, factory.Response())
	check("Rule", &model.Rule{}, factory.Rule())
	check("Stream", &model.Stream{}, factory.Stream())
	check("StreamSource", &model.StreamSource{}, factory.StreamSource())
	check("Privilege", &model.Privilege{}, factory.Privilege())

	// checkNone confirms that an object has no service, which is reported
	checkNone := func(name string, object data.Object) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			capture := captureReports(t)
			require.Nil(t, factory.ModelService(object))
			require.Len(t, capture.reported(), 1)
		})
	}

	checkNone("a nil object", nil)
	checkNone("a User has no ModelService here", &model.User{})
	checkNone("a SearchTag has no ModelService here", &model.SearchTag{})
	checkNone("a Collection has no ModelService here", &model.Collection{})
}

// TestFactory_ImportableLocator pins the service that imports each kind of exported record
func TestFactory_ImportableLocator(t *testing.T) {

	factory := &Factory{}
	locate := factory.ImportableLocator()

	// check confirms that a collection name resolves to the expected importer
	check := func(name string, expected Importable) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			importer, err := locate(name)
			require.NoError(t, err)
			require.Same(t, expected, importer)
		})
	}

	check("emissary:annotation", factory.Annotation())
	check("emissary:circle", factory.Circle())
	check("emissary:collection", factory.Collection())
	check("emissary:collectionItem", factory.CollectionItem())
	check("emissary:folder", factory.Folder())
	check("emissary:follower", factory.Follower())
	check("emissary:following", factory.Following())
	check("emissary:newsItem", factory.NewsFeed())
	check("emissary:merchantAccount", factory.MerchantAccount())
	check("emissary:outboxItem", factory.Outbox2())
	check("emissary:privilege", factory.Privilege())
	check("emissary:product", factory.Product())
	check("emissary:response", factory.Response())
	check("emissary:rule", factory.Rule())
	check("emissary:stream", factory.Stream())
	check("emissary:user", factory.User())

	t.Run("a legacy outbox export is converted by Outbox2", func(t *testing.T) {
		importer, err := locate("emissary:outboxMessage")
		require.NoError(t, err)
		require.IsType(t, factory.Outbox2().LegacyImporter(), importer)
	})

	// The four ActivityPub collections are named in a comment, and are not importable yet
	for _, name := range []string{"", "outbox", "content", "following", "blocked", "emissary:", "emissary:Stream", "EMISSARY:STREAM", "stream", " emissary:stream", "emissary:keyPackage", "\xff"} {
		t.Run("no importer for "+name, func(t *testing.T) {
			importer, err := locate(name)
			require.True(t, derp.IsInternal(err), "%v", err)
			require.Nil(t, importer)
		})
	}
}

// TestFactory_Collections pins the collection names of one domain
func TestFactory_Collections(t *testing.T) {

	collections := (&Factory{}).Collections()

	require.Equal(t, []string{
		"Annotation", "Attachment", "Bookmark", "Circle", "Connection", "Collection", "Domain",
		"EncryptionKey", "Folder", "Follower", "Following", "Group", "Identity", "NewsFeed", "JWT",
		"Notification", "MerchantAccount", "UserConnection", "OAuthClient", "OAuthUserToken", "Outbox",
		"Privilege", "Product", "PushSubscription", "Relay", "Response", "Rule", "SearchQuery",
		"SearchResult", "SearchTag", "StarterPack", "Stream", "StreamDraft", "StreamOutbox", "StreamSource", "User",
	}, collections)

	require.Len(t, slices.Compact(slices.Sorted(slices.Values(collections))), len(collections), "no name is listed twice")

	// These collections are written by services in this package, and are not in the list
	for _, name := range []string{"KeyPackage", "Object", "OutboxItem", "CollectionItem", "ImportItem", "Import"} {
		require.NotContains(t, collections, name)
	}

	// Each call returns a list of its own
	collections[0] = "Changed"
	require.Equal(t, "Annotation", (&Factory{}).Collections()[0])
}

// FuzzFactory_Model checks that any name resolves to a service or to an error, and never to both
func FuzzFactory_Model(f *testing.F) {

	f.Add("stream")
	f.Add("STREAM")
	f.Add("keyPackage")
	f.Add("")
	f.Add("\xff\xfe")
	f.Add("activity")

	factory := &Factory{}

	f.Fuzz(func(t *testing.T, name string) {

		service, err := factory.Model(name)

		if err != nil {
			require.Nil(t, service)
			return
		}

		require.NotNil(t, service)

		// A match never depends on the case of the name
		again, err := factory.Model(strings.ToUpper(strings.ToLower(name)))
		require.NoError(t, err)
		require.Same(t, service, again)
	})
}

// FuzzFactory_ImportableLocator checks that only a name with the emissary prefix ever finds an importer
func FuzzFactory_ImportableLocator(f *testing.F) {

	f.Add("emissary:stream")
	f.Add("emissary:outboxMessage")
	f.Add("outbox")
	f.Add("")
	f.Add("\xff")

	locate := (&Factory{}).ImportableLocator()

	f.Fuzz(func(t *testing.T, name string) {

		importer, err := locate(name)

		if err != nil {
			require.Nil(t, importer)
			return
		}

		require.NotNil(t, importer)
		require.True(t, strings.HasPrefix(name, "emissary:"), "found an importer for %q", name)
	})
}

// FuzzFactory_DBConfigChanged checks that a reconnect is asked for only when a complete database differs
func FuzzFactory_DBConfigChanged(f *testing.F) {

	f.Add("mongodb://localhost:27017", "emissary", "mongodb://localhost:27017", "emissary")
	f.Add("", "", "mongodb://localhost:27017", "emissary")
	f.Add("mongodb://localhost:27017", "emissary", "", "")
	f.Add("a", "b", "a", "c")

	f.Fuzz(func(t *testing.T, currentConnect string, currentName string, nextConnect string, nextName string) {

		factory := Factory{config: config.Domain{ConnectString: currentConnect, DatabaseName: currentName}}
		changed := factory.dbConfigChanged(config.Domain{ConnectString: nextConnect, DatabaseName: nextName})

		isComplete := (nextConnect != "") && (nextName != "")
		isDifferent := (currentConnect != nextConnect) || (currentName != nextName)

		require.Equal(t, isComplete && isDifferent, changed)
	})
}

/******************************************
 * NewFactory and Refresh against a real database
 ******************************************/

// svcbFactoryDatabase returns the name of a database that does not exist yet in the local replica
// set, and drops it when the test ends
func svcbFactoryDatabase(t *testing.T) string {

	t.Helper()

	mongotest.RequireReplicaSet(t, domainTestConnection)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(domainTestConnection))
	require.NoError(t, err)

	name := "emissary_svcb_factory_" + primitive.NewObjectID().Hex()

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Database(name).Drop(ctx) // A leftover test database is harmless
		_ = client.Disconnect(ctx)
	})

	return name
}

// svcbWaitForStartup blocks until the Domain service's background upgrade and index sync have
// finished on the Factory's database, so that nothing writes to it after the test drops it
func svcbWaitForStartup(t *testing.T, factory *Factory) {

	t.Helper()

	// The relay catalog is synced last, after every index is built
	require.Eventually(t, func() bool {
		count, err := factory.Database().Collection("Relay").CountDocuments(context.Background(), bson.M{})
		return (err == nil) && (count > 0)
	}, 60*time.Second, 50*time.Millisecond, "the Domain service never finished starting")
}

// TestNewFactory_WithDatabase pins what a Factory does once its domain names a database: it
// connects, creates the Domain record, starts its watchers, and reconnects when the database changes
func TestNewFactory_WithDatabase(t *testing.T) {

	firstDatabase := svcbFactoryDatabase(t)
	secondDatabase := svcbFactoryDatabase(t)

	domain := config.Domain{
		Hostname:      "localhost",
		Label:         "Factory Test",
		ConnectString: domainTestConnection,
		DatabaseName:  firstDatabase,
		MasterKey:     config.NewMasterKey(),
	}

	test, err := svcbNewFactoryTest(t, domain)
	require.NoError(t, err)
	factory := test.factory

	svcbWaitForStartup(t, factory)

	t.Run("the Factory is connected to its own database", func(t *testing.T) {
		require.NotNil(t, factory.Server().Client())
		require.Equal(t, firstDatabase, factory.Database().Name())
		require.NoError(t, factory.Server().Client().Ping(context.Background(), readpref.Primary()))
		require.NotNil(t, factory.refreshContext, "the change stream watchers are running")
	})

	t.Run("the Domain record was created, and stamped with the configured hostname", func(t *testing.T) {
		require.Equal(t, "localhost", factory.Domain().Cached().Hostname)

		session, cancel, err := factory.Session(10 * time.Second)
		require.NoError(t, err)
		defer cancel()

		stored := loadStoredDomain(t, session)
		require.Equal(t, "localhost", stored.Hostname)
	})

	t.Run("a transaction commits its writes, and a failed one rolls them back", func(t *testing.T) {
		kept := model.NewSearchTag()
		kept.Name = "Kept"

		_, err := factory.WithTransaction(context.Background(), func(session data.Session) (any, error) {
			return nil, factory.SearchTag().Save(session, &kept, "test")
		})
		require.NoError(t, err)

		dropped := model.NewSearchTag()
		dropped.Name = "Dropped"
		failure := errors.New("the request failed")

		_, err = factory.WithTransaction(context.Background(), func(session data.Session) (any, error) {
			if err := factory.SearchTag().Save(session, &dropped, "test"); err != nil {
				return nil, err
			}
			return nil, failure
		})
		require.ErrorIs(t, err, failure)

		session, cancel, err := factory.Session(10 * time.Second)
		require.NoError(t, err)
		defer cancel()

		loaded := model.NewSearchTag()
		require.NoError(t, factory.SearchTag().LoadByID(session, kept.SearchTagID, &loaded))
		require.True(t, derp.IsNotFound(factory.SearchTag().LoadByID(session, dropped.SearchTagID, &loaded)))
	})

	t.Run("a reload with the same configuration keeps the connection and the watchers", func(t *testing.T) {
		client := factory.Server().Client()
		watchers := factory.newRefreshContext()

		require.NoError(t, factory.Refresh(domain, test.originals, test.cache))

		require.Same(t, client, factory.Server().Client())
		require.NoError(t, watchers.Err(), "watchers follow the connection, which did not change")
	})

	t.Run("a rename keeps the connection, and stamps the new hostname on the stored record", func(t *testing.T) {
		client := factory.Server().Client()

		renamed := domain
		renamed.Hostname = "renamed.localhost"
		require.NoError(t, factory.Refresh(renamed, test.originals, test.cache))
		svcbWaitForStartup(t, factory)

		require.Same(t, client, factory.Server().Client())
		require.Equal(t, "renamed.localhost", factory.Hostname())

		session, cancel, err := factory.Session(10 * time.Second)
		require.NoError(t, err)
		defer cancel()

		require.Equal(t, "renamed.localhost", loadStoredDomain(t, session).Hostname)
	})

	t.Run("a new database name reconnects, restarts the watchers, and disconnects the old client", func(t *testing.T) {
		previous := factory.Server().Client()
		watchers := factory.newRefreshContext()

		moved := domain
		moved.Hostname = "renamed.localhost"
		moved.DatabaseName = secondDatabase
		require.NoError(t, factory.Refresh(moved, test.originals, test.cache))
		svcbWaitForStartup(t, factory)

		require.NotSame(t, previous, factory.Server().Client())
		require.Equal(t, secondDatabase, factory.Database().Name())
		require.Error(t, watchers.Err(), "the old watchers are stopped")
		requireEventuallyDisconnected(t, previous)

		// The new database gets a Domain record of its own
		session, cancel, err := factory.Session(10 * time.Second)
		require.NoError(t, err)
		defer cancel()

		require.Equal(t, "renamed.localhost", loadStoredDomain(t, session).Hostname)
	})

	t.Run("a reload that cannot connect returns the error, and keeps the working connection", func(t *testing.T) {
		client := factory.Server().Client()

		broken := domain
		broken.ConnectString = "not-a-connect-string"
		require.Error(t, factory.Refresh(broken, test.originals, test.cache))

		require.Same(t, client, factory.Server().Client())
		require.NoError(t, client.Ping(context.Background(), readpref.Primary()))

		// RULE: The Factory keeps its old configuration, so the next Refresh tries again
		require.Equal(t, domain.ConnectString, factory.Config().ConnectString)
	})

	t.Run("Close disconnects the database", func(t *testing.T) {
		client := factory.Server().Client()
		factory.Close()
		requireEventuallyDisconnected(t, client)
	})
}
