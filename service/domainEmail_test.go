package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFollowerPost verifies which activities bring a post to email, and what the email shows of it
func TestFollowerPost(t *testing.T) {

	note := map[string]any{"id": "https://example.com/notes/1", "type": "Note", "content": "Hello"}

	// test checks the post that one activity brings, if any
	test := func(name string, activity map[string]any, expected followerEmailPost, isPost bool) {
		t.Run(name, func(t *testing.T) {
			post, ok := followerPost(activity)
			require.Equal(t, isPost, ok)
			require.Equal(t, expected, post)
		})
	}

	hello := followerEmailPost{ContentHTML: "Hello", URL: "https://example.com/notes/1"}
	none := followerEmailPost{}

	test("a Create of a Note", map[string]any{"type": "Create", "object": note}, hello, true)
	test("an object as mapof.Any", map[string]any{"type": "Create", "object": mapof.Any(note)}, hello, true)
	test("a Create of a Stream with no body", map[string]any{"type": "Create", "object": map[string]any{"id": "https://example.com/1", "type": "Event", "name": "Tour date"}}, followerEmailPost{Title: "Tour date", URL: "https://example.com/1"}, true)
	test("the link is the id, not the url", map[string]any{"type": "Create", "object": map[string]any{"id": "https://example.com/1", "url": "https://example.com/1.mp3", "type": "Audio", "name": "Song"}}, followerEmailPost{Title: "Song", URL: "https://example.com/1"}, true)

	test("a Create of an Article with only a name", map[string]any{"type": "Create", "object": map[string]any{"type": "Article", "name": "Title"}}, followerEmailPost{Title: "Title"}, true)

	test("an Update of a Note", map[string]any{"type": "Update", "object": note}, none, false)
	test("an Announce of a Note", map[string]any{"type": "Announce", "object": note}, none, false)
	test("an Announce of a Create of a Note", map[string]any{"type": "Announce", "object": map[string]any{"type": "Create", "object": note}}, none, false)
	test("a Create of a Person", map[string]any{"type": "Create", "object": map[string]any{"type": "Person", "name": "Author"}}, none, false)
	test("a Create of an empty Note", map[string]any{"type": "Create", "object": map[string]any{"type": "Note"}}, none, false)
	test("a Create of a Note whose content is null", map[string]any{"type": "Create", "object": map[string]any{"type": "Note", "content": nil}}, none, false)
	test("a Create of an object named by its URL", map[string]any{"type": "Create", "object": "https://remote.example/notes/1"}, none, false)
	test("a Create with no object", map[string]any{"type": "Create"}, none, false)
	test("an Update of a Person", map[string]any{"type": "Update", "object": map[string]any{"type": "Person", "name": "Author"}}, none, false)
	test("an Update of a Service", map[string]any{"type": "Update", "object": map[string]any{"type": "Service", "name": "Stream"}}, none, false)
	test("a Delete", map[string]any{"type": "Delete", "object": map[string]any{"type": "Tombstone", "name": "Gone"}}, none, false)
	test("an Announce of a boosted URL", map[string]any{"type": "Announce", "object": "https://remote.example/notes/1"}, none, false)
	test("an Announce of a Delete", map[string]any{"type": "Announce", "object": map[string]any{"type": "Delete", "object": "https://remote.example/notes/1"}}, none, false)
	test("an Announce of a Create of a URL", map[string]any{"type": "Announce", "object": map[string]any{"type": "Create", "object": "https://remote.example/notes/1"}}, none, false)
	test("an Undo of a Boost", map[string]any{"type": "Undo", "object": map[string]any{"type": "Announce", "object": note}}, none, false)
	test("a Block", map[string]any{"type": "Block", "object": "https://remote.example/@someone"}, none, false)
	test("an Accept", map[string]any{"type": "Accept", "object": map[string]any{"type": "Follow"}}, none, false)
	test("a Like", map[string]any{"type": "Like", "object": note}, none, false)
	test("no type", map[string]any{"object": note}, none, false)
	test("an empty activity", map[string]any{}, none, false)
	test("a nil activity", nil, none, false)
}

// followerActivityTestFollower returns an email Follower whose address and name must never reach an error
func followerActivityTestFollower() model.Follower {

	follower := model.NewFollower()
	follower.ParentType = model.FollowerTypeUser
	follower.ParentID = primitive.NewObjectID()
	follower.Method = model.FollowerMethodEmail
	follower.Actor.Name = "Sarah Connor"
	follower.Actor.EmailAddress = "sarah@connor.example"

	return follower
}

// renderFollowerActivity renders the shipped follower-activity body and subject for one activity
func renderFollowerActivity(t *testing.T, activity mapof.Any, actor model.PersonLink) (string, string) {

	t.Helper()

	email := loadEmbeddedEmail(t, "email-follower-activity", "follower-activity")
	follower := followerActivityTestFollower()

	post, isPost := followerPost(activity)
	require.True(t, isPost, "the activity must bring a post")

	values := followerActivityValues("https://example.com", &follower, actor, post)
	values["Domain_Name"] = "Example"
	values["Domain_Icon"] = ""

	var body strings.Builder
	require.NoError(t, email.Body.Execute(&body, values))

	var subject strings.Builder
	require.NoError(t, email.Subject.Execute(&subject, values))

	return body.String(), subject.String()
}

// TestFollowerActivity_RendersEveryShape renders the shipped email for every kind of activity that
// is emailed, and checks that each shows its post, its link, and its author
func TestFollowerActivity_RendersEveryShape(t *testing.T) {

	// BUG-372: the body piped the object's `content` into htmlMinimal, which stops on a missing
	// value, so a post with no body failed to render for every subscriber
	author := model.PersonLink{Name: "Ben Pate", IconURL: "https://example.com/@ben/pub/avatar", ProfileURL: "https://example.com/@ben"}

	// test renders one activity and checks what the email shows
	test := func(name string, activity mapof.Any, expected ...string) {
		t.Run(name, func(t *testing.T) {
			body, subject := renderFollowerActivity(t, activity, author)

			require.Equal(t, "New Activity From Ben Pate", subject)
			require.Contains(t, body, "Ben Pate")
			require.Contains(t, body, `src="https://example.com/@ben/pub/avatar"`)
			require.NotContains(t, body, `href=""`)
			require.NotContains(t, body, "Sarah Connor", "the subscriber is not the author")

			for _, value := range expected {
				require.Contains(t, body, value)
			}
		})
	}

	article := mapof.Any{"id": "https://example.com/1", "type": "Article", "name": "Our new song", "content": "<p>Have a listen</p>"}

	test("a Create with a name and content", mapof.Any{"type": "Create", "object": article}, "Our new song", "Have a listen", `href="https://example.com/1"`)
	test("a Stream with no body", mapof.Any{"type": "Create", "object": mapof.Any{"id": "https://example.com/2", "type": "Event", "name": "Tour date"}}, "Tour date", `href="https://example.com/2"`)
	test("a Note with no name", mapof.Any{"type": "Create", "object": mapof.Any{"id": "https://example.com/3", "type": "Note", "content": "Just a thought"}}, "Just a thought", `href="https://example.com/3"`)
}

// TestFollowerActivity_RendersWithoutAnIcon verifies that an author with no icon renders no empty image
func TestFollowerActivity_RendersWithoutAnIcon(t *testing.T) {

	activity := mapof.Any{"type": "Create", "object": mapof.Any{"id": "https://example.com/1", "type": "Note", "content": "Hello"}}
	body, _ := renderFollowerActivity(t, activity, model.PersonLink{Name: "Ben Pate"})

	require.NotContains(t, body, `src=""`)
	require.Contains(t, body, "Ben Pate")
}

// parentActorStub returns a fixed actor, or fails, and counts its calls
type parentActorStub struct {
	actor model.PersonLink
	err   error
	calls int
}

// LoadParentActor returns the stub's actor or error
func (stub *parentActorStub) LoadParentActor(_ data.Session, _ *model.Follower) (model.PersonLink, error) {
	stub.calls++
	return stub.actor, stub.err
}

// newFollowerActivityTestService returns a DomainEmail that holds the shipped follower-activity
// email and has no SMTP connection, so every send fails
func newFollowerActivityTestService(t *testing.T, parentActors parentActorLoader) DomainEmail {

	t.Helper()

	serverEmail := testServerEmail()
	serverEmail.emails["follower-activity"] = loadEmbeddedEmail(t, "email-follower-activity", "follower-activity")

	return DomainEmail{
		serverEmail:   &serverEmail,
		domainService: &Domain{},
		parentActors:  parentActors,
	}
}

// TestSendFollowerActivity_SendsNothingWithoutAPost verifies that an activity with no post sends
// nothing, and loads nothing
func TestSendFollowerActivity_SendsNothingWithoutAPost(t *testing.T) {

	stub := &parentActorStub{}
	service := newFollowerActivityTestService(t, stub)
	follower := followerActivityTestFollower()

	// The send would fail, because no SMTP connection is configured, so a nil error proves nothing was sent
	for _, activity := range []mapof.Any{
		{"type": "Delete", "object": mapof.Any{"id": "https://example.com/1", "type": "Tombstone"}},
		{"type": "Undo", "object": mapof.Any{"type": "Announce", "object": "https://remote.example/1"}},
		{"type": "Announce", "object": "https://remote.example/1"},
		{"type": "Create", "object": mapof.Any{"type": "Note"}},
	} {
		require.NoError(t, service.SendFollowerActivity(nil, &follower, activity))
	}

	require.Zero(t, stub.calls)
}

// TestSendFollowerActivity_ErrorNamesNoSubscriber verifies that a failed send names the Follower by
// id, and never carries the subscriber's address or name
func TestSendFollowerActivity_ErrorNamesNoSubscriber(t *testing.T) {

	// BUG-372 Defect B: the error carried the subscriber's address, and its caller attached the
	// whole Follower, so both were stored in ErrorLog
	follower := followerActivityTestFollower()
	activity := mapof.Any{"type": "Create", "object": mapof.Any{"id": "https://example.com/1", "type": "Note", "content": "Hello"}}

	// requireNoSubscriber checks one error for the subscriber's address and name
	requireNoSubscriber := func(t *testing.T, err error) {
		t.Helper()
		require.Error(t, err)
		secretcheck.RequireAbsent(t, err, "sarah@connor.example")
		secretcheck.RequireAbsent(t, err, "Sarah Connor")
	}

	t.Run("a send that fails", func(t *testing.T) {
		stub := &parentActorStub{actor: model.PersonLink{Name: "Ben Pate"}}
		service := newFollowerActivityTestService(t, stub)
		requireNoSubscriber(t, service.SendFollowerActivity(nil, &follower, activity))
		require.Equal(t, 1, stub.calls)
	})

	t.Run("an actor that cannot be loaded", func(t *testing.T) {
		service := newFollowerActivityTestService(t, &parentActorStub{err: derp.Internal("test", "Synthetic failure")})
		requireNoSubscriber(t, service.SendFollowerActivity(nil, &follower, activity))
	})

	t.Run("a confirmation that fails", func(t *testing.T) {
		serverEmail := testServerEmail()
		serverEmail.emails["follower-confirmation"] = loadEmbeddedEmail(t, "email-follower-confirmation", "follower-confirmation")
		service := DomainEmail{serverEmail: &serverEmail, domainService: &Domain{}}
		requireNoSubscriber(t, service.SendFollowerConfirmation(model.PersonLink{Name: "Ben Pate"}, &follower))
	})
}

// FuzzFollowerPost verifies that any JSON activity is read without panicking, that a post always has
// something to show, and that every post renders in the shipped email
func FuzzFollowerPost(f *testing.F) {

	f.Add(`{"type":"Create","object":{"id":"https://example.com/1","type":"Note","content":"Hello"}}`)
	f.Add(`{"type":"Announce","object":{"type":"Create","object":{"type":"Article","name":"Song"}}}`)
	f.Add(`{"type":"Create","object":{"type":"Note","content":null,"name":{"en":"x"}}}`)
	f.Add(`{"type":"Update","object":{"type":"Person","name":"Author"}}`)
	f.Add(`{"type":"Create","object":{"type":"Note","content":"<script>alert(1)</script>"}}`)
	f.Add(`{"type":["Create","Update"],"object":[{"name":"a"},{"name":"b"}]}`)

	email := loadEmbeddedEmail(f, "email-follower-activity", "follower-activity")
	follower := followerActivityTestFollower()

	f.Fuzz(func(t *testing.T, document string) {

		activity := mapof.NewAny()

		if err := json.Unmarshal([]byte(document), &activity); err != nil {
			return
		}

		post, isPost := followerPost(activity)

		if !isPost {
			require.Equal(t, followerEmailPost{}, post)
			return
		}

		require.True(t, (post.Title != "") || (post.ContentHTML != ""))

		values := followerActivityValues("https://example.com", &follower, model.PersonLink{}, post)
		values["Domain_Name"] = "Example"
		values["Domain_Icon"] = ""

		var body strings.Builder
		require.NoError(t, email.Body.Execute(&body, values))
		require.NotContains(t, body.String(), "<script>")
	})
}

// TestSendWelcome_ErrorNamesNoAddress verifies that a welcome email that fails names the new User
// by username, and never by the address they registered with
func TestSendWelcome_ErrorNamesNoAddress(t *testing.T) {

	jwtService := newTestJWT(mockdb.New())

	// No welcome email is loaded and no SMTP connection is configured, so the send fails
	serverEmail := testServerEmail()
	service := DomainEmail{
		serverEmail:   &serverEmail,
		domainService: &Domain{},
		jwtService:    &jwtService,
	}

	txn := model.NewRegistrationTxn()
	txn.Username = "sarahconnor"
	txn.DisplayName = "Sarah Connor"
	txn.EmailAddress = "sarah@connor.example"

	err := service.SendWelcome(nil, txn)
	require.Error(t, err)
	require.Contains(t, derp.Message(err), "Sending welcome email")
	secretcheck.RequireAbsent(t, err, "sarah@connor.example")

	forms, findErr := secretcheck.Find(err, "sarahconnor")
	require.NoError(t, findErr)
	require.NotEmpty(t, forms, "the error names the User by username")
}

// renderResetCodeEmail renders a shipped email that carries a reset code, and returns its body and subject
func renderResetCodeEmail(t *testing.T, folder string, emailID string) (string, string) {

	t.Helper()

	email := loadEmbeddedEmail(t, folder, emailID)

	user := model.NewUser()
	user.UserID = primitive.NewObjectID()
	user.Username = "sarahconnor"
	user.DisplayName = "Sarah Connor"
	user.EmailAddress = "sarah@connor.example"
	user.PasswordReset = model.NewPasswordReset(model.PasswordResetDurationWelcome)

	values := resetCodeValues(&user)
	values["Domain_URL"] = "https://example.com"
	values["Domain_Name"] = "Example"
	values["Domain_Icon"] = ""

	var body strings.Builder
	require.NoError(t, email.Body.Execute(&body, values))

	var subject strings.Builder
	require.NoError(t, email.Subject.Execute(&subject, values))

	require.Contains(t, body.String(), "/signin/reset-code?userId="+user.UserID.Hex()+"&code="+user.PasswordReset.AuthCode)
	return body.String(), subject.String()
}

// TestInvitationEmail_SaysItIsAnInvitation verifies that the shipped invitation states 24 hours
// and never mentions a password reset (BUG-005985)
func TestInvitationEmail_SaysItIsAnInvitation(t *testing.T) {

	body, subject := renderResetCodeEmail(t, "email-user-invitation", "user-invitation")

	require.Equal(t, "Your new account on Example", subject)
	require.Contains(t, body, "Hi Sarah Connor,")
	require.Contains(t, body, "<b>sarahconnor</b>")
	require.Contains(t, body, "24 hours")
	require.NotContains(t, strings.ToLower(body), "reset your password")
	require.NotContains(t, body, "1 hour.")
}

// TestPasswordResetEmail_SaysOneHour verifies that the shipped reset email keeps its one-hour limit
func TestPasswordResetEmail_SaysOneHour(t *testing.T) {

	body, _ := renderResetCodeEmail(t, "email-user-password-reset", "user-password-reset")

	require.Contains(t, body, "expire in 1 hour.")
	require.Contains(t, body, "reset the password")
}

// TestPasswordResetEmail_NamesTheAccount verifies that the subject and body name the username, so a person
// whose address is shared by several accounts can tell which one each link resets (BUG-006140)
func TestPasswordResetEmail_NamesTheAccount(t *testing.T) {

	body, subject := renderResetCodeEmail(t, "email-user-password-reset", "user-password-reset")

	require.Equal(t, "Reset the password for sarahconnor on Example", subject)
	require.Contains(t, body, "the account <b>sarahconnor</b>")
	require.Contains(t, body, "Account: <b>sarahconnor</b>")
	require.Contains(t, body, "Email address: <b>sarah@connor.example</b>")
}

// TestSendInvitation_ErrorCarriesNoCredential verifies that a failed invitation names the User by
// username, and never carries their address or reset code
func TestSendInvitation_ErrorCarriesNoCredential(t *testing.T) {

	// The invitation email is loaded, but no SMTP connection is configured, so the send fails
	serverEmail := testServerEmail()
	serverEmail.emails["user-invitation"] = loadEmbeddedEmail(t, "email-user-invitation", "user-invitation")

	service := DomainEmail{
		serverEmail:   &serverEmail,
		domainService: &Domain{},
	}

	user := model.NewUser()
	user.UserID = primitive.NewObjectID()
	user.Username = "sarahconnor"
	user.EmailAddress = "sarah@connor.example"
	user.PasswordReset = model.NewPasswordReset(model.PasswordResetDurationWelcome)

	err := service.SendInvitation(&user)
	require.Error(t, err)
	require.Contains(t, derp.Message(err), "Sending invitation email")
	secretcheck.RequireAbsent(t, err, "sarah@connor.example")
	secretcheck.RequireAbsent(t, err, user.PasswordReset.AuthCode)
}

// TestSendInvitation_RefusesAnEmailForAnotherModel verifies that an invitation defined for some
// other object is not sent
func TestSendInvitation_RefusesAnEmailForAnotherModel(t *testing.T) {

	serverEmail := testServerEmail()
	service := DomainEmail{
		serverEmail:   &serverEmail,
		domainService: &Domain{},
	}

	user := model.NewUser()
	err := service.SendInvitation(&user)

	require.Error(t, err)
	require.Contains(t, derp.Message(err), "Sending invitation email")
}

// TestPasswordSetEmail_ConfirmsANewAccount verifies that the shipped password-set email names the
// account and never mentions a reset
func TestPasswordSetEmail_ConfirmsANewAccount(t *testing.T) {

	email := loadEmbeddedEmail(t, "email-user-password-set", "user-password-set")

	values := mapof.Any{
		"UserID":      primitive.NewObjectID().Hex(),
		"Username":    "sarahconnor",
		"Name":        "Sarah Connor",
		"Email":       "sarah@connor.example",
		"Domain_Name": "Example",
		"Domain_Icon": "",
	}

	var body strings.Builder
	require.NoError(t, email.Body.Execute(&body, values))

	var subject strings.Builder
	require.NoError(t, email.Subject.Execute(&subject, values))

	require.Equal(t, "Your password on Example is set", subject.String())
	require.Contains(t, body.String(), "Hi Sarah Connor,")
	require.Contains(t, body.String(), "<b>sarahconnor</b>")
	require.NotContains(t, strings.ToLower(body.String()), "reset")
}

// TestSendPasswordSetConfirmation_ErrorCarriesNoAddress verifies that a failed send names the User
// by username, and never by their address
func TestSendPasswordSetConfirmation_ErrorCarriesNoAddress(t *testing.T) {

	// The email is loaded, but no SMTP connection is configured, so the send fails
	serverEmail := testServerEmail()
	serverEmail.emails["user-password-set"] = loadEmbeddedEmail(t, "email-user-password-set", "user-password-set")

	service := DomainEmail{
		serverEmail:   &serverEmail,
		domainService: &Domain{},
	}

	user := model.NewUser()
	user.Username = "sarahconnor"
	user.EmailAddress = "sarah@connor.example"

	err := service.SendPasswordSetConfirmation(&user)
	require.Error(t, err)
	require.Contains(t, derp.Message(err), "Sending password set email")
	secretcheck.RequireAbsent(t, err, "sarah@connor.example")
}
