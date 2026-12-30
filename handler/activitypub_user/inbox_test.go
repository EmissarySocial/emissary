package activitypub_user

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// inboxActivityDocument builds a streams.Document for the suppress-storage table below.
func inboxActivityDocument(activityType string, addressing []any, object any) streams.Document {

	value := mapof.Any{
		vocab.PropertyType:  activityType,
		vocab.PropertyActor: "https://example.com/@sender",
	}

	if addressing != nil {
		value[vocab.PropertyTo] = addressing
	}

	if object != nil {
		value[vocab.PropertyObject] = object
	}

	return streams.NewDocument(value)
}

// TestInbox_SuppressStorage pins the 4B storage gate: a MUTED actor's plain, non-public Create, and
// MLS for a User the Domain bars from MLS, are suppressed. Everything else stores.
func TestInbox_SuppressStorage(t *testing.T) {

	muted := model.RuleDisposition{Action: model.RuleActionMute}
	blocked := model.RuleDisposition{Action: model.RuleActionBlock}
	clean := model.RuleDisposition{}

	privateTo := []any{"https://this.server/@recipient"}
	publicTo := []any{vocab.NamespaceActivityStreamsPublic}

	plainNote := map[string]any{vocab.PropertyType: "Note", vocab.PropertyContent: "Hello"}
	mlsNote := map[string]any{vocab.PropertyType: "Note", vocab.PropertyMediaType: vocab.MediaTypeMLS}

	// The one suppressed shape: muted + Create + non-public + non-MLS
	directMessage := inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, plainNote)
	require.True(t, inbox_SuppressStorage(muted, directMessage, true))

	// A clean or blocked disposition never suppresses (blocked non-MLS never reaches this gate anyway)
	require.False(t, inbox_SuppressStorage(clean, directMessage, true))
	require.False(t, inbox_SuppressStorage(blocked, directMessage, true))

	// MLS is never dropped, even from a muted or blocked sender (4B)
	mlsMessage := inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, mlsNote)
	require.False(t, inbox_SuppressStorage(muted, mlsMessage, true))
	require.False(t, inbox_SuppressStorage(blocked, mlsMessage, true))
	require.False(t, inbox_SuppressStorage(clean, mlsMessage, true))

	// MLS for a User the Domain bars from MLS is never stored, whatever the sender's disposition
	require.True(t, inbox_SuppressStorage(clean, mlsMessage, false))
	require.True(t, inbox_SuppressStorage(muted, mlsMessage, false))
	require.True(t, inbox_SuppressStorage(blocked, mlsMessage, false))

	// Barring MLS does not touch plain messages: only the mute rule decides those
	require.True(t, inbox_SuppressStorage(muted, directMessage, false))
	require.False(t, inbox_SuppressStorage(clean, directMessage, false))

	// Public-addressed or link-shaped "MLS" is not an MLS Create, so it keeps the normal rules
	publicMLS := inboxActivityDocument(vocab.ActivityTypeCreate, publicTo, mlsNote)
	require.False(t, inbox_SuppressStorage(clean, publicMLS, false))

	linkedMLS := inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, "https://example.com/mls/1")
	require.False(t, inbox_SuppressStorage(clean, linkedMLS, false))

	// A muted actor's public post passes this gate; inbox_DropContent drops it and still routes it
	publicPost := inboxActivityDocument(vocab.ActivityTypeCreate, publicTo, plainNote)
	require.False(t, inbox_SuppressStorage(muted, publicPost, true))

	// RULE: only Create is suppressed. Likes and Undos carry no addressing (IsPublic is FALSE for
	// them), so an addressing-only test would swallow muted aggregates (R9) and subtractive
	// actions (D6).
	mutedLike := inboxActivityDocument(vocab.ActivityTypeLike, nil, "https://this.server/post/1")
	require.False(t, inbox_SuppressStorage(muted, mutedLike, true))

	mutedUndo := inboxActivityDocument(vocab.ActivityTypeUndo, nil, "https://example.com/likes/1")
	require.False(t, inbox_SuppressStorage(muted, mutedUndo, true))

	mutedDelete := inboxActivityDocument(vocab.ActivityTypeDelete, nil, "https://example.com/notes/1")
	require.False(t, inbox_SuppressStorage(muted, mutedDelete, true))
}

// TestInbox_DropContent pins the receipt drop: someone else's post that the User's rules mute or
// block (by sender or by content) is never stored, while reactions, retractions, and MLS are.
func TestInbox_DropContent(t *testing.T) {

	muted := model.RuleDisposition{Action: model.RuleActionMute}
	blocked := model.RuleDisposition{Action: model.RuleActionBlock}
	clean := model.RuleDisposition{}

	privateTo := []any{"https://this.server/@recipient"}
	publicTo := []any{vocab.NamespaceActivityStreamsPublic}

	plainNote := map[string]any{vocab.PropertyType: "Note", vocab.PropertyContent: "Hello"}
	mlsNote := map[string]any{vocab.PropertyType: "Note", vocab.PropertyMediaType: vocab.MediaTypeMLS}

	// Content deliveries drop when muted or blocked, public or not
	for _, activityType := range []string{vocab.ActivityTypeCreate, vocab.ActivityTypeUpdate, vocab.ActivityTypeAnnounce} {
		publicPost := inboxActivityDocument(activityType, publicTo, plainNote)
		require.True(t, inbox_DropContent(muted, publicPost), activityType)
		require.True(t, inbox_DropContent(blocked, publicPost), activityType)
		require.False(t, inbox_DropContent(clean, publicPost), activityType)
	}

	require.True(t, inbox_DropContent(muted, inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, plainNote)))

	// RULE: MLS is never dropped for its sender (4B)
	require.False(t, inbox_DropContent(muted, inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, mlsNote)))
	require.False(t, inbox_DropContent(blocked, inboxActivityDocument(vocab.ActivityTypeCreate, privateTo, mlsNote)))

	// RULE: reactions and retractions are never dropped, so R9 aggregates and D6 retractions apply
	for _, activityType := range []string{vocab.ActivityTypeLike, vocab.ActivityTypeDislike, vocab.ActivityTypeUndo, vocab.ActivityTypeDelete, vocab.ActivityTypeFollow, vocab.ActivityTypeMove} {
		reaction := inboxActivityDocument(activityType, nil, "https://example.com/notes/1")
		require.False(t, inbox_DropContent(muted, reaction), activityType)
		require.False(t, inbox_DropContent(blocked, reaction), activityType)
	}
}

// TestGetInboxCollection_DirectMessages_MLS_RefusesAUserTheDomainBars verifies that the MLS inbox
// answers 403, before reading the inbox, when the Domain's MLS mode does not allow the User.
func TestGetInboxCollection_DirectMessages_MLS_RefusesAUserTheDomainBars(t *testing.T) {

	request := httptest.NewRequest(http.MethodGet, "https://example.com/@me/pub/inbox/direct-messages/mls", nil)
	recorder := httptest.NewRecorder()
	ctx := &steranko.Context{Context: echo.New().NewContext(request, recorder)}

	// A zero Factory caches a new Domain, whose MLS mode is NONE, and has no inbox to read
	user := model.NewUser()
	err := GetInboxCollection_DirectMessages_MLS(ctx, &service.Factory{}, nil, &user)

	require.Error(t, err)
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	require.Empty(t, recorder.Body.String())
}
