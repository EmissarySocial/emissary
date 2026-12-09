package service

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/emissary/tools/set"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// newStartupAnonymousService returns a Stream service that knows an "article" Template with
// "default" and "published" States and "viewer" and "editor" roles, and a "published-only" Template
func newStartupAnonymousService() *Stream {

	article := model.NewTemplate("article", nil)
	article.States = mapof.Object[model.State]{"default": {}, "published": {}}
	article.AccessRoles = mapof.Object[model.Role]{"viewer": {}, "editor": {}}

	publishedOnly := model.NewTemplate("published-only", nil)
	publishedOnly.States = mapof.Object[model.State]{"published": {}}
	publishedOnly.AccessRoles = mapof.Object[model.Role]{"viewer": {}}

	return &Stream{templateService: &Template{templates: set.Map[model.Template]{
		"article":        article,
		"published-only": publishedOnly,
	}}}
}

// TestStream_newStartupStream_Anonymous verifies that each role named in "anonymous" is granted to
// anonymous visitors, whether the Theme writes one role or a list
func TestStream_newStartupStream_Anonymous(t *testing.T) {

	streamService := &Stream{}

	granted := func(value any, expected []string, message string) {
		t.Helper()

		data := mapof.Any{"templateId": "article", "token": "home", "anonymous": value}

		stream, err := streamService.newStartupStream(data)
		require.NoError(t, err, message)

		want := mapof.Object[id.Slice]{}
		for _, role := range expected {
			want[role] = id.Slice{model.MagicGroupIDAnonymous}
		}

		require.Equal(t, want, stream.Groups, message)
		require.Equal(t, value, data["anonymous"], "%s: the shared Theme map is not changed", message)

		for _, role := range expected {
			require.True(t, stream.RolesToGroupIDs(role).IsAnonymous(), "%s: %s is granted to anonymous visitors", message, role)
		}
	}

	granted("viewer", []string{"viewer"}, "a single role")
	granted([]any{"viewer", "editor"}, []string{"viewer", "editor"}, "a list, as hjson decodes it")
	granted([]string{"viewer"}, []string{"viewer"}, "a list of strings")
	granted([]any{"", "viewer", ""}, []string{"viewer"}, "empty roles are skipped")
	granted("", nil, "an empty string grants nothing")
	granted([]any{}, nil, "an empty list grants nothing")
	granted(nil, nil, "a null grants nothing")
}

// TestStream_newStartupStream_NoAnonymous verifies that an entry without "anonymous" grants nothing
func TestStream_newStartupStream_NoAnonymous(t *testing.T) {

	streamService := &Stream{}

	stream, err := streamService.newStartupStream(mapof.Any{"templateId": "article", "token": "home"})

	require.NoError(t, err)
	require.Empty(t, stream.Groups)
	require.False(t, stream.RolesToGroupIDs("viewer").IsAnonymous())
	require.Equal(t, "default", stream.StateID.Value(), "a Stream starts in the default State")
}

// TestStream_newStartupStream_StateID verifies that "stateId" is applied through the schema, beside "anonymous"
func TestStream_newStartupStream_StateID(t *testing.T) {

	streamService := &Stream{}

	stream, err := streamService.newStartupStream(mapof.Any{
		"templateId": "article",
		"token":      "home",
		"stateId":    "published",
		"anonymous":  "viewer",
	})

	require.NoError(t, err)
	require.Equal(t, "published", stream.StateID.Value())
	require.True(t, stream.RolesToGroupIDs("viewer").IsAnonymous())
}

// TestStream_validateStartupStream verifies that an entry may name only a State and anonymous
// roles that its Template defines
func TestStream_validateStartupStream(t *testing.T) {

	streamService := newStartupAnonymousService()

	check := func(data mapof.Any) error {
		t.Helper()

		stream, err := streamService.newStartupStream(data)
		require.NoError(t, err, "the entry must build before it is validated")

		return streamService.validateStartupStream(&stream, data)
	}

	accepted := func(data mapof.Any, message string) {
		t.Helper()
		require.NoError(t, check(data), message)
	}

	refused := func(data mapof.Any, message string) {
		t.Helper()
		require.Error(t, check(data), message)
	}

	// Entries that a Template defines
	accepted(mapof.Any{"templateId": "article"}, "no State and no roles")
	accepted(mapof.Any{"templateId": "article", "stateId": "published", "anonymous": "viewer"}, "a published page")
	accepted(mapof.Any{"templateId": "article", "stateId": "default"}, "the default State, named")
	accepted(mapof.Any{"templateId": "article", "anonymous": []any{"viewer", "editor"}}, "a list of roles")
	accepted(mapof.Any{"templateId": "article", "anonymous": ""}, "an empty role")
	accepted(mapof.Any{"templateId": "published-only"}, "an unnamed State is not checked")

	// States that the Template does not define
	refused(mapof.Any{"templateId": "article", "stateId": "publishd"}, "a misspelled State")
	refused(mapof.Any{"templateId": "published-only", "stateId": "default"}, "a State another Template defines")

	// Roles that the Template does not define
	refused(mapof.Any{"templateId": "article", "anonymous": "viewr"}, "a misspelled role")
	refused(mapof.Any{"templateId": "article", "anonymous": " viewer"}, "a role with a space")
	refused(mapof.Any{"templateId": "article", "anonymous": []any{"viewer", "commenter"}}, "one undefined role in a list")
	refused(mapof.Any{"templateId": "published-only", "anonymous": "editor"}, "a role another Template defines")

	// Magic roles, which Groups never grants
	for _, role := range []string{"anonymous", "authenticated", "author", "owner", "self"} {
		refused(mapof.Any{"templateId": "article", "anonymous": role}, "the magic role "+role)
	}

	// A Template that does not load
	refused(mapof.Any{"templateId": "unknown"}, "an unknown Template")
}

// TestStream_Startup_RefusesUndefinedRole verifies that Startup stops at an entry that fails
// validation, before it saves any Stream
func TestStream_Startup_RefusesUndefinedRole(t *testing.T) {

	streamService := newStartupAnonymousService()

	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	theme := model.NewTheme("test", nil)
	theme.StartupStreams = append(theme.StartupStreams, mapof.Any{
		"templateId": "article",
		"token":      "home",
		"stateId":    "published",
		"anonymous":  "owner",
	})

	require.Error(t, streamService.Startup(session, &theme))

	count, err := streamService.Count(session, exp.All())
	require.NoError(t, err)
	require.Zero(t, count, "no Stream is saved")
}
