package build

import (
	"context"
	"html/template"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	emissarytemplates "github.com/EmissarySocial/emissary/tools/templates"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/icon"
	"github.com/stretchr/testify/require"
)

/******************************************
 * Test Doubles
 ******************************************/

// stubRelayFactory adds the Relay service to the admin Domain stub
type stubRelayFactory struct {
	stubAdminDomainFactory
	relayService *service.Relay
}

// Relay implements the build.Factory interface, returning this stub's Relay service
func (f stubRelayFactory) Relay() *service.Relay { return f.relayService }

// Hostname implements the build.Factory interface, naming the domain that Permalink is built on
func (f stubRelayFactory) Hostname() string { return "example.com" }

// relayListSession is a data.Session whose one collection answers every query with the same relays
type relayListSession struct {
	collection relayListCollection
}

// Collection implements the data.Session interface
func (s relayListSession) Collection(string) data.Collection { return s.collection }

// Context implements the data.Session interface
func (s relayListSession) Context() context.Context { return context.Background() }

// Close implements the data.Session interface. The stub holds nothing.
func (s relayListSession) Close() {}

// relayListCollection is a data.Collection that answers every Query with a copy of its relays, and records the sort it was asked for
type relayListCollection struct {
	relays []model.Relay
	err    error
	sorts  *[]option.SortOption
}

// Context implements the data.Collection interface
func (c relayListCollection) Context() context.Context { return context.Background() }

// Count implements the data.Collection interface. Unused by these tests.
func (c relayListCollection) Count(exp.Expression, ...option.Option) (int64, error) {
	return 0, derp.Internal("test", "unused")
}

// Query copies the relays into a *[]model.Relay, or fails with the stub's error
func (c relayListCollection) Query(target any, _ exp.Expression, options ...option.Option) error {

	// Record the sort, so that a test can see what the page asked the database for
	for _, queryOption := range options {

		sortOption, isSort := queryOption.(option.SortOption)

		if !isSort {
			continue
		}

		if c.sorts != nil {
			*c.sorts = append(*c.sorts, sortOption)
		}
	}

	if c.err != nil {
		return c.err
	}

	result, ok := target.(*[]model.Relay)

	if !ok {
		return derp.Internal("test", "unexpected target type")
	}

	*result = slices.Clone(c.relays)
	return nil
}

// Iterator implements the data.Collection interface. Unused by these tests.
func (c relayListCollection) Iterator(exp.Expression, ...option.Option) (data.Iterator, error) {
	return nil, derp.Internal("test", "unused")
}

// Load implements the data.Collection interface. Unused by these tests.
func (c relayListCollection) Load(exp.Expression, data.Object, ...option.Option) error {
	return derp.Internal("test", "unused")
}

// Save implements the data.Collection interface. Unused by these tests.
func (c relayListCollection) Save(data.Object, string) error {
	return derp.Internal("test", "unused")
}

// Delete implements the data.Collection interface. Unused by these tests.
func (c relayListCollection) Delete(data.Object, string) error {
	return derp.Internal("test", "unused")
}

// HardDelete implements the data.Collection interface. Unused by these tests.
func (c relayListCollection) HardDelete(exp.Expression) error {
	return derp.Internal("test", "unused")
}

// namedIcons is an icon.Provider that writes each icon's name in brackets, so a test can see which one was drawn
type namedIcons struct{}

// Get implements the icon.Provider interface
func (namedIcons) Get(name string) string { return "[" + name + "]" }

// Write implements the icon.Provider interface
func (namedIcons) Write(name string, writer io.Writer) {
	// The writer is a test buffer, which cannot fail
	_, _ = io.WriteString(writer, "["+name+"]")
}

// newTestRelayFactory returns a factory with a Relay service
func newTestRelayFactory(t *testing.T) stubRelayFactory {

	t.Helper()

	domainFactory, _ := newAdminDomainFactory(t, newAdminDomainFixture())
	relayService := service.NewRelay()

	return stubRelayFactory{
		stubAdminDomainFactory: domainFactory,
		relayService:           &relayService,
	}
}

// newTestRelayBuilder returns a Relay builder for the owner, over the provided relay and stored relays
func newTestRelayBuilder(t *testing.T, factory stubRelayFactory, relay *model.Relay, stored ...model.Relay) Relay {

	t.Helper()

	session := relayListSession{collection: relayListCollection{relays: stored}}
	builder, err := NewRelay(factory, session, newAdminDomainOwnerRequest(t), httptest.NewRecorder(), newAdminDomainTemplate(), relay, "index")
	require.NoError(t, err)

	return builder
}

// newTestRelay returns a saved-looking catalog relay in the provided state
func newTestRelay(label string, inboxURL string, state string) model.Relay {

	relay := model.NewRelay()
	relay.Label = label
	relay.InboxURL = inboxURL
	relay.StateID.Set(state)
	relay.CreateDate = 1

	return relay
}

// newCustomTestRelay returns a saved-looking relay that an owner added by hand
func newCustomTestRelay(label string, inboxURL string, state string) model.Relay {

	relay := newTestRelay(label, inboxURL, state)
	relay.IsCustom = true

	return relay
}

// newSortedRelayBuilder returns a Relay builder for the owner, whose request asks for the provided sort and order,
// and whose collection records each sort the page asks the database for
func newSortedRelayBuilder(t *testing.T, factory stubRelayFactory, sortValue string, order string, sorts *[]option.SortOption, stored ...model.Relay) Relay {

	t.Helper()

	request := newAdminDomainOwnerRequest(t)
	request.URL.RawQuery = url.Values{"sort": {sortValue}, "order": {order}}.Encode()

	relay := model.NewRelay()
	session := relayListSession{collection: relayListCollection{relays: stored, sorts: sorts}}
	builder, err := NewRelay(factory, session, request, httptest.NewRecorder(), newAdminDomainTemplate(), &relay, "index")
	require.NoError(t, err)

	return builder
}

// renderRelayTemplate parses an admin-relays file and the partials it calls the way the template loader does, and renders it
func renderRelayTemplate(t *testing.T, file string, dot any, partials ...string) string {

	t.Helper()

	return executeRelayTemplate(t, parseRelayTemplate(t, silentIcons{}, file, partials...), dot)
}

// parseRelayTemplate parses an admin-relays file and the partials it calls the way the template loader does
func parseRelayTemplate(t *testing.T, icons icon.Provider, file string, partials ...string) *template.Template {

	t.Helper()

	parsed, err := template.New(file + ".html").
		Funcs(emissarytemplates.FuncMap(icons)).
		ParseFiles("../_embed/templates/admin-relays/" + file + ".html")

	require.NoError(t, err)

	// The loader names each file without its extension, which is how {{template "state" .}} finds it
	for _, partial := range partials {
		content, err := os.ReadFile("../_embed/templates/admin-relays/" + partial + ".html")
		require.NoError(t, err)

		_, err = parsed.New(partial).Parse(string(content))
		require.NoError(t, err)
	}

	return parsed
}

// executeRelayTemplate renders a parsed template, with every run of whitespace collapsed to one space
func executeRelayTemplate(t *testing.T, parsed *template.Template, dot any) string {

	t.Helper()

	var buffer strings.Builder
	require.NoError(t, parsed.Execute(&buffer, dot))

	return strings.Join(strings.Fields(buffer.String()), " ")
}

/******************************************
 * Builder Tests
 ******************************************/

// TestNewRelay_RejectsNonOwner confirms that only a domain owner can reach the Relays page
func TestNewRelay_RejectsNonOwner(t *testing.T) {

	factory := newTestRelayFactory(t)
	relay := model.NewRelay()

	_, err := NewRelay(factory, relayListSession{}, newAdminDomainRequest(t, model.NewAuthorization()), httptest.NewRecorder(), newAdminDomainTemplate(), &relay, "index")

	require.Error(t, err)
	require.True(t, derp.IsForbidden(err), "a non-owner must be refused, got %v", err)
}

// TestNewRelay_RejectsUnknownAction confirms that an action the Template does not define is refused
func TestNewRelay_RejectsUnknownAction(t *testing.T) {

	factory := newTestRelayFactory(t)
	relay := model.NewRelay()

	_, err := NewRelay(factory, relayListSession{}, newAdminDomainOwnerRequest(t), httptest.NewRecorder(), newAdminDomainTemplate(), &relay, "no-such-action")

	require.Error(t, err)
	require.True(t, derp.IsBadRequest(err), "an unknown action must be a bad request, got %v", err)
}

// TestRelay_Accessors confirms what the Relays templates read from the builder
func TestRelay_Accessors(t *testing.T) {

	factory := newTestRelayFactory(t)
	relay := newTestRelay("Example", "https://relay.example/inbox", model.RelayStatePending)
	relay.SetCatalogDetails(model.Relay{Software: "aoderelay", Sites: 30, Policy: model.RelayPolicyApproval, Location: "Canada", Focus: "tech"})
	builder := newTestRelayBuilder(t, factory, &relay)

	require.Equal(t, relay.RelayID.Hex(), builder.ID())
	require.Equal(t, "Example", builder.Label())
	require.Equal(t, "https://relay.example/inbox", builder.InboxURL())
	require.Equal(t, "relay.example", builder.InboxHost())
	require.Equal(t, "https://relay.example", builder.WebsiteURL())
	require.Equal(t, model.RelayStatePending, builder.StateID())
	require.Equal(t, "Waiting for approval", builder.StateLabel())
	require.False(t, builder.IsCustom())
	require.Equal(t, "Operator approves each site", builder.PolicyLabel())
	require.Equal(t, "Canada", builder.Location())
	require.Equal(t, "tech", builder.Focus())
	require.Equal(t, 30, builder.Sites())
	require.Equal(t, "aoderelay", builder.Software())

	custom := newCustomTestRelay("Custom", "https://custom.example/inbox", model.RelayStateOff)
	require.True(t, newTestRelayBuilder(t, factory, &custom).IsCustom())

	require.Equal(t, "relays", builder.Token())
	require.Equal(t, "admin", builder.NavigationID())
	require.Equal(t, "Settings", builder.PageTitle())
	require.Equal(t, "/admin/relays/"+relay.RelayID.Hex(), builder.BasePath())
	require.True(t, strings.HasSuffix(builder.Permalink(), "/admin/relays/"+relay.RelayID.Hex()))
	require.True(t, builder.IsAdminBuilder())
	require.Equal(t, "Relay", builder.objectType())
	require.Equal(t, relay.RelayID, builder.objectID())
	require.Same(t, &relay, builder.object())
	require.Same(t, factory.relayService, builder.service())

	// The builder writes through the same schema as the service, so the switch works in a form
	require.NoError(t, builder.schema().Set(builder.object(), "isActive", false))
	require.Equal(t, model.RelayStateOff, relay.StateID.Value())
}

// TestRelay_ViewAndClone confirms that a builder for another action is still an owner's builder
func TestRelay_ViewAndClone(t *testing.T) {

	factory := newTestRelayFactory(t)
	relay := model.NewRelay()
	builder := newTestRelayBuilder(t, factory, &relay)

	clone, err := builder.clone("index")
	require.NoError(t, err)
	require.Equal(t, "relays", clone.(Relay).Token())

	_, err = builder.clone("no-such-action")
	require.Error(t, err)

	_, err = builder.View("no-such-action")
	require.Error(t, err)
}

// TestRelay_Relays lists every relay on the domain through a QueryBuilder, and fails loudly rather than drawing an empty page
func TestRelay_Relays(t *testing.T) {

	factory := newTestRelayFactory(t)

	stored := []model.Relay{
		newTestRelay("bravo.example", "https://bravo.example/inbox", model.RelayStateAccepted),
		newCustomTestRelay("Custom", "https://custom.example/inbox", model.RelayStateOff),
	}

	relay := model.NewRelay()
	relays, err := newTestRelayBuilder(t, factory, &relay, stored...).Relays().All().Slice()
	require.NoError(t, err)
	require.Equal(t, stored, []model.Relay(relays))

	// A database failure halts the page
	session := relayListSession{collection: relayListCollection{err: derp.Internal("test", "database is down")}}
	failing, err := NewRelay(factory, session, newAdminDomainOwnerRequest(t), httptest.NewRecorder(), newAdminDomainTemplate(), &relay, "index")
	require.NoError(t, err)

	_, err = failing.Relays().All().Slice()
	require.Error(t, err)
}

/******************************************
 * Template Tests
 ******************************************/

// TestRelayRow draws a catalog relay and a custom one, each opening its editor by ID
func TestRelayRow(t *testing.T) {

	// A catalog relay is labelled by its host, which the row does not repeat, and shows the catalog's details
	listed := newTestRelay("relay.example", "https://relay.example/inbox", model.RelayStateOff)
	listed.SetCatalogDetails(model.Relay{Sites: 30, Policy: model.RelayPolicyOpen, Location: "Canada", Focus: "general"})
	rendered := renderRelayTemplate(t, "row", listed)

	require.Contains(t, rendered, `<tr role="link" hx-get="/admin/relays/`+listed.RelayID.Hex()+`/edit" class="clickable"> <td class="nowrap text-lg"><i class="bi bi-circle-fill text-light-gray" aria-label="Inactive"></i></td>`, "the state icon is the first cell, and names the state")
	require.Contains(t, rendered, `<div class="bold">relay.example</div> <div class="text-sm text-gray"></div> </td> <td class="hide md:show">Canada</td> <td class="hide md:show">general</td> <td>Open to all</td> </tr>`, "no server count between the label and the location")

	// Switched on, it says how the relay answered
	listed.StateID.Set(model.RelayStateAccepted)
	rendered = renderRelayTemplate(t, "row", listed)

	require.Contains(t, rendered, `<td class="nowrap text-lg"><i class="bi bi-check-circle-fill text-green" aria-label="Active"></i></td>`)
	require.Contains(t, rendered, `<div class="text-sm text-gray">Connected</div>`)

	// A custom relay says so, shows its host beside a label of its own, and leaves the catalog's columns empty
	byHand := newCustomTestRelay("Mine", "https://by-hand.example/inbox", model.RelayStatePending)
	rendered = renderRelayTemplate(t, "row", byHand)

	require.Contains(t, rendered, `<div class="bold">Mine</div> <div class="text-sm text-gray">by-hand.example · Custom relay · Waiting for approval</div> </td> <td class="hide md:show"></td> <td class="hide md:show"></td> <td></td> </tr>`)
}

// TestRelayIndex asks the database for the sort the URL names, links each heading to its sort, and keeps the sort when the page redraws
func TestRelayIndex(t *testing.T) {

	factory := newTestRelayFactory(t)

	stored := []model.Relay{
		newTestRelay("a.example", "https://a.example/inbox", model.RelayStateOff),
		newCustomTestRelay("Custom", "https://custom.example/inbox", model.RelayStateOff),
	}

	parsed := parseRelayTemplate(t, namedIcons{}, "index", "row")
	_, err := parsed.New("menubar").Parse(`<div class="app-content">`)
	require.NoError(t, err)

	// RULE: Each heading holds a button, so that a screen reader still announces a column heading
	heading := func(class string, sort string, label string) string {
		return `<th scope="col" class="` + class + `"><button type="button" class="button-plain width-100%" hx-get="/admin/relays/index?sort=` + sort + `">` + label + `</button></th>`
	}

	// The page opens with the most servers first, though no heading shows the count, and the state's heading has no visible text
	sorts := []option.SortOption{}
	rendered := executeRelayTemplate(t, parsed, newSortedRelayBuilder(t, factory, "", "", &sorts, stored...))

	require.Equal(t, []option.SortOption{option.SortOption{FieldName: "sites", Direction: option.SortDirectionDescending}}, sorts)
	require.Contains(t, rendered, `<thead hx-target="main" hx-swap="innerHTML" hx-push-url="true">`)
	require.Contains(t, rendered, heading("nowrap", "stateId&amp;order=asc", `<span class="hide-visual">Status</span>&nbsp;`))
	require.Contains(t, rendered, heading("nowrap", "label&amp;order=asc", `Relay`))
	require.NotContains(t, rendered, "sort=sites&amp;order=asc", "no heading sorts by the server count")
	require.NotContains(t, rendered, "Servers")
	require.Contains(t, rendered, heading("nowrap hide md:show", "location&amp;order=asc", `Location`))
	require.Contains(t, rendered, heading("nowrap hide md:show", "focus&amp;order=asc", `Focus`))
	require.Contains(t, rendered, heading("nowrap", "policy&amp;order=asc", `Registration`))
	require.NotContains(t, rendered[:strings.Index(rendered, "</thead>")], "<a ", "headings are not styled as links")
	require.Contains(t, rendered, `<td colspan="6">[add] Add a Relay</td>`)
	require.Contains(t, rendered, `hx-get="/admin/relays/`+stored[0].RelayID.Hex()+`/edit"`)
	require.Contains(t, rendered, `hx-get="/admin/relays/`+stored[1].RelayID.Hex()+`/edit"`)
	require.Contains(t, rendered, `hx-get="/admin/relays/index?sort=sites&amp;order=desc" hx-trigger="refreshPage from:window"`)
	require.NotContains(t, rendered, "Reload catalog")

	// A column sorted A to Z: its heading points up, and a click on it reverses the order
	sorts = []option.SortOption{}
	rendered = executeRelayTemplate(t, parsed, newSortedRelayBuilder(t, factory, "label", "asc", &sorts, stored...))

	require.Equal(t, []option.SortOption{option.SortOption{FieldName: "label", Direction: option.SortDirectionAscending}}, sorts)
	require.Contains(t, rendered, heading("nowrap", "label&amp;order=desc", `Relay [caret-up-fill]`))
	require.Contains(t, rendered, heading("nowrap", "stateId&amp;order=asc", `<span class="hide-visual">Status</span>&nbsp;`))
	require.Contains(t, rendered, `hx-get="/admin/relays/index?sort=label&amp;order=asc" hx-trigger="refreshPage from:window"`, "saving a relay keeps the sort")

	// Sorted by state, that heading shows only its arrow
	sorts = []option.SortOption{}
	rendered = executeRelayTemplate(t, parsed, newSortedRelayBuilder(t, factory, "stateId", "desc", &sorts, stored...))

	require.Equal(t, []option.SortOption{option.SortOption{FieldName: "stateId", Direction: option.SortDirectionDescending}}, sorts)
	require.Contains(t, rendered, heading("nowrap", "stateId&amp;order=asc", `<span class="hide-visual">Status</span> [caret-down-fill]`))

	// RULE: Only the listed columns sort the page; anything else draws the default
	sorts = []option.SortOption{}
	executeRelayTemplate(t, parsed, newSortedRelayBuilder(t, factory, "followActivityId", "desc", &sorts, stored...))
	require.Equal(t, []option.SortOption{option.SortOption{FieldName: "sites", Direction: option.SortDirectionDescending}}, sorts)

	// An order that is not "desc" is ascending
	sorts = []option.SortOption{}
	executeRelayTemplate(t, parsed, newSortedRelayBuilder(t, factory, "stateId", "<script>", &sorts, stored...))
	require.Equal(t, []option.SortOption{option.SortOption{FieldName: "stateId", Direction: option.SortDirectionAscending}}, sorts)
}

// TestRelayState adds a Status row that says what the state means while the relay is on, and nothing while it is off
func TestRelayState(t *testing.T) {

	factory := newTestRelayFactory(t)

	explanations := map[string]string{
		model.RelayStatePending:  "This site asked to join, and the relay has not answered.",
		model.RelayStateAccepted: "The relay accepted this site",
		model.RelayStateRejected: "The relay refused this site.",
	}

	for state, explanation := range explanations {
		relay := newTestRelay("Example", "https://relay.example/inbox", state)
		rendered := renderRelayTemplate(t, "state", newTestRelayBuilder(t, factory, &relay))
		require.Contains(t, rendered, `<tr> <th scope="row" class="nowrap">Status</th> <td> <span class="bold">`+relay.StateLabel()+`.</span> `+explanation, "state %s", state)
	}

	off := newTestRelay("Example", "https://relay.example/inbox", model.RelayStateOff)
	require.Empty(t, renderRelayTemplate(t, "state", newTestRelayBuilder(t, factory, &off)))
}

// TestRelayView heads a catalog relay's modal with its host, inbox, the catalog's details, and state, and nothing to edit
func TestRelayView(t *testing.T) {

	factory := newTestRelayFactory(t)

	listed := newTestRelay("listed.example", "https://listed.example/inbox", model.RelayStateOff)
	listed.SetCatalogDetails(model.Relay{Software: "aoderelay", Sites: 30, Policy: model.RelayPolicyApproval, Location: "Canada", Focus: "tech"})
	rendered := renderRelayTemplate(t, "view", newTestRelayBuilder(t, factory, &listed), "state")

	require.Contains(t, rendered, "listed.example</h1>")
	require.Contains(t, rendered, `<tr> <th scope="row" class="nowrap">Website</th> <td><a href="https://listed.example" target="_blank" rel="noopener noreferrer">https://listed.example</a></td> </tr>`)
	require.Contains(t, rendered, `<tr> <th scope="row" class="nowrap">Inbox</th> <td>https://listed.example/inbox</td> </tr>`)
	require.Contains(t, rendered, `<tr> <th scope="row" class="nowrap">Registration</th> <td>Operator approves each site</td> </tr>`)
	require.Contains(t, rendered, `<tr> <th scope="row" class="nowrap">Location</th> <td>Canada</td> </tr>`)
	require.Contains(t, rendered, `<tr> <th scope="row" class="nowrap">Focus</th> <td>tech</td> </tr>`)
	require.NotContains(t, rendered, "Servers", "the server count is not shown")
	require.Contains(t, rendered, `<tr> <th scope="row" class="nowrap">Software</th> <td>aoderelay</td> </tr>`)
	require.NotContains(t, rendered, "Status", "a relay that is off has no status row")
	require.NotContains(t, rendered, "<input")

	// Switched on, it says how the relay answered
	listed.StateID.Set(model.RelayStateAccepted)
	rendered = renderRelayTemplate(t, "view", newTestRelayBuilder(t, factory, &listed), "state")
	require.Contains(t, rendered, `<th scope="row" class="nowrap">Status</th> <td> <span class="bold">Connected.</span>`)

	// A catalog relay that names no place, focus, or software leaves those rows out
	plain := newTestRelay("plain.example", "https://plain.example/inbox", model.RelayStateOff)
	plain.SetCatalogDetails(model.Relay{Sites: 2, Policy: model.RelayPolicyOpen})
	rendered = renderRelayTemplate(t, "view", newTestRelayBuilder(t, factory, &plain), "state")

	require.Contains(t, rendered, `<tr> <th scope="row" class="nowrap">Registration</th> <td>Open to all</td> </tr></table>`)
	require.NotContains(t, rendered, "Location")
	require.NotContains(t, rendered, "Software")
}

// TestRelayEdit heads a custom relay's modal with its label, then a table of its website, inbox, and state
func TestRelayEdit(t *testing.T) {

	factory := newTestRelayFactory(t)
	relay := newCustomTestRelay("My Relay", "http://custom.example:8080/inbox", model.RelayStateRejected)
	rendered := renderRelayTemplate(t, "edit", newTestRelayBuilder(t, factory, &relay), "state")

	require.Contains(t, rendered, "My Relay</h1>")
	require.Contains(t, rendered, `<tr> <th scope="row" class="nowrap">Website</th> <td><a href="http://custom.example:8080" target="_blank" rel="noopener noreferrer">http://custom.example:8080</a></td> </tr>`)
	require.Contains(t, rendered, `<th scope="row" class="nowrap">Inbox</th> <td> <div>http://custom.example:8080/inbox</div> <div class="text-sm text-gray">A custom relay.`)
	require.Contains(t, rendered, `<th scope="row" class="nowrap">Status</th> <td> <span class="bold">Refused.</span>`)

	// An inbox that is not a web address gets no website link
	unlinked := newCustomTestRelay("Odd", "relay.example/inbox", model.RelayStateOff)
	rendered = renderRelayTemplate(t, "edit", newTestRelayBuilder(t, factory, &unlinked), "state")

	require.NotContains(t, rendered, "Website")
	require.NotContains(t, rendered, "Status")
}
