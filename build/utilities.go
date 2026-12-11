package build

import (
	"bytes"
	stdhtml "html"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/html"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/first"
	"github.com/benpate/rosetta/list"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// WrapInlineSuccess sends a confirmation message to the #htmx-response-message element
func WrapInlineSuccess(response http.ResponseWriter, message any) error {

	// Content-Type must be explicit: Go's sniffer doesn't recognize `<span` as HTML, so an
	// unlabeled fragment goes out as text/plain and renders as raw markup anywhere the
	// browser shows the response directly (e.g. a non-htmx form submit on the setup console).
	response.Header().Set("Content-Type", "text/html; charset=utf-8")
	response.Header().Set("HX-Reswap", "innerHTML")
	response.Header().Set("HX-Retarget", "#htmx-response-message")
	response.WriteHeader(http.StatusOK)

	// Escape the message: this span is swapped into the page as raw HTML.
	escaped := stdhtml.EscapeString(convert.String(message))

	if _, err := response.Write([]byte(`<span class="text-green">` + escaped + `</span>`)); err != nil {
		return derp.Wrap(err, "build.WrapInlineSuccess", "Writing response. This should never happen", message)
	}

	return nil
}

// WrapInlineError sends an error message to the #htmx-response-message element
func WrapInlineError(response http.ResponseWriter, err error) error {

	derp.Report(err)

	// Content-Type must be explicit: Go's sniffer doesn't recognize `<span` as HTML, so an
	// unlabeled fragment goes out as text/plain and renders as raw markup anywhere the
	// browser shows the response directly (BUG-109's headline symptom).
	response.Header().Set("Content-Type", "text/html; charset=utf-8")
	response.Header().Set("HX-Reswap", "innerHTML")
	response.Header().Set("HX-Retarget", "#htmx-response-message")
	response.WriteHeader(http.StatusOK)

	// Escape the message: error text can echo fragments of remote/user input, and this span
	// is swapped into the page as raw HTML.
	message := stdhtml.EscapeString(inlineErrorMessage(err))

	if _, writeError := response.Write([]byte(`<span class="text-red">` + message + `</span>`)); writeError != nil {
		return derp.Wrap(writeError, "build.WrapInlineError", "Writing response", err)
	}

	return nil
}

// inlineErrorMessage returns the user-facing text for an error shown inline in a form.
func inlineErrorMessage(err error) string {

	// RULE: A validation (422) chain always terminates in a message written for a human --
	// the wrappers above it ("Saving model object", "Executing steps for child") are for the
	// error log, so hoist the root message past them.
	if derp.IsValidation(err) {
		return derp.RootMessage(err)
	}

	// Any other error is the opposite shape: its root is internals (a database or network
	// failure), and the outermost message is the presentable one.
	return derp.Message(err)
}

// modalSwap is the HX-Reswap value for every modal; transition:true lets the window animate between sizes
const modalSwap = "innerHTML transition:true"

// WrapModal wraps the provided content in a modal window, and sets the htmx headers that display it
func WrapModal(response http.ResponseWriter, content string, options ...string) string {

	// These three headers make it a modal
	header := response.Header()
	header.Set("HX-Retarget", "aside")
	header.Set("HX-Reswap", modalSwap)
	header.Set("HX-Push-Url", "false")

	optionMap := parseOptions(options...)

	// Build the HTML
	b := html.New()

	// Modal Wrapper
	b.Div().ID("modal").Script("install Modal").Data("hx-swap", "none")
	b.Div().ID("modal-underlay").Close()
	b.Div().ID("modal-window").Class(optionMap.GetString("class")).EndBracket() // this is needed because we're embedding foreign content below.

	// Contents
	b.Grow(len(content))
	b.WriteString(content) // #nosec G104 -- html.Builder embeds *strings.Builder, whose WriteString is documented to always return a nil error

	// Done
	b.CloseAll()

	return b.String()
}

// WrapModalWithCloseButton wraps the provided content in a modal window that has its own close button
func WrapModalWithCloseButton(response http.ResponseWriter, content string, options ...string) string {
	b := html.New()

	b.Div()
	b.Button().Script("on click trigger closeModal").InnerText("Close Window")

	return WrapModal(response, content+b.String())
}

// WrapTooltip wraps the provided content in a tooltip, and sets the htmx headers that display it
func WrapTooltip(response http.ResponseWriter, content string) string {

	// These headers make it a modal
	header := response.Header()
	header.Set("HX-Reswap", "beforeend")
	header.Set("HX-Push-Url", "false")

	b := html.New()

	b.Span().ID("tooltip").Script("install tooltip").EndBracket()
	b.WriteString(content) // #nosec G104 -- html.Builder embeds *strings.Builder, whose WriteString is documented to always return a nil error
	b.CloseAll()

	return b.String()
}

// WrapForm wraps the provided content in a form that posts back to the named endpoint
func WrapForm(endpoint string, content string, encoding string, options ...string) string {

	optionMap := parseOptions(options...)

	// Allow options to override the endpoint
	if optionEndpoint := optionMap.GetString("endpoint"); optionEndpoint != "" {
		endpoint = optionEndpoint
	}

	b := html.New()

	// Form Wrapper
	b.Form("post", "").
		ID(optionMap.GetString("id")).
		Attr("hx-post", endpoint).
		Attr("hx-swap", "none").
		Attr("hx-push-url", "false").
		Attr("hx-encoding", encoding).
		Attr("hx-trigger", "submit").
		Script("init send checkFormRules(changed:me as Values)").
		EndBracket()

	// Contents
	b.Grow(len(content))
	b.WriteString(content) // #nosec G104 -- html.Builder embeds *strings.Builder, whose WriteString is documented to always return a nil error

	// Controls
	b.Div().Class("flex-row", "flex-align-center")
	b.Div().Class("flex-grow")
	{
		// Show the submit button
		if submitButton := optionMap.GetString("submit-button"); submitButton != "hide" {
			submitLabel := first.String(optionMap.GetString("submit-label"), "Save Changes")
			b.Button().Type("submit").ID("inline-save-button").Class("primary").TabIndex("0").Script("install SaveButton").InnerText(submitLabel).Close()
		} else {
			b.Button().Type("submit").Class("hide").Close()
		}

		// Show the cancel button
		if cancelButton := optionMap.GetString("cancel-button"); cancelButton != "hide" {

			cancelLabel := first.String(optionMap.GetString("cancel-label"), "Cancel")

			if cancelHref := first.String(optionMap.GetString("cancel-href"), ""); cancelHref != "" {
				b.Space()
				b.A(cancelHref).Class("button").InnerText(cancelLabel).Close()
				b.Space()

			} else {
				b.Space()
				b.Button().Type("button").Script("on click trigger closeModal").TabIndex("0").InnerText(cancelLabel).Close()
				b.Space()
			}
		}

		b.Span().ID("htmx-response-message").Script("on submit from closest <form/> set my innerHTML to ''").Close()
	}
	b.Close()

	if deleteURL := optionMap.GetString("delete"); deleteURL != "" {
		deleteLabel := first.String(optionMap.GetString("delete-label"), "Delete")
		b.Div()
		b.Span().Class("text-red").Role("button").Attr("hx-get", deleteURL).Attr("hx-push-url", "false").InnerText(deleteLabel).Close()
		b.Close()
	}

	if nextURL := optionMap.GetString("next"); nextURL != "" {
		nextLabel := first.String(optionMap.GetString("next-label"), "Next")
		b.Div()
		b.A(nextURL).InnerHTML(nextLabel).Close()
		b.Close()
	}

	// Done
	b.CloseAll()

	return b.String()
}

// WrapModalForm wraps the provided content in a form, inside a modal window
func WrapModalForm(response http.ResponseWriter, endpoint string, content string, encoding string, options ...string) string {
	return WrapModal(response, WrapForm(endpoint, content, encoding, options...), options...)
}

// CloseModal sets Response header to close a modal on the client and optionally forward to a new location.
func CloseModal(ctx echo.Context) {
	ctx.Response().Header().Set("HX-Trigger", `{"closeModal":"", "refreshPage": ""}`)
}

// RefreshPage sets the response headers that tell htmx to reload the current page
func RefreshPage(ctx echo.Context) {
	header := ctx.Response().Header()
	header.Set("HX-Trigger", "refreshPage")
	header.Set("HX-Reswap", "none")
}

// TriggerEvent sets the response header that fires the named event on the client
func TriggerEvent(ctx echo.Context, event string) {
	ctx.Response().Header().Set("HX-Trigger", event)
}

// getAuthorization extracts a model.Authorization record from the steranko.Context
func getAuthorization(steranko *steranko.Steranko, request *http.Request) model.Authorization {

	if claims, err := steranko.GetAuthorization(request); err == nil {

		if auth, ok := claims.(*model.Authorization); ok {
			return *auth
		}
	}

	return model.NewAuthorization()
}

// parseOptions parses a string of options into a map of key/value pairs
func parseOptions(options ...string) mapof.Any {

	result := mapof.NewAny()

	for _, item := range options {
		head, tail := list.Split(item, ':')
		result.SetString(head, tail)
	}

	return result
}

// replaceActionID replaces the actionID in the URL with the new value
func replaceActionID(path string, newActionID string) string {

	path = strings.TrimPrefix(path, "/")
	parsedPath := list.Head(path, list.DelimiterSlash)

	return "/" + parsedPath + "/" + newActionID
}

// TemplateLike is anything that can render itself into a Writer, which lets HTML and text templates share one code path
type TemplateLike interface {
	Execute(wr io.Writer, data interface{}) error
}

// executeTemplate returns the result of a template execution as a string
func executeTemplate(template TemplateLike, data any) string {

	var buffer bytes.Buffer

	if err := template.Execute(&buffer, data); err != nil {
		derp.Report(derp.Wrap(err, "build.execute", "Executing template", data))
		return ""
	}

	return buffer.String()
}

// truncateRunes shortens a value to at most maxLength runes, marking the cut with an ellipsis so
// that a shortened value cannot be read as the whole one.  Counted in runes rather than bytes to
// match schema.Set and the rest of the codebase, and so that a multi-byte character is never cut
// in half into invalid UTF-8.
func truncateRunes(value string, maxLength int) string {

	runes := []rune(value)

	if len(runes) <= maxLength {
		return value
	}

	return string(runes[:maxLength]) + "\u2026"
}

// Returns TRUE if the value is either empty or "new" (case insensitive)
func isNewOrEmpty(value string) bool {

	if value == "" {
		return true
	}

	if len(value) == 3 {
		if strings.ToLower(value) == "new" {
			return true
		}
	}

	return false
}

// Returns TRUE if the value is neither empty nor "new" (case insensitive)
func notNewOrEmpty(value string) bool {
	return !isNewOrEmpty(value)
}

// AsHTML collects the logic to build complete vs. partial HTML pages.
func AsHTML(ctx echo.Context, factory Factory, b Builder, actionMethod ActionMethod) error {

	const location = "build.AsHTML"
	var partialPage bytes.Buffer

	// Execute the action pipeline
	pipeline := Pipeline(b.action().Steps)

	status := pipeline.Execute(factory, b, &partialPage, actionMethod)

	if status.Error != nil {

		// RULE: A validation error on an htmx form submission must be shown to the user, not swallowed.
		// WrapForm renders the form with hx-swap="none" plus an empty #htmx-response-message span; the
		// global error handler would otherwise return a bare 422, which htmx discards -- leaving the Save
		// button looking like it did nothing. WrapInlineError retargets the message into that span and
		// returns 200 so htmx actually swaps it in.
		if actionMethod == ActionMethodPost && b.IsPartialRequest() && derp.IsValidation(status.Error) {
			return WrapInlineError(ctx.Response(), status.Error)
		}

		return derp.Wrap(status.Error, location, "Executing action pipeline")
	}

	// Copy status values into the Response...
	status.Apply(ctx.Response())

	// Partial page requests can be completed here.
	if b.IsPartialRequest() || status.FullPage {
		if err := ctx.HTML(status.GetStatusCode(), partialPage.String()); err != nil {
			return derp.Wrap(err, location, "Building partial-page content", status.GetStatusCode())
		}

		return nil
	}

	// Full Page requests require the theme service to wrap the built content
	htmlTemplate := factory.Domain().Theme().HTMLTemplate
	b.SetContent(partialPage.String())
	var fullPage bytes.Buffer

	if err := htmlTemplate.ExecuteTemplate(&fullPage, "page", b); err != nil {
		return derp.Wrap(err, location, "Building full-page content")
	}

	return ctx.HTML(http.StatusOK, fullPage.String())
}

// isUserVisible returns TRUE if the currently signed in user is allowed to
// view the provided model.User record.
func isUserVisible(authorization *model.Authorization, user *model.User) bool {

	// If the user is the domain owner, they can see everything
	if authorization.DomainOwner {
		return true
	}

	// If the user is the same as the one being viewed, they can always see themselves
	if authorization.UserID == user.UserID {
		return true
	}

	// Otherwise, only public users are visible.
	return user.IsPublic
}

// multipartForm replicates the echo.Context.MultipartForm() function without
// using an echo.Context
func multipartForm(request *http.Request) (*multipart.Form, error) {

	if err := request.ParseMultipartForm(32 << 20); err != nil {
		return nil, derp.Wrap(err, "build.multipartForm", "Parsing multipart form")
	}

	return request.MultipartForm, nil
}

// getTemplate returns the model.Template from a Builder, if it exists
func getTemplate(builder Builder) (model.Template, bool) {

	if templateGetter, ok := builder.(templateGetter); ok {
		return templateGetter.template(), true
	}

	return model.Template{}, false
}

// searchIndexObjectID returns the ID of the User or Stream that this Builder is displaying,
// or the zero ID when the Builder displays nothing that the search index holds
func searchIndexObjectID(builder Builder) primitive.ObjectID {

	switch typed := builder.(type) {

	case Stream:
		return typed._stream.StreamID

	case User:
		return typed._user.UserID

	case Outbox:
		return typed._user.UserID
	}

	return primitive.NilObjectID
}

// queueSearchIndex queues the index task for the User or Stream that this Builder is displaying
func queueSearchIndex(builder Builder, searchResultService *service.SearchResult) {

	switch typed := builder.(type) {

	case Stream:
		searchResultService.QueueIndexStream(builder.session(), typed._stream.StreamID)

	case User:
		searchResultService.QueueIndexUser(builder.session(), typed._user.UserID)

	case Outbox:
		searchResultService.QueueIndexUser(builder.session(), typed._user.UserID)
	}
}

// mapProductsToLookupCodes converts Products into form lookup codes, sorted by group then label
func mapProductsToLookupCodes(products ...model.Product) sliceof.Object[form.LookupCode] {

	lookupCodes := make([]form.LookupCode, len(products))

	for index, product := range products {
		lookupCodes[index] = product.LookupCode()
	}

	slices.SortFunc(lookupCodes, form.SortLookupCodeByGroupThenLabel)
	return lookupCodes
}

// mapCirclesToLookupCodes converts Circles into form lookup codes, sorted by group then label
func mapCirclesToLookupCodes(circles ...model.Circle) sliceof.Object[form.LookupCode] {

	lookupCodes := make([]form.LookupCode, len(circles))

	for index, circle := range circles {
		lookupCodes[index] = circle.LookupCode()
	}

	slices.SortFunc(lookupCodes, form.SortLookupCodeByGroupThenLabel)
	return lookupCodes
}

// groupLookupCodes splits a flat list of lookup codes into one slice per group, special groups first
func groupLookupCodes(lookupCodes []form.LookupCode) sliceof.Object[sliceof.Object[form.LookupCode]] {

	// First, sort all LookupCodes into groups
	grouped := mapof.NewObject[sliceof.Object[form.LookupCode]]()

	for _, code := range lookupCodes {
		grouped[code.Group] = append(grouped[code.Group], code)
	}

	// Then put the groups into the result (with special groups first)
	result := sliceof.NewObject[sliceof.Object[form.LookupCode]]()

	// Special case for groups we want to appear first
	for _, group := range []string{"Content", "Media", "Search", "Special", "Custom"} {
		if codes, ok := grouped[group]; ok {
			result = append(result, codes)
			delete(grouped, group)
		}
	}

	// Sort the remaining groups in alphabetical order
	keys := grouped.Keys()
	slices.Sort(keys)

	for _, group := range keys {
		if codes, ok := grouped[group]; ok {
			result = append(result, codes)
		}
	}

	return result
}

// oEmbedURL returns the URL of this domain's oEmbed endpoint, describing the provided permalink
//
// TODO: (oembed/TODO.md Phase 9.5) Re-evaluate when the oEmbed rework lands: the
// discovery-link primitives should replace this hand-built URL. NOTE this helper is
// LIVE despite having no in-repo callers — bandwagon and qwertylicious templates call
// it through Stream.OEmbedJSON/OEmbedXML, so its URL shape may not change casually.
func oEmbedURL(host string, permalink string, format string) string {

	// The permalink is escaped because it is a VALUE inside this URL's query string.  Raw
	// concatenation truncates the "url" parameter at the permalink's first "&" or "#".
	return host + "/.oembed?url=" + url.QueryEscape(permalink) + "&format=" + format
}
