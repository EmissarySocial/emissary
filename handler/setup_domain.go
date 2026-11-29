package handler

import (
	_ "embed" // for the //go:embed directive below
	"net/http"
	"time"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/labstack/echo/v4"
)

// smtpTestTimeout bounds the SMTP connectivity check run when a domain is saved, so an unreachable
// mail server fails in seconds instead of hanging the setup request.
const smtpTestTimeout = 10 * time.Second

// SetupDomainGet displays the form for creating/editing a domain.
func SetupDomainGet(factory *server.SetupFactory) echo.HandlerFunc {

	const location = "handler.SetupDomainGet"

	return func(ctx echo.Context) error {

		// RULE: This endpoint serves a bare htmx fragment. Rendered standalone (a direct
		// navigation) it is a scriptless page whose Save button falls back to a native
		// form submit (BUG-109), so non-htmx requests are sent to the parent page instead.
		if !isHTMXRequest(ctx) {
			return ctx.Redirect(http.StatusSeeOther, "/domains")
		}

		domainID := ctx.Param("domain")

		domain, err := factory.FindDomain(domainID)

		if err != nil {
			return derp.Wrap(err, location, "Loading configuration", domainID)
		}

		header := "Edit Domain"

		if domainID == "new" {
			header = "Add a Domain"
		}

		domainEditForm := setupDomainForm(header)

		s := schema.New(config.DomainSchema())

		formHTML, err := form.Editor(s, domainEditForm, &domain, nil)

		if err != nil {
			return derp.Wrap(err, location, "Generating form")
		}

		result := build.WrapModalForm(ctx.Response(), "/domains/"+domain.DomainID, formHTML, domainEditForm.Encoding())

		return ctx.HTML(200, result)
	}
}

// SetupDomainPost updates/creates a domain
func SetupDomainPost(serverFactory *server.SetupFactory) echo.HandlerFunc {

	const location = "handler.SetupDomainPost"

	return func(ctx echo.Context) error {

		domainID := ctx.Param("domain")

		// Try to load the existing domain.  If it does not exist, then create a new one.
		domain, _ := serverFactory.FindDomain(domainID)

		// RULE: Heal domains that have no master key.  Domains declared directly in a config
		// file skip NewDomain(), so they can arrive here without one; generate a key now so
		// this save persists it.  The key is deliberately not settable through the form (BUG-110).
		if domain.MasterKey == "" {
			domain.MasterKey = config.NewMasterKey()
		}

		input := mapof.Any{}

		// These wrap messages are user-facing: WrapInlineError displays the OUTERMOST message
		// of a non-validation chain, so they must read as sentences, not pipeline labels.
		if err := (&echo.DefaultBinder{}).BindBody(ctx, &input); err != nil {
			return build.WrapInlineError(ctx.Response(), derp.Wrap(err, location, "Unable to read the submitted form"))
		}

		// Update the domain configuration and save it to the domain storage (db/file/etc)
		s := schema.New(config.DomainSchema())

		if err := s.SetAll(&domain, input); err != nil {
			return build.WrapInlineError(ctx.Response(), derp.Wrap(err, location, "One or more settings could not be saved"))
		}

		if _, err := s.Validate(&domain); err != nil {
			return build.WrapInlineError(ctx.Response(), derp.Wrap(err, location, "Validating config values"))
		}

		// Fail fast if the database is unreachable, so we don't hang on the driver's default
		// timeout or leave a broken domain persisted in the configuration file.  The error is
		// surfaced directly (not re-wrapped) so its specific, actionable message reaches the user.
		if err := serverFactory.TestConnection(domain); err != nil {
			return build.WrapInlineError(ctx.Response(), err)
		}

		// Verify the mail server is actually reachable (and the credentials work) before persisting,
		// so a typo'd host, wrong port, bad password, or mismatched TLS setting is caught HERE -- not
		// silently, the first time a member needs a password reset.  An unconfigured (empty) SMTP block
		// is allowed; TestConnection treats it as a no-op success.
		if err := domain.SMTPConnection.TestConnection(smtpTestTimeout); err != nil {
			return build.WrapInlineError(ctx.Response(), err)
		}

		// The error is surfaced directly (not re-wrapped) so actionable messages -- like
		// "configure the ActivityPub Cache first" -- reach the user.
		if err := serverFactory.PutDomain(domain); err != nil {
			return build.WrapInlineError(ctx.Response(), err)
		}

		build.CloseModal(ctx)
		build.RefreshPage(ctx)
		return ctx.NoContent(http.StatusOK)
	}
}

// SetupDomainDelete deletes a domain from the configuration
func SetupDomainDelete(factory *server.SetupFactory) echo.HandlerFunc {
	return func(ctx echo.Context) error {

		// Get the domain ID
		domainID := ctx.Param("domain")

		// Unsubscribe from relays while the domain can still sign, or they keep sending it posts
		unsubscribeDomainRelays(factory, domainID)

		// Delete the domain
		if err := factory.DeleteDomain(domainID); err != nil {
			return derp.Wrap(err, "handler.SetupDomainDelete", "Deleting domain")
		}

		// Close the modal and return OK
		build.RefreshPage(ctx)
		return ctx.NoContent(http.StatusOK)
	}
}

// unsubscribeDomainRelays sends an Undo to every relay the domain is subscribed to.  It is
// best-effort: a domain that cannot be reached is reported, and is still deleted.
func unsubscribeDomainRelays(factory *server.SetupFactory, domainID string) {

	const location = "handler.unsubscribeDomainRelays"

	domainConfig, err := factory.FindDomain(domainID)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Finding domain", domainID))
		return
	}

	domainFactory, err := factory.ByHostname(domainConfig.Hostname)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Loading domain", domainConfig.Hostname))
		return
	}

	session, cancel, err := domainFactory.Session(time.Minute)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Opening database session", domainConfig.Hostname))
		return
	}

	defer cancel()

	domainFactory.Relay().UnsubscribeAll(session)
}

// SetupDomainSigninPost signs you in to the requested domain as an administrator
func SetupDomainSigninPost(serverFactory *server.SetupFactory) echo.HandlerFunc {

	const location = "handler.SetupDomainSigninPost"

	return func(ctx echo.Context) error {

		// Get the domain config requested in the URL (by index)
		domain, err := serverFactory.FindDomain(ctx.Param("domain"))

		if err != nil {
			return derp.Wrap(err, location, "Loading configuration")
		}

		// Get the real factory for this domain
		factory, err := serverFactory.ByHostname(domain.Hostname)

		if err != nil {
			return derp.Wrap(err, location, "Loading Domain")
		}

		// Create a new database session
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return derp.Wrap(err, location, "Opening database session")
		}

		defer cancel()

		// Create a fake "User" record for the system administrator and sign in
		administrator := model.NewUser()
		administrator.DisplayName = "Server Administrator"
		administrator.IsOwner = true

		// Sign the Administrator into the system
		if err := factory.Steranko(session).SigninUser(ctx, &administrator); err != nil {
			return derp.Wrap(err, location, "Signing in administrator")
		}

		// Redirect to the admin page of this domain
		return ctx.Redirect(http.StatusTemporaryRedirect, "//"+domain.Hostname+"/startup")
	}
}

// setupDomainForm returns the form definition used to create and edit a Domain
func setupDomainForm(header string) form.Element {
	return form.Element{
		Type:  "layout-tabs",
		Label: header,
		Children: []form.Element{{
			Label: "Domain",
			Type:  "layout-vertical",
			Children: []form.Element{{
				Type:        "text",
				Path:        "label",
				Label:       "Label",
				Description: "Admin-friendly label for this domain",
			}, {
				Type:        "text",
				Path:        "hostname",
				Label:       "Hostname",
				Description: "Complete domain name (but no https:// or trailing slashes)",
			}, {
				Type:        "text",
				Path:        "connectString",
				Label:       "MongoDB Connection String",
				Description: "Should look like: mongodb://127.0.0.1:27017/?directConnection=true&replicaSet=rs0",
			}, {
				Type:        "text",
				Path:        "databaseName",
				Label:       "MongoDB Database Name",
				Description: "Name of the database to use on the server",
			}},
		}, {
			Label: "Account Owner",
			Type:  "layout-vertical",
			Children: []form.Element{
				{
					Type:  "text",
					Path:  "owner.displayName",
					Label: "Name",
				},
				{
					Type:        "text",
					Path:        "owner.username",
					Label:       "Username",
					Description: "The username for this account",
				},
				{
					Type:        "text",
					Path:        "owner.emailAddress",
					Label:       "Email Address",
					Description: "A welcome email will be sent to this address",
				},
				{
					Type:  "text",
					Path:  "owner.phoneNumber",
					Label: "Phone Number",
				},
				{
					Type:  "textarea",
					Path:  "owner.mailingAddress",
					Label: "Mailing Address",
					Options: mapof.Template{
						"rows": "3",
					},
				},
			},
		}, {
			Label: "SMTP Setup",
			Type:  "layout-vertical",
			Children: []form.Element{{
				Type:  "text",
				Path:  "smtp.hostname",
				Label: "Hostname",
			}, {
				Type:  "text",
				Path:  "smtp.username",
				Label: "Username",
			}, {
				Type:  "text",
				Path:  "smtp.password",
				Label: "Password",
			}, {
				Type:  "text",
				Path:  "smtp.port",
				Label: "Port",
			}, {
				Type:  "toggle",
				Path:  "smtp.tls",
				Label: "Use TLS?",
			}},
		}},
	}
}
