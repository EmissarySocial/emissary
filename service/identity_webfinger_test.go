package service

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// phishingHandles are typed identifiers that once put a working link into the guest-code message (BUG-006215)
var phishingHandles = []string{
	`@"<a href='https://phish.example'>Verify your account</a>"@evil.example`,
	`@<a/href='https://phish.example'>Verify</a>@evil.example`,
	`@"<b>"@evil.example`,
	`@a&lt;b@evil.example`,
	`https://evil.example/<a href='https://phish.example'>Verify</a>`,
	`https://evil.example/"><b>`,
}

/******************************************
 * Identifier validation
 ******************************************/

// TestIsValidHandle pins which typed handles pass, including the internationalized examples
// from https://swicg.github.io/activitypub-webfinger/internationalized
func TestIsValidHandle(t *testing.T) {

	accepts := func(handle string) {
		t.Helper()
		require.True(t, isValidHandle(handle), "handle %q should be accepted", handle)
	}

	refuses := func(handle string) {
		t.Helper()
		require.False(t, isValidHandle(handle), "handle %q should be refused", handle)
	}

	// Ordinary handles
	accepts("@user1@example.net")
	accepts("@bob@good.example")
	accepts("@first.last_name-2@sub.example.com")

	// Internationalized userparts and hosts
	accepts("@renée@café.example")
	accepts("@иван@எடுத்துக்காட்டு.example")
	accepts("@ελπίδα@ఉదాహరణ.example")
	accepts("@小明@example.中国")
	accepts("@ليلى@ምሳሌ.example")
	accepts("@שרה@example.net")
	accepts("@민수@example.net")
	accepts("@さくら@example.net")
	accepts("@anne.o'neill+notes@example.net")

	// Markup and anything that is not a bare @user@host
	refuses(`@"<a href='https://phish.example'>Verify your account</a>"@evil.example`)
	refuses(`@<a/href='https://phish.example'>Verify</a>@evil.example`)
	refuses(`@"<b>"@evil.example`)
	refuses(`@"quoted"@evil.example`)
	refuses(`@a&lt;b@evil.example`)
	refuses(`@a"b@evil.example`)
	refuses(`@Barry Gibbs <bg@example.com>`)
	refuses(`@has space@example.net`)
	refuses(`@a@@example.net`)
	refuses(`@@example.net`)
	refuses(`@user@`)
	refuses(`@user`)
	refuses(`@`)
	refuses(`user@example.net`)
	refuses(` @user@example.net`)
	refuses("@user@example.net\n")
	refuses("@us\x00er@example.net")
	refuses("@\xff\xfe@example.net")
	refuses("")
}

// TestIsValidActorURL pins which typed profile URLs pass
func TestIsValidActorURL(t *testing.T) {

	accepts := func(value string) {
		t.Helper()
		require.True(t, isValidActorURL(value), "URL %q should be accepted", value)
	}

	refuses := func(value string) {
		t.Helper()
		require.False(t, isValidActorURL(value), "URL %q should be refused", value)
	}

	accepts("https://mastodon.social/users/bob")
	accepts("https://mastodon.social/@bob")
	accepts("http://localhost:8080/@bob")
	accepts("https://xn--caf-dma.net/@renee")
	accepts("https://example.net/users/o'neill")

	// Markup re-encodes, so it is refused
	refuses(`https://evil.net/<a href='https://phish.net'>Verify</a>`)
	refuses(`https://evil.net/"><b>`)
	refuses(`https://evil.net/has space`)

	// A Unicode host re-encodes too; the handle form still works for these
	refuses("https://café.net/@renee")

	// The host must be a real hostname (found by FuzzIsValidActorURL)
	refuses(`http://"`)
	refuses(`https://<b>/`)
	refuses("https://evil.notatld/@bob")
	refuses("https:///path")
	refuses("https://")

	// Not an absolute http(s) URL
	refuses("javascript:alert(1)")
	refuses("ftp://example.net/bob")
	refuses("/users/bob")
	refuses("https://exa mple.net/")
	refuses("")
}

// TestGuessIdentifierType_RefusesMarkup pins that a handle or URL carrying markup has no type
func TestGuessIdentifierType_RefusesMarkup(t *testing.T) {

	service := Identity{}

	require.Equal(t, model.IdentifierTypeWebfinger, service.GuessIdentifierType("@bob@good.example"))
	require.Equal(t, model.IdentifierTypeWebfinger, service.GuessIdentifierType("@renée@café.example"))
	require.Equal(t, model.IdentifierTypeActivityPub, service.GuessIdentifierType("https://good.net/@bob"))
	require.Equal(t, model.IdentifierTypeEmail, service.GuessIdentifierType("sarah@connor.example"))
	require.Equal(t, "", service.GuessIdentifierType("not an identifier"))
	require.Equal(t, "", service.GuessIdentifierType(""))

	for _, identifier := range phishingHandles {
		require.Equal(t, "", service.GuessIdentifierType(identifier), "identifier %q", identifier)
	}
}

// FuzzIsValidHandle checks that no accepted handle can carry markup or whitespace
func FuzzIsValidHandle(f *testing.F) {

	for _, seed := range append([]string{"@bob@good.example", "@renée@café.example", "@anne.o'neill+notes@example.net"}, phishingHandles...) {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {
		if isValidHandle(value) {
			require.False(t, strings.ContainsAny(value, "<>\" \t\r\n"), "accepted %q", value)
		}
	})
}

// FuzzIsValidActorURL checks that no accepted profile URL can carry markup or whitespace
func FuzzIsValidActorURL(f *testing.F) {

	for _, seed := range append([]string{"https://good.net/@bob", "http://localhost/@bob", `http://"`}, phishingHandles...) {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {
		if isValidActorURL(value) {
			require.False(t, strings.ContainsAny(value, "<>\" \t\r\n"), "accepted %q", value)
		}
	})
}

/******************************************
 * SendGuestCode
 ******************************************/

// TestSendGuestCode_RefusesMarkupInHandle verifies that both Fediverse types refuse a handle or URL
// carrying markup before any lookup, whichever type the form declared, and without quoting it
func TestSendGuestCode_RefusesMarkupInHandle(t *testing.T) {

	// BUG-006215: PostIdentityIdentifier takes identifierType from the form, so GuessIdentifierType never runs
	for _, identifierType := range []string{model.IdentifierTypeWebfinger, model.IdentifierTypeActivityPub} {
		for _, identifier := range phishingHandles {
			t.Run(identifierType+" "+identifier, func(t *testing.T) {

				loader := &stubActorLoader{actors: map[string]streams.Document{}}
				service, session := newIdentityTestService(loader)

				err := service.SendGuestCode(session, nil, identifierType, identifier)
				require.True(t, derp.IsBadRequest(err), "%v", err)
				require.Equal(t, "Please enter a valid Fediverse handle or profile URL", derp.RootMessage(err))
				require.Zero(t, loader.calls, "a refused identifier is never looked up")
				require.Empty(t, drainTasks(t, session))
				secretcheck.RequireAbsent(t, err, identifier)
			})
		}
	}
}

// TestSendGuestCode_AcceptsEitherDeclaredType pins that a valid handle passes whichever Fediverse type a form declared
func TestSendGuestCode_AcceptsEitherDeclaredType(t *testing.T) {

	// URL identifiers need a real TLD to pass uri.ParseURL
	bob := newActor("https://good.net/@bob", "bob", "Bob")
	loader := &stubActorLoader{
		actors: map[string]streams.Document{
			"@bob@good.net":         bob,
			"https://good.net/@bob": bob,
		},
	}

	service, session := newIdentityTestService(loader)

	require.NoError(t, service.SendGuestCode(session, nil, model.IdentifierTypeActivityPub, "@bob@good.net"))
	require.NoError(t, service.SendGuestCode(session, nil, model.IdentifierTypeWebfinger, "https://good.net/@bob"))
	require.Len(t, drainTasks(t, session), 2)
}

// TestSendGuestCode_GreetsResolvedActor verifies that the message names the actor the handle resolved to,
// never the typed handle, even when that handle's server points it at someone else
func TestSendGuestCode_GreetsResolvedActor(t *testing.T) {

	// evil.example's WebFinger names Bob's actor, as any server may (there is no loop-back check)
	loader := &stubActorLoader{
		actors: map[string]streams.Document{
			"@support@evil.example": newActor("https://good.example/@bob", "bob", "Bob"),
		},
	}

	service, session := newIdentityTestService(loader)
	require.NoError(t, service.SendGuestCode(session, nil, model.IdentifierTypeWebfinger, "@support@evil.example"))

	content, mention := sentGuestMessage(t, session)
	require.True(t, strings.HasPrefix(content, "Hello @bob@good.example<br><br>"), content)
	require.NotContains(t, content, "evil.example")
	require.NotContains(t, content, "support")
	require.Equal(t, "@bob@good.example", mention["name"])
	require.Equal(t, "https://good.example/@bob", mention["href"])
}

// TestSendGuestCode_EscapesResolvedHandle verifies that markup in a remote actor's username reaches the message as text
func TestSendGuestCode_EscapesResolvedHandle(t *testing.T) {

	// A remote server chooses preferredUsername. hannibal's String() strips tags and then unescapes
	// entities, so an escaped tag in the remote document comes back as live markup.
	const username = `&lt;a href='https://phish.example'&gt;x&lt;/a&gt;`
	const unescaped = `<a href='https://phish.example'>x</a>`

	actor := newActor("https://good.example/@bob", username, "Bob")
	require.Equal(t, unescaped, actor.PreferredUsername(), "precondition: the remote username reads back as markup")

	loader := &stubActorLoader{
		actors: map[string]streams.Document{
			"@bob@good.example": actor,
		},
	}

	service, session := newIdentityTestService(loader)
	require.NoError(t, service.SendGuestCode(session, nil, model.IdentifierTypeWebfinger, "@bob@good.example"))

	content, mention := sentGuestMessage(t, session)
	require.True(t, strings.HasPrefix(content, "Hello @&lt;a href=&#39;https://phish.example&#39;&gt;x&lt;/a&gt;@good.example<br><br>"), content)
	require.NotContains(t, content, "phish.example'")
	require.Equal(t, 1, strings.Count(content, "<a "), "the sign-in link is the only link")

	// The Mention name is JSON text, not HTML, so it keeps the handle as it is
	require.Equal(t, "@"+unescaped+"@good.example", mention["name"])
}

// TestSendGuestCode_GreetsActorWithoutHandle verifies the plain greeting for an actor with no preferredUsername
func TestSendGuestCode_GreetsActorWithoutHandle(t *testing.T) {

	loader := &stubActorLoader{
		actors: map[string]streams.Document{
			"https://good.net/users/1": newActor("https://good.net/users/1", "", "Nobody"),
		},
	}

	service, session := newIdentityTestService(loader)
	require.NoError(t, service.SendGuestCode(session, nil, model.IdentifierTypeActivityPub, "https://good.net/users/1"))

	content, mention := sentGuestMessage(t, session)
	require.True(t, strings.HasPrefix(content, "Hello,<br><br>"), content)
	require.NotContains(t, mention, "name")
	require.Equal(t, "https://good.net/users/1", mention["href"])
}

// drainTasks returns the tasks spooled on the session's context, failing the test when it carries no spool
func drainTasks(t *testing.T, session data.Session) []queue.Task {

	t.Helper()

	spool := postcommit.From(session.Context())

	if spool == nil {
		require.FailNow(t, "the session carries no postcommit spool")
		return nil
	}

	return spool.Drain()
}

// sentGuestMessage drains the one queued guest-code activity and returns its Note content and Mention
func sentGuestMessage(t *testing.T, session data.Session) (string, mapof.Any) {

	t.Helper()

	tasks := drainTasks(t, session)
	require.Len(t, tasks, 1)

	object, ok := tasks[0].Arguments["object"].(mapof.Any)
	require.True(t, ok, "the activity carries its Note as a map")

	content, ok := object["content"].(string)
	require.True(t, ok, "the Note has content")

	tags, ok := object["tag"].([]mapof.Any)
	require.True(t, ok, "the Note carries its tags as maps")
	require.Len(t, tags, 1)
	require.Equal(t, "Mention", tags[0]["type"])

	return content, tags[0]
}
