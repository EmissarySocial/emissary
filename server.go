/*
Package main is the entry point for the application.  It reads the server
configuration info,  initializes the server.Factory, wires up routes to
the appropriate handlers, then starts the HTTP/HTTPS server.
*/
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/handler"
	ap_application "github.com/EmissarySocial/emissary/handler/activitypub_application"
	ap_domain "github.com/EmissarySocial/emissary/handler/activitypub_domain"
	ap_search "github.com/EmissarySocial/emissary/handler/activitypub_search"
	ap_stream "github.com/EmissarySocial/emissary/handler/activitypub_stream"
	ap_user "github.com/EmissarySocial/emissary/handler/activitypub_user"
	"github.com/EmissarySocial/emissary/handler/stripe"
	"github.com/EmissarySocial/emissary/handler/unsplash"
	mw "github.com/EmissarySocial/emissary/middleware"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	derpconsole "github.com/EmissarySocial/emissary/tools/derp-console"
	"github.com/EmissarySocial/hannibal"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome4echo"
	"github.com/benpate/form/widget"
	"github.com/benpate/redact"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/slice"
	tootecho "github.com/benpate/toot-echo"
	"github.com/benpate/uri"
	"github.com/davecgh/go-spew/spew"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	gommonlog "github.com/labstack/gommon/log"
	"github.com/pkg/browser"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/acme/autocert"
)

// embeddedFiles contains the templates, themes, widgets, and static assets that ship inside the
// Emissary binary
//
//go:embed all:_embed/**
var embeddedFiles embed.FS

/******************************************
 * Main Application Entry Point
 ******************************************/

// main boots the Emissary server: it reads the configuration, then serves either the setup
// console or the live domains, depending on whether that configuration is complete.
func main() {

	fmt.Println(" _____           _                          ")
	fmt.Println("| ____|_ __ ___ (_)___ ___  __ _ _ __ _   _ ")
	fmt.Println("|  _| | '_ ` _ \\| / __/ __|/ _` | '__| | | |")
	fmt.Println("| |___| | | | | | \\__ \\__ \\ (_| | |  | |_| |")
	fmt.Println("|_____|_| |_| |_|_|___/___/\\__,_|_|   \\__, |")
	fmt.Println("                                      |___/ ")
	fmt.Println("")

	// Derp configuration (rewritten once we have a shared database)
	derp.SetReporters(derpconsole.New())

	// Troubleshoot / Error Reporting
	spew.Config.DisableMethods = true
	spew.Config.Indent = " "

	// Logging Configuration
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
	zerolog.SetGlobalLevel(zerolog.InfoLevel)
	log.Logger = log.Output(zerolog.ConsoleWriter{
		Out:        os.Stderr,
		NoColor:    true,
		TimeFormat: "",
	})

	// Configure form library
	widget.UseAll()

	// Locate the configuration file and populate the server factory
	commandLineArgs := config.GetCommandLineArgs()

	// Start and configure the Web server
	e := echo.New()
	e.Logger.SetLevel(gommonlog.OFF)
	e.HideBanner = true
	e.HidePort = true
	e.HTTPErrorHandler = errorHandler

	// Trust X-Forwarded-Proto from any peer, as echo did before v4.16.  Load balancers that terminate
	// TLS may connect from public addresses, which the new default ignores, and HttpsRedirect loops.
	e.SchemeExtractor = echo.LegacySchemeExtractor()

	// Global middleware
	// Browser-protection headers for both server modes; a pipeline step may replace them
	e.Pre(mw.SecurityHeaders())

	// Every request body is limited before anything reads it, in both server modes
	e.Pre(mw.BodyLimit())

	// TODO: MEDIUM: Implement Rate Limiter - https://echo.labstack.com/docs/middleware/rate-limiter
	// TODO: LOW: Implement Timeout - https://echo.labstack.com/docs/middleware/timeout
	// TODO: LOW: Implement GZip - https://echo.labstack.com/docs/middleware/gzip

	e.Use(middleware.Recover())

	// Load the configuration storage and wait for the first "read" of the config
	// file, so the run mode can be decided BEFORE any factory is constructed.
	// (FACTORY-MODES D2: a not-ready config must reach the setup console, never
	// the live factory's hard requirements.)
	//
	// RULE: This is where boot failures end the process.  The config and server packages never
	// call os.Exit -- they return errors carrying the operator-facing guidance, and main (here)
	// is the ONE place that decides a failure is fatal.
	storage, err := config.Load(&commandLineArgs)

	if err != nil {
		derp.Report(err)
		log.Error().Msg("Emissary could not start because the configuration could not be loaded.")
		log.Error().Msg(derp.Message(err))
		os.Exit(1)
	}

	subscription := storage.Subscribe()
	firstConfig := <-subscription

	// RULE: Setup mode runs when asked for (--setup), or when the config is too
	// incomplete to serve domains.
	runSetup := commandLineArgs.Setup

	if !runSetup && !firstConfig.IsReadyForDomains() {
		log.Warn().Msg("Server config is not complete. Switching to `setup` mode.")
		runSetup = true
	}

	if runSetup {

		// Build the setup factory (tolerates a missing/unreachable common database)
		setupFactory := server.NewSetupFactory(storage, firstConfig, subscription, embeddedFiles)

		// Get config modifiers from the command line (like HTTP PORT)
		configOptions := commandLineArgs.ConfigOptions()

		// Add routes for setup tool
		makeSetupRoutes(setupFactory, e)

		// When running the setup tool, wait a second, then open a browser window to the correct URL
		openLocalhostBrowser(setupFactory, configOptions...)

		// Prepare HTTP (only) server using the new configuration
		go startHTTP(setupFactory, e, configOptions...)

	} else {

		// Build the live factory (hard-requires the common database)
		serverFactory, err := server.NewFactory(storage, firstConfig, subscription, embeddedFiles)

		// RULE: A FIRST configuration that cannot be applied refuses to start the server.  Later
		// configurations that fail are handled inside the factory, which keeps last-known-good.
		if err != nil {
			derp.Report(err)
			log.Error().Msg("Emissary could not start because the configuration could not be applied.")
			log.Error().Msg(derp.Message(err))
			os.Exit(1)
		}

		// Add routes for standard web server
		makeStandardRoutes(serverFactory, e)

		// Prepare HTTP and HTTPS servers using the new configuration
		go startHTTP(serverFactory, e)
		go startHTTPS(serverFactory, e)

		// Start the task queue after the HTTP server is running
		go serverFactory.StartQueue()

		// Replace the embedded TLD list with IANA's current one. Each node holds its own
		// copy, so this runs on every boot; a failed fetch keeps the embedded list.
		go uri.RefreshTLDs()
	}

	// Listen to the OS SIGINT channel for an interrupt signal
	// Use a buffered channel to avoid missing signals as recommended for signal.Notify
	// https://golang.org/pkg/os/signal/#Notify
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt)

	// Wait for the "quit" signal from the OS, then shut down
	<-quit
	gracefulShutdown(e)
}

/******************************************
 * Routes for Different Application Modes
 ******************************************/

// makeSetupRoutes generates a new Echo instance for the setup behavior
func makeSetupRoutes(factory *server.SetupFactory, e *echo.Echo) {

	// Boot proof-of-life prints unconditionally: it must be visible at every log level
	fmt.Println("Starting Emissary Setup Console.")

	// Locate the setup templates
	setupFiles, err := fs.Sub(embeddedFiles, "_embed/setup")

	if err != nil {
		panic("Unable to open embedded files for setup. " + err.Error())
	}

	setupTemplates := template.Must(template.New("").
		Funcs(factory.FuncMap()).
		ParseFS(setupFiles, "*.html"))

	// Middleware for setup pages
	e.Use(mw.Localhost())

	// CSRF protection: the setup console has no authentication, so this is the only
	// thing preventing a malicious web page from posting configuration changes to localhost
	e.Use(mw.CrossOriginProtection())

	// Setup Routes
	e.GET("/", handler.SetupPageGet(factory, setupTemplates, "index.html"))
	e.GET("/server", handler.SetupPageGet(factory, setupTemplates, "server.html"))
	e.POST("/server", handler.SetupServerPost(factory))
	e.GET("/server/:section", handler.SetupServerGet(factory))
	e.POST("/server/:section", handler.SetupServerPost(factory))
	e.GET("/domains", handler.SetupPageGet(factory, setupTemplates, "domains.html"))
	e.GET("/domains/:domain", handler.SetupDomainGet(factory))
	e.POST("/domains/:domain", handler.SetupDomainPost(factory))
	e.DELETE("/domains/:domain", handler.SetupDomainDelete(factory))
	e.GET("/domains/:domain/users", handler.SetupDomainUsersGet(factory, setupTemplates))
	e.POST("/domains/:domain/users", handler.SetupDomainUserPost(factory, setupTemplates))
	e.POST("/domains/:domain/users/:user/invite", handler.SetupDomainUserInvite(factory, setupTemplates))
	e.DELETE("/domains/:domain/users/:user", handler.SetupDomainUserDelete(factory, setupTemplates))
	e.GET("/.themes/:themeId/:bundleId", handler.GetThemeBundle(factory))
	e.GET("/.themes/:themeId/resources/:filename", handler.GetThemeResource(factory))
}

// makeStandardRoutes configures the middleware and routes for the primary server behavior
func makeStandardRoutes(factory *server.Factory, e *echo.Echo) {

	// Boot proof-of-life prints unconditionally: it must be visible at every log level
	fmt.Println("Starting Emissary Server.")

	// Recovery Middleware to catch panics
	e.Pre(middleware.Recover())

	// Web Application Firewall Middleware
	e.Pre(dome4echo.New(factory.DigitalDome()))

	// Enforce HTTPS for public traffic: redirect insecure requests, and assert HSTS
	// on secure ones so browsers upgrade every future request themselves
	e.Pre(mw.HttpsRedirect)

	// Remove trailing slashes
	e.Pre(middleware.RemoveTrailingSlash())

	// CORS Middleware
	e.Use(corsMiddleware())

	// CSRF protection: reject state-changing requests from other web origins.
	// This backstops the SameSite=Lax cookie policy, which is enforced only by the browser.
	// The two OAuth endpoints and the Mastodon API (/api/) stay open to browser-based clients.
	// They authorize by Bearer token or a value in the body, and read no cookie.
	e.Use(mw.CrossOriginProtection(
		"POST /oauth/token",
		"POST /oauth/revoke",
		"POST /api/",
		"PUT /api/",
		"PATCH /api/",
		"DELETE /api/",
	))

	// Restore Steranko in the future
	// e.Use(steranko.Middleware(factory))

	makeApplicationRoutes(factory, e)
}

// corsMiddleware allows any origin to read the site, and to call the Mastodon API (/api/) with any
// method it uses. Credentials are never allowed, so the API's Bearer tokens carry all authorization.
func corsMiddleware() echo.MiddlewareFunc {

	isAPI := func(ctx echo.Context) bool {
		return strings.HasPrefix(ctx.Request().URL.Path, "/api/")
	}

	site := middleware.CORSWithConfig(middleware.CORSConfig{
		Skipper:          isAPI,
		AllowOrigins:     []string{"*"},
		AllowMethods:     []string{http.MethodGet},
		AllowCredentials: false,
	})

	api := middleware.CORSWithConfig(middleware.CORSConfig{
		Skipper:          func(ctx echo.Context) bool { return !isAPI(ctx) },
		AllowOrigins:     []string{"*"},
		AllowMethods:     []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions},
		AllowCredentials: false,
	})

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return site(api(next))
	}
}

// makeApplicationRoutes registers every application route on the provided Echo instance
func makeApplicationRoutes(factory *server.Factory, e *echo.Echo) {

	// Split from makeStandardRoutes (which owns middleware) so that server_routes_test.go can build
	// the route table alone.  Every handler below closes over the Factory and dereferences it only
	// once a request arrives, so a nil Factory registers the real routes safely.

	// RULE: Every GET registers a HEAD beside it (RFC 9110 s9.3.2), because Echo never derives one.
	// Omitting HEAD does not refuse it: the request falls back into a param route at the same depth.
	// A route that must refuse HEAD registers refuseHead explicitly.  server_routes_head_test.go checks all three.

	// Common routes (but not .well-known)
	e.GET("/robots.txt", handler.RobotsTxt) // https://developers.google.com/search/docs/advanced/robots/create-robots-txt
	e.HEAD("/robots.txt", handler.RobotsTxt)
	e.GET("/sitemap.xml", handler.TBD) // https://developers.google.com/search/docs/advanced/sitemaps/build-sitemap
	e.HEAD("/sitemap.xml", handler.TBD)
	e.GET("/humans.txt", handler.TBD) // http://humanstxt.org/
	e.HEAD("/humans.txt", handler.TBD)
	e.GET("/ads.txt", handler.TBD) // https://iabtechlab.com/standards/ads-txt/
	e.HEAD("/ads.txt", handler.TBD)
	e.GET("/security.txt", handler.TBD) // https://securitytxt.org/
	e.HEAD("/security.txt", handler.TBD)
	e.GET("/poco", handler.TBD) // Friendica polls this route
	e.HEAD("/poco", handler.TBD)
	// Not in toot: an empty list, since translation is off
	e.GET("/api/v1/instance/translation_languages", handler.GetTranslationLanguages)
	e.HEAD("/api/v1/instance/translation_languages", handler.GetTranslationLanguages)
	// Not in toot: Ice Cubes' Explore tab reads these. Trending tags are the admins' featured tags
	e.GET("/api/v1/trends/tags", handler.MastodonTrendsTags(factory))
	e.HEAD("/api/v1/trends/tags", handler.MastodonTrendsTags(factory))
	e.GET("/api/v1/suggestions", handler.MastodonSuggestionsV1(factory))
	e.HEAD("/api/v1/suggestions", handler.MastodonSuggestionsV1(factory))
	// Not in toot: Mastodon's streaming API, over a websocket
	e.GET("/api/v1/streaming", handler.MastodonStreaming(factory))
	e.HEAD("/api/v1/streaming", handler.MastodonStreaming(factory))
	e.GET("/api/v1/streaming/health", handler.GetStreamingHealth)
	e.HEAD("/api/v1/streaming/health", handler.GetStreamingHealth)
	e.GET("/api/**", handler.APINotFound) // API paths with no Mastodon handler
	e.HEAD("/api/**", handler.APINotFound)
	e.POST("/api/**", handler.APINotFound) // Every method, because Dome scores the 405 Echo would send
	e.PUT("/api/**", handler.APINotFound)
	e.PATCH("/api/**", handler.APINotFound)
	e.DELETE("/api/**", handler.APINotFound)
	e.GET("/favicon.ico", handler.TBD) // https://developer.mozilla.org/en-US/docs/Glossary/Favicon
	e.HEAD("/favicon.ico", handler.TBD)
	e.GET("/favicon.png", handler.TBD) // https://developer.mozilla.org/en-US/docs/Glossary/Favicon
	e.HEAD("/favicon.png", handler.TBD)
	e.GET("/apple-touch-icon.png", handler.TBD) // https://developer.apple.com/library/archive/documentation/AppleApplications/Reference/SafariWebContent/ConfiguringWebApplications/ConfiguringWebApplications.html
	e.HEAD("/apple-touch-icon.png", handler.TBD)
	e.GET("/apple-touch-icon-precomposed.png", handler.TBD) // https://developer.apple.com/library/archive/documentation/AppleApplications/Reference/SafariWebContent/ConfiguringWebApplications/ConfiguringWebApplications.html
	e.HEAD("/apple-touch-icon-precomposed.png", handler.TBD)
	e.GET("/manifest.json", handler.TBD) // https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/manifest.json
	e.HEAD("/manifest.json", handler.TBD)

	// NodeInfo Routes
	e.GET("/nodeinfo/2.0", handler.WithFactory(factory, handler.GetNodeInfo20))
	e.HEAD("/nodeinfo/2.0", handler.WithFactory(factory, handler.GetNodeInfo20))
	e.GET("/nodeinfo/2.0.json", handler.WithFactory(factory, handler.GetNodeInfo20))
	e.HEAD("/nodeinfo/2.0.json", handler.WithFactory(factory, handler.GetNodeInfo20))
	e.GET("/nodeinfo/2.1", handler.WithFactory(factory, handler.GetNodeInfo21))
	e.HEAD("/nodeinfo/2.1", handler.WithFactory(factory, handler.GetNodeInfo21))
	e.GET("/nodeinfo/2.1.json", handler.WithFactory(factory, handler.GetNodeInfo21))
	e.HEAD("/nodeinfo/2.1.json", handler.WithFactory(factory, handler.GetNodeInfo21))

	// Built-In Service Routes
	e.GET("/.api/actors", handler.WithAuthenticatedAPI(factory, handler.GetAPIActors))
	e.HEAD("/.api/actors", handler.WithAuthenticatedAPI(factory, handler.GetAPIActors))
	e.GET("/.api/collectionHeader", handler.WithAuthenticatedAPI(factory, handler.GetAPICollectionHeader))
	e.HEAD("/.api/collectionHeader", handler.WithAuthenticatedAPI(factory, handler.GetAPICollectionHeader))
	e.GET("/.checkout", handler.WithProduct(factory, handler.GetCheckout))
	e.HEAD("/.checkout", handler.WithProduct(factory, handler.GetCheckout))
	e.GET("/.checkout/response", handler.WithMerchantAccountJWT(factory, handler.GetCheckoutResponse))
	e.HEAD("/.checkout/response", handler.WithMerchantAccountJWT(factory, handler.GetCheckoutResponse))
	e.GET("/.echo", handler.WithOwner(factory, handler.GetEcho))
	e.HEAD("/.echo", handler.WithOwner(factory, handler.GetEcho))
	e.POST("/.follower/new", handler.WithFactory(factory, handler.PostEmailFollower))
	e.GET("/.geocode/network", handler.WithFactory(factory, handler.GetGeocodeNetwork))
	e.HEAD("/.geocode/network", refuseHead) // GET only: each request calls a paid IP-geolocation provider
	e.GET("/.geocode/autocomplete", handler.WithFactory(factory, handler.GetGeocodeAutocomplete))
	e.HEAD("/.geocode/autocomplete", handler.WithFactory(factory, handler.GetGeocodeAutocomplete))
	e.GET("/.giphy", handler.WithFactory(factory, handler.GetGiphyWidget))
	e.HEAD("/.giphy", handler.WithFactory(factory, handler.GetGiphyWidget))
	e.GET("/.imported", handler.WithFactory(factory, handler.GetImportedURL))
	e.HEAD("/.imported", handler.WithFactory(factory, handler.GetImportedURL))
	e.GET("/.intents/discover", handler.WithFactory(factory, handler.GetIntentInfo))
	e.HEAD("/.intents/discover", refuseHead) // GET only: each request fetches a remote actor the caller names
	e.GET("/.intents/:intent", handler.WithFactory(factory, handler.GetOutboundIntent))
	e.HEAD("/.intents/:intent", handler.WithFactory(factory, handler.GetOutboundIntent))
	e.POST("/.masquerade", handler.WithOwner(factory, handler.PostMasquerade))
	e.GET("/.mailchimp/webhook/:userConnectionId", handler.WithFactory(factory, handler.GetMailchimpWebhook))
	e.HEAD("/.mailchimp/webhook/:userConnectionId", handler.WithFactory(factory, handler.GetMailchimpWebhook))
	e.POST("/.mailchimp/webhook/:userConnectionId", handler.WithFactory(factory, handler.PostMailchimpWebhook))
	e.GET("/.oembed", handler.WithFactory(factory, handler.GetOEmbed))
	e.HEAD("/.oembed", handler.WithFactory(factory, handler.GetOEmbed))
	e.POST("/.ostatus/discover", handler.WithFactory(factory, handler.PostOStatusDiscover))
	e.GET("/.ostatus/tunnel", handler.GetFollowingTunnel)
	e.HEAD("/.ostatus/tunnel", handler.GetFollowingTunnel)
	e.POST("/.proxy", handler.WithFactory(factory, handler.PostProxyURL))
	e.GET("/.searchTag/:searchTagId/attachments/:attachmentId", handler.WithFactory(factory, handler.GetSearchTagAttachment))
	e.HEAD("/.searchTag/:searchTagId/attachments/:attachmentId", handler.WithFactory(factory, handler.GetSearchTagAttachment))
	e.GET("/.sso", handler.WithDomain(factory, handler.GetSingleSignOn))
	e.HEAD("/.sso", handler.WithDomain(factory, handler.GetSingleSignOn))
	e.POST("/.streamsource/webhook/:token", handler.WithFactory(factory, handler.PostStreamSourceWebhook))
	// e.GET("/.stripe/connect", handler.WithAuthenticatedUser(factory, handler.GetStripe)) // Replaced with Stripe Connect
	// e.POST("/.stripe/webhook/signup", handler.WithDomain(factory, stripe.PostSignupWebhook))
	// e.POST("/.stripe/webhook/checkout", handler.WithMerchantAccount(factory, handler.PostStripeWebhook_Checkout))
	e.GET("/.stripe-connect/connect", handler.WithAuthenticatedUser(factory, handler.GetStripeConnect))
	e.HEAD("/.stripe-connect/connect", refuseHead) // GET only: each request can create a Stripe account
	e.GET("/.stripe-connect/return", handler.WithAuthenticatedUser(factory, handler.GetStripeConnectReturn))
	e.HEAD("/.stripe-connect/return", refuseHead) // GET only: each request calls the Stripe API
	e.POST("/.stripe-connect/webhook/signup", handler.WithDomain(factory, stripe.PostSignupWebhook))
	e.POST("/.stripe-connect/webhook/checkout", handler.WithConnection(model.ConnectionProviderStripeConnect, factory, handler.PostStripeConnectWebhook_Checkout))
	e.GET("/.themes/:themeId/:bundleId", handler.GetThemeBundle(factory))
	e.HEAD("/.themes/:themeId/:bundleId", handler.GetThemeBundle(factory))
	e.GET("/.themes/:themeId/resources/:filename", handler.GetThemeResource(factory))
	e.HEAD("/.themes/:themeId/resources/:filename", handler.GetThemeResource(factory))
	e.GET("/.templates/:templateId/:bundleId", handler.GetTemplateBundle(factory))
	e.HEAD("/.templates/:templateId/:bundleId", handler.GetTemplateBundle(factory))
	e.GET("/.templates/:templateId/resources/:filename", handler.GetTemplateResource(factory))
	e.HEAD("/.templates/:templateId/resources/:filename", handler.GetTemplateResource(factory))
	e.GET("/.unsplash/photos/:photo", handler.WithFactory(factory, unsplash.GetPhoto))
	e.HEAD("/.unsplash/photos/:photo", refuseHead) // GET only: each request spends Unsplash API quota
	e.GET("/.unsplash/collections/:collection/random", handler.WithFactory(factory, unsplash.GetCollectionRandom))
	e.HEAD("/.unsplash/collections/:collection/random", refuseHead) // GET only: each request spends Unsplash API quota
	e.GET("/.validate/signupCode", handler.WithFactory(factory, handler.GetValidateSignupCode))
	e.HEAD("/.validate/signupCode", handler.WithFactory(factory, handler.GetValidateSignupCode))
	e.GET("/.validate/stream/token", handler.WithFactory(factory, handler.GetValidateStreamToken))
	e.HEAD("/.validate/stream/token", handler.WithFactory(factory, handler.GetValidateStreamToken))
	e.GET("/.validate/group/token", handler.WithOwner(factory, handler.GetValidateGroupToken))
	e.HEAD("/.validate/group/token", handler.WithOwner(factory, handler.GetValidateGroupToken))
	e.GET("/.validate/user/username", handler.WithFactory(factory, handler.GetValidateUsername))
	e.HEAD("/.validate/user/username", handler.WithFactory(factory, handler.GetValidateUsername))
	e.Add(handler.MethodQuery, "/.validate/password", handler.WithFactory(factory, handler.QueryValidatePassword))
	e.GET("/.validate/user/exists", handler.WithAuthenticatedUser(factory, handler.GetValidateUserExists))
	e.HEAD("/.validate/user/exists", handler.WithAuthenticatedUser(factory, handler.GetValidateUserExists))
	e.GET("/.validate/folder/name", handler.WithAuthenticatedUser(factory, handler.GetValidateFoldername))
	e.HEAD("/.validate/folder/name", handler.WithAuthenticatedUser(factory, handler.GetValidateFoldername))
	e.GET("/.validate/circle/name", handler.WithAuthenticatedUser(factory, handler.GetValidateCirclename))
	e.HEAD("/.validate/circle/name", handler.WithAuthenticatedUser(factory, handler.GetValidateCirclename))
	e.GET("/.web-push-worker.js", handler.GetWebPushWorker) // Web Push service worker (must be served from site root for full scope)
	e.HEAD("/.web-push-worker.js", handler.GetWebPushWorker)
	e.GET("/.widgets/:widgetId/:bundleId", handler.GetWidgetBundle(factory))
	e.HEAD("/.widgets/:widgetId/:bundleId", handler.GetWidgetBundle(factory))
	e.GET("/.widgets/:widgetId/resources/:filename", handler.GetWidgetResource(factory))
	e.HEAD("/.widgets/:widgetId/resources/:filename", handler.GetWidgetResource(factory))

	// Well-Known Routes https://en.wikipedia.org/wiki/List_of_/.well-known/_services_offered_by_webservers
	e.GET("/.well-known/atproto-did", handler.GetBlueskyDID(factory))
	e.HEAD("/.well-known/atproto-did", handler.GetBlueskyDID(factory))
	e.GET("/.well-known/change-password", handler.GetChangePassword(factory))
	e.HEAD("/.well-known/change-password", handler.GetChangePassword(factory))
	e.GET("/.well-known/host-meta", handler.GetHostMeta(factory))
	e.HEAD("/.well-known/host-meta", handler.GetHostMeta(factory))
	e.GET("/.well-known/host-meta.json", handler.GetHostMetaJSON(factory))
	e.HEAD("/.well-known/host-meta.json", handler.GetHostMetaJSON(factory))
	e.GET("/.well-known/webfinger", handler.WithFactory(factory, handler.GetWebfinger))
	e.HEAD("/.well-known/webfinger", handler.WithFactory(factory, handler.GetWebfinger))
	e.GET("/.well-known/nodeinfo", handler.WithFactory(factory, handler.GetNodeInfo))
	e.HEAD("/.well-known/nodeinfo", handler.WithFactory(factory, handler.GetNodeInfo))
	e.GET("/.well-known/nodeinfo/2.0", handler.WithFactory(factory, handler.GetNodeInfo20))
	e.HEAD("/.well-known/nodeinfo/2.0", handler.WithFactory(factory, handler.GetNodeInfo20))
	e.GET("/.well-known/nodeinfo/2.1", handler.WithFactory(factory, handler.GetNodeInfo21))
	e.HEAD("/.well-known/nodeinfo/2.1", handler.WithFactory(factory, handler.GetNodeInfo21))
	e.GET("/.well-known/oauth-authorization-server", handler.WithFactory(factory, handler.GetOAuthWellKnown))
	e.HEAD("/.well-known/oauth-authorization-server", handler.WithFactory(factory, handler.GetOAuthWellKnown))
	e.GET("/.well-known/openid-configuration", handler.WithFactory(factory, handler.GetOAuthWellKnown))
	e.HEAD("/.well-known/openid-configuration", handler.WithFactory(factory, handler.GetOAuthWellKnown))
	e.GET("/.well-known/security.txt", handler.TBD) // https://securitytxt.org/
	e.HEAD("/.well-known/security.txt", handler.TBD)
	e.GET("/.well-known/x-nodeinfo2", handler.TBD) // Friendica polls this route
	e.HEAD("/.well-known/x-nodeinfo2", handler.TBD)

	// Authentication Pages
	e.GET("/signin", handler.WithFactory(factory, handler.GetSignIn))
	e.HEAD("/signin", handler.WithFactory(factory, handler.GetSignIn))
	e.POST("/signin", handler.WithFactory(factory, handler.PostSignIn))
	e.GET("/signin/reset", handler.WithFactory(factory, handler.GetResetPassword))
	e.HEAD("/signin/reset", handler.WithFactory(factory, handler.GetResetPassword))
	e.POST("/signin/reset", handler.WithFactory(factory, handler.PostResetPassword))
	e.GET("/signin/reset-code", handler.WithFactory(factory, handler.GetResetCode))
	e.HEAD("/signin/reset-code", handler.WithFactory(factory, handler.GetResetCode))
	e.POST("/signin/reset-code", handler.WithFactory(factory, handler.PostResetCode))
	e.GET("/signin/verify-email", handler.WithFactory(factory, handler.GetVerifyEmail))
	e.HEAD("/signin/verify-email", handler.WithFactory(factory, handler.GetVerifyEmail))
	e.POST("/signin/verify-email", handler.WithFactory(factory, handler.PostVerifyEmail))
	e.GET("/signin/verify-email/:jwt", handler.WithFactory(factory, handler.GetVerifyEmailWithJWT))
	e.HEAD("/signin/verify-email/:jwt", handler.WithFactory(factory, handler.GetVerifyEmailWithJWT))
	e.POST("/signin/verify-email/:jwt", handler.WithFactory(factory, handler.PostVerifyEmailWithJWT))
	e.GET("/signout", handler.WithFactory(factory, handler.GetSignOut))
	e.HEAD("/signout", handler.WithFactory(factory, handler.GetSignOut))
	e.POST("/signout", handler.WithFactory(factory, handler.PostSignOut))
	e.GET("/register", handler.WithRegistration(factory, handler.GetRegister))
	e.HEAD("/register", handler.WithRegistration(factory, handler.GetRegister))
	e.GET("/register/:action", handler.WithRegistration(factory, handler.GetRegister))
	e.HEAD("/register/:action", handler.WithRegistration(factory, handler.GetRegister))
	e.POST("/register", handler.WithRegistration(factory, handler.PostRegister))
	e.GET("/register/complete", handler.WithRegistration(factory, handler.GetCompleteRegistration))
	e.HEAD("/register/complete", handler.WithRegistration(factory, handler.GetCompleteRegistration))
	e.POST("/register/update", handler.WithRegistration(factory, handler.PostRegister))

	// Domain Pages
	e.GET("/.domain/attachments/:attachmentId", handler.WithFactory(factory, handler.GetDomainAttachment))
	e.HEAD("/.domain/attachments/:attachmentId", handler.WithFactory(factory, handler.GetDomainAttachment))

	// Home Pages
	// NOTE: these must be direct calls because they look up
	// custom domains like yomama.myserver.social
	e.GET("/", handler.GetHome(factory))
	e.HEAD("/", handler.GetHome(factory))

	// Stream Pages
	e.HEAD("/:stream", handler.WithStream(factory, handler.HeadStream))
	e.GET("/:stream", handler.WithTemplate(factory, handler.GetStream))
	e.GET("/:stream/:action", handler.WithTemplate(factory, handler.GetStreamWithAction))
	e.HEAD("/:stream/:action", handler.WithTemplate(factory, handler.GetStreamWithAction))
	e.POST("/:stream/:action", handler.WithTemplate(factory, handler.PostStreamWithAction))
	e.DELETE("/:stream", handler.WithTemplate(factory, handler.PostStreamWithAction))

	// Hard-coded routes for additional stream services
	e.GET("/:stream/attachments/:attachmentId", handler.WithStream(factory, handler.GetStreamAttachment))
	e.HEAD("/:stream/attachments/:attachmentId", handler.WithStream(factory, handler.GetStreamAttachment))
	e.GET("/:stream/qrcode", handler.WithStream(factory, handler.GetQRCode_Stream))
	e.HEAD("/:stream/qrcode", handler.WithStream(factory, handler.GetQRCode_Stream))
	e.GET("/:stream/sse", handler.WithStream(factory, handler.ServerSentEvent_Stream))
	e.HEAD("/:stream/sse", handler.WithStream(factory, handler.ServerSentEvent_Stream))
	e.GET("/:stream/sse/updated", handler.WithStream(factory, handler.ServerSentEvent_Stream_Updated))
	e.HEAD("/:stream/sse/updated", handler.WithStream(factory, handler.ServerSentEvent_Stream_Updated))
	e.GET("/:stream/sse/child-updated", handler.WithStream(factory, handler.ServerSentEvent_Stream_ChildUpdated))
	e.HEAD("/:stream/sse/child-updated", handler.WithStream(factory, handler.ServerSentEvent_Stream_ChildUpdated))
	e.GET("/:stream/sse/new-replies", handler.WithStream(factory, handler.ServerSentEvent_Stream_NewReplies))
	e.HEAD("/:stream/sse/new-replies", handler.WithStream(factory, handler.ServerSentEvent_Stream_NewReplies))
	e.GET("/:stream/sse/stream-source-updated", handler.WithStream(factory, handler.ServerSentEvent_Stream_StreamSourceUpdated))
	e.HEAD("/:stream/sse/stream-source-updated", handler.WithStream(factory, handler.ServerSentEvent_Stream_StreamSourceUpdated))

	e.GET("/:objectId/sse/import-progress", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Object_ImportProgress))
	e.HEAD("/:objectId/sse/import-progress", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Object_ImportProgress))

	// ActivityPub Routes for Streams
	e.GET("/:stream/pub", handler.WithTemplate(factory, ap_stream.GetJSONLD))
	e.HEAD("/:stream/pub", handler.WithTemplate(factory, ap_stream.GetJSONLD))
	e.GET("/:stream/pub/children", handler.WithStream(factory, ap_stream.GetChildrenCollection))
	e.HEAD("/:stream/pub/children", handler.WithStream(factory, ap_stream.GetChildrenCollection))
	e.GET("/:stream/pub/dislikes", handler.WithStream(factory, ap_stream.GetDislikesCollection))
	e.HEAD("/:stream/pub/dislikes", handler.WithStream(factory, ap_stream.GetDislikesCollection))
	e.GET("/:stream/pub/followers", handler.WithTemplate(factory, ap_stream.GetFollowersCollection))
	e.HEAD("/:stream/pub/followers", handler.WithTemplate(factory, ap_stream.GetFollowersCollection))
	e.POST("/:stream/pub/inbox", handler.WithTemplate(factory, ap_stream.PostInbox))
	e.GET("/:stream/pub/likes", handler.WithStream(factory, ap_stream.GetLikesCollection))
	e.HEAD("/:stream/pub/likes", handler.WithStream(factory, ap_stream.GetLikesCollection))
	e.GET("/:stream/pub/outbox", handler.WithTemplate(factory, ap_stream.GetOutboxCollection))
	e.HEAD("/:stream/pub/outbox", handler.WithTemplate(factory, ap_stream.GetOutboxCollection))
	e.GET("/:stream/pub/outbox/:messageId", handler.WithTemplate(factory, ap_stream.GetOutboxMessage))
	e.HEAD("/:stream/pub/outbox/:messageId", handler.WithTemplate(factory, ap_stream.GetOutboxMessage))
	e.GET("/:stream/pub/quoteAuthorization/:quoteAuthorizationId", handler.WithStream(factory, ap_stream.GetQuoteAuthorization))
	e.HEAD("/:stream/pub/quoteAuthorization/:quoteAuthorizationId", handler.WithStream(factory, ap_stream.GetQuoteAuthorization))
	e.GET("/:stream/pub/replies", handler.WithActorAndStream(factory, ap_stream.GetRepliesCollection))
	e.HEAD("/:stream/pub/replies", handler.WithActorAndStream(factory, ap_stream.GetRepliesCollection))
	e.GET("/:stream/pub/shares", handler.WithStream(factory, ap_stream.GetSharesCollection))
	e.HEAD("/:stream/pub/shares", handler.WithStream(factory, ap_stream.GetSharesCollection))

	// ActivityPub pages for the application actor
	e.GET("/@application", handler.WithFactory(factory, ap_application.GetJSONLD))
	e.HEAD("/@application", handler.WithFactory(factory, ap_application.GetJSONLD))
	e.POST("/@application/inbox", handler.WithFactory(factory, ap_application.PostInbox))
	e.GET("/@application/inbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@application/inbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@application/outbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@application/outbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@application/following", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@application/following", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@application/followers", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@application/followers", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@application/liked", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@application/liked", handler.WithFactory(factory, handler.GetEmptyCollection))

	// Aliases for @service even though we use @application instead
	e.GET("/@service", handler.WithFactory(factory, ap_application.GetJSONLD))
	e.HEAD("/@service", handler.WithFactory(factory, ap_application.GetJSONLD))
	e.POST("/@service/inbox", handler.WithFactory(factory, ap_application.PostInbox))
	e.GET("/@service/inbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@service/inbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@service/outbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@service/outbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@service/following", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@service/following", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@service/followers", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@service/followers", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@service/liked", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@service/liked", handler.WithFactory(factory, handler.GetEmptyCollection))

	// Profile Pages for "me" only routes
	e.GET("/@me", handler.WithAuthenticatedUser(factory, handler.ForwardMeURLs))
	e.HEAD("/@me", handler.WithAuthenticatedUser(factory, handler.ForwardMeURLs))
	e.POST("/@me/delete", handler.WithAuthenticatedUser(factory, handler.PostProfileDelete))

	e.GET("/@me/conversations", handler.WithAuthenticatedUser(factory, handler.GetConversations))
	e.HEAD("/@me/conversations", handler.WithAuthenticatedUser(factory, handler.GetConversations))
	e.POST("/@me/conversations", handler.WithAuthenticatedUser(factory, handler.PostConversations))
	e.GET("/@me/conversations/:action", handler.WithAuthenticatedUser(factory, handler.GetConversations))
	e.HEAD("/@me/conversations/:action", handler.WithAuthenticatedUser(factory, handler.GetConversations))
	e.POST("/@me/conversations/:action", handler.WithAuthenticatedUser(factory, handler.PostConversations))
	e.GET("/@me/newsfeed", handler.WithAuthenticatedUser(factory, handler.GetNewsfeed))
	e.HEAD("/@me/newsfeed", handler.WithAuthenticatedUser(factory, handler.GetNewsfeed))
	e.POST("/@me/newsfeed", handler.WithAuthenticatedUser(factory, handler.PostNewsfeed))
	e.GET("/@me/newsfeed/:action", handler.WithAuthenticatedUser(factory, handler.GetNewsfeed))
	e.HEAD("/@me/newsfeed/:action", handler.WithAuthenticatedUser(factory, handler.GetNewsfeed))
	e.POST("/@me/newsfeed/:action", handler.WithAuthenticatedUser(factory, handler.PostNewsfeed))

	e.GET("/@me/notifications", handler.WithAuthenticatedUser(factory, handler.GetNotifications))
	e.HEAD("/@me/notifications", handler.WithAuthenticatedUser(factory, handler.GetNotifications))
	e.POST("/@me/notifications", handler.WithAuthenticatedUser(factory, handler.PostNotifications))
	e.GET("/@me/notifications/:action", handler.WithAuthenticatedUser(factory, handler.GetNotifications))
	e.HEAD("/@me/notifications/:action", handler.WithAuthenticatedUser(factory, handler.GetNotifications))
	e.POST("/@me/notifications/:action", handler.WithAuthenticatedUser(factory, handler.PostNotifications))

	e.GET("/@me/outbox", handler.WithAuthenticatedUser(factory, ap_user.GetOutboxCollection))
	e.HEAD("/@me/outbox", handler.WithAuthenticatedUser(factory, ap_user.GetOutboxCollection))
	e.POST("/@me/outbox", handler.WithAuthenticatedUser(factory, ap_user.PostOutbox))
	e.POST("/@me/push-subscriptions", handler.WithAuthenticatedUser(factory, handler.PostPushSubscription))
	e.DELETE("/@me/push-subscriptions", handler.WithAuthenticatedUser(factory, handler.DeletePushSubscription))
	e.GET("/@me/welcome", handler.WithAuthenticatedUser(factory, handler.GetOnboardingStart))
	e.HEAD("/@me/welcome", handler.WithAuthenticatedUser(factory, handler.GetOnboardingStart))
	e.POST("/@me/welcome/interests", handler.WithAuthenticatedUser(factory, handler.PostOnboardingInterests))
	e.POST("/@me/welcome/follow/:packId", handler.WithAuthenticatedUser(factory, handler.PostOnboardingFollowAll))
	e.POST("/@me/welcome/follow/:packId/account", handler.WithAuthenticatedUser(factory, handler.PostOnboardingFollowOne))
	e.GET("/@me/settings", handler.WithAuthenticatedUser(factory, handler.GetSettings))
	e.HEAD("/@me/settings", handler.WithAuthenticatedUser(factory, handler.GetSettings))
	e.POST("/@me/settings", handler.WithAuthenticatedUser(factory, handler.PostSettings))
	e.GET("/@me/settings/:action", handler.WithAuthenticatedUser(factory, handler.GetSettings))
	e.HEAD("/@me/settings/:action", handler.WithAuthenticatedUser(factory, handler.GetSettings))
	e.POST("/@me/settings/:action", handler.WithAuthenticatedUser(factory, handler.PostSettings))

	e.GET("/@me/intent/announce", handler.WithAuthenticatedUser(factory, handler.GetIntent_Announce))
	e.HEAD("/@me/intent/announce", handler.WithAuthenticatedUser(factory, handler.GetIntent_Announce))
	e.POST("/@me/intent/announce", handler.WithAuthenticatedUser(factory, handler.PostIntent_Announce))
	e.GET("/@me/intent/create", handler.WithAuthenticatedUser(factory, handler.GetIntent_Create))
	e.HEAD("/@me/intent/create", handler.WithAuthenticatedUser(factory, handler.GetIntent_Create))
	e.POST("/@me/intent/create", handler.WithAuthenticatedUser(factory, handler.PostIntent_Create))
	e.GET("/@me/intent/dislike", handler.WithAuthenticatedUser(factory, handler.GetIntent_Dislike))
	e.HEAD("/@me/intent/dislike", handler.WithAuthenticatedUser(factory, handler.GetIntent_Dislike))
	e.POST("/@me/intent/dislike", handler.WithAuthenticatedUser(factory, handler.PostIntent_Dislike))
	e.GET("/@me/intent/follow", handler.WithAuthenticatedUser(factory, handler.GetIntent_Follow))
	e.HEAD("/@me/intent/follow", handler.WithAuthenticatedUser(factory, handler.GetIntent_Follow))
	e.POST("/@me/intent/follow", handler.WithAuthenticatedUser(factory, handler.PostIntent_Follow))
	e.GET("/@me/intent/like", handler.WithAuthenticatedUser(factory, handler.GetIntent_Like))
	e.HEAD("/@me/intent/like", handler.WithAuthenticatedUser(factory, handler.GetIntent_Like))
	e.POST("/@me/intent/like", handler.WithAuthenticatedUser(factory, handler.PostIntent_Like))
	e.GET("/@me/intent/continue", handler.WithAuthenticatedUser(factory, handler.GetIntent_Continue))
	e.HEAD("/@me/intent/continue", handler.WithAuthenticatedUser(factory, handler.GetIntent_Continue))

	e.GET("/@me/sse", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me))
	e.HEAD("/@me/sse", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me))
	e.GET("/@me/sse/updated", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_Updated))
	e.HEAD("/@me/sse/updated", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_Updated))
	e.GET("/@me/sse/following-updated", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_FollowingUpdated))
	e.HEAD("/@me/sse/following-updated", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_FollowingUpdated))
	e.GET("/@me/sse/inbox", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_Inbox))
	e.HEAD("/@me/sse/inbox", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_Inbox))
	e.GET("/@me/sse/inbox/direct-messages", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_Inbox_DirectMessage))
	e.HEAD("/@me/sse/inbox/direct-messages", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_Inbox_DirectMessage))
	e.GET("/@me/sse/inbox/direct-messages/mls", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_Inbox_DirectMessage_MLS))
	e.HEAD("/@me/sse/inbox/direct-messages/mls", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_Inbox_DirectMessage_MLS))
	e.GET("/@me/sse/notifications", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_Notifications))
	e.HEAD("/@me/sse/notifications", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me_Notifications))

	e.GET("/@guest", handler.WithIdentity(factory, handler.GetIdentity))
	e.HEAD("/@guest", handler.WithIdentity(factory, handler.GetIdentity))
	e.POST("/@guest", handler.WithIdentity(factory, handler.PostIdentity))
	e.GET("/@guest/delete/:privilegeId", handler.WithPrivilege(factory, handler.GetPrivilegeDelete))
	e.HEAD("/@guest/delete/:privilegeId", handler.WithPrivilege(factory, handler.GetPrivilegeDelete))
	e.POST("/@guest/delete/:privilegeId", handler.WithPrivilege(factory, handler.PostPrivilegeDelete))
	e.GET("/@guest/:action", handler.WithIdentity(factory, handler.GetIdentity))
	e.HEAD("/@guest/:action", handler.WithIdentity(factory, handler.GetIdentity))
	e.POST("/@guest/:action", handler.WithIdentity(factory, handler.PostIdentity))
	e.GET("/@guest/signin", handler.WithFactory(factory, handler.GetIdentitySignin))
	e.HEAD("/@guest/signin", handler.WithFactory(factory, handler.GetIdentitySignin))
	e.POST("/@guest/signin", handler.WithFactory(factory, handler.PostIdentitySignin))
	e.GET("/@guest/signin/jwt", handler.WithFactory(factory, handler.GetIdentitySigninWithJWT))
	e.HEAD("/@guest/signin/jwt", handler.WithFactory(factory, handler.GetIdentitySigninWithJWT))
	e.POST("/@guest/signin/jwt", handler.WithFactory(factory, handler.PostIdentitySigninWithJWT))
	e.POST("/@guest/identifier", handler.WithIdentity(factory, handler.PostIdentityIdentifier))

	// Global Search Actor (ActivityPub)
	// RULE: The followers/following collections are advertised in the actor document, so they
	// must answer GET.  They were registered as POST until BUG-24; GetEmptyCollection is a read
	// handler, and a POST to a followers collection is meaningless for an actor that accepts no C2S.
	e.GET("/@search", handler.WithFactory(factory, ap_domain.GetJSONLD))
	e.HEAD("/@search", handler.WithFactory(factory, ap_domain.GetJSONLD))
	e.GET("/@search/pub/followers", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@search/pub/followers", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@search/pub/following", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@search/pub/following", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@search/pub/inbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@search/pub/inbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.POST("/@search/pub/inbox", handler.WithFactory(factory, ap_domain.PostInbox))
	e.GET("/@search/pub/outbox", handler.WithFactory(factory, ap_domain.GetOutboxCollection))
	e.HEAD("/@search/pub/outbox", handler.WithFactory(factory, ap_domain.GetOutboxCollection))
	e.GET("/@search/pub/outbox/:searchResultId", handler.WithFactory(factory, ap_domain.GetOutboxMessage))
	e.HEAD("/@search/pub/outbox/:searchResultId", handler.WithFactory(factory, ap_domain.GetOutboxMessage))

	// Search Query Routes (ActivityPub)
	// RULE: These routes must mirror the @search routes above, verb for verb.  The two actors are
	// the same type and must give the same answer to the same request (BUG-24).
	e.POST("/.searchQuery", handler.WithFactory(factory, handler.PostSearchLookup))
	e.GET("/@search_:searchId", handler.WithSearchQuery(factory, ap_search.GetJSONLD))
	e.HEAD("/@search_:searchId", handler.WithSearchQuery(factory, ap_search.GetJSONLD))
	e.GET("/@search_:searchId/pub/followers", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@search_:searchId/pub/followers", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@search_:searchId/pub/following", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@search_:searchId/pub/following", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.GET("/@search_:searchId/pub/inbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.HEAD("/@search_:searchId/pub/inbox", handler.WithFactory(factory, handler.GetEmptyCollection))
	e.POST("/@search_:searchId/pub/inbox", handler.WithSearchQuery(factory, ap_search.PostInbox))
	e.GET("/@search_:searchId/pub/outbox", handler.WithSearchQuery(factory, ap_search.GetOutboxCollection))
	e.HEAD("/@search_:searchId/pub/outbox", handler.WithSearchQuery(factory, ap_search.GetOutboxCollection))
	e.GET("/@search_:searchId/pub/outbox/:searchResultId", handler.WithSearchQuery(factory, ap_search.GetOutboxMessage))
	e.HEAD("/@search_:searchId/pub/outbox/:searchResultId", handler.WithSearchQuery(factory, ap_search.GetOutboxMessage))

	// Routes for Users
	e.HEAD("/@:userId", handler.WithUser(factory, handler.HeadOutbox)) // NOSONAR (don't need constants for server routes.)
	e.GET("/@:userId", handler.WithUserForwarding(factory, handler.GetOutbox))
	e.POST("/@:userId", handler.WithUser(factory, handler.PostOutbox))
	e.GET("/@:userId/:action", handler.WithUser(factory, handler.GetOutbox))
	e.HEAD("/@:userId/:action", handler.WithUser(factory, handler.GetOutbox))
	e.POST("/@:userId/:action", handler.WithUser(factory, handler.PostOutbox))
	e.GET("/@:userId/attachments/:attachmentId", handler.WithUser(factory, handler.GetUserAttachment))
	e.HEAD("/@:userId/attachments/:attachmentId", handler.WithUser(factory, handler.GetUserAttachment))
	e.GET("/@:userId/qrcode", handler.WithUser(factory, handler.GetQRCode_User))
	e.HEAD("/@:userId/qrcode", handler.WithUser(factory, handler.GetQRCode_User))

	// DEPRECATED: Backwards-compatible alias for "/@me/sse".  Pages built before BUG-003234 moved
	// the SSE routes still name the User in the URL, and they reconnect forever.  Without this
	// route they fall through to "/@:userId/:action" and log an error on every retry.  The handler
	// ignores :userId entirely and streams the *signed-in* User's events, so this cannot reopen
	// the unauthenticated-subscription hole that BUG-003234 closed.  Remove once those pages
	// (and third-party skins) have aged out.
	e.GET("/@:userId/sse", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me))
	e.HEAD("/@:userId/sse", handler.WithAuthenticatedUser(factory, handler.ServerSentEvent_Me))

	// Export Routes for Users
	e.GET("/@:userId/export", handler.NotFound)
	e.HEAD("/@:userId/export", handler.NotFound)
	e.POST("/@:userId/export/start", handler.WithOAuthUser(factory, handler.PostUserExportStart))
	e.POST("/@:userId/export/finish", handler.WithAuthenticatedUser(factory, handler.PostUserExportFinish))
	e.GET("/@:userId/export/complete", handler.WithFactory(factory, handler.GetUserExportComplete))
	e.HEAD("/@:userId/export/complete", handler.WithFactory(factory, handler.GetUserExportComplete))
	e.GET("/@:userId/export/:collection", handler.WithOAuthUser(factory, handler.GetUserExportCollection))
	e.HEAD("/@:userId/export/:collection", handler.WithOAuthUser(factory, handler.GetUserExportCollection))
	e.GET("/@:userId/export/:collection/:recordId", handler.WithOAuthUser(factory, handler.GetUserExportDocument))
	e.HEAD("/@:userId/export/:collection/:recordId", handler.WithOAuthUser(factory, handler.GetUserExportDocument))
	e.GET("/@:userId/export/emissary-stream/:streamId/attachments", handler.WithOAuthUserStream(factory, handler.GetAttachmentsExportCollection))
	e.HEAD("/@:userId/export/emissary-stream/:streamId/attachments", handler.WithOAuthUserStream(factory, handler.GetAttachmentsExportCollection))
	e.GET("/@:userId/export/emissary-stream/:streamId/attachments/:attachmentId", handler.WithOAuthUserStream(factory, handler.GetAttachmentsExportDocument))
	e.HEAD("/@:userId/export/emissary-stream/:streamId/attachments/:attachmentId", handler.WithOAuthUserStream(factory, handler.GetAttachmentsExportDocument))
	// GET only: ServeOriginal copies the whole file, so a HEAD here would read it just to discard it
	e.GET("/@:userId/export/emissary-stream/:streamId/attachments/:attachmentId/original", handler.WithOAuthUserStream(factory, handler.GetAttachmentsExportOriginal))
	e.HEAD("/@:userId/export/emissary-stream/:streamId/attachments/:attachmentId/original", refuseHead)

	// ActivityPub Routes for Users
	e.GET("/@:userId/pub", handler.WithUser(factory, handler.GetOutbox))
	e.HEAD("/@:userId/pub", handler.WithUser(factory, handler.GetOutbox))
	e.GET("/@:userId/pub/circles/:circleId", handler.WithUser(factory, ap_user.GetCircle))
	e.HEAD("/@:userId/pub/circles/:circleId", handler.WithUser(factory, ap_user.GetCircle))
	e.GET("/@:userId/pub/collections/:collectionId", handler.WithActorAndUser(factory, ap_user.GetCollection))
	e.HEAD("/@:userId/pub/collections/:collectionId", handler.WithActorAndUser(factory, ap_user.GetCollection))
	e.GET("/@:userId/pub/featured", handler.WithUser(factory, ap_user.GetFeaturedCollection))
	e.HEAD("/@:userId/pub/featured", handler.WithUser(factory, ap_user.GetFeaturedCollection))
	e.GET("/@:userId/pub/followers", handler.WithUser(factory, ap_user.GetFollowersCollection))
	e.HEAD("/@:userId/pub/followers", handler.WithUser(factory, ap_user.GetFollowersCollection))
	e.GET("/@:userId/pub/following", handler.WithUser(factory, ap_user.GetFollowingCollection))
	e.HEAD("/@:userId/pub/following", handler.WithUser(factory, ap_user.GetFollowingCollection))
	e.GET("/@:userId/pub/following/:followingId", handler.WithUser(factory, ap_user.GetFollowingRecord))
	e.HEAD("/@:userId/pub/following/:followingId", handler.WithUser(factory, ap_user.GetFollowingRecord))
	e.GET("/@:userId/pub/inbox", handler.WithAuthenticatedUser(factory, ap_user.GetInboxCollection))
	e.HEAD("/@:userId/pub/inbox", handler.WithAuthenticatedUser(factory, ap_user.GetInboxCollection))
	e.GET("/@:userId/pub/inbox/direct-messages", handler.WithAuthenticatedUser(factory, ap_user.GetInboxCollection_DirectMessages))
	e.HEAD("/@:userId/pub/inbox/direct-messages", handler.WithAuthenticatedUser(factory, ap_user.GetInboxCollection_DirectMessages))
	e.GET("/@:userId/pub/inbox/direct-messages/mls", handler.WithAuthenticatedUser(factory, ap_user.GetInboxCollection_DirectMessages_MLS))
	e.HEAD("/@:userId/pub/inbox/direct-messages/mls", handler.WithAuthenticatedUser(factory, ap_user.GetInboxCollection_DirectMessages_MLS))
	e.POST("/@:userId/pub/inbox", handler.WithUser(factory, ap_user.PostInbox))
	e.GET("/@:userId/pub/keyPackages", handler.WithUser(factory, ap_user.GetKeyPackageCollection))
	e.HEAD("/@:userId/pub/keyPackages", handler.WithUser(factory, ap_user.GetKeyPackageCollection))
	e.GET("/@:userId/pub/keyPackages/:keyPackageId", handler.WithUser(factory, ap_user.GetKeyPackageRecord))
	e.HEAD("/@:userId/pub/keyPackages/:keyPackageId", handler.WithUser(factory, ap_user.GetKeyPackageRecord))
	e.GET("/@:userId/pub/objects", handler.WithUser(factory, ap_user.GetObjectsCollection))
	e.HEAD("/@:userId/pub/objects", handler.WithUser(factory, ap_user.GetObjectsCollection))
	e.GET("/@:userId/pub/objects/:objectId", handler.WithActor(factory, ap_user.GetObject))
	e.HEAD("/@:userId/pub/objects/:objectId", handler.WithActor(factory, ap_user.GetObject))
	e.GET("/@:userId/pub/outbox", handler.WithUser(factory, ap_user.GetOutboxCollection))
	e.HEAD("/@:userId/pub/outbox", handler.WithUser(factory, ap_user.GetOutboxCollection))
	e.POST("/@:userId/pub/outbox", handler.WithAuthenticatedUser(factory, ap_user.PostOutbox))
	e.GET("/@:userId/pub/outbox/:messageId", handler.WithUser(factory, ap_user.GetOutboxActivity))
	e.HEAD("/@:userId/pub/outbox/:messageId", handler.WithUser(factory, ap_user.GetOutboxActivity))

	// Removed these routes for now...
	// e.GET("/@:userId/pub/disliked", handler.WithUser(factory, ap_user.GetResponseCollection))
	// e.GET("/@:userId/pub/disliked/:response", handler.WithUser(factory, ap_user.GetResponse))
	// e.GET("/@:userId/pub/liked", handler.WithUser(factory, ap_user.GetResponseCollection))
	// e.GET("/@:userId/pub/liked/:response", handler.WithUser(factory, ap_user.GetResponse))

	// Domain Admin Pages
	e.GET("/admin", handler.RedirectTo("/admin/domain/index"))
	e.HEAD("/admin", handler.RedirectTo("/admin/domain/index"))
	e.GET("/admin/:param1", handler.WithOwner(factory, handler.GetAdmin))
	e.HEAD("/admin/:param1", handler.WithOwner(factory, handler.GetAdmin))
	e.POST("/admin/:param1", handler.WithOwner(factory, handler.PostAdmin))
	e.GET("/admin/:param1/:param2", handler.WithOwner(factory, handler.GetAdmin))
	e.HEAD("/admin/:param1/:param2", handler.WithOwner(factory, handler.GetAdmin))
	e.POST("/admin/:param1/:param2", handler.WithOwner(factory, handler.PostAdmin))
	e.GET("/admin/:param1/:param2/:param3", handler.WithOwner(factory, handler.GetAdmin))
	e.HEAD("/admin/:param1/:param2/:param3", handler.WithOwner(factory, handler.GetAdmin))
	e.POST("/admin/:param1/:param2/:param3", handler.WithOwner(factory, handler.PostAdmin))
	e.POST("/admin/reindex-activitystream-cache", handler.WithOwner(factory, handler.ReIndexActivityStreamCache))
	e.POST("/admin/search-index/rebuild", handler.WithOwner(factory, handler.PostSearchIndexRebuild))
	e.POST("/admin/reindex-replies", handler.WithOwner(factory, handler.ReindexReplies))

	// Startup Wizard
	e.GET("/startup", handler.WithOwner(factory, handler.GetStartup))
	e.HEAD("/startup", handler.WithOwner(factory, handler.GetStartup))
	e.GET("/startup/:action", handler.WithOwner(factory, handler.GetStartup))
	e.HEAD("/startup/:action", handler.WithOwner(factory, handler.GetStartup))
	e.POST("/startup", handler.WithOwner(factory, handler.PostStartup))
	e.POST("/startup/:action", handler.WithOwner(factory, handler.PostStartup))

	// OAuth Client Connections
	e.GET("/oauth/metadata", handler.WithFactory(factory, handler.GetOAuthClientMetadata))
	e.HEAD("/oauth/metadata", handler.WithFactory(factory, handler.GetOAuthClientMetadata))
	e.GET("/oauth/clients/:provider", handler.WithOwner(factory, handler.GetOAuth))
	e.HEAD("/oauth/clients/:provider", handler.WithOwner(factory, handler.GetOAuth))
	// GET only: the callback exchanges its one-time code, and AllowCSR special-cases GET alone
	e.GET("/oauth/clients/:provider/callback", handler.WithOwner(factory, handler.GetOAuthCallback), mw.AllowCSR)
	e.HEAD("/oauth/clients/:provider/callback", refuseHead)
	e.GET("/oauth/clients/import/callback", handler.WithAuthenticatedUser(factory, handler.GetOAuthImportCallback))
	e.HEAD("/oauth/clients/import/callback", handler.WithAuthenticatedUser(factory, handler.GetOAuthImportCallback))
	e.GET("/oauth/clients/redirect", handler.WithOwner(factory, handler.OAuthRedirect))
	e.HEAD("/oauth/clients/redirect", handler.WithOwner(factory, handler.OAuthRedirect))

	// OAuth Server
	e.GET("/oauth/authorize", handler.WithAuthenticatedUser(factory, handler.GetOAuthAuthorization))
	e.HEAD("/oauth/authorize", handler.WithAuthenticatedUser(factory, handler.GetOAuthAuthorization))
	e.POST("/oauth/authorize", handler.RouteOAuthAuthorization(
		handler.WithFactory(factory, handler.PostOAuthAuthorizationRedemption),
		handler.WithAuthenticatedUser(factory, handler.PostOAuthAuthorization),
	))
	e.POST("/oauth/token", handler.WithFactory(factory, handler.PostOAuthToken))
	e.POST("/oauth/revoke", handler.WithFactory(factory, handler.PostOAuthRevoke))

	// Mastodon API, which toot-echo registers with GET routes alone
	registerWithHEAD(e, func() {
		tootecho.Register(e, handler.Mastodon(factory), handler.MastodonHost(factory))
	})
}

// refuseHead answers 405 Method Not Allowed, naming GET as the method this route serves.
func refuseHead(ctx echo.Context) error {
	ctx.Response().Header().Set(echo.HeaderAllow, "OPTIONS, GET") // RFC 9110 s15.5.6 requires Allow on a 405
	return echo.ErrMethodNotAllowed
}

// registerWithHEAD runs register, then adds a HEAD route beside every GET route it added, with the
// same handler and middleware.
func registerWithHEAD(e *echo.Echo, register func()) {

	// Note each GET route as it is added
	type getRoute struct {
		path       string
		handler    echo.HandlerFunc
		middleware []echo.MiddlewareFunc
	}

	added := make([]getRoute, 0)
	previous := e.OnAddRouteHandler

	e.OnAddRouteHandler = func(host string, route echo.Route, handler echo.HandlerFunc, middleware []echo.MiddlewareFunc) {

		if route.Method == http.MethodGet {
			added = append(added, getRoute{path: route.Path, handler: handler, middleware: middleware})
		}

		if previous != nil {
			previous(host, route, handler, middleware)
		}
	}

	// Run the registration, then put back whatever hook was there before
	register()
	e.OnAddRouteHandler = previous

	// Answer HEAD wherever GET was added (RFC 9110 s9.3.2), because Echo never derives one
	for _, route := range added {
		e.HEAD(route.path, route.handler, route.middleware...)
	}
}

/******************************************
 * Start HTTP/HTTPS Servers
 ******************************************/

// startHTTPS starts the HTTPS server using Let's Encrypt SSL certificates.
// If the configured port is not available, it will wait one second and retry until it is
func startHTTPS(factory server.ConfigProvider, e *echo.Echo, options ...config.Option) {

	// Get and modify the configuration
	config := factory.Config()
	config.With(options...)

	// If HTTPS is configured, then try to start an HTTPS server
	if portString, ok := config.HTTPSPortString(); ok {

		// RULE: We need AT LEAST ONE non-local domain before binding the TLS port, because a
		// server with nothing to certify has no business holding :443.
		//
		// This check is still a BOOT-TIME gate, and deliberately so: binding :443 unconditionally
		// would make every developer running with the default config fail on a privileged port.
		// The consequence is that a server whose FIRST non-local domain is added at runtime still
		// needs a restart to serve HTTPS.  Every domain added AFTER that is picked up live, by the
		// host policy below.
		if len(slice.Filter(config.DomainNames(), uri.NotLocalHostname)) == 0 {
			fmt.Println("Skipping HTTPS server because there are no non-local domains.")
			fmt.Println("Add a non-local domain and restart the server to enable HTTPS.")
			return
		}

		// Initialize Let's Encrypt autocert for TLS certificates.
		//
		// RULE: HostPolicy and Cache read the LIVE configuration on every use -- see
		// server.CertificateHosts and server.CertificateCache.  The Manager itself is built once
		// and lives for the whole process, so anything captured here by value is frozen until the
		// next restart.  Email is exactly that: autocert reads it once, when it registers the
		// ACME account, and never again (BUG-137).
		e.AutoTLSManager = autocert.Manager{
			HostPolicy: server.NewCertificateHosts(factory).HostPolicy,
			Cache:      server.NewCertificateCache(factory),
			Prompt:     autocert.AcceptTOS,
			Email:      config.AdminEmail,
		}

		fmt.Println("Starting HTTPS server on port " + portString + ".")

		for {
			if err := e.StartAutoTLS(portString); err != nil {
				// Bind failures print unconditionally: a silently-retrying server reads as a hang
				fmt.Println("ERROR: Unable to start HTTPS server: " + err.Error())
				time.Sleep(1 * time.Second)
			}
		}
	}

	fmt.Println("NO HTTPS PORT CONFIGURED. Skipping HTTPS server.")
}

// startHTTP starts the HTTP server.
// If the configured port is not available, it will wait one second and retry until it is
func startHTTP(factory server.ConfigProvider, e *echo.Echo, options ...config.Option) {

	// Get and modify the configuration
	config := factory.Config()
	config.With(options...)

	if portString, ok := config.HTTPPortString(); ok {

		fmt.Println("Starting HTTP server on port " + portString + ".")

		for {
			if err := e.Start(portString); err != nil {
				// Bind failures print unconditionally: a silently-retrying server reads as a hang
				fmt.Println("ERROR: Unable to start HTTP server: " + err.Error())
				time.Sleep(1 * time.Second)
			}
		}
	}

	fmt.Println("NO HTTP PORT CONFIGURED. Skipping HTTP server")
}

/******************************************
 * Additional Helper Functions
 ******************************************/

// openLocalhostBrowser opens a browser window to the localhost URL
// IF the server is configured to run on HTTP or HTTPS
func openLocalhostBrowser(factory server.ConfigProvider, options ...config.Option) {

	// Get and modify the configuration
	config := factory.Config()
	config.With(options...)

	portString, ok := config.HTTPPortString()

	// RULE: The setup tool is unreachable without an HTTP port, so there is nothing to open
	if !ok {
		fmt.Println("ERROR: Unable to open setup tool because no HTTP port is configured.")
		os.Exit(0)
	}

	// Give the server a moment to begin listening before the browser knocks
	time.Sleep(500 * time.Millisecond)

	if err := browser.OpenURL("http://localhost" + portString + "/"); err != nil {
		log.Debug().Err(err).Msg("Unable to open setup tool browser window. Visit http://localhost" + portString + "/ in your web browser to edit Emissary settings")
	}
}

// gracefulShutdown listens for a SIGINT signal, then shuts down the server gracefully
func gracefulShutdown(e *echo.Echo) {

	// Get a cancellation context with a 5 second timeout
	// https://echo.labstack.com/docs/cookbook/graceful-shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Try to shut down the server
	if err := e.Shutdown(ctx); err != nil {
		e.Logger.Fatal(err)
	}
}

// errorHandler is a custom error handler that returns a JSON error message to the client
func errorHandler(err error, ctx echo.Context) {

	const location = "server.errorHandler"

	// RULE: An error can reach this handler more than once (a middleware that handles errors passes
	// it on too). Once a response has been sent, a second body would corrupt it, so stop here.
	if ctx.Response().Committed {
		return
	}

	// Special handling of permisssion errors
	request := ctx.Request()

	// RULE: If the client disconnected, then there is nobody to respond to, and the
	// error is just noise (HTMX aborts in-flight requests when the user navigates).
	// Log quietly and move on.
	if request.Context().Err() != nil {
		// The cause and the handler's own error tell a dropped connection from a server-side cancel
		log.Debug().Err(err).AnErr("cause", context.Cause(request.Context())).Str("url", reportedURL(ctx)).Msg("Request canceled by client")
		return
	}

	// RULE: Echo reports routing failures — 404 Not Found and 405 Method Not Allowed
	// (the latter covers unsupported methods like PUT/PATCH, and TRACE, which Echo
	// never registers) — using its own *echo.HTTPError type. derp does not recognize
	// that type, so left alone its status code would be lost and reported as a generic
	// 500. Translate it into a derp error carrying Echo's status code, so the correct
	// 4xx (and the Allow header Echo already set for 405s) reaches the client.
	var httpError *echo.HTTPError
	if errors.As(err, &httpError) {
		err = derp.Wrap(err, location, http.StatusText(httpError.Code), derp.WithCode(httpError.Code))
	}

	// Forward "Unauthorized" requests to the signin page
	if derp.IsUnauthorized((err)) {

		// Special case for ActivityPub requests: Just display the status code and JSON-LD error
		if handleActivityPubError(ctx, err) {
			return
		}

		// RULE: A signed request is a machine, so it gets the status code rather than a redirect.
		// Only a browser can act on /signin, and a peer whose signature was just refused would read
		// the 303 as "your request worked" -- re-hiding the failure that the refusal exists to
		// surface. The Accept header cannot be relied on to tell them apart here: a peer with a
		// misconfigured Accept is exactly the population being diagnosed. (BUG-20)
		if sigs.HasSignature(request) {
			_ = ctx.String(derp.ErrorCode(err), derp.Message(err))
			return
		}

		// RULE: The JSON API (Mastodon-compatible and otherwise) is a machine too. An OAuth client
		// needs the real 401 and a JSON body to know its bearer token expired and refresh it; a 303
		// to the HTML /signin page is something it cannot parse, and its decoder fails on the HTML.
		if strings.HasPrefix(request.URL.Path, "/api/") {
			_ = ctx.JSON(derp.ErrorCode(err), mapof.Any{"error": apiErrorMessage(err)})
			return
		}

		// Otherwise, forward the user to the signin page
		requestURL := request.URL

		if currentPath := requestURL.Path; currentPath != "/signin" {
			nextPage := requestURL.String()
			_ = ctx.Redirect(http.StatusSeeOther, "/signin?next="+url.QueryEscape(nextPage))
			return
		}

		_ = ctx.String(derp.ErrorCode(err), derp.Message(err))
		return
	}

	// Write the error to the console (on production and local domains)
	// RULE: Echo's own routing failures are not defects. Dome already logs every 404 and 405
	// to the DigitalDome collection, so they stay out of the ErrorLog.
	if !isRoutingError(err) {
		derp.Report(
			derp.Wrap(
				err,
				location,
				"Generating web page",
				"url: "+reportedURL(ctx),
				"method: "+request.Method,

				// RULE: redact before reporting. derp stores details verbatim, and this
				// report reaches the console AND the durable ErrorLog collection, so a raw
				// header block publishes the caller's session cookie and bearer token.
				redact.Header(request.Header),
			),
		)
	}

	// RULE: Mastodon clients show the "error" text of a JSON body, and fall back to a generic
	// failure for anything else, so every JSON API error answers in that shape
	if strings.HasPrefix(request.URL.Path, "/api/") {
		_ = ctx.JSON(derp.ErrorCode(err), mapof.Any{"error": apiErrorMessage(err)})
		return
	}

	// If this is a local request, then show developers a full error dump
	// X-Forwarded-Host is not needed here because this is for development only.
	if uri.IsLocalHostname(request.Host) {
		_ = ctx.JSONPretty(derp.ErrorCode(err), err, "  ")
		return
	}

	// Special case for ActivityPub requests: Just display the status code and JSON-LD error
	if handleActivityPubError(ctx, err) {
		return
	}

	// Fall through to general error handler that only returns the error code and message
	_ = ctx.String(derp.ErrorCode(err), visitorErrorMessage(err))
}

// reportedURL returns the request URL for an error report or log line, with every query
// value and every credential in the path redacted
func reportedURL(ctx echo.Context) string {

	// The path is replaced before redact.URL sees it, because redact.URL keeps a path as it is
	request := ctx.Request()
	value := url.URL{Path: reportedPath(ctx), RawQuery: request.URL.RawQuery}

	return uri.PrependProtocol(request.Host) + redact.URL(&value)
}

// apiErrorMessage returns the text an API client is shown for an error: the original message for a
// 4xx, and a generic one for a server failure, whose details stay in the error log
func apiErrorMessage(err error) string {

	if derp.ErrorCode(err) >= http.StatusInternalServerError {
		return http.StatusText(http.StatusInternalServerError)
	}

	return derp.RootMessage(err)
}

// visitorErrorMessage returns the text a web visitor or remote server is shown for an error: the
// message for a 4xx, and only the status text for a server failure, whose details stay in the error log
func visitorErrorMessage(err error) string {

	if code := derp.ErrorCode(err); code >= http.StatusInternalServerError {
		return http.StatusText(code)
	}

	return derp.Message(err)
}

// handleActivityPubError displays a simple JSON error message for ActivityPub requests
// (instead of an HTML result)
func handleActivityPubError(ctx echo.Context, err error) bool {

	// If this is not an ActivityPub request, then don't handle it here.
	if hannibal.NotActivityPubRequest(ctx.Request()) {
		return false
	}

	result := mapof.Any{
		"statusCode": derp.ErrorCode(err),
		"message":    visitorErrorMessage(err),
	}

	_ = ctx.JSON(derp.ErrorCode(err), result)
	return true
}

// isRoutingError returns TRUE if Echo's router rejected the request: no route matched
// the path, or the route does not serve the request's method.
func isRoutingError(err error) bool {
	return errors.Is(err, echo.ErrNotFound) || errors.Is(err, echo.ErrMethodNotAllowed)
}

// reportedPath returns the request path, or the route's pattern when a path parameter carries a credential
func reportedPath(ctx echo.Context) string {

	// RULE: A link that signs someone in or authorizes a webhook is never stored in a log (BUG-006027)
	for _, name := range ctx.ParamNames() {
		if isCredentialParam(name) {
			return ctx.Path()
		}
	}

	return ctx.Request().URL.Path
}

// isCredentialParam returns TRUE if a route's path parameter carries a credential
func isCredentialParam(name string) bool {

	switch name {
	case "jwt", "token":
		return true
	}

	return false
}
