package service

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/model/step"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// adminFollowerBuilder is the smallest dot that the admin-followers detail modal renders against
type adminFollowerBuilder struct {
	follower model.Follower
}

// Label returns the subscriber's display name
func (builder adminFollowerBuilder) Label() string {
	return builder.follower.Actor.Name
}

// Actor returns the subscriber's actor
func (builder adminFollowerBuilder) Actor() model.PersonLink {
	return builder.follower.Actor
}

// MethodLabel returns how the subscriber receives updates
func (builder adminFollowerBuilder) MethodLabel() string {
	return builder.follower.MethodLabel()
}

// CreateDate returns when the subscriber subscribed
func (builder adminFollowerBuilder) CreateDate() int64 {
	return builder.follower.CreateDate
}

// FollowerID returns the subscriber's ID
func (builder adminFollowerBuilder) FollowerID() primitive.ObjectID {
	return builder.follower.FollowerID
}

// newAdminFollowerBuilder returns a stub for an ActivityPub subscriber to the search index
func newAdminFollowerBuilder() adminFollowerBuilder {

	follower := model.NewFollower()
	follower.ParentType = model.FollowerTypeSearchDomain
	follower.Method = model.FollowerMethodActivityPub
	follower.Actor.Name = "Search Engine"
	follower.Actor.ProfileURL = "https://search.social/@index"
	follower.CreateDate = 1700000000000

	return adminFollowerBuilder{follower: follower}
}

// loadAdminFollowersTemplate returns the shipped admin-followers Template after inheritance
func loadAdminFollowersTemplate(t *testing.T) model.Template {

	t.Helper()

	templateService := loadEmbeddedTemplates(t)
	template, exists := templateService.templates["admin-followers"]
	require.True(t, exists)

	return template
}

// TestAdminFollowers_RowsOpenTheSubscriber confirms each listed subscriber links to its detail modal
func TestAdminFollowers_RowsOpenTheSubscriber(t *testing.T) {

	// The index page needs the whole admin menubar to render, so this reads its source instead
	source, err := os.ReadFile("../_embed/templates/admin-followers/index.html")
	require.NoError(t, err)

	require.Contains(t, string(source), `hx-get="/admin/followers/edit?followerId={{.FollowerID.Hex}}"`)
}

// TestAdminFollowers_EditShowsTheSubscriber confirms the detail modal names the subscriber and offers removal
func TestAdminFollowers_EditShowsTheSubscriber(t *testing.T) {

	template := loadAdminFollowersTemplate(t)
	builder := newAdminFollowerBuilder()

	var buffer bytes.Buffer
	require.NoError(t, template.HTMLTemplate.ExecuteTemplate(&buffer, "edit", builder))
	html := buffer.String()

	require.Contains(t, html, "Search Engine")
	require.Contains(t, html, `href="https://search.social/@index"`)
	require.Contains(t, html, "ActivityPub")
	require.Contains(t, html, `hx-get="/admin/followers/delete?followerId=`+builder.follower.FollowerID.Hex()+`"`)
	require.NotContains(t, html, `"followerId"`, "the modal must not dump the raw record")
}

// TestAdminFollowers_EditOmitsAMissingAddress confirms a subscriber without a profile URL draws no empty link
func TestAdminFollowers_EditOmitsAMissingAddress(t *testing.T) {

	template := loadAdminFollowersTemplate(t)
	builder := newAdminFollowerBuilder()
	builder.follower.Actor.ProfileURL = ""

	var buffer bytes.Buffer
	require.NoError(t, template.HTMLTemplate.ExecuteTemplate(&buffer, "edit", builder))

	require.NotContains(t, buffer.String(), "<a href")
}

// TestAdminFollowers_DeleteNamesTheSubscriberAndRefreshes confirms the delete action loads the
// subscriber, names it in the confirmation, and redraws the list afterward
func TestAdminFollowers_DeleteNamesTheSubscriberAndRefreshes(t *testing.T) {

	template := loadAdminFollowersTemplate(t)
	action, exists := template.Action("delete")
	require.True(t, exists)
	require.Len(t, action.Steps, 1)

	withFollower, isWithFollower := action.Steps[0].(step.WithFollower)
	require.True(t, isWithFollower, "delete must load the subscriber first")
	require.Len(t, withFollower.SubSteps, 2)

	deleteStep, isDelete := withFollower.SubSteps[0].(step.Delete)
	require.True(t, isDelete)

	_, isRefresh := withFollower.SubSteps[1].(step.RefreshPage)
	require.True(t, isRefresh, "the list must redraw after removal")

	var message strings.Builder
	require.NoError(t, deleteStep.Message.Execute(&message, newAdminFollowerBuilder()))
	require.Contains(t, message.String(), "'Search Engine'")
}
