package service

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	modelStep "github.com/EmissarySocial/emissary/model/step"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/hjson/hjson-go/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Waitlist Templates
 *
 * A waitlist page lets anonymous visitors create child Streams
 * that hold their email addresses.  These tests pin the rules
 * that keep those entries private, which are explained in
 * _embed/templates/stream-waitlist/AGENTS.md.
 ******************************************/

// waitlistTemplate parses a shipped definition and calculates the access list of every action
func waitlistTemplate(t *testing.T, folder string, templateID string) model.Template {

	t.Helper()

	definition, err := os.ReadFile(filepath.Join("../_embed/templates", folder, "template.hjson")) // #nosec G304 -- test-only, fixed root
	require.NoError(t, err)

	result := model.NewTemplate(templateID, testFuncMap())
	require.NoError(t, hjson.Unmarshal(definition, &result))

	for actionID, action := range result.Actions {
		action.CalcAccessList(&result)
		result.Actions[actionID] = action
	}

	return result
}

// waitlistStep returns the first step of type T in the named action
func waitlistStep[T any](t *testing.T, template model.Template, actionID string) T {

	t.Helper()

	action, exists := template.Actions[actionID]
	require.True(t, exists, "template has no %q action", actionID)

	for _, step := range action.Steps {
		if result, ok := step.(T); ok {
			return result
		}
	}

	var empty T
	require.FailNow(t, "action "+actionID+" has no step of the expected type")
	return empty
}

// TestWaitlistTemplate_JoinMatchesView verifies that a waitlist accepts signups exactly when its page is public
func TestWaitlistTemplate_JoinMatchesView(t *testing.T) {

	template := waitlistTemplate(t, "stream-waitlist", "waitlist")

	view := template.Actions["view"].AccessList
	join := template.Actions["join"].AccessList

	require.Equal(t, []string{model.MagicRoleAnonymous}, []string(view["published"]))
	require.Equal(t, []string(view["published"]), []string(join["published"]), "view and join must open to the same audience")
	require.NotContains(t, join["default"], model.MagicRoleAnonymous, "an unpublished waitlist must not accept signups")
}

// TestWaitlistTemplate_JoinAddsOnlyEntries verifies that the join action can create nothing but a waitlist entry
func TestWaitlistTemplate_JoinAddsOnlyEntries(t *testing.T) {

	step := waitlistStep[modelStep.AddStream](t, waitlistTemplate(t, "stream-waitlist", "waitlist"), "join")

	require.Equal(t, "waitlist-entry", step.TemplateID)
	require.Equal(t, "child", step.Location)
	require.Empty(t, step.WithData)
}

// TestWaitlistTemplate_EntriesAreForOwners verifies that only domain owners may list a waitlist's entries
func TestWaitlistTemplate_EntriesAreForOwners(t *testing.T) {

	template := waitlistTemplate(t, "stream-waitlist", "waitlist")

	for _, actionID := range []string{"entries", "entries-list"} {
		action, exists := template.Actions[actionID]
		require.True(t, exists, actionID)
		require.Equal(t, []string{model.MagicRoleOwner}, []string(action.Roles), actionID)
		require.Empty(t, action.StateRoles, actionID)
	}
}

// TestWaitlistTemplate_SharesNothingWithEntries verifies that a public waitlist does not pass its sharing to its entries
func TestWaitlistTemplate_SharesNothingWithEntries(t *testing.T) {
	require.False(t, waitlistTemplate(t, "stream-waitlist", "waitlist").ShareWithChildren)
}

// TestWaitlistTemplate_FormMatchesCreate verifies that the signup form posts the fields the entry's
// create action reads, and that the entry's schema bounds each one
func TestWaitlistTemplate_FormMatchesCreate(t *testing.T) {

	entry := waitlistTemplate(t, "stream-waitlist-entry", "waitlist-entry")
	setData := waitlistStep[modelStep.SetData](t, entry, "create")

	// Collect the field names that the signup form posts
	view, err := os.ReadFile("../_embed/templates/stream-waitlist/view.html")
	require.NoError(t, err)

	form := regexp.MustCompile(`(?s)<form .*?</form>`).Find(view)
	require.NotNil(t, form, "view.html has no form")

	posted := make([]string, 0)
	for _, match := range regexp.MustCompile(`\sname="([^"]+)"`).FindAllSubmatch(form, -1) {
		posted = append(posted, string(match[1]))
	}

	// Compare them with the paths that create reads
	expected := slices.Clone(setData.FromForm)
	slices.Sort(expected)
	slices.Sort(posted)
	require.Equal(t, []string{"data.email", "data.fediverse", "label"}, expected)
	require.Equal(t, expected, posted, "the form and the create action disagree about which fields a visitor sends")

	// RULE: Every path a visitor writes is a bounded string
	for _, path := range setData.FromForm {
		element, exists := entry.Schema.GetElement(path)
		require.True(t, exists, "%s is not declared in the entry schema", path)
		require.IsType(t, schema.String{}, element, path)
		require.Positive(t, element.(schema.String).MaxLength, "%s has no maxLength", path)
	}

	// RULE: A visitor must give a name and an email address
	for _, path := range []string{"label", "data.email"} {
		element, _ := entry.Schema.GetElement(path)
		require.True(t, element.(schema.String).Required, "%s must be required", path)
	}
}

// TestWaitlistEntryTemplate_CreateRefusesASavedEntry verifies that create, which anonymous visitors
// may run, starts by requiring a new entry, so that only a domain owner can change a saved one
func TestWaitlistEntryTemplate_CreateRefusesASavedEntry(t *testing.T) {

	entry := waitlistTemplate(t, "stream-waitlist-entry", "waitlist-entry")
	create, exists := entry.Actions["create"]
	require.True(t, exists)
	require.NotEmpty(t, create.Steps)

	// RULE: The requirement comes before any step that writes
	requirement, isRequire := create.Steps[0].(modelStep.Require)
	require.True(t, isRequire, "the first step of create must be a require step")

	// The condition is true for a new entry and false for a saved one
	for _, isNew := range []bool{true, false} {
		var result strings.Builder
		require.NoError(t, requirement.Condition.Execute(&result, waitlistEntryStub{isNew: isNew}))
		require.Equal(t, strconv.FormatBool(isNew), result.String())
	}
}

// waitlistEntryStub answers IsNew the way the Stream builder does
type waitlistEntryStub struct{ isNew bool }

// IsNew returns TRUE if the entry has not been saved
func (stub waitlistEntryStub) IsNew() bool { return stub.isNew }

// TestWaitlistEntryTemplate_OnlyOwnersCanRead verifies that no one but a domain owner can run an action
// on a saved entry, so that its defaultAllow is empty in every state
func TestWaitlistEntryTemplate_OnlyOwnersCanRead(t *testing.T) {

	entry := waitlistTemplate(t, "stream-waitlist-entry", "waitlist-entry")
	require.NotEmpty(t, entry.States)
	require.Equal(t, "view", entry.DefaultAction)

	// Every action but create grants nothing beyond the domain owner, who passes every check anyway
	for actionID, action := range entry.Actions {

		if actionID == "create" {
			continue
		}

		for stateID := range entry.States {
			require.Empty(t, action.AccessList[stateID], "%s in state %s", actionID, stateID)
		}
	}

	// Calculate defaultAllow as Stream.Save does, for an anonymous visitor and for a signed-in one
	streamService := Stream{}

	for stateID := range entry.States {
		for _, visitorID := range []primitive.ObjectID{primitive.NilObjectID, primitive.NewObjectID()} {

			stream := model.NewStream()
			stream.StateID.Set(stateID)
			stream.AttributedTo.UserID = visitorID

			streamService.calcDefaultAllow(&entry, &stream)
			require.Empty(t, stream.DefaultAllow, "state %s, visitor %s", stateID, visitorID.Hex())
		}
	}
}

// TestWaitlistEntryTemplate_DefaultAllowControl verifies that the defaultAllow calculation in the
// test above can see an anonymous grant, by running it against the public waitlist page
func TestWaitlistEntryTemplate_DefaultAllowControl(t *testing.T) {

	waitlist := waitlistTemplate(t, "stream-waitlist", "waitlist")

	stream := model.NewStream()
	stream.StateID.Set("published")

	streamService := Stream{}
	streamService.calcDefaultAllow(&waitlist, &stream)
	require.True(t, stream.DefaultAllowAnonymous())
}

// TestWaitlistEntryTemplate_OnlyAWaitlistContainsIt verifies that no other page can host an entry,
// because anyone may run an entry's create action
func TestWaitlistEntryTemplate_OnlyAWaitlistContainsIt(t *testing.T) {

	entry := waitlistTemplate(t, "stream-waitlist-entry", "waitlist-entry")
	require.Equal(t, []string{"waitlist"}, []string(entry.ContainedBy))
	require.Equal(t, []string{model.MagicRoleAnonymous}, []string(entry.Actions["create"].Roles))

	// RULE: Only the waitlist page itself claims the "waitlist" role
	files, err := filepath.Glob("../_embed/templates/*/template.hjson")
	require.NoError(t, err)
	require.NotEmpty(t, files)

	claimants := make([]string, 0)

	for _, filename := range files {

		definition, err := os.ReadFile(filename) // #nosec G304 -- a template file found by the glob above
		require.NoError(t, err)

		parsed := mapof.NewAny()
		require.NoError(t, hjson.Unmarshal(definition, &parsed), filename)

		if parsed.GetString("templateRole") == "waitlist" {
			claimants = append(claimants, filepath.Base(filepath.Dir(filename)))
		}
	}

	require.Equal(t, []string{"stream-waitlist"}, claimants)
}

// TestWaitlistEntryTemplate_NeverSearchedOrSent verifies that an entry is not indexed for search and not sent to followers
func TestWaitlistEntryTemplate_NeverSearchedOrSent(t *testing.T) {

	entry := waitlistTemplate(t, "stream-waitlist-entry", "waitlist-entry")
	require.Empty(t, entry.SearchOptions)

	for stateID, state := range entry.States {
		require.False(t, state.IsOutbox, stateID)
	}
}
