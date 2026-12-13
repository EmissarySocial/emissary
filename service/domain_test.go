package service

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/tools/dataset"
	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

/******************************************
 * Untested Paths
 *
 * createOwner and inviteOwner inside bootstrap need a fully wired
 * User service and Steranko, so no test here sets CreateOwner.
 * persist's second Validate cannot fail alone, because Schema()
 * returns the same schema as the first.  Start's background
 * upgrade needs a live database; queries tests UpgradeMongoDB.
 * bootstrap's in-transaction Load error needs a read that fails
 * only inside the transaction, which data-mock cannot stage.
 ******************************************/

// domainTestConnection is the local MongoDB replica set that the integration tests require
const domainTestConnection = "mongodb://localhost:27017/?directConnection=true"

// newTestDomainWithHost returns a Domain service with no database, stamped with host and hostname
func newTestDomainWithHost(host string, hostname string) *Domain {
	service := &Domain{hostname: hostname}
	service.setHost(host)
	return service
}

// newTestDomainService returns a Domain service for hostname whose record lives in an in-memory
// database.  Its background upgrade stops at once, because there is no real database to upgrade.
func newTestDomainService(t *testing.T, hostname string) (*Domain, data.Session) {

	t.Helper()

	server := mockdb.New()
	session, err := server.Session(context.Background())
	require.NoError(t, err)

	service := NewDomain()
	service.hostname = hostname
	service.configuration = config.Domain{Hostname: hostname, Label: "Test Domain"}
	service.database = func() *mongo.Database { return nil }
	service.withTransaction = server.WithTransaction
	service.newSession = func(timeout time.Duration) (data.Session, context.CancelFunc, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		session, err := server.Session(ctx)
		return session, cancel, err
	}

	return &service, session
}

// storeTestDomain writes a Domain record for hostname straight to the database
func storeTestDomain(t *testing.T, session data.Session, hostname string) model.WritableDomain {

	t.Helper()

	writableDomain := model.NewWritableDomain()
	writableDomain.Hostname = hostname
	writableDomain.Label = "Stored Label"
	require.NoError(t, session.Collection("Domain").Save(&writableDomain, "Stored"))

	return writableDomain
}

// loadStoredDomain returns the Domain record stored in the database that session reaches
func loadStoredDomain(t *testing.T, session data.Session) model.WritableDomain {

	t.Helper()

	writableDomain := model.NewWritableDomain()
	require.NoError(t, session.Collection("Domain").Load(exp.All(), &writableDomain))

	return writableDomain
}

// requireNothingStored fails unless the database that session reaches holds no Domain record
func requireNothingStored(t *testing.T, session data.Session) {

	t.Helper()

	writableDomain := model.NewWritableDomain()
	err := session.Collection("Domain").Load(exp.All(), &writableDomain)
	require.True(t, derp.IsNotFound(err), "expected no Domain record, got %v", err)
}

// newDomainTestDatabase returns a throwaway database on the local MongoDB replica set, dropped when
// the test ends.  The test is skipped in -short mode, or when no replica set is reachable.
func newDomainTestDatabase(t *testing.T) *mongo.Database {

	t.Helper()

	// RULE: Change streams need a replica set
	mongotest.RequireReplicaSet(t, domainTestConnection)

	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(domainTestConnection))
	require.NoError(t, err)

	database := client.Database("emissary_domaintest_" + primitive.NewObjectID().Hex())

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = database.Drop(ctx)     // A leftover test database is harmless
		_ = client.Disconnect(ctx) // ...and so is a connection closed by process exit
	})

	return database
}

// newReplicaSetSession returns a session on a throwaway database in the local replica set, and the
// server it came from, for tests that need a real BSON round trip (see AGENTS.md).
func newReplicaSetSession(t *testing.T) (data.Server, data.Session) {

	t.Helper()

	server := mongodb.NewServer(newDomainTestDatabase(t))

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	session, err := server.Session(ctx)
	require.NoError(t, err)

	return server, session
}

// requireSharesNoMapOrSlice fails if any map or slice field of a and b points at the same memory.
// A nil field proves nothing, so the fixtures used with it must populate every field.
func requireSharesNoMapOrSlice(t *testing.T, a model.Domain, b model.Domain) {

	t.Helper()

	aValue := reflect.ValueOf(a)
	bValue := reflect.ValueOf(b)

	for index := range aValue.NumField() {

		field := aValue.Type().Field(index)

		if kind := field.Type.Kind(); kind != reflect.Map && kind != reflect.Slice {
			continue
		}

		require.False(t, aValue.Field(index).IsNil(), "the fixture must populate %s", field.Name)
		require.False(t, bValue.Field(index).IsNil(), "the fixture must populate %s", field.Name)
		require.NotEqual(t, aValue.Field(index).Pointer(), bValue.Field(index).Pointer(), "%s must not be shared", field.Name)
	}
}

// newPopulatedDomain returns a Domain with a value in every map and slice, so that a test which
// compares map and slice pointers has something to compare.
func newPopulatedDomain(hostname string) model.WritableDomain {

	writableDomain := model.NewWritableDomain()
	writableDomain.Hostname = hostname
	writableDomain.Label = "Populated"
	writableDomain.Data["sso_secret"] = "secret"
	writableDomain.ThemeData["stylesheet"] = "body {}"
	writableDomain.RegistrationData["field"] = "value"
	writableDomain.Syndication = sliceof.Object[form.LookupCode]{{Value: "bluesky", Label: "Bluesky"}}
	writableDomain.StartupTasks = sliceof.String{"/startup/content"}
	writableDomain.MLSMode = model.DomainMLSModeGroups
	writableDomain.MLSGroupIDs = sliceof.String{"group"}
	writableDomain.Connections["stripe"] = model.Connection{ProviderID: "stripe", Type: "payment", Data: mapof.NewAny()}

	return writableDomain
}

// failingSession is a data.Session whose every collection fails to load
type failingSession struct {
	data.Session
}

// Collection returns a collection whose Load always fails
func (session failingSession) Collection(_ string) data.Collection {
	return failingCollection{}
}

// failingCollection is a data.Collection whose Load always fails with an internal error
type failingCollection struct {
	data.Collection
}

// Load always fails with an internal error
func (collection failingCollection) Load(_ exp.Expression, _ data.Object, _ ...option.Option) error {
	return derp.Internal("service.failingCollection.Load", "Synthetic failure")
}

// TestNewOwnerFromConfig pins how the bootstrap owner account is built from the configuration,
// including the defaults and the whitespace trimming.
func TestNewOwnerFromConfig(t *testing.T) {

	t.Run("FullyConfigured", func(t *testing.T) {
		owner := newOwnerFromConfig(config.Owner{
			DisplayName:  "Ben Pate",
			Username:     "benpate",
			EmailAddress: "ben@pate.org",
		}, "example.com")

		require.Equal(t, "Ben Pate", owner.DisplayName)
		require.Equal(t, "benpate", owner.Username)
		require.Equal(t, "ben@pate.org", owner.EmailAddress)
		require.True(t, owner.IsOwner)
		require.True(t, owner.IsPublic)
	})

	t.Run("BlankFieldsUseDefaults", func(t *testing.T) {
		owner := newOwnerFromConfig(config.Owner{}, "localhost")

		require.Equal(t, "Demo", owner.DisplayName)
		require.Equal(t, "demo", owner.Username)
		require.Equal(t, "demo@localhost", owner.EmailAddress)
		require.True(t, owner.IsOwner)
		require.True(t, owner.IsPublic)
	})

	t.Run("BlankEmailFallsBackToHostname", func(t *testing.T) {
		// A blank email on a public host still yields a valid, non-empty address so that
		// User.Save (which requires an email) succeeds.
		owner := newOwnerFromConfig(config.Owner{
			DisplayName: "Site Admin",
			Username:    "siteadmin",
		}, "example.com")

		require.Equal(t, "demo@example.com", owner.EmailAddress)
	})

	t.Run("WhitespaceIsTrimmed", func(t *testing.T) {
		// The shipped demo config used "admin " (trailing space); it must be trimmed so
		// the username is usable for sign-in and passes username validation.
		owner := newOwnerFromConfig(config.Owner{
			DisplayName:  "  Demo Admin  ",
			Username:     "admin ",
			EmailAddress: "  demo@example.com ",
		}, "example.com")

		require.Equal(t, "Demo Admin", owner.DisplayName)
		require.Equal(t, "admin", owner.Username)
		require.Equal(t, "demo@example.com", owner.EmailAddress)
	})

	t.Run("WhitespaceOnlyFieldsUseDefaults", func(t *testing.T) {
		owner := newOwnerFromConfig(config.Owner{
			DisplayName:  "   ",
			Username:     "   ",
			EmailAddress: "   ",
		}, "localhost")

		require.Equal(t, "Demo", owner.DisplayName)
		require.Equal(t, "demo", owner.Username)
		require.Equal(t, "demo@localhost", owner.EmailAddress)
	})
}

// TestNeedsHostnameStamp pins when the stored hostname is rewritten from the configuration, which
// wins unless it is blank.
func TestNeedsHostnameStamp(t *testing.T) {

	testCases := []struct {
		name       string
		stored     string
		configured string
		expected   bool
	}{
		{"LegacyRecordWithNoHostname", "", "example.com", true},
		{"RenamedInSetupTool", "old.example.com", "new.example.com", true},
		{"AlreadyMatches", "example.com", "example.com", false},
		{"BlankConfigNeverClearsStored", "example.com", "", false},
		{"BothBlank", "", "", false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			result := needsHostnameStamp(testCase.stored, testCase.configured)
			require.Equal(t, testCase.expected, result)
		})
	}
}

// TestNewOAuthClient_EmptyProviderID pins that a failed Connection load returns an error, rather
// than panicking on the zero Connection's nil Data map.
func TestNewOAuthClient_EmptyProviderID(t *testing.T) {

	domainService := Domain{connectionService: &Connection{}}

	// An empty providerID is rejected by LoadOrCreateByProvider before it touches the session,
	// so a nil session is enough to reach the guard -- and is the proof it returns rather than
	// dereferencing anything.
	connection, err := domainService.NewOAuthClient(nil, "")

	require.Error(t, err)
	require.Equal(t, model.Connection{}, connection)
}

// TestDomain_Get_ZeroValue pins that a Domain service that has never loaded a record returns a
// blank Domain, and the SAME blank Domain on every call.
func TestDomain_Get_ZeroValue(t *testing.T) {

	service := Domain{}

	first := service.Cached()
	require.NotNil(t, first)
	require.Equal(t, "default", first.ThemeID)
	require.NotNil(t, first.Connections)
	require.Same(t, first, service.Cached())
}

// TestDomain_Publish pins that a published record replaces the cached one
func TestDomain_Publish(t *testing.T) {

	service := NewDomain()

	writableDomain := model.NewWritableDomain()
	writableDomain.Label = "Published"
	service.publish(writableDomain)

	require.Equal(t, "Published", service.Cached().Label)
}

// TestDomain_Publish_KeepsOldSnapshots pins that publishing never modifies a record a reader
// already holds, which is what makes a background reload safe.
func TestDomain_Publish_KeepsOldSnapshots(t *testing.T) {

	service := NewDomain()

	before := model.NewWritableDomain()
	before.Label = "Before"
	service.publish(before)

	held := service.Cached()

	after := model.NewWritableDomain()
	after.Label = "After"
	service.publish(after)

	require.Equal(t, "Before", held.Label)
	require.Equal(t, "After", service.Cached().Label)
	require.NotSame(t, held, service.Cached())
}

// TestDomain_Publish_KeepsItsOwnCopy pins that a writer which keeps editing after publish never
// reaches the cache, which is what lets a builder's pipeline continue past its save step.
func TestDomain_Publish_KeepsItsOwnCopy(t *testing.T) {

	service := NewDomain()

	writableDomain := newPopulatedDomain("example.com")
	service.publish(writableDomain)

	writableDomain.Label = "Edited"
	writableDomain.Data["sso_secret"] = "edited"
	writableDomain.Connections["stripe"] = model.Connection{ProviderID: "edited"}
	writableDomain.StartupTasks[0] = "/edited"

	require.Equal(t, newPopulatedDomain("example.com").Domain, *service.Cached())
	requireSharesNoMapOrSlice(t, writableDomain.Domain, *service.Cached())
}

// TestDomain_Publish_DropsUnsealedVaultValues pins that the cache holds only what the database
// stores, so a secret that was never sealed cannot reach any other request
func TestDomain_Publish_DropsUnsealedVaultValues(t *testing.T) {

	service := NewDomain()

	connection := model.NewConnection()
	connection.ProviderID = model.ConnectionProviderGiphy
	connection.Vault.Encrypted = mapof.String{"sealed": "stored-ciphertext"}
	connection.Vault.SetString("apiKey", "unsealed-secret")

	writableDomain := model.NewWritableDomain()
	writableDomain.Connections[connection.ProviderID] = connection
	service.publish(writableDomain)

	cached := service.Cached().Connections[model.ConnectionProviderGiphy]
	require.False(t, cached.Vault.NeedsEncryption())
	require.False(t, cached.Vault.HasString("apiKey"))
	require.Equal(t, mapof.String{"sealed": "stored-ciphertext"}, cached.Vault.Encrypted)

	// The publisher keeps its own unsealed value
	require.True(t, writableDomain.Connections[model.ConnectionProviderGiphy].Vault.NeedsEncryption())
}

// TestDomain_Publish_Concurrent pins that readers and a background publisher can run at once.
// It proves nothing without -race.
func TestDomain_Publish_Concurrent(t *testing.T) {

	service := NewDomain()
	done := make(chan struct{})

	go func() {
		defer close(done)
		for index := range 1000 {
			writableDomain := model.NewWritableDomain()
			writableDomain.DatabaseVersion = uint(index)
			service.publish(writableDomain)
		}
	}()

	for range 1000 {
		_ = service.Cached().Label
	}

	<-done
	require.Equal(t, uint(999), service.Cached().DatabaseVersion)
}

// TestDomain_StampsHost pins that every Domain the service hands out builds its URLs from
// the server's host, port included (BUG-006063)
func TestDomain_StampsHost(t *testing.T) {

	const host = "http://localhost:8080"

	t.Run("Publish", func(t *testing.T) {
		service := NewDomain()
		service.setHost(host)

		writableDomain := model.NewWritableDomain()
		writableDomain.Hostname = "localhost"
		writableDomain.IconID = primitive.NewObjectID()
		service.publish(writableDomain)

		require.Equal(t, host+"/.domain/attachments/"+writableDomain.IconID.Hex(), service.Cached().IconURL())
	})

	t.Run("BlankCache", func(t *testing.T) {
		service := NewDomain()
		service.setHost(host)

		require.Equal(t, host, service.Cached().Host())
	})

	t.Run("Load", func(t *testing.T) {
		service, session := newTestDomainService(t, "localhost")
		service.setHost(host)
		storeTestDomain(t, session, "localhost")

		writableDomain := model.NewWritableDomain()
		require.NoError(t, service.Load(session, &writableDomain))
		require.Equal(t, host, writableDomain.Host())
	})

	t.Run("RestampAfterTheHostChanges", func(t *testing.T) {
		service := NewDomain()
		service.setHost("http://localhost:8080")

		writableDomain := model.NewWritableDomain()
		writableDomain.Label = "Kept"
		service.publish(writableDomain)

		service.setHost("http://localhost:9090")
		service.restampCachedHost()

		require.Equal(t, "http://localhost:9090", service.Cached().Host())
		require.Equal(t, "Kept", service.Cached().Label)
	})

	t.Run("NoRestampWhenTheHostIsUnchanged", func(t *testing.T) {
		service := NewDomain()
		service.setHost(host)
		service.publish(model.NewWritableDomain())

		before := service.Cached()
		service.restampCachedHost()

		require.Same(t, before, service.Cached())
	})

	t.Run("NoRestampOfAnEmptyCache", func(t *testing.T) {
		service := NewDomain()
		service.setHost(host)
		service.restampCachedHost()

		require.Nil(t, service.cache.Load())
	})

	t.Run("HostChangesWhileTheWatcherPublishes", func(t *testing.T) {

		// The watcher publishes on its own goroutine while a config reload sets the host; -race checks it
		service := NewDomain()
		service.setHost(host)
		done := make(chan struct{})

		go func() {
			defer close(done)
			for range 200 {
				service.publish(model.NewWritableDomain())
			}
		}()

		for range 200 {
			service.setHost("http://localhost:9090")
			service.restampCachedHost()
		}

		<-done
		require.Equal(t, "http://localhost:9090", service.Host())
	})
}

// TestDomain_ObjectLoad pins that ObjectLoad returns a copy of the stored record, whatever the
// criteria, and never the cached one
func TestDomain_ObjectLoad(t *testing.T) {

	t.Run("ReturnsTheStoredRecord", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		storeTestDomain(t, session, "example.com")

		cached := model.NewWritableDomain()
		cached.Label = "Cached"
		service.publish(cached)

		object, err := service.ObjectLoad(session, exp.Equal("_id", primitive.NewObjectID()))
		require.NoError(t, err)

		writableDomain, ok := object.(*model.WritableDomain)
		require.True(t, ok)
		require.Equal(t, "Stored Label", writableDomain.Label)
		require.NotSame(t, service.Cached(), &writableDomain.Domain)
	})

	t.Run("NotFoundWhenNothingStored", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")

		_, err := service.ObjectLoad(session, exp.All())
		require.True(t, derp.IsNotFound(err), "expected NotFound, got %v", err)
	})
}

// TestDomain_Load pins that Load reads the stored record into the caller's value, and reports
// NotFound when nothing is stored.
func TestDomain_Load(t *testing.T) {

	t.Run("NotFoundWhenNothingStored", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")

		writableDomain := model.NewWritableDomain()
		err := service.Load(session, &writableDomain)
		require.True(t, derp.IsNotFound(err), "expected NotFound, got %v", err)
	})

	t.Run("ReadsTheStoredRecord", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		stored := storeTestDomain(t, session, "example.com")

		writableDomain := model.NewWritableDomain()
		require.NoError(t, service.Load(session, &writableDomain))

		require.Equal(t, "Stored Label", writableDomain.Label)
		require.Equal(t, stored.CreateDate, writableDomain.CreateDate)
	})

	t.Run("SharesNothingWithTheCache", func(t *testing.T) {

		_, session := newReplicaSetSession(t)
		service := NewDomain()

		populated := newPopulatedDomain("example.com")
		require.NoError(t, service.Save(session, &populated, "test"))

		loaded := model.NewWritableDomain()
		require.NoError(t, service.Load(session, &loaded))

		require.Equal(t, service.Cached().Label, loaded.Label)
		requireSharesNoMapOrSlice(t, loaded.Domain, *service.Cached())

		// Editing the loaded record, all the way down, leaves the cache untouched
		loaded.Connections["stripe"].Data["mode"] = "edited"
		require.NotContains(t, service.Cached().Connections["stripe"].Data, "mode")
	})

	t.Run("ReadsItsOwnWriteInsideATransaction", func(t *testing.T) {

		server, _ := newReplicaSetSession(t)
		service := NewDomain()

		_, err := server.WithTransaction(context.Background(), func(txn data.Session) (any, error) {

			first := model.NewWritableDomain()
			first.Hostname = "example.com"
			first.Label = "First"

			if err := service.Save(txn, &first, "test"); err != nil {
				return nil, err
			}

			second := model.NewWritableDomain()

			if err := service.Load(txn, &second); err != nil {
				return nil, err
			}

			require.Equal(t, "First", second.Label)
			return nil, nil
		})

		require.NoError(t, err)
	})
}

// TestDomain_Save pins that Save publishes exactly what persist wrote, and publishes nothing when
// the write fails.
func TestDomain_Save(t *testing.T) {

	t.Run("PublishesItsOwnCopy", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")

		writableDomain := newPopulatedDomain("example.com")
		require.NoError(t, service.Save(session, &writableDomain, "test"))

		// A writer that keeps editing after Save never reaches the cache
		writableDomain.Data["after"] = "after"
		require.NotContains(t, service.Cached().Data, "after")
		requireSharesNoMapOrSlice(t, writableDomain.Domain, *service.Cached())
	})

	t.Run("RejectedSaveLeavesTheDatabaseUnchanged", func(t *testing.T) {

		_, session := newReplicaSetSession(t)
		service := NewDomain()

		populated := newPopulatedDomain("example.com")
		require.NoError(t, service.Save(session, &populated, "test"))
		before := service.Cached()

		// Edit a loaded record into something the schema refuses
		rejected := model.NewWritableDomain()
		require.NoError(t, service.Load(session, &rejected))
		rejected.Label = "Rejected"
		delete(rejected.Connections, "stripe")
		rejected.ColorMode = "NOT-A-COLOR-MODE"
		require.Error(t, service.Save(session, &rejected, "test"))

		// Neither the database nor the cache saw any of it
		stored := model.NewWritableDomain()
		require.NoError(t, service.Load(session, &stored))
		require.Equal(t, "Populated", stored.Label)
		require.Contains(t, stored.Connections, "stripe")
		require.Same(t, before, service.Cached())
	})

	t.Run("PublishesWhatWasWritten", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")

		writableDomain := model.NewWritableDomain()
		writableDomain.Hostname = "example.com"
		writableDomain.Label = "Saved"
		writableDomain.MLSMode = model.DomainMLSModeAll
		writableDomain.MLSGroupIDs = sliceof.String{"group"}
		require.NoError(t, service.Save(session, &writableDomain, "test"))

		// persist clears group IDs outside GROUPS mode, in both copies
		stored := loadStoredDomain(t, session)
		require.Equal(t, "Saved", stored.Label)
		require.Empty(t, stored.MLSGroupIDs)
		require.Equal(t, "Saved", service.Cached().Label)
		require.Empty(t, service.Cached().MLSGroupIDs)

		// The journal that persist stamped lands on the caller's value and in the cache
		require.NotZero(t, writableDomain.CreateDate)
		require.Equal(t, stored.CreateDate, writableDomain.CreateDate)
		require.Equal(t, stored.CreateDate, service.cache.Load().CreateDate)
	})

	t.Run("KeepsGroupIDsInGroupsMode", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")

		writableDomain := model.NewWritableDomain()
		writableDomain.MLSMode = model.DomainMLSModeGroups
		writableDomain.MLSGroupIDs = sliceof.String{"group"}
		require.NoError(t, service.Save(session, &writableDomain, "test"))

		require.Equal(t, sliceof.String{"group"}, loadStoredDomain(t, session).MLSGroupIDs)
		require.Equal(t, sliceof.String{"group"}, service.Cached().MLSGroupIDs)
	})

	t.Run("InvalidRecordIsNotPublished", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		before := service.Cached()

		writableDomain := model.NewWritableDomain()
		writableDomain.ColorMode = "NOT-A-COLOR-MODE"
		require.Error(t, service.Save(session, &writableDomain, "test"))

		require.Same(t, before, service.Cached())
		requireNothingStored(t, session)
	})

	t.Run("DatabaseErrorIsNotPublished", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		before := service.Cached()

		// data-mock refuses any save whose note starts with "ERROR"
		writableDomain := model.NewWritableDomain()
		require.Error(t, service.Save(session, &writableDomain, "ERROR: synthetic"))

		require.Same(t, before, service.Cached())
		requireNothingStored(t, session)
	})
}

// TestDomain_Start pins what Start publishes and stores for a new domain, an existing one, and a
// renamed one, and what it leaves behind when it fails.
func TestDomain_Start(t *testing.T) {

	t.Run("FirstRunBootstraps", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		require.NoError(t, service.Start())

		stored := loadStoredDomain(t, session)
		require.Equal(t, "example.com", stored.Hostname)
		require.Equal(t, "Test Domain", stored.Label)
		require.NotZero(t, stored.CreateDate)

		// A new database starts at the current version, with the defaults that slots once supplied
		require.Equal(t, queries.CurrentDatabaseVersion(), stored.DatabaseVersion)
		require.Equal(t, queries.CurrentDatabaseVersion(), service.Cached().DatabaseVersion)
		require.Equal(t, model.DomainMLSModeNone, stored.MLSMode)

		require.Equal(t, "example.com", service.Cached().Hostname)
		require.Equal(t, "Test Domain", service.Cached().Label)
		require.Equal(t, stored.CreateDate, service.cache.Load().CreateDate)
	})

	t.Run("PublishesTheStoredRecord", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		before := storeTestDomain(t, session, "example.com")

		require.NoError(t, service.Start())
		require.Equal(t, "Stored Label", service.Cached().Label)

		// The hostname already matches, so nothing is written back
		require.Equal(t, before.UpdateDate, loadStoredDomain(t, session).UpdateDate)
	})

	t.Run("StampsARenamedHostname", func(t *testing.T) {

		service, session := newTestDomainService(t, "new.example.com")
		storeTestDomain(t, session, "old.example.com")

		require.NoError(t, service.Start())

		stored := loadStoredDomain(t, session)
		require.Equal(t, "new.example.com", stored.Hostname)
		require.Equal(t, "Stored Label", stored.Label)
		require.Equal(t, "new.example.com", service.Cached().Hostname)
		require.Equal(t, "Stored Label", service.Cached().Label)
	})

	t.Run("BlankHostnameKeepsTheStoredOne", func(t *testing.T) {

		service, session := newTestDomainService(t, "")
		storeTestDomain(t, session, "example.com")

		require.NoError(t, service.Start())
		require.Equal(t, "example.com", loadStoredDomain(t, session).Hostname)
		require.Equal(t, "example.com", service.Cached().Hostname)
	})

	t.Run("StampFailureIsReturned", func(t *testing.T) {

		service, session := newTestDomainService(t, "new.example.com")

		// A stored record that fails validation cannot be saved back with its new hostname
		stored := model.NewWritableDomain()
		stored.Hostname = "old.example.com"
		stored.ColorMode = "NOT-A-COLOR-MODE"
		require.NoError(t, session.Collection("Domain").Save(&stored, "Stored"))

		require.Error(t, service.Start())
		require.Equal(t, "old.example.com", loadStoredDomain(t, session).Hostname)
		require.Equal(t, "old.example.com", service.Cached().Hostname)
	})

	t.Run("SessionErrorChangesNothing", func(t *testing.T) {

		service, _ := newTestDomainService(t, "example.com")
		service.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
			return nil, nil, derp.Internal("test", "Synthetic failure")
		}

		before := service.Cached()
		require.Error(t, service.Start())
		require.Same(t, before, service.Cached())
	})

	t.Run("LoadErrorLeavesABlankRecord", func(t *testing.T) {

		service, _ := newTestDomainService(t, "example.com")
		service.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
			return failingSession{}, func() {}, nil
		}

		published := model.NewWritableDomain()
		published.Label = "Published"
		service.publish(published)

		// Pins current behavior: the reset before the Load stays published when the Load fails
		require.Error(t, service.Start())
		require.Empty(t, service.Cached().Label)
		require.Equal(t, "default", service.Cached().ThemeID)
	})

	t.Run("TransactionErrorStoresAndPublishesNothing", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		service.withTransaction = func(context.Context, data.TransactionCallbackFunc) (any, error) {
			return nil, derp.Internal("test", "Synthetic failure")
		}

		require.Error(t, service.Start())
		requireNothingStored(t, session)
		require.Empty(t, service.Cached().Hostname)
	})

	t.Run("InvalidRecordStoresAndPublishesNothing", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		service.configuration.Label = strings.Repeat("x", 129) // longer than the schema allows

		require.Error(t, service.Start())
		requireNothingStored(t, session)
		require.Empty(t, service.Cached().Hostname)
	})

	t.Run("AdoptsARecordCommittedFirst", func(t *testing.T) {

		service, session := newTestDomainService(t, "example.com")
		withTransaction := service.withTransaction

		// Another server commits its record after Start's Load, but before this transaction begins
		service.withTransaction = func(ctx context.Context, callback data.TransactionCallbackFunc) (any, error) {
			storeTestDomain(t, session, "example.com")
			return withTransaction(ctx, callback)
		}

		require.NoError(t, service.Start())
		require.Equal(t, "Stored Label", service.Cached().Label)

		count, err := service.Count(session, exp.All())
		require.NoError(t, err)
		require.Equal(t, int64(1), count)
	})
}

// TestDomain_Bootstrap_TwoServers_ReplicaSet starts two servers against one empty database with
// overlapping transactions.  One record survives, and both servers hold it.
func TestDomain_Bootstrap_TwoServers_ReplicaSet(t *testing.T) {

	database := newDomainTestDatabase(t)
	server := mongodb.NewServer(database)

	first := newBootstrapTestDomain(server, "First")
	second := newBootstrapTestDomain(server, "Second")

	firstWrote := make(chan struct{})
	secondTried := make(chan struct{})
	var firstOnce, secondOnce sync.Once

	// The first server writes its record, then holds its transaction open until the second has tried
	first.withTransaction = func(ctx context.Context, callback data.TransactionCallbackFunc) (any, error) {
		return server.WithTransaction(ctx, func(txn data.Session) (any, error) {
			result, err := callback(txn)
			firstOnce.Do(func() { close(firstWrote) })

			select {
			case <-secondTried:
			case <-time.After(10 * time.Second):
			}

			return result, err
		})
	}

	// The second server begins only once the first has written, so their transactions overlap
	second.withTransaction = func(ctx context.Context, callback data.TransactionCallbackFunc) (any, error) {
		<-firstWrote
		return server.WithTransaction(ctx, func(txn data.Session) (any, error) {
			result, err := callback(txn)
			secondOnce.Do(func() { close(secondTried) })
			return result, err
		})
	}

	// Bootstrap both at once
	firstDomain := model.NewWritableDomain()
	secondDomain := model.NewWritableDomain()
	errs := make(chan error, 2)

	go func() { errs <- first.bootstrap(nil, &firstDomain) }()
	go func() { errs <- second.bootstrap(nil, &secondDomain) }()

	require.NoError(t, <-errs)
	require.NoError(t, <-errs)

	// Exactly one record survives, and both servers hold it
	session, err := server.Session(context.Background())
	require.NoError(t, err)

	count, err := first.Count(session, exp.All())
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	// The database picks the winner, so either label may survive
	stored := loadStoredDomain(t, session)
	require.Contains(t, []string{"First", "Second"}, stored.Label)

	for _, held := range []model.WritableDomain{firstDomain, secondDomain} {
		require.Equal(t, stored.Label, held.Label)
		require.Equal(t, stored.CreateDate, held.CreateDate)
	}
}

// newBootstrapTestDomain returns a Domain service for "example.com" on server, configured with label
func newBootstrapTestDomain(server data.Server, label string) *Domain {

	service := NewDomain()
	service.hostname = "example.com"
	service.configuration = config.Domain{Hostname: "example.com", Label: label}
	service.withTransaction = server.WithTransaction

	return &service
}

// TestDomain_StampHostname pins the two paths that Start does not reach through a clean record
func TestDomain_StampHostname(t *testing.T) {

	t.Run("NoOpWhenAlreadyStamped", func(t *testing.T) {

		service := NewDomain()
		service.hostname = "example.com"

		writableDomain := model.NewWritableDomain()
		writableDomain.Hostname = "example.com"
		service.publish(writableDomain)

		// A nil session proves that nothing is written
		require.NoError(t, service.stampHostname(nil))
	})

	t.Run("SaveErrorIsReturned", func(t *testing.T) {

		service, session := newTestDomainService(t, "new.example.com")

		// The stored record fails validation, so it cannot be saved back with its new hostname
		stored := model.NewWritableDomain()
		stored.Hostname = "old.example.com"
		stored.ColorMode = "NOT-A-COLOR-MODE"
		require.NoError(t, session.Collection("Domain").Save(&stored, "Stored"))
		service.publish(stored)

		require.Error(t, service.stampHostname(session))
		require.Equal(t, "old.example.com", service.Cached().Hostname)
		require.Equal(t, "old.example.com", loadStoredDomain(t, session).Hostname)
	})

	t.Run("LoadErrorIsReturned", func(t *testing.T) {

		service := NewDomain()
		service.hostname = "new.example.com"

		writableDomain := model.NewWritableDomain()
		writableDomain.Hostname = "old.example.com"
		service.publish(writableDomain)

		require.Error(t, service.stampHostname(failingSession{}))
		require.Equal(t, "old.example.com", service.Cached().Hostname)
	})

	t.Run("StoredRecordAlreadyStamped", func(t *testing.T) {

		service, session := newTestDomainService(t, "new.example.com")
		before := storeTestDomain(t, session, "new.example.com")

		// The cache is stale, but the stored record already carries the hostname, so nothing is written
		stale := model.NewWritableDomain()
		stale.Hostname = "old.example.com"
		service.publish(stale)

		require.NoError(t, service.stampHostname(session))
		require.Equal(t, before.Revision, loadStoredDomain(t, session).Revision)
	})
}

// TestDomain_Save_ReachesAnotherServer pins BUG-170 end to end: a Domain saved by one server is
// published on another through queries.WatchDomain, with no restart.
func TestDomain_Save_ReachesAnotherServer(t *testing.T) {

	server := mongodb.NewServer(newDomainTestDatabase(t))

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	// Two Domain services stand in for two servers that share one database
	saving := NewDomain()
	watching := NewDomain()
	go queries.WatchDomain(ctx, server, watching.publish)

	session, err := server.Session(ctx)
	require.NoError(t, err)

	// The first save inserts the record, which the watcher reports once its stream is open
	writableDomain := model.NewWritableDomain()
	writableDomain.Hostname = "example.com"
	writableDomain.Label = "First"
	require.NoError(t, saving.Save(session, &writableDomain, "test"))
	require.Eventually(t, func() bool { return watching.Cached().Label == "First" }, 10*time.Second, 20*time.Millisecond)

	// The second save replaces the record, and can only arrive as a change event
	updated := model.NewWritableDomain()
	require.NoError(t, saving.Load(session, &updated))
	updated.Label = "Second"
	require.NoError(t, saving.Save(session, &updated, "test"))
	require.Eventually(t, func() bool { return watching.Cached().Label == "Second" }, 10*time.Second, 20*time.Millisecond)
}

// TestDomain_SyncRelayCatalog_ReplicaSet writes the catalog that ships with Emissary into a domain's database
func TestDomain_SyncRelayCatalog_ReplicaSet(t *testing.T) {

	database := newDomainTestDatabase(t)
	queries.SyncDomainIndexes(context.Background(), database)

	relayService := NewRelay()

	service := NewDomain()
	service.relayService = &relayService
	service.newSession = func(timeout time.Duration) (data.Session, context.CancelFunc, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		session, err := mongodb.NewServer(database).Session(ctx)
		return session, cancel, err
	}

	// Run twice, as two starts would: the second adds nothing
	service.syncRelayCatalog()
	service.syncRelayCatalog()

	session, err := mongodb.NewServer(database).Session(context.Background())
	require.NoError(t, err)

	relays, err := relayService.Query(session, exp.All())
	require.NoError(t, err)
	require.Len(t, relays, len(dataset.Relays()))

	for _, relay := range relays {
		require.False(t, relay.IsCustom)
		require.False(t, relay.IsActive())
	}
}

// TestDomain_SyncRelayCatalog_NoDatabase reports a failed connection and returns, so the domain still starts
func TestDomain_SyncRelayCatalog_NoDatabase(t *testing.T) {

	relayService := NewRelay()

	service := NewDomain()
	service.relayService = &relayService
	service.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
		return nil, func() {}, derp.Internal("test", "no database")
	}

	require.NotPanics(t, service.syncRelayCatalog)
}

// TestDomain_UnsubscribeRelays hands the relays a session of its own, and closes it afterwards
func TestDomain_UnsubscribeRelays(t *testing.T) {

	relayService, session := newTestRelayService()

	var received data.Session
	relayService.sendLocator = func(given data.Session) SendLocator {
		received = given
		return SendLocator{host: "https://example.com"}
	}

	isClosed := false

	service := NewDomain()
	service.relayService = relayService
	service.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
		return session, func() { isClosed = true }, nil
	}

	service.UnsubscribeRelays()

	require.Equal(t, session, received)
	require.True(t, isClosed)
}

// TestDomain_UnsubscribeRelays_NoDatabase reports a failed connection and returns before reaching the relays
func TestDomain_UnsubscribeRelays_NoDatabase(t *testing.T) {

	// A nil relay service panics if it is reached
	service := NewDomain()
	service.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
		return nil, func() {}, derp.Internal("test", "no database")
	}

	require.NotPanics(t, service.UnsubscribeRelays)
}

// requireStoredPrimaryUser checks the stored Domain record and this server's cached copy
func requireStoredPrimaryUser(t *testing.T, service *Domain, session data.Session, expected primitive.ObjectID) {

	t.Helper()

	stored := model.NewWritableDomain()
	require.NoError(t, service.Load(session, &stored))
	require.Equal(t, expected, stored.PrimaryUserID, "stored")
	require.Equal(t, expected, service.Cached().PrimaryUserID, "cached")

	// The rest of the record is untouched
	require.Equal(t, "Populated", stored.Label)
}

// newPrimaryUserDomain returns a Domain service whose populated record is stored in a fresh replica-set database
func newPrimaryUserDomain(t *testing.T) (*Domain, data.Session) {

	t.Helper()
	_, session := newReplicaSetSession(t)

	service := NewDomain()
	populated := newPopulatedDomain("example.com")
	require.NoError(t, service.Save(session, &populated, "test"))

	return &service, session
}

// TestDomain_SetPrimaryUser verifies that the primary UserID is written from the stored record and published
func TestDomain_SetPrimaryUser(t *testing.T) {

	t.Run("RefusesTheZeroID", func(t *testing.T) {

		// A nil session panics on any read, so this passes only if nothing is read
		service := NewDomain()
		err := service.SetPrimaryUser(nil, primitive.NilObjectID)
		require.True(t, derp.IsInternal(err), err)
	})

	t.Run("WritesAndPublishes", func(t *testing.T) {

		service, session := newPrimaryUserDomain(t)
		first := primitive.NewObjectID()
		second := primitive.NewObjectID()

		require.NoError(t, service.SetPrimaryUser(session, first))
		requireStoredPrimaryUser(t, service, session, first)

		// A new primary user replaces the old one
		require.NoError(t, service.SetPrimaryUser(session, second))
		requireStoredPrimaryUser(t, service, session, second)
	})

	t.Run("NoOpWhenTheCacheAgrees", func(t *testing.T) {

		service, session := newPrimaryUserDomain(t)
		userID := primitive.NewObjectID()
		require.NoError(t, service.SetPrimaryUser(session, userID))

		// A nil session panics on any read, so this passes only if nothing is read
		require.NoError(t, service.SetPrimaryUser(nil, userID))
	})

	t.Run("AnotherServerGotThereFirst", func(t *testing.T) {

		first, session := newPrimaryUserDomain(t)
		second := NewDomain()
		userID := primitive.NewObjectID()
		require.NoError(t, first.SetPrimaryUser(session, userID))

		// The second server's cache is stale, so it loads the record, finds the same User, and writes nothing
		before := second.Cached()
		require.True(t, before.PrimaryUserID.IsZero())
		require.NoError(t, second.SetPrimaryUser(session, userID))
		require.Same(t, before, second.Cached(), "a no-op publishes nothing")
	})
}

// TestDomain_ClearPrimaryUser verifies that the primary UserID is cleared only while it still names this User
func TestDomain_ClearPrimaryUser(t *testing.T) {

	t.Run("NoOpForTheZeroID", func(t *testing.T) {

		// A nil session panics on any read, so this passes only if nothing is read
		service := NewDomain()
		require.NoError(t, service.ClearPrimaryUser(nil, primitive.NilObjectID))
	})

	t.Run("NoOpWhenTheCacheNamesNobody", func(t *testing.T) {

		// A nil session panics on any read, so this passes only if nothing is read
		service := NewDomain()
		require.NoError(t, service.ClearPrimaryUser(nil, primitive.NewObjectID()))
	})

	t.Run("ClearsOnlyTheNamedUser", func(t *testing.T) {

		service, session := newPrimaryUserDomain(t)
		primaryID := primitive.NewObjectID()
		require.NoError(t, service.SetPrimaryUser(session, primaryID))

		// Clearing someone else reads nothing and changes nothing
		require.NoError(t, service.ClearPrimaryUser(nil, primitive.NewObjectID()))
		requireStoredPrimaryUser(t, service, session, primaryID)

		// Clearing the primary user leaves the domain with none
		require.NoError(t, service.ClearPrimaryUser(session, primaryID))
		requireStoredPrimaryUser(t, service, session, primitive.NilObjectID)
		require.False(t, service.Cached().HasPrimaryUser())
	})

	t.Run("AnotherServerMovedIt", func(t *testing.T) {

		first, session := newPrimaryUserDomain(t)
		second := NewDomain()
		oldID := primitive.NewObjectID()
		newID := primitive.NewObjectID()

		// Both servers know the old primary user, then the first one moves it
		require.NoError(t, first.SetPrimaryUser(session, oldID))
		stale := model.NewWritableDomain()
		require.NoError(t, first.Load(session, &stale))
		second.publish(stale)
		require.NoError(t, first.SetPrimaryUser(session, newID))

		// The second server's cache still names the old User, so it loads the record and leaves the new one alone
		before := second.Cached()
		require.NoError(t, second.ClearPrimaryUser(session, oldID))
		require.Same(t, before, second.Cached(), "a no-op publishes nothing")
		requireStoredPrimaryUser(t, first, session, newID)
	})
}
