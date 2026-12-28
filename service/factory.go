package service

import (
	"context"
	"html/template"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/camper"
	"github.com/EmissarySocial/emissary/tools/httpcache"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/emissary/tools/templates"
	"github.com/EmissarySocial/hannibal/clients"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/floodgate"
	"github.com/benpate/form"
	"github.com/benpate/icon"
	"github.com/benpate/mediaserver"
	"github.com/benpate/steranko"
	"github.com/benpate/steranko/plugin/hash"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"github.com/rs/zerolog/log"
	"github.com/spf13/afero"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Factory creates and populates every service for one domain.  Server-level resources that a
// reload can rebuild are read through serverFactory, never captured (see AGENTS.md).
type Factory struct {
	serverFactory ServerFactory
	server        mongodb.Server
	config        config.Domain
	port          string

	// services (from server)
	contentService      *Content
	httpCache           *httpcache.HTTPCache
	jwtService          *JWT
	registrationService *Registration
	templateService     *Template
	themeService        *Theme
	widgetService       *Widget
	workingDirectory    *mediaserver.WorkingDirectory

	// Upload Directories (from server)
	attachmentOriginals afero.Fs
	attachmentCache     afero.Fs
	exportCache         afero.Fs

	// services (within this domain/factory)
	activityStream          ActivityStream
	annotationService       Annotation
	attachmentService       Attachment
	circleService           Circle
	collectionService       Collection
	collectionItemService   CollectionItem
	connectionService       Connection
	domainService           Domain
	emailService            DomainEmail
	encryptionKeyService    EncryptionKey
	folderService           Folder
	followerService         Follower
	followingService        Following
	groupService            Group
	identityService         Identity
	importService           Import
	importItemService       ImportItem
	inboxService            Inbox
	keyPackageService       KeyPackage
	locatorService          Locator
	merchantAccountService  MerchantAccount
	newsFeedService         NewsFeed
	notificationService     Notification
	oauthClient             OAuthClient
	oauthUserToken          OAuthUserToken
	objectService           Object
	outboxService           Outbox
	outbox2Service          Outbox2
	permissionService       Permission
	productService          Product
	providerService         Provider
	pushSubscriptionService PushSubscription
	bookmarkService         Bookmark
	responseService         Response
	webPushService          WebPush
	mobilePushService       MobilePush
	ruleService             Rule
	ruleSuppressionService  RuleSuppression
	searchDomainService     SearchDomain
	searchQueryService      SearchQuery
	searchTagService        SearchTag
	starterPackService      StarterPack
	onboardingService       Onboarding
	tagFollowService        TagFollow
	tagRelayService         TagRelay
	searchResultService     SearchResult
	streamService           Stream
	streamArchiveService    StreamArchive
	streamDraftService      StreamDraft
	streamSourceService     StreamSource
	privilegeService        Privilege
	realtimeBroker          *realtime.Broker
	userConnectionService   UserConnection
	userService             User
	relayService            Relay
	translateService        Translate

	// real-time watchers
	refreshContext   context.CancelFunc
	sseUpdateChannel chan realtime.Message

	closeOnce       sync.Once // makes Close safe to call more than once
	MarkForDeletion bool
}

// NewFactory creates a new factory tied to a MongoDB database.  The common database, the task
// queue, and the server email service are read through serverFactory, so none is a parameter.
func NewFactory(serverFactory ServerFactory, domain config.Domain, port string, contentService *Content, registrationService *Registration, templateService *Template, themeService *Theme, widgetService *Widget, attachmentOriginals afero.Fs, attachmentCache afero.Fs, exportCache afero.Fs, httpCache *httpcache.HTTPCache, workingDirectory *mediaserver.WorkingDirectory) (*Factory, error) { // NOSONAR: this constructor really needs this many arguments.

	const location = "domain.factory.NewFactory"
	log.Info().Msg("Starting domain: " + domain.Hostname)

	// Base Factory object
	factory := Factory{
		serverFactory:       serverFactory,
		contentService:      contentService,
		registrationService: registrationService,
		themeService:        themeService,
		templateService:     templateService,
		widgetService:       widgetService,
		workingDirectory:    workingDirectory,

		httpCache:           httpCache,
		attachmentOriginals: attachmentOriginals,
		attachmentCache:     attachmentCache,
		exportCache:         exportCache,
		sseUpdateChannel:    make(chan realtime.Message, 256),
		port:                port,
	}

	factory.config.Hostname = domain.Hostname

	// Each domain signs with keys in its own database, sealed with its master key, and names itself in every token.
	// Every getter reads through the factory, so a reload never strands it.  The common database holds only legacy keys.
	jwtService := NewJWT(factory.domainServer, factory.commonServer, factory.MasterKey, domain.Hostname, domain.DomainID)
	factory.jwtService = &jwtService

	// Create empty services, which Refresh populates.  This resolves circular dependencies, and lets
	// service configurations reload separately from the services themselves.

	factory.activityStream = NewActivityStream()
	factory.annotationService = NewAnnotation()
	factory.attachmentService = NewAttachment()
	factory.circleService = NewCircle()
	factory.collectionService = NewCollection()
	factory.collectionItemService = NewCollectionItem()
	factory.connectionService = NewConnection()
	factory.domainService = NewDomain()
	factory.emailService = NewDomainEmail()
	factory.encryptionKeyService = NewEncryptionKey()
	factory.folderService = NewFolder()
	factory.followerService = NewFollower()
	factory.followingService = NewFollowing()
	factory.groupService = NewGroup()
	factory.identityService = NewIdentity()
	factory.importService = NewImport()
	factory.importItemService = NewImportItem()
	factory.inboxService = NewInbox()
	factory.newsFeedService = NewNewsFeed()
	factory.keyPackageService = NewKeyPackage()
	factory.locatorService = NewLocator()
	factory.merchantAccountService = NewMerchantAccount()
	factory.notificationService = NewNotification()
	factory.oauthClient = NewOAuthClient()
	factory.oauthUserToken = NewOAuthUserToken()
	factory.objectService = NewObject()
	factory.outboxService = NewOutbox()
	factory.outbox2Service = NewOutbox2()
	factory.permissionService = NewPermission()
	factory.productService = NewProduct()
	factory.providerService = NewProvider()
	factory.pushSubscriptionService = NewPushSubscription()
	factory.bookmarkService = NewBookmark()
	factory.webPushService = NewWebPush()
	factory.mobilePushService = NewMobilePush()
	factory.collectionItemService = NewCollectionItem()
	factory.responseService = NewResponse()
	factory.realtimeBroker = realtime.NewBroker(factory.SSEUpdateChannel())
	factory.ruleService = NewRule()
	factory.ruleSuppressionService = NewRuleSuppression()
	factory.searchDomainService = NewSearchDomain()
	factory.searchQueryService = NewSearchQuery()
	factory.searchResultService = NewSearchResult()
	factory.searchTagService = NewSearchTag()
	factory.starterPackService = NewStarterPack()
	factory.onboardingService = NewOnboarding()
	factory.tagFollowService = NewTagFollow()
	factory.tagRelayService = NewTagRelay()
	factory.streamService = NewStream()
	factory.streamArchiveService = NewStreamArchive()
	factory.streamDraftService = NewStreamDraft()
	factory.streamSourceService = NewStreamSource()
	factory.privilegeService = NewPrivilege()
	factory.userConnectionService = NewUserConnection()
	factory.userService = NewUser()
	factory.relayService = NewRelay()
	factory.translateService = NewTranslate(&factory.connectionService)

	// Refresh the configuration with values that (may) change during the lifetime of the factory.
	// A factory that fails here already runs a broker, and may hold a database client.  Errors
	// name the hostname, never the configuration, which carries the domain's secrets.
	if err := factory.Refresh(domain, attachmentOriginals, attachmentCache); err != nil {
		factory.Close()
		return nil, derp.Wrap(err, location, "Creating factory", domain.Hostname)
	}

	// Success!
	return &factory, nil
}

// Refresh applies a (possibly changed) domain configuration to this Factory and re-links every
// service to its dependencies.  It runs once from NewFactory and again on every config reload.
func (factory *Factory) Refresh(newConfig config.Domain, attachmentOriginals afero.Fs, attachmentCache afero.Fs) error {

	const location = "domain.Factory.Refresh"

	// Track changes for additional steps below.  Both are computed BEFORE the new configuration
	// is applied, because each compares the incoming values against the current ones.
	hasDatabaseChanged := factory.dbConfigChanged(newConfig)            // nolint:scopeguard - this cached value is used below.
	hasHostnameChanged := factory.config.Hostname != newConfig.Hostname // nolint:scopeguard - this cached value is used below.

	// RULE: Connect to a changed database BEFORE applying anything, so a failed connection leaves
	// this Factory on its old configuration, and the next Refresh tries again
	var newServer mongodb.Server

	if hasDatabaseChanged {

		server, err := mongodb.New(newConfig.ConnectString, newConfig.DatabaseName, options.Client())

		if err != nil {
			return derp.Wrap(err, location, "Connecting to MongoDB (Server)", newConfig.Hostname, newConfig.DatabaseName)
		}

		newServer = server
	}

	// Keep the old configuration, to roll back to if the domain service cannot start
	previousConfig := factory.config // nolint:scopeguard - captured before the new configuration is applied.

	// Update the factory with the new configuration
	factory.config = newConfig

	// Update global pointers
	factory.attachmentOriginals = attachmentOriginals
	factory.attachmentCache = attachmentCache

	// Refresh all services
	factory.refreshServices()

	// The client that a reconnect replaces, closed once the watchers using it have stopped
	var previous mongodb.Server

	// If the database connect string has changed,
	// then reconnect to the new database
	if hasDatabaseChanged {
		previous = factory.server
		factory.server = newServer
	}

	// Start the domain service (load domain, stamp hostname, upgrade collections, reindex).
	// This runs AFTER the reconnect above, because Start needs a session on whichever database
	// the new configuration points at.
	if shouldStartDomainService(newConfig, hasDatabaseChanged, hasHostnameChanged) {

		// Start blanks the cached Domain record before it loads, so keep the one being replaced
		previousDomain := factory.domainService.cache.Load()

		if err := factory.domainService.Start(); err != nil {

			// RULE: Roll back to the old configuration, database, and Domain record, so this domain
			// keeps serving and the next Refresh tries again
			factory.config = previousConfig
			factory.domainService.cache.Store(previousDomain)

			if hasDatabaseChanged {
				factory.server = previous
				go disconnectDatabase(newServer)
			}

			factory.refreshServices()

			return derp.Wrap(err, location, "Starting domain service", newConfig.Hostname)
		}
	}

	// REALTIME WATCHERS follow the database connection, so they restart only when it does.
	if hasDatabaseChanged {

		refreshContext := factory.newRefreshContext()

		// Watch for updates to Import records
		go queries.WatchImports(refreshContext, factory.server, factory.sseUpdateChannel)

		// Watch for updates to Stream records
		go queries.WatchStreams(refreshContext, factory.server, factory.sseUpdateChannel)

		// Watch for updates to User records
		go queries.WatchUsers(refreshContext, factory.server, factory.sseUpdateChannel)

		// Watch for updates to the Domain record, which may be saved by another server
		go queries.WatchDomain(refreshContext, factory.server, factory.domainService.publish)

		// The old watchers are stopped, so only requests already in progress still use the
		// previous client, and disconnectDatabase gives them time to finish.
		go disconnectDatabase(previous)
	}

	return nil
}

// refreshServices re-links every service to this Factory's current configuration and dependencies
func (factory *Factory) refreshServices() {
	factory.activityStream.Refresh(factory)
	factory.annotationService.Refresh(factory)
	factory.attachmentService.Refresh(factory)
	factory.circleService.Refresh(factory)
	factory.collectionService.Refresh(factory)
	factory.collectionItemService.Refresh(factory)
	factory.connectionService.Refresh(factory)
	factory.domainService.Refresh(factory)
	factory.emailService.Refresh(factory)
	factory.encryptionKeyService.Refresh(factory)
	factory.folderService.Refresh(factory)
	factory.followerService.Refresh(factory)
	factory.followingService.Refresh(factory)
	factory.groupService.Refresh(factory)
	factory.identityService.Refresh(factory)
	factory.importService.Refresh(factory)
	factory.importItemService.Refresh(factory)
	factory.inboxService.Refresh(factory)
	factory.keyPackageService.Refresh(factory)
	factory.locatorService.Refresh(factory)
	factory.merchantAccountService.Refresh(factory)
	factory.newsFeedService.Refresh(factory)
	factory.notificationService.Refresh(factory)
	factory.oauthClient.Refresh(factory)
	factory.oauthUserToken.Refresh(factory)
	factory.objectService.Refresh(factory)
	factory.outboxService.Refresh(factory)
	factory.outbox2Service.Refresh(factory)
	factory.permissionService.Refresh(factory)
	factory.productService.Refresh(factory)
	factory.providerService.Refresh(factory)
	factory.pushSubscriptionService.Refresh(factory)
	factory.bookmarkService.Refresh(factory)
	factory.webPushService.Refresh(factory)
	factory.mobilePushService.Refresh(factory)
	factory.collectionItemService.Refresh(factory)
	factory.realtimeBroker.Refresh()
	factory.responseService.Refresh(factory)
	factory.ruleService.Refresh(factory)
	factory.ruleSuppressionService.Refresh(factory)
	factory.searchDomainService.Refresh(factory)
	factory.searchQueryService.Refresh(factory)
	factory.searchResultService.Refresh(factory)
	factory.searchTagService.Refresh(factory)
	factory.starterPackService.Refresh(factory)
	factory.onboardingService.Refresh(factory)
	factory.tagFollowService.Refresh(factory)
	factory.tagRelayService.Refresh(factory)
	factory.streamService.Refresh(factory)
	factory.streamArchiveService.Refresh(factory)
	factory.streamDraftService.Refresh(factory)
	factory.streamSourceService.Refresh(factory)
	factory.privilegeService.Refresh(factory)
	factory.userConnectionService.Refresh(factory)
	factory.userService.Refresh(factory)
	factory.relayService.Refresh(factory)
}

// shouldStartDomainService reports whether Refresh must (re)start the Domain service: on a reconnect,
// or on a rename once a database is configured (see AGENTS.md).
func shouldStartDomainService(newConfig config.Domain, hasDatabaseChanged bool, hasHostnameChanged bool) bool {

	// A reconnect always restarts the service.  dbConfigChanged has already proven that the
	// incoming configuration names a database, so no further check is needed here.
	if hasDatabaseChanged {
		return true
	}

	// Otherwise, only a renamed domain needs its stored record rewritten
	if !hasHostnameChanged {
		return false
	}

	// ...and only once there is a database to rewrite it in
	if newConfig.ConnectString == "" {
		return false
	}

	return newConfig.DatabaseName != ""
}

// Close releases everything this factory owns, and is safe to call more than once.  Services
// shared with the server, such as templates, stay open.
func (factory *Factory) Close() {

	factory.closeOnce.Do(func() {

		// Stop the watchers first, so they exit quietly instead of reporting a lost connection
		factory.StopWatchers()

		// A zero Factory has no broker, like StopWatchers' missing context
		if factory.realtimeBroker != nil {
			factory.realtimeBroker.Close()
		}

		// Stop the translation caches' cleanup
		factory.translateService.Close()

		// RULE: Never close sseUpdateChannel.  A request still in progress may send on it, and a
		// send on a closed channel panics.  It is garbage collected with the factory.
		go disconnectDatabase(factory.server)
	})
}

// disconnectDatabase closes a domain's database client, giving operations already in progress up
// to 30 seconds to finish.
func disconnectDatabase(server mongodb.Server) {

	const location = "service.disconnectDatabase"

	client := server.Client()

	// RULE: A factory that never connected has nothing to close
	if client == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := client.Disconnect(ctx); err != nil {
		derp.Report(derp.Wrap(err, location, "Disconnecting from domain database"))
	}
}

/******************************************
 * Domain Data Accessors
 ******************************************/

// Version returns the current version of the Emissary server software
func (factory *Factory) Version() string {
	return "0.9.0"
}

// ID implements the set.Set interface.  (Domains are indexed by their hostname)
func (factory *Factory) ID() string {
	return factory.config.Hostname
}

// Host returns the domain name AND protocol (probably HTTPS) => e.g. "https://example.com"
func (factory *Factory) Host() string {
	return uri.GuessProtocolForHostname(factory.config.Hostname) + factory.config.Hostname + factory.port
}

// RequestHostname returns the public hostname that a request was sent to, as the server factory reads it
func (factory *Factory) RequestHostname(request *http.Request) string {
	return factory.serverFactory.Hostname(request)
}

// Hostname returns the domain name only (without a protocol) => e.g. "example.com"
func (factory *Factory) Hostname() string {
	return factory.config.Hostname
}

// IsLocalhost returns TRUE if this is a local domain (localhost, *.local, etc)
func (factory *Factory) IsLocalhost() bool {
	return uri.IsLocalHostname(factory.Hostname())
}

// Config returns the domain configuration that this Factory currently runs under
func (factory *Factory) Config() config.Domain {
	return factory.config
}

/******************************************
 * Database Connection Methods
 ******************************************/

// CommonDatabase returns the CURRENT connection to the shared (ActivityPub Cache) database, read
// through the server factory on every call and never captured (see AGENTS.md).
func (factory *Factory) CommonDatabase() mongodb.Server {

	commonDatabase := factory.serverFactory.CommonDatabase()

	// While the server factory is disconnected (setup mode, FACTORY-MODES D7), return the zero
	// Server rather than letting mongodb.NewServer panic on a nil database.  Domain factories
	// only exist while the common database is connected, so this is defense in depth.
	if commonDatabase == nil {
		return mongodb.Server{}
	}

	return mongodb.NewServer(commonDatabase)
}

// commonServer returns the CURRENT shared database as a data.Server, or nil while it is disconnected
func (factory *Factory) commonServer() data.Server {

	// RULE: A nil interface, never the zero Server, so that a caller's nil check holds.
	// The zero Server opens a session on a nil database, which panics at its first Collection.
	if factory.serverFactory.CommonDatabase() == nil {
		return nil
	}

	return factory.CommonDatabase()
}

// Server returns the connection to this domain's OWN database (not the shared common database)
func (factory *Factory) Server() mongodb.Server {
	return factory.server
}

// domainServer returns this domain's own database as a data.Server, or nil while it is not connected
func (factory *Factory) domainServer() data.Server {

	// RULE: A nil interface, never the zero Server, which opens a session on a nil database and panics
	if factory.server.Database() == nil {
		return nil
	}

	return factory.server
}

// Database returns the raw mongo handle for this domain's OWN database, for maintenance paths (index
// sync, migrations) only.  Call it on every use, because a reconnect replaces the handle.
func (factory *Factory) Database() *mongo.Database {
	return factory.server.Database()
}

// Session returns a new data.Session using the primary database for this domain, using the specified timeout
func (factory *Factory) Session(timeout time.Duration) (data.Session, context.CancelFunc, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	session, err := factory.Server().Session(ctx)

	if session == nil {
		err = derp.Internal("domain.Factory.Session", "Database session is nil")
	}

	return session, cancel, err
}

// WithTransaction runs the callback inside a database transaction, and publishes the tasks it spools
// only after a commit.  Open every transaction here, never through Server() (see the root AGENTS.md).
func (factory *Factory) WithTransaction(ctx context.Context, callback data.TransactionCallbackFunc) (any, error) {
	return postcommit.WithTransaction(ctx, factory.server, factory.Queue(), callback)
}

/******************************************
 * Domain Model Services
 ******************************************/

// ActivityStream returns a fully populated ActivityStream service
func (factory *Factory) ActivityStream() *ActivityStream {
	return &factory.activityStream
}

// LinkPreview returns the service that caches the metadata of pages that posts link to
func (factory *Factory) LinkPreview() LinkPreview {
	return NewLinkPreview(factory.serverFactory.CommonDatabase, factory.Queue, factory.Hostname(), factory.Version())
}

// Annotation returns a fully populated Annotation service
func (factory *Factory) Annotation() *Annotation {
	return &factory.annotationService
}

// Attachment returns a fully populated Attachment service
func (factory *Factory) Attachment() *Attachment {
	return &factory.attachmentService
}

// Circle returns a fully populated Circle service
func (factory *Factory) Circle() *Circle {
	return &factory.circleService
}

// Collection returns a fully populated Collection service
func (factory *Factory) Collection() *Collection {
	return &factory.collectionService
}

// CollectionItem returns a fully populated CollectionItem service
func (factory *Factory) CollectionItem() *CollectionItem {
	return &factory.collectionItemService
}

// Connection returns a fully populated Connection service
func (factory *Factory) Connection() *Connection {
	return &factory.connectionService
}

// Domain returns a fully populated Domain service
func (factory *Factory) Domain() *Domain {
	return &factory.domainService
}

// EncryptionKey returns a fully populated EncryptionKey service
func (factory *Factory) EncryptionKey() *EncryptionKey {
	return &factory.encryptionKeyService
}

// Follower returns a fully populated Follower service
func (factory *Factory) Follower() *Follower {
	return &factory.followerService
}

// Following returns a fully populated Following service
func (factory *Factory) Following() *Following {
	return &factory.followingService
}

// FeedReader returns a fully populated FeedReader service
func (factory *Factory) FeedReader() FeedReader {
	return NewFeedReader(factory.ActivityStream(), factory.Following())
}

// Folder returns a fully populated Folder service
func (factory *Factory) Folder() *Folder {
	return &factory.folderService
}

// Translate returns this Domain's Translate service
func (factory *Factory) Translate() *Translate {
	return &factory.translateService
}

// GeocodeAddress returns a fully populated Geocode service
func (factory *Factory) GeocodeAddress() GeocodeAddress {
	return NewGeocodeAddress(factory.Hostname(), factory.Queue(), factory.Connection(), factory.GeocodeTimezone())
}

// GeocodeAutocomplete returns a fully populated Geocode service
func (factory *Factory) GeocodeAutocomplete() GeocodeAutocomplete {
	return NewGeocodeAutocomplete(factory.Connection(), factory.Hostname())
}

// GeocodeNetwork returns a fully populated Geocode service
func (factory *Factory) GeocodeNetwork() GeocodeNetwork {
	return NewGeocodeNetwork(factory.Connection(), factory.Queue(), factory.Hostname())
}

// GeocodeTiles returns a fully populated Geocode service
func (factory *Factory) GeocodeTiles() GeocodeTiles {
	return NewGeocodeTiles(factory.Connection(), factory.Hostname())
}

// GeocodeTimezone returns a fully populated Geocode service
func (factory *Factory) GeocodeTimezone() GeocodeTimezone {
	return NewGeocodeTimezone(factory.Connection(), factory.Hostname())
}

// Group returns a fully populated Group service
func (factory *Factory) Group() *Group {
	return &factory.groupService
}

// Identity returns a fully populated Identity service
func (factory *Factory) Identity() *Identity {
	return &factory.identityService
}

// Import returns the Import service, which imports user records from other systems
func (factory *Factory) Import() *Import {
	return &factory.importService
}

// ImportItem returns the ImportItem service, which manages individual records to be imported
func (factory *Factory) ImportItem() *ImportItem {
	return &factory.importItemService
}

// Inbox returns a fully populated Inbox service
func (factory *Factory) Inbox() *Inbox {
	return &factory.inboxService
}

// KeyPackage returns a fully populated KeyPackage service
func (factory *Factory) KeyPackage() *KeyPackage {
	return &factory.keyPackageService
}

// MerchantAccount returns a fully populated MerchantAccount service
func (factory *Factory) MerchantAccount() *MerchantAccount {
	return &factory.merchantAccountService
}

// UserConnection returns a fully populated UserConnection service
func (factory *Factory) UserConnection() *UserConnection {
	return &factory.userConnectionService
}

// Notification returns a fully populated Notification service
func (factory *Factory) Notification() *Notification {
	return &factory.notificationService
}

// NewsFeed returns a fully populated NewsFeed service
func (factory *Factory) NewsFeed() *NewsFeed {
	return &factory.newsFeedService
}

// OAuthClient returns a fully populated OAuthClient service
func (factory *Factory) OAuthClient() *OAuthClient {
	return &factory.oauthClient
}

// OAuthUserToken returns a fully populated OAuthUserToken service
func (factory *Factory) OAuthUserToken() *OAuthUserToken {
	return &factory.oauthUserToken
}

// Object returns a fully populated Object service
func (factory *Factory) Object() *Object {
	return &factory.objectService
}

// Outbox returns a fully populated Outbox service
func (factory *Factory) Outbox() *Outbox {
	return &factory.outboxService
}

// Outbox2 returns a fully populated Outbox2 service, under a temporary name until it merges into Outbox
func (factory *Factory) Outbox2() *Outbox2 {
	return &factory.outbox2Service
}

// Permission returns a fully populated Permission service
func (factory *Factory) Permission() *Permission {
	return &factory.permissionService
}

// Privilege returns a fully populated Privilege service
func (factory *Factory) Privilege() *Privilege {
	return &factory.privilegeService
}

// Product returns a fully populated Product service
func (factory *Factory) Product() *Product {
	return &factory.productService
}

// Response returns a fully populated Response service
func (factory *Factory) Response() *Response {
	return &factory.responseService
}

// Rule returns a fully populated Rule service
func (factory *Factory) Rule() *Rule {
	return &factory.ruleService
}

// RuleSuppression returns a fully populated RuleSuppression service
func (factory *Factory) RuleSuppression() *RuleSuppression {
	return &factory.ruleSuppressionService
}

// SearchDomain returns a fully populated SearchDomain service
func (factory *Factory) SearchDomain() *SearchDomain {
	return &factory.searchDomainService
}

// SearchResult returns a fully populated SearchResult service
func (factory *Factory) SearchResult() *SearchResult {
	return &factory.searchResultService
}

// SearchQuery returns a fully populated SearchQuery service
func (factory *Factory) SearchQuery() *SearchQuery {
	return &factory.searchQueryService
}

// SearchTag returns a fully populated SearchTag service
func (factory *Factory) SearchTag() *SearchTag {
	return &factory.searchTagService
}

// Onboarding returns a fully populated Onboarding service
func (factory *Factory) Onboarding() *Onboarding {
	return &factory.onboardingService
}

// StarterPack returns a fully populated StarterPack service
func (factory *Factory) StarterPack() *StarterPack {
	return &factory.starterPackService
}

// TagFollow returns a fully populated TagFollow service
func (factory *Factory) TagFollow() *TagFollow {
	return &factory.tagFollowService
}

// TagRelay returns a fully populated TagRelay service
func (factory *Factory) TagRelay() *TagRelay {
	return &factory.tagRelayService
}

// SendLocator returns a SendLocator bound to the provided session, which resolves outbound
// ActivityPub actors, signing keys, and recipients for this domain
func (factory *Factory) SendLocator(session data.Session) SendLocator {
	return NewSendLocator(factory, session)
}

// ServerEmail returns the server-level email service (read through the server factory)
func (factory *Factory) ServerEmail() *ServerEmail {
	return factory.serverFactory.Email()
}

// Stream returns a fully populated Stream service
func (factory *Factory) Stream() *Stream {
	return &factory.streamService
}

// StreamArchive returns a fully populated StreamArchive service
func (factory *Factory) StreamArchive() *StreamArchive {
	return &factory.streamArchiveService
}

// StreamDraft returns a fully populated StreamDraft service
func (factory *Factory) StreamDraft() *StreamDraft {
	return &factory.streamDraftService
}

// StreamSource returns a fully populated StreamSource service
func (factory *Factory) StreamSource() *StreamSource {
	return &factory.streamSourceService
}

// User returns a fully populated User service
func (factory *Factory) User() *User {
	return &factory.userService
}

// Widget returns a fully populated Widget service
func (factory *Factory) Widget() *Widget {
	return factory.widgetService
}

// Relay returns a fully populated Relay service
func (factory *Factory) Relay() *Relay {
	return &factory.relayService
}

/******************************************
 * Render Objects
 ******************************************/

// Theme returns the Theme service, which manages global website themes (managed globally by the server.Factory)
func (factory *Factory) Theme() *Theme {
	return factory.themeService
}

// Template returns a fully populated Template service (managed globally by the server.Factory)
func (factory *Factory) Template() *Template {
	return factory.templateService
}

/******************************************
 * Real-Time Update Channels
 ******************************************/

// RealtimeBroker returns this domain's broker, which pushes stream updates to connected clients.
func (factory *Factory) RealtimeBroker() *realtime.Broker {
	return factory.realtimeBroker
}

// SSEUpdateChannel returns the channel that carries realtime updates to the broker
func (factory *Factory) SSEUpdateChannel() chan realtime.Message {
	return factory.sseUpdateChannel
}

/******************************************
 * Media Server
 ******************************************/

// MediaServer manages all file uploads
func (factory *Factory) MediaServer() mediaserver.MediaServer {

	// A local on-read cache in front of AttachmentCache (afero.NewCacheOnReadFs over a temp
	// directory, 10 minutes) is not wired in.
	return mediaserver.New(factory.AttachmentOriginals(), factory.AttachmentCache(), factory.workingDirectory)
}

// AttachmentOriginals returns a reference to the Filesystem where original attachment files are stored
func (factory *Factory) AttachmentOriginals() afero.Fs {
	return factory.getSubFolder(factory.attachmentOriginals, factory.Hostname())
}

// AttachmentCache returns a reference to the Filesystem where cached/manipulated attachment files are stored.
func (factory *Factory) AttachmentCache() afero.Fs {
	return factory.getSubFolder(factory.attachmentCache, factory.Hostname())
}

// getSubFolder returns a filesystem rooted at path within base, creating the folder and reporting
// (not returning) any failure
func (factory *Factory) getSubFolder(base afero.Fs, path string) afero.Fs {

	// Try to make a new subfolder at the chosen path (returns nil if already exists)
	if err := base.MkdirAll(path, 0777); err != nil {
		derp.Report(derp.Wrap(err, "domain.factory.getSubFolder", "Creating subfolder", path))
	}

	// Return a filesystem pointing to the new subfolder.
	return afero.NewBasePathFs(base, path)
}

/******************************************
 * Other Non-Model Services
 ******************************************/

// Camper returns a fully initialized Camper client (for Activity Intents)
func (factory *Factory) Camper() camper.Camper {
	middleware := httpcache.NewHTTPMiddleware(factory.HTTPCache())

	// AllowPrivateIPs is FALSE in production; local/dev installs opt in so that
	// intent lookups can reach home servers on loopback/private addresses.
	return camper.New(
		camper.WithRoundTripper(middleware),
		camper.WithAllowPrivateIPs(factory.ActivityStream().AllowPrivateIPs()),
	)
}

// ClientIP returns the real client IP for the provided request, using the server's
// configured client-IP strategy
func (factory *Factory) ClientIP(request *http.Request) string {
	return factory.serverFactory.ClientIP(request)
}

// Carpool returns the server's process-wide Carpool, which merges concurrent ActivityStream Loads
func (factory *Factory) Carpool() *clients.Carpool {
	return factory.serverFactory.Carpool()
}

// DigitalDome returns the shared Digital Dome web-application firewall, which
// tracks and blocks abusive client IP addresses.
func (factory *Factory) DigitalDome() *dome.Dome {
	return factory.serverFactory.DigitalDome()
}

// Content returns the Content transformation service
func (factory *Factory) Content() *Content {
	return factory.contentService
}

// Email returns the Domain Email service, which sends email on behalf of the domain
func (factory *Factory) Email() *DomainEmail {
	return &factory.emailService
}

// Export returns the Export service, which can export user records to other systems
func (factory *Factory) Export() *Export {
	result := NewExport(factory)
	return &result
}

// FuncMap returns a template.FuncMap populated with functions for this domain
func (factory *Factory) FuncMap() template.FuncMap {
	return templates.FuncMap(factory.Icons())
}

// Icons returns the icon manager service, which manages
// aliases for icons in the UI
func (factory *Factory) Icons() icon.Provider {
	return Icons{}
}

// JWT returns this domain's JWT service, which names this domain in every token it signs
func (factory *Factory) JWT() *JWT {
	return factory.jwtService
}

// Locator returns the locator service, which locates records based on their URLs
func (factory *Factory) Locator() *Locator {
	return &factory.locatorService
}

// HTTPCache returns the HTTP Cache service for this domain
func (factory *Factory) HTTPCache() *httpcache.HTTPCache {
	return factory.httpCache
}

// MasterKey returns the master key for this domain
func (factory *Factory) MasterKey() string {
	return factory.config.MasterKey
}

// Queue returns the Queue service, which manages background jobs.  It reads through the server
// factory on every call and is never captured (see AGENTS.md).
func (factory *Factory) Queue() *queue.Queue {

	// NILCHECK: A Factory built without a server factory has no queue, and postcommit.Publish accepts nil
	if factory.serverFactory == nil {
		return nil
	}

	return factory.serverFactory.Queue()
}

// Registration returns the Registration service, which manages new user registrations
func (factory *Factory) Registration() *Registration {
	return factory.registrationService
}

// Steranko returns a Steranko adapter for the provided database session.
func (factory *Factory) Steranko(session data.Session) *steranko.Steranko {

	// RULE: This is the ONLY place the password hashing policy is set: BCrypt cost 12 for every
	// new hash, and a Plaintext fallback that steranko re-hashes on first use (see AGENTS.md).
	// Plaintext must stay last, or it accepts a stored hash typed in as the password.
	return steranko.New(
		factory.SterankoUserService(session),
		factory.JWT(),
		steranko.WithSigninService(factory.SterankoSigninService()),
		steranko.WithPasswordHasher(hash.BCrypt(12), hash.Plaintext{}),
	)
}

// SterankoUserService returns a SterankoUserService adapter for the provided database session
func (factory *Factory) SterankoUserService(session data.Session) SterankoUserService {
	return NewSterankoUserService(factory.Identity(), factory.User(), factory.Email(), factory.JWT(), session)
}

// SterankoSigninService returns a SterankoSigninService adapter, which keeps its signin attempts
// outside of any request's transaction
func (factory *Factory) SterankoSigninService() SterankoSigninService {
	return NewSterankoSigninService(factory)
}

// LookupProvider returns the LookupProvider service for this UserID
func (factory *Factory) LookupProvider(request *http.Request, session data.Session, userID primitive.ObjectID) form.LookupProvider {
	return NewLookupProvider(factory, request, session, userID)
}

/******************************************
 * External APIs
 ******************************************/

// Provider returns a fully populated Provider service (external OAuth/API providers)
func (factory *Factory) Provider() *Provider {
	return &factory.providerService
}

// Bookmark returns a fully populated Bookmark service
func (factory *Factory) Bookmark() *Bookmark {
	return &factory.bookmarkService
}

// PushSubscription returns a fully populated PushSubscription service
func (factory *Factory) PushSubscription() *PushSubscription {
	return &factory.pushSubscriptionService
}

// WebPush returns a fully populated WebPush service
func (factory *Factory) WebPush() *WebPush {
	return &factory.webPushService
}

// MobilePush returns a fully populated MobilePush service
func (factory *Factory) MobilePush() *MobilePush {
	return &factory.mobilePushService
}

// RSS returns a fully populated RSS service
func (factory *Factory) RSS() *RSS {
	return NewRSS(factory.Stream(), factory.Host())
}

/******************************************
 * Helper Utilities
 ******************************************/

// Floodgate returns the circuit breaker for outbound deliveries, which every domain on the server shares
func (factory *Factory) Floodgate() floodgate.Gate {
	return factory.serverFactory.Floodgate()
}

// ReviveHost tells Floodgate that the host of an Actor URL has just sent a request that passed validation
func (factory *Factory) ReviveHost(actorURL string) {
	factory.serverFactory.ReviveHost(actorURL)
}

// ImportableLocator returns an ImportableLocator for this domain
func (factory *Factory) ImportableLocator() ImportableLocator {

	const location = "service.Factory.ImportableLocator"

	return func(name string) (Importable, error) {

		// "outbox", "content", "following", and "blocked" will map to NilImporter() once other
		// services exist to test them against.
		switch name {

		/* THESE TO BE ADDED ONCE WE HAVE OTHER SERVICES TO TEST WITH
		case "outbox":
			return NilImporter(), nil

		case "content":
			return NilImporter(), nil

		case "following":
			return NilImporter(), nil

		case "blocked":
			return NilImporter(), nil
		*/

		case "emissary:annotation":
			return factory.Annotation(), nil

		case "emissary:circle":
			return factory.Circle(), nil

		case "emissary:collection":
			return factory.Collection(), nil

		case "emissary:collectionItem":
			return factory.CollectionItem(), nil

		case "emissary:folder":
			return factory.Folder(), nil

		case "emissary:follower":
			return factory.Follower(), nil

		case "emissary:following":
			return factory.Following(), nil

		case "emissary:newsItem":
			return factory.NewsFeed(), nil

		case "emissary:merchantAccount":
			return factory.MerchantAccount(), nil

		case "emissary:outboxItem":
			return factory.Outbox2(), nil

		// A legacy export is converted, so that every imported activity lands in Outbox2
		case "emissary:outboxMessage":
			return factory.Outbox2().LegacyImporter(), nil

		case "emissary:privilege":
			return factory.Privilege(), nil

		case "emissary:product":
			return factory.Product(), nil

		case "emissary:response":
			return factory.Response(), nil

		case "emissary:rule":
			return factory.Rule(), nil

		case "emissary:stream":
			return factory.Stream(), nil

		case "emissary:user":
			return factory.User(), nil

		}

		return nil, derp.Internal(location, "Unrecognized service name. This should never happen", name)
	}
}

// Model returns the ModelService that matches the provided name
func (factory *Factory) Model(name string) (ModelService, error) {

	const location = "domain.Factory.Model"

	switch strings.ToLower(name) {

	case "activity":
		return factory.NewsFeed(), nil

	case "annotation":
		return factory.Annotation(), nil

	case "circle":
		return factory.Circle(), nil

	case "collection":
		return factory.Collection(), nil

	case "folder":
		return factory.Folder(), nil

	case "follower":
		return factory.Follower(), nil

	case "following":
		return factory.Following(), nil

	case "identity":
		return factory.Identity(), nil

	case "keypackage":
		return factory.KeyPackage(), nil

	case "merchantaccount":
		return factory.MerchantAccount(), nil

	case "userconnection":
		return factory.UserConnection(), nil

	case "oauthusertoken":
		return factory.OAuthUserToken(), nil

	case "privilege":
		return factory.Privilege(), nil

	case "stream":
		return factory.Stream(), nil

	case "user":
		return factory.User(), nil

	}

	return nil, derp.Internal(location, "Unknown model", name)
}

// ModelService returns the correct service to use for this particular Model object
func (factory *Factory) ModelService(object data.Object) ModelService {

	switch object.(type) {

	case *model.Annotation:
		return factory.Annotation()

	case *model.Circle:
		return factory.Circle()

	case *model.CollectionItem:
		return factory.CollectionItem()

	case *model.Folder:
		return factory.Folder()

	case *model.Follower:
		return factory.Follower()

	case *model.Following:
		return factory.Following()

	case *model.Identity:
		return factory.Identity()

	case *model.Import:
		return factory.Import()

	case *model.ImportItem:
		return factory.ImportItem()

	case *model.KeyPackage:
		return factory.KeyPackage()

	case *model.MerchantAccount:
		return factory.MerchantAccount()

	case *model.UserConnection:
		return factory.UserConnection()

	case *model.NewsItem:
		return factory.NewsFeed()

	case *model.OAuthUserToken:
		return factory.OAuthUserToken()

	case *model.Response:
		return factory.Response()

	case *model.Rule:
		return factory.Rule()

	case *model.Stream:
		return factory.Stream()

	case *model.StreamSource:
		return factory.StreamSource()

	case *model.Privilege:
		return factory.Privilege()

	default:
		derp.Report(derp.Internal("factory.ModelService", "Unrecognized object type", object))
		return nil
	}
}

// Collections returns a list of all collection names used by this domain
func (factory *Factory) Collections() []string {

	return []string{
		"Annotation",
		"Attachment",
		"Bookmark",
		"Circle",
		"Connection",
		"Collection",
		"Domain",
		"EncryptionKey",
		"Folder",
		"Follower",
		"Following",
		"Group",
		"Identity",
		"NewsFeed",
		"JWT",
		// "KeyPackage",
		"Notification",
		"MerchantAccount",
		"UserConnection",
		"OAuthClient",
		"OAuthUserToken",
		"Outbox",
		"Privilege",
		"Product",
		"PushSubscription",
		"Relay",
		"Response",
		"Rule",
		"SearchQuery",
		"SearchResult",
		"SearchTag",
		"StarterPack",
		"Stream",
		"StreamDraft",
		"StreamOutbox",
		"StreamSource",
		"User",
	}
}

// StopWatchers ends every change stream watcher that this factory started
func (factory *Factory) StopWatchers() {

	if factory.refreshContext != nil {
		factory.refreshContext()
	}
}

// newRefreshContext cancels any existing refresh context and returns a new one
func (factory *Factory) newRefreshContext() context.Context {

	factory.StopWatchers()

	ctx, cancelFunction := context.WithCancel(context.Background())

	factory.refreshContext = cancelFunction

	return ctx
}

// dbConfigChanged returns TRUE if the database connection settings have changed
func (factory *Factory) dbConfigChanged(newConfig config.Domain) bool {

	// If we don't have a valid configuration yet, then nothing has changed
	if newConfig.ConnectString == "" {
		return false
	}

	if newConfig.DatabaseName == "" {
		return false
	}

	// Otherwise, return TRUE if new values are different from current ones
	if factory.config.ConnectString != newConfig.ConnectString {
		return true
	}

	if factory.config.DatabaseName != newConfig.DatabaseName {
		return true
	}

	return false
}
