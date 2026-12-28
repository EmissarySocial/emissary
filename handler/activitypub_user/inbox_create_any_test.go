package activitypub_user

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestInboxCreateOrUpdate_DropsCreateWithoutObject confirms that a Create or Update that does not
// carry an object is accepted and dropped.
func TestInboxCreateOrUpdate_DropsCreateWithoutObject(t *testing.T) {

	// BUG-225: every shape below must stop at the RULE. The empty Context has no factory,
	// so reaching the newsfeed or context steps would panic.
	selfURL := "https://social.example.com/activities/self"
	loopA := "https://social.example.com/activities/a"
	loopB := "https://social.example.com/activities/b"

	client := &createTestClient{documents: map[string]mapof.Any{
		selfURL: publicCreate(selfURL, selfURL),
		loopA:   publicCreate(loopA, loopB),
		loopB:   publicCreate(loopB, loopA),
	}}

	shapes := map[string]mapof.Any{
		"no object":             publicCreate("https://social.example.com/activities/empty", nil),
		"embedded Create":       publicCreate("https://social.example.com/activities/outer", publicCreate("https://social.example.com/activities/inner", mapof.Any{vocab.PropertyType: vocab.ObjectTypeNote})),
		"Create of itself":      client.documents[selfURL],
		"two Creates in a loop": client.documents[loopA],
	}

	for name, value := range shapes {
		activity := streams.NewDocument(value, streams.WithClient(client))
		require.NoError(t, inbox_CreateOrUpdate(Context{}, activity), name)
	}
}

// TestInboxCreateOrUpdate_ReportsFailedLoad confirms that an object URL that cannot be loaded
// returns an error, so that the sender retries the delivery.
func TestInboxCreateOrUpdate_ReportsFailedLoad(t *testing.T) {

	client := &createTestClient{documents: map[string]mapof.Any{}}
	value := publicCreate("https://social.example.com/activities/missing", "https://social.example.com/notes/missing")

	err := inbox_CreateOrUpdate(Context{}, streams.NewDocument(value, streams.WithClient(client)))
	require.True(t, derp.IsNotFound(err))
}

// publicCreate returns a public Create activity wrapping the provided object
func publicCreate(id string, object any) mapof.Any {

	result := mapof.Any{
		vocab.PropertyID:    id,
		vocab.PropertyType:  vocab.ActivityTypeCreate,
		vocab.PropertyActor: "https://social.example.com/@sender",
		vocab.PropertyTo:    []any{vocab.NamespaceActivityStreamsPublic},
	}

	if object != nil {
		result[vocab.PropertyObject] = object
	}

	return result
}

// createTestClient is a streams.Client that serves fixed documents by URL
type createTestClient struct {
	documents map[string]mapof.Any
}

// SetRootClient implements the streams.Client interface
func (client *createTestClient) SetRootClient(streams.Client) {}

// Load implements the streams.Client interface, returning the fixed document for this URL
func (client *createTestClient) Load(url string, _ ...any) (streams.Document, error) {

	if document, exists := client.documents[url]; exists {
		return streams.NewDocument(document, streams.WithClient(client)), nil
	}

	return streams.NilDocument(), derp.NotFound("createTestClient.Load", "Document not found", url)
}

// Save implements the streams.Client interface
func (client *createTestClient) Save(streams.Document) error {
	return nil
}

// Delete implements the streams.Client interface
func (client *createTestClient) Delete(string) error {
	return nil
}

// TestInboxIsOwnUpdate confirms that only an Update of an object on its actor's own origin
// reloads the cached copy of that object.
func TestInboxIsOwnUpdate(t *testing.T) {

	// BUG-006002: publicCreate's actor is on social.example.com
	note := func(id string) mapof.Any {
		return mapof.Any{vocab.PropertyID: id, vocab.PropertyType: vocab.ObjectTypeNote}
	}

	test := func(name string, activityType string, object mapof.Any, expected bool) {
		value := publicCreate("https://social.example.com/activities/1", object)
		value[vocab.PropertyType] = activityType

		activity := streams.NewDocument(value)
		require.Equal(t, expected, inbox_IsOwnUpdate(activity, activity.Object()), name)
	}

	test("Update of an own object", vocab.ActivityTypeUpdate, note("https://social.example.com/notes/1"), true)
	test("Create of an own object", vocab.ActivityTypeCreate, note("https://social.example.com/notes/1"), false)
	test("Update of an object on another origin", vocab.ActivityTypeUpdate, note("https://other.example.com/notes/1"), false)
	test("Update of an object with no id", vocab.ActivityTypeUpdate, note(""), false)
}
