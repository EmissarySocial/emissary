package service

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/EmissarySocial/emissary/tools/set"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newUserValidateTestService returns a User service wired to a Stream service, both backed by the
// in-memory session from stream_webfinger_test.go. The User collection starts empty.
func newUserValidateTestService(streams ...model.Stream) (*User, webfingerSession) {

	streamService, session := newStreamWebFingerService([]model.Template{actorTemplate("group")}, streams...)
	service := &User{host: "https://example.com", streamService: streamService}

	return service, session
}

// TestUser_ValidateUsername_RefusesStreamToken pins the other half of the acct: namespace rule (BUG-98):
// a username matching a Stream token in any letter case is refused, or WebFinger would hand that handle to the User.
func TestUser_ValidateUsername_RefusesStreamToken(t *testing.T) {

	service, session := newUserValidateTestService(newActorStream("group", "alice"))

	for _, username := range []string{"alice", "Alice", "ALICE"} {
		err := service.ValidateUsername(session, primitive.NewObjectID(), username)
		require.Error(t, err, "username %q", username)
		require.True(t, derp.IsBadRequest(err), "username %q", username)
	}
}

// TestUser_ValidateUsername_FreeUsername confirms that a username no Stream token claims is accepted
func TestUser_ValidateUsername_FreeUsername(t *testing.T) {

	service, session := newUserValidateTestService(newActorStream("group", "alice"))

	require.NoError(t, service.ValidateUsername(session, primitive.NewObjectID(), "bob"))
}

// TestUser_ValidateUsername_MaxLength accepts a username at the stored limit and refuses one past it
func TestUser_ValidateUsername_MaxLength(t *testing.T) {

	service, session := newUserValidateTestService()

	require.NoError(t, service.ValidateUsername(session, primitive.NewObjectID(), strings.Repeat("a", model.UsernameMaxLength)))

	err := service.ValidateUsername(session, primitive.NewObjectID(), strings.Repeat("a", model.UsernameMaxLength+1))
	require.Error(t, err)
	require.True(t, derp.IsBadRequest(err))
	require.Equal(t, usernameTooLongMessage, derp.Message(err))
}

// TestUser_ValidateUsername_StreamErrorIsNotAvailability confirms that a database failure while
// checking Stream tokens is reported, rather than reading as an available username.
func TestUser_ValidateUsername_StreamErrorIsNotAvailability(t *testing.T) {

	service, session := newUserValidateTestService()
	session.streams.loadError = derp.Internal("test", "database unavailable")

	err := service.ValidateUsername(session, primitive.NewObjectID(), "bob")

	require.Error(t, err)
	require.Equal(t, 500, derp.ErrorCode(err))
}

// TestUser_Save_ErrorsCarryNoUser verifies that a refused save names the User by ID, and never carries
// the password hash or a live reset code into the error log
func TestUser_Save_ErrorsCarryNoUser(t *testing.T) {

	user := model.NewUser()
	user.Password = "$2a$12$abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRS"
	user.PasswordReset.AuthCode = "reset-code-that-takes-over-the-account"

	// A missing email address is refused before the service reads anything
	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	err = (&User{}).Save(session, &user, "test")

	require.True(t, derp.IsBadRequest(err))
	secretcheck.RequireAbsent(t, err, user.Password)
	secretcheck.RequireAbsent(t, err, user.PasswordReset.AuthCode)

	found, findErr := secretcheck.Find(err, user.UserID.Hex())
	require.NoError(t, findErr)
	require.NotEmpty(t, found, "the error should still name the User")
}

/******************************************
 * Untested Paths
 *
 * Save cannot reach its "New User" display name,
 * because it has already refused an empty email
 * address.  It cannot fail at the profile
 * fingerprint, because the actor document always
 * marshals.  SendPasswordResetEmail never succeeds
 * here, and NotifySigninLockout never sends,
 * because no SMTP server is configured.
 ******************************************/

// svcaUserTest contains a User service wired for Save and Delete against a real MongoDB
type svcaUserTest struct {
	service *User
	domain  *Domain
	session svcaSession
	updates chan realtime.Message
}

// newSvcaUserTest returns a User service whose outbox Template declares the given default children
func newSvcaUserTest(t *testing.T, defaultChildren ...mapof.Any) svcaUserTest {

	t.Helper()

	const host = "https://example.com"

	// The Domain record includes a Bluesky connection, so that a change to the bridge setting has work to do
	_, plain := newReplicaSetSession(t)
	session := svcaWrap(plain)

	domainService := NewDomain()
	domainService.themeService = &Theme{}
	record := newPopulatedDomain("example.com")
	record.Connections[model.ConnectionProviderBluesky] = model.Connection{ProviderID: model.ConnectionProviderBluesky, Type: "bridge", Data: mapof.NewAny()}
	require.NoError(t, domainService.Save(plain, &record, "test setup"))

	// The outbox Template scans the status message for hashtags
	templates := newDefaultChildTemplates(defaultChildren...)
	outbox := templates["test-outbox"]
	outbox.TagURL = "/search?q="
	outbox.TagPaths = []string{"statusMessage", "data.missing", "location"}
	templates["test-outbox"] = outbox
	templateService := &Template{templates: templates}

	locator := &Locator{host: host}
	updates := make(chan realtime.Message, 1000)

	streamService := &Stream{
		host:             host,
		templateService:  templateService,
		locatorService:   locator,
		userService:      &User{},
		sseUpdateChannel: updates,
		newSession: func(time.Duration) (data.Session, context.CancelFunc, error) {
			return plain, func() {}, nil
		},
	}

	service := newUserDeleteTestService()
	service.attachmentService = &Attachment{}
	service.connectionService = &Connection{domainService: &domainService}
	service.domainService = &domainService
	service.emailService = &DomainEmail{serverEmail: &ServerEmail{}}
	service.folderService = &Folder{domainService: &domainService, themeService: &Theme{}}
	service.outbox2Service = &Outbox2{locator: locator, host: host}
	service.ruleService = &Rule{activityStreamService: svcaActorLoader{}, userService: &service, ruleSuppressionService: &RuleSuppression{}, host: host}
	service.searchTagService = &SearchTag{}
	service.streamService = streamService
	service.templateService = templateService
	service.sseUpdateChannel = updates
	service.host = host

	return svcaUserTest{service: &service, domain: &domainService, session: session, updates: updates}
}

// newUser returns an unsaved User on the test outbox Template
func (test svcaUserTest) newUser(username string) model.User {
	user := model.NewUser()
	user.Username = username
	user.DisplayName = "User " + username
	user.EmailAddress = username + "@example.com"
	user.OutboxTemplate = "test-outbox"
	return user
}

// save stores a new User through the service, and returns it
func (test svcaUserTest) save(t *testing.T, username string, mutate func(*model.User)) model.User {

	t.Helper()

	user := test.newUser(username)

	if mutate != nil {
		mutate(&user)
	}

	require.NoError(t, test.service.Save(test.session, &user, "test setup"))
	test.session.drainTasks()
	return user
}

// stored returns the User as it is stored now, deleted or not
func (test svcaUserTest) stored(t *testing.T, userID primitive.ObjectID) model.User {
	t.Helper()
	user := model.NewUser()
	require.NoError(t, test.session.Collection("User").Load(exp.Equal("_id", userID), &user))
	return user
}

// svcaUsernames returns the username of each User, sorted
func svcaUsernames(users []model.User) []string {

	result := make([]string, 0, len(users))

	for _, user := range users {
		result = append(result, user.Username)
	}

	slices.Sort(result)
	return result
}

// TestUser_Lifecycle verifies that Refresh takes every dependency from the Factory
func TestUser_Lifecycle(t *testing.T) {

	factory := svcaFactory("social.example")
	service := NewUser()
	require.Equal(t, "", service.Host())
	require.Equal(t, "", service.Hostname())

	service.Refresh(factory)

	require.Same(t, factory.ActivityStream(), service.activityService)
	require.Same(t, factory.Annotation(), service.annotationService)
	require.Same(t, factory.Attachment(), service.attachmentService)
	require.Same(t, factory.Connection(), service.connectionService)
	require.Same(t, factory.Domain(), service.domainService)
	require.Same(t, factory.Email(), service.emailService)
	require.Same(t, factory.Folder(), service.folderService)
	require.Same(t, factory.Follower(), service.followerService)
	require.Same(t, factory.Following(), service.followingService)
	require.Same(t, factory.NewsFeed(), service.newsFeedService)
	require.Same(t, factory.EncryptionKey(), service.keyService)
	require.Same(t, factory.Outbox(), service.outboxService)
	require.Same(t, factory.Outbox2(), service.outbox2Service)
	require.Same(t, factory.Response(), service.responseService)
	require.Same(t, factory.Rule(), service.ruleService)
	require.Same(t, factory.SearchResult(), service.searchResultService)
	require.Same(t, factory.SearchTag(), service.searchTagService)
	require.Same(t, factory.Stream(), service.streamService)
	require.Same(t, factory.UserConnection(), service.userConnectionService)
	require.Nil(t, service.templateService)
	require.Nil(t, service.queue)
	require.NotNil(t, service.steranko)
	require.Equal(t, "https://social.example", service.Host())
	require.Equal(t, "social.example", service.Hostname())

	// A local hostname is served over http
	local := NewUser()
	local.Refresh(svcaFactory("localhost"))
	require.Equal(t, "http://localhost", local.Host())
	require.Equal(t, "localhost", local.Hostname())
}

// TestUser_Save_NewUser verifies everything that the first save of a User sets up
func TestUser_Save_NewUser(t *testing.T) {

	test := newSvcaUserTest(t, notesEntry())

	user := test.newUser("")
	user.DisplayName = ""
	user.EmailAddress = "Sarah.Connor@example.com"
	user.StatusMessage = "Mother of the #Future. No #fate but what we make."
	user.Location = "#LosAngeles"
	user.PasswordReset = model.PasswordReset{AuthCode: "expired-code", ExpireDate: 100}

	require.NoError(t, test.service.Save(test.session, &user, "Created"))

	// The display name comes from the email address, and the username from the display name
	require.Equal(t, "Sarah.Connor", user.DisplayName)
	require.Equal(t, "sarahconnor", user.Username)
	require.Equal(t, "https://example.com/@"+user.UserID.Hex(), user.ProfileURL)
	require.Equal(t, "user-inbox", user.InboxTemplate, "the Theme's default inbox")
	require.Equal(t, "test-outbox", user.OutboxTemplate, "a Template that is already set is kept")
	require.Equal(t, "/search?q=", user.TagURL)
	require.ElementsMatch(t, []string{"Future", "fate", "LosAngeles"}, []string(user.Hashtags))
	require.Empty(t, user.PasswordReset.AuthCode, "an expired reset code is cleared")
	require.NotEmpty(t, user.ProfileFingerprint)

	stored := test.stored(t, user.UserID)
	require.Equal(t, "sarahconnor", stored.Username)
	require.Equal(t, user.ProfileFingerprint, stored.ProfileFingerprint)

	// A signing key and the outbox Template's default Stream were made with the User
	count, err := test.session.Collection("EncryptionKey").Count(exp.Equal("parentId", user.UserID))
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	child := model.NewStream()
	require.NoError(t, test.session.Collection("Stream").Load(exp.Equal("parentId", user.UserID), &child))
	require.Equal(t, "Notes", child.Label)
	require.Equal(t, user.UserID, child.AttributedTo.UserID)

	// A new profile is announced to no one, and the realtime channel hears of the User
	for _, name := range test.session.taskNames() {
		require.NotEqual(t, "Delivery:FanOut", name)
	}

	heard := false
	for range len(test.updates) {
		if message := <-test.updates; message.ObjectID == user.UserID {
			heard = true
		}
	}
	require.True(t, heard)

	// The Domain names no primary user
	requireStoredPrimaryUser(t, test.domain, test.session, primitive.NilObjectID)
}

// TestUser_Save_Defaults verifies the values that Save fills in or normalizes
func TestUser_Save_Defaults(t *testing.T) {

	test := newSvcaUserTest(t)

	t.Run("an empty display name takes the username", func(t *testing.T) {
		user := test.save(t, "kyle", func(user *model.User) { user.DisplayName = "" })
		require.Equal(t, "kyle", user.DisplayName)
	})

	t.Run("an empty username is made from the display name, with spaces and dots removed", func(t *testing.T) {
		user := test.save(t, "", func(user *model.User) {
			user.DisplayName = "John Q. Connor"
			user.EmailAddress = "john@example.com"
		})
		require.Equal(t, "johnqconnor", user.Username)
	})

	t.Run("a second User with the same name gets a four-digit suffix", func(t *testing.T) {
		user := test.save(t, "", func(user *model.User) {
			user.DisplayName = "John Q. Connor"
			user.EmailAddress = "john2@example.com"
		})
		require.Regexp(t, `^johnqconnor[1-9][0-9]{3}$`, user.Username)
	})

	t.Run("a User with no outbox Template takes the Theme's, and saves without one loaded", func(t *testing.T) {
		user := test.save(t, "miles", func(user *model.User) { user.OutboxTemplate = "" })
		require.Equal(t, "user-outbox", user.OutboxTemplate)
		require.Empty(t, user.TagURL)
		require.Empty(t, user.Hashtags)
	})

	t.Run("markup is removed from the display name", func(t *testing.T) {
		user := test.save(t, "tarissa", func(user *model.User) { user.DisplayName = "<b>Tarissa</b> Dyson" })
		require.Equal(t, "Tarissa Dyson", user.DisplayName)
	})

	t.Run("a display name over 64 characters is cut, not refused", func(t *testing.T) {
		user := test.save(t, "longname", func(user *model.User) { user.DisplayName = strings.Repeat("n", 65) })
		require.Equal(t, strings.Repeat("n", 64), user.DisplayName)
	})

	t.Run("a reset code that has not expired is kept", func(t *testing.T) {
		user := test.save(t, "danny", func(user *model.User) { user.PasswordReset = model.NewPasswordReset(time.Hour) })
		require.Len(t, user.PasswordReset.AuthCode, 64)
	})

	t.Run("a reset code with no expiry date is kept", func(t *testing.T) {
		// This looks wrong: an expire date of zero is "already expired" to PasswordReset.IsExpired, and Save keeps its code
		user := test.save(t, "enrique", func(user *model.User) { user.PasswordReset = model.PasswordReset{AuthCode: "kept"} })
		require.Equal(t, "kept", user.PasswordReset.AuthCode)
		require.True(t, user.PasswordReset.IsExpired())
	})
}

// TestUser_Save_ProfileUpdate verifies that only a changed profile is sent to followers
func TestUser_Save_ProfileUpdate(t *testing.T) {

	test := newSvcaUserTest(t)
	user := test.save(t, "sarah", func(user *model.User) { user.IsPublic = true })

	// fanOuts returns the activity of every delivery queued since the last call
	fanOuts := func() []mapof.Any {
		result := make([]mapof.Any, 0)
		for _, task := range test.session.drainTasks() {
			if task.Name == "Delivery:FanOut" {
				result = append(result, task.Arguments.GetMap("activity"))
			}
		}
		return result
	}

	// A save that changes nothing public sends nothing
	loaded := test.stored(t, user.UserID)
	loaded.PasswordReset = model.NewPasswordReset(time.Hour)
	require.NoError(t, test.service.Save(test.session, &loaded, "Bookkeeping"))
	require.Empty(t, fanOuts())

	// A changed display name sends one Update to Public and the User's followers
	loaded = test.stored(t, user.UserID)
	loaded.DisplayName = "Sarah Connor"
	require.NoError(t, test.service.Save(test.session, &loaded, "Renamed"))

	activities := fanOuts()
	require.Len(t, activities, 1)
	require.Equal(t, vocab.ActivityTypeUpdate, activities[0].GetString(vocab.PropertyType))
	require.Equal(t, user.ProfileURL, activities[0].GetString(vocab.PropertyActor))
	require.Equal(t, user.ProfileURL+"#updates/"+loaded.ProfileFingerprint[:16], activities[0].GetString(vocab.PropertyID))
	require.EqualValues(t, []string{vocab.NamespaceActivityStreamsPublic}, activities[0][vocab.PropertyTo])
	require.EqualValues(t, []string{user.ProfileURL + "/pub/followers"}, activities[0][vocab.PropertyCC])
	require.Equal(t, "Sarah Connor", activities[0].GetMap(vocab.PropertyObject).GetString(vocab.PropertyName))
	require.NotEqual(t, user.ProfileFingerprint, loaded.ProfileFingerprint)

	// A profile that is not public is sent to followers alone
	loaded = test.stored(t, user.UserID)
	loaded.IsPublic = false
	loaded.DisplayName = "S. Connor"
	require.NoError(t, test.service.Save(test.session, &loaded, "Hidden"))

	activities = fanOuts()
	require.Len(t, activities, 1)
	require.NotContains(t, activities[0], vocab.PropertyTo)

	// A record with no stored fingerprint counts as changed
	loaded = test.stored(t, user.UserID)
	loaded.ProfileFingerprint = ""
	require.NoError(t, test.service.Save(test.session, &loaded, "Pre-feature record"))
	require.Len(t, fanOuts(), 1)

	t.Run("an Update that cannot be assembled fails the save, after the User is stored", func(t *testing.T) {
		loaded := test.stored(t, user.UserID)
		loaded.DisplayName = "Changed Again"

		test.session.fail("EncryptionKey.Load")
		defer test.session.heal()

		err := test.service.Save(test.session, &loaded, "Renamed")
		svcaRequireFault(t, err)
		require.Equal(t, "Sending profile Update", derp.Message(err))

		// Only a transaction around the save takes the new name back
		test.session.heal()
		require.Equal(t, "Changed Again", test.stored(t, user.UserID).DisplayName)
	})
}

// TestUser_Save_PrimaryUser verifies that the primary flag moves in one save, and that the Domain follows it
func TestUser_Save_PrimaryUser(t *testing.T) {

	test := newSvcaUserTest(t)

	first := test.save(t, "first", func(user *model.User) {
		user.IsOwner = true
		user.IsPrimary = true
	})
	requireStoredPrimaryUser(t, test.domain, test.session, first.UserID)

	// A second owner takes the flag, and the first loses it in the same save
	second := test.save(t, "second", func(user *model.User) {
		user.IsOwner = true
		user.IsPrimary = true
	})

	require.False(t, test.stored(t, first.UserID).IsPrimary)
	require.True(t, test.stored(t, second.UserID).IsPrimary)
	requireStoredPrimaryUser(t, test.domain, test.session, second.UserID)

	// A User who is not an owner cannot be primary
	member := test.save(t, "member", func(user *model.User) { user.IsPrimary = true })
	require.False(t, member.IsPrimary)
	requireStoredPrimaryUser(t, test.domain, test.session, second.UserID)

	// Demoting the primary owner clears the flag, and the Domain names no one
	demoted := test.stored(t, second.UserID)
	demoted.IsOwner = false
	require.NoError(t, test.service.Save(test.session, &demoted, "Demoted"))
	require.False(t, demoted.IsPrimary)
	requireStoredPrimaryUser(t, test.domain, test.session, primitive.NilObjectID)

	t.Run("a failed read of the other primary users fails the save", func(t *testing.T) {
		promoted := test.stored(t, first.UserID)
		promoted.IsPrimary = true

		test.session.fail("User.Query")
		defer test.session.heal()

		err := test.service.Save(test.session, &promoted, "Promoted")
		svcaRequireFault(t, err)
		require.Equal(t, "Applying primary user rules", derp.Message(err))
	})

	t.Run("a Domain that cannot be written fails the save, after the User is stored", func(t *testing.T) {
		promoted := test.stored(t, first.UserID)
		promoted.IsPrimary = true

		test.session.failAll("Domain")
		defer test.session.heal()

		err := test.service.Save(test.session, &promoted, "Promoted")
		svcaRequireFault(t, err)
		require.Equal(t, "Recording the primary user", derp.Message(err))
	})
}

// TestUser_Save_Refusals verifies each User that Save refuses, and the step that refuses it
func TestUser_Save_Refusals(t *testing.T) {

	test := newSvcaUserTest(t)
	test.save(t, "taken", nil)

	// checkErr defines one change to a valid new User that Save must refuse
	checkErr := func(name string, mutate func(user *model.User), wantMessage string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			user := test.newUser("fresh")
			mutate(&user)

			err := test.service.Save(test.session, &user, "Created")
			require.Error(t, err)
			require.Equal(t, "service.User.Save", derp.Location(err))
			require.Equal(t, wantMessage, derp.Message(err))

			// Nothing was stored
			count, err := test.session.Collection("User").Count(exp.Equal("_id", user.UserID))
			require.NoError(t, err)
			require.Zero(t, count)
		})
	}

	checkErr("no email address", func(user *model.User) { user.EmailAddress = "" }, "EmailAddress is required")
	checkErr("an email address that is not one", func(user *model.User) { user.EmailAddress = "not-an-address" }, "Invalid User Data")
	checkErr("a notification channel that does not exist", func(user *model.User) { user.NotificationChannels = sliceof.String{"CARRIER_PIGEON"} }, "Invalid User Data")
	checkErr("a reserved username", func(user *model.User) { user.Username = "admin" }, "Username is invalid")
	checkErr("a username that is taken", func(user *model.User) { user.Username = "taken" }, "Username is invalid")
	checkErr("a username of two characters", func(user *model.User) { user.Username = "ab" }, "Username is invalid")
}

// TestUser_Save_SetupFailures verifies each failure while a new User's records are created
func TestUser_Save_SetupFailures(t *testing.T) {

	t.Run("a username that cannot be made unique", func(t *testing.T) {
		test := newSvcaUserTest(t)
		user := test.newUser("")

		// Every lookup finds a User, so the plain name and all 31 suffixes are taken
		test.session.pretend("User.Load")

		err := test.service.Save(test.session, &user, "Created")
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Calculating username", derp.Message(err))
		require.Empty(t, user.Username)
	})

	t.Run("a failed User save", func(t *testing.T) {
		test := newSvcaUserTest(t)
		user := test.newUser("fresh")

		err := test.service.Save(test.session.fail("User.Save"), &user, "Created")
		svcaRequireFault(t, err)
		require.Equal(t, "Saving User", derp.Message(err))
	})

	t.Run("no master key to seal a signing key with", func(t *testing.T) {
		test := newSvcaUserTest(t)
		test.service.keyService = &EncryptionKey{}
		user := test.newUser("fresh")

		err := test.service.Save(test.session, &user, "Created")
		require.Error(t, err)
		require.Equal(t, "Creating encryption key for User", derp.Message(err))

		// Only a transaction around the save removes the User that was already stored
		require.Equal(t, "fresh", test.stored(t, user.UserID).Username)
	})

	t.Run("a default folder that cannot be saved", func(t *testing.T) {
		test := newSvcaUserTest(t)

		theme := model.NewTheme("default", nil)
		theme.DefaultFolders = sliceof.Object[mapof.Any]{{"label": "Inbox"}}
		test.service.folderService.themeService = &Theme{themes: mapof.Object[model.Theme]{"default": theme}}

		user := test.newUser("fresh")
		err := test.service.Save(test.session.fail("Folder.Save"), &user, "Created")
		svcaRequireFault(t, err)
		require.Equal(t, "Creating default folders for User", derp.Message(err))
	})

	t.Run("a default child that names no Template", func(t *testing.T) {
		test := newSvcaUserTest(t, mapof.Any{"templateId": "missing-template", "label": "Broken"})
		user := test.newUser("fresh")

		err := test.service.Save(test.session, &user, "Created")
		require.Error(t, err)
		require.Equal(t, "Creating default children for User", derp.Message(err))
	})

	t.Run("a bridge setting that cannot be applied", func(t *testing.T) {
		test := newSvcaUserTest(t)
		user := test.newUser("fresh")
		user.IsPublic = true // A hidden profile cannot be bridged
		user.IsBridgeBluesky.Set(true)

		// Unblocking the bridge actor is the first step, and it fails before anything is followed
		err := test.service.Save(test.session.fail("Rule.Load"), &user, "Created")
		svcaRequireFault(t, err)
		require.Equal(t, "Updating bridge settings", derp.Message(err))
	})
}

// TestUser_Queries verifies each lookup and list against a real MongoDB
func TestUser_Queries(t *testing.T) {

	test := newSvcaUserTest(t)
	groupID := primitive.NewObjectID()

	owner := test.save(t, "boss", func(user *model.User) {
		user.IsOwner = true
		user.MapIDs["stripe"] = "cus_123"
	})
	alice := test.save(t, "Alice", func(user *model.User) {
		user.GroupIDs = append(user.GroupIDs, groupID)
	})
	bob := test.save(t, "bob", nil)

	// One User is deleted straight in the collection
	deleted := test.save(t, "deleted", nil)
	gone := test.stored(t, deleted.UserID)
	require.NoError(t, test.session.Collection("User").Delete(&gone, "test setup"))

	// check defines one lookup that must find the expected User
	check := func(name string, want model.User, load func(user *model.User) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			user := model.NewUser()
			require.NoError(t, load(&user))
			require.Equal(t, want.UserID, user.UserID)
		})
	}

	// checkMissing defines one lookup that must find no one
	checkMissing := func(name string, load func(user *model.User) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			user := model.NewUser()
			require.True(t, derp.IsNotFound(load(&user)))
		})
	}

	check("LoadByID", alice, func(user *model.User) error { return test.service.LoadByID(test.session, alice.UserID, user) })
	checkMissing("LoadByID hides a deleted User", func(user *model.User) error { return test.service.LoadByID(test.session, deleted.UserID, user) })
	checkMissing("LoadByID finds no one for a zero ID", func(user *model.User) error {
		return test.service.LoadByID(test.session, primitive.NilObjectID, user)
	})

	check("LoadByMapID", owner, func(user *model.User) error { return test.service.LoadByMapID(test.session, "stripe", "cus_123", user) })
	checkMissing("LoadByMapID matches the key and the value", func(user *model.User) error {
		return test.service.LoadByMapID(test.session, "paypal", "cus_123", user)
	})

	check("LoadByProfileURL", bob, func(user *model.User) error { return test.service.LoadByProfileURL(test.session, bob.ProfileURL, user) })
	check("LoadByProfileURL ignores letter case", bob, func(user *model.User) error {
		return test.service.LoadByProfileURL(test.session, strings.ToUpper(bob.ProfileURL), user)
	})
	checkMissing("LoadByProfileURL matches the whole URL", func(user *model.User) error {
		return test.service.LoadByProfileURL(test.session, bob.ProfileURL+"/", user)
	})

	check("LoadByUsername ignores letter case", alice, func(user *model.User) error { return test.service.LoadByUsername(test.session, "ALICE", user) })
	checkMissing("LoadByUsername matches the whole name", func(user *model.User) error { return test.service.LoadByUsername(test.session, "ali", user) })
	checkMissing("LoadByUsername reads a pattern as text", func(user *model.User) error { return test.service.LoadByUsername(test.session, ".*", user) })

	check("LoadByUsernameOrEmail finds a username", bob, func(user *model.User) error {
		return test.service.LoadByUsernameOrEmail(test.session, "BOB", user)
	})
	check("LoadByUsernameOrEmail finds an email address", alice, func(user *model.User) error {
		return test.service.LoadByUsernameOrEmail(test.session, "alice@EXAMPLE.com", user)
	})
	checkMissing("LoadByUsernameOrEmail finds no one for an empty value", func(user *model.User) error {
		return test.service.LoadByUsernameOrEmail(test.session, "", user)
	})

	check("LoadByEmail ignores letter case", alice, func(user *model.User) error { return test.service.LoadByEmail(test.session, "ALICE@example.com", user) })
	checkMissing("LoadByEmail hides a deleted User", func(user *model.User) error {
		return test.service.LoadByEmail(test.session, "deleted@example.com", user)
	})

	check("LoadByToken reads 24 hex digits as an ID", alice, func(user *model.User) error {
		return test.service.LoadByToken(test.session, alice.UserID.Hex(), user)
	})
	check("LoadByToken reads anything else as a username", alice, func(user *model.User) error {
		return test.service.LoadByToken(test.session, "alice", user)
	})
	checkMissing("LoadByToken finds no one for an ID that is not stored", func(user *model.User) error {
		return test.service.LoadByToken(test.session, primitive.NewObjectID().Hex(), user)
	})
	checkMissing("LoadByToken finds no one for an empty token", func(user *model.User) error {
		return test.service.LoadByToken(test.session, "", user)
	})

	t.Run("Count, Query, List, Range and RangeAll leave out the deleted User", func(t *testing.T) {
		count, err := test.service.Count(test.session, exp.All())
		require.NoError(t, err)
		require.Equal(t, int64(3), count)

		queried, err := test.service.Query(test.session, exp.All(), option.SortAsc("username"))
		require.NoError(t, err)
		require.Equal(t, []string{"Alice", "bob", "boss"}, svcaUsernames(queried))

		iterator, err := test.service.List(test.session, exp.Equal("isOwner", true))
		require.NoError(t, err)
		require.Equal(t, 1, iterator.Count())
		require.NoError(t, iterator.Close())

		ranged, err := test.service.Range(test.session, exp.Equal("username", "bob"))
		require.NoError(t, err)
		require.Equal(t, []string{"bob"}, svcaUsernames(slices.Collect(ranged)))

		all, err := test.service.RangeAll(test.session)
		require.NoError(t, err)
		require.Equal(t, []string{"Alice", "bob", "boss"}, svcaUsernames(slices.Collect(all)))
	})

	t.Run("the owner lists", func(t *testing.T) {
		iterator, err := test.service.ListOwners(test.session)
		require.NoError(t, err)
		require.Equal(t, 1, iterator.Count())
		require.NoError(t, iterator.Close())

		summaries, err := test.service.ListOwnersAsSlice(test.session)

		require.NoError(t, err)
		require.Len(t, summaries, 1)
		require.Equal(t, owner.UserID, summaries[0].UserID)
		require.Equal(t, "boss", summaries[0].Username)

		either, err := test.service.ListUsernameOrOwner(test.session, "bob")
		require.NoError(t, err)
		require.Equal(t, 2, either.Count())
		require.NoError(t, either.Close())
	})

	t.Run("RangeByGroup returns the members of one group", func(t *testing.T) {
		members, err := test.service.RangeByGroup(test.session, groupID)
		require.NoError(t, err)
		require.Equal(t, []string{"Alice"}, svcaUsernames(slices.Collect(members)))

		nobody, err := test.service.RangeByGroup(test.session, primitive.NewObjectID())
		require.NoError(t, err)
		require.Empty(t, slices.Collect(nobody))
	})

	t.Run("UsernameExists is TRUE only for another User's name, in any letter case", func(t *testing.T) {
		require.True(t, svcaMust(t)(test.service.UsernameExists(test.session, bob.UserID, "Alice")))
		require.False(t, svcaMust(t)(test.service.UsernameExists(test.session, alice.UserID, "Alice")), "a User's own name is free to them")
		require.False(t, svcaMust(t)(test.service.UsernameExists(test.session, bob.UserID, "nobody")))
		require.False(t, svcaMust(t)(test.service.UsernameExists(test.session, bob.UserID, "deleted")), "a deleted User's name is free")

		require.True(t, svcaMust(t)(test.service.UsernameExists(test.session, bob.UserID, "alice")))

		// A failed lookup is an error, never a free name
		_, err := test.service.UsernameExists(test.session.fail("User.Load"), bob.UserID, "Alice")
		require.Error(t, err)
		test.session.heal()
	})

	t.Run("LoadByResetCode needs the User's own live code", func(t *testing.T) {
		record := test.stored(t, bob.UserID)
		require.NoError(t, test.service.MakeNewPasswordResetCode(test.session, &record, time.Hour))
		code := record.PasswordReset.AuthCode
		require.Len(t, code, 64)

		loaded := model.NewUser()
		require.NoError(t, test.service.LoadByResetCode(test.session, bob.UserID.Hex(), code, &loaded))
		require.Equal(t, bob.UserID, loaded.UserID)
		require.NoError(t, test.service.LoadByResetCode(test.session, "BOB", code, &loaded))

		for name, wrong := range map[string]string{"an empty code": "", "another code": code + "x", "a code in another case": strings.ToUpper(code)} {
			err := test.service.LoadByResetCode(test.session, bob.UserID.Hex(), wrong, &loaded)
			require.True(t, derp.IsUnauthorized(err), name)
		}

		// Another User cannot use it, and an unknown User is not found
		require.True(t, derp.IsUnauthorized(test.service.LoadByResetCode(test.session, alice.UserID.Hex(), code, &loaded)))
		require.True(t, derp.IsNotFound(test.service.LoadByResetCode(test.session, "nobody", code, &loaded)))

		// A second request replaces the code, and moves its deadline
		again := test.stored(t, bob.UserID)
		require.NoError(t, test.service.MakeNewPasswordResetCode(test.session, &again, 2*time.Hour))
		require.NotEqual(t, code, again.PasswordReset.AuthCode)
		require.True(t, derp.IsUnauthorized(test.service.LoadByResetCode(test.session, bob.UserID.Hex(), code, &loaded)))
		require.Greater(t, again.PasswordReset.ExpireDate, record.PasswordReset.ExpireDate)

		// An expired code is refused, and replaced by the next request
		expired := test.stored(t, bob.UserID)
		expired.PasswordReset.ExpireDate = time.Now().Add(-time.Minute).Unix()
		require.NoError(t, test.session.Collection("User").Save(&expired, "test setup"))
		require.True(t, derp.IsUnauthorized(test.service.LoadByResetCode(test.session, bob.UserID.Hex(), again.PasswordReset.AuthCode, &loaded)))

		require.NoError(t, test.service.MakeNewPasswordResetCode(test.session, &expired, time.Hour))
		require.NotEqual(t, again.PasswordReset.AuthCode, expired.PasswordReset.AuthCode)
	})

	t.Run("a failed save of the reset code is wrapped", func(t *testing.T) {
		record := test.stored(t, bob.UserID)
		test.session.fail("User.Save")
		defer test.session.heal()

		err := test.service.MakeNewPasswordResetCode(test.session, &record, time.Hour)
		svcaRequireFault(t, err)
		require.Equal(t, "service.User.MakeNewPasswordResetCode", derp.Location(err))

		err = test.service.SendPasswordResetEmail(test.session, &record)
		svcaRequireFault(t, err)
		require.Equal(t, "Making password reset", derp.Message(err))
	})

	t.Run("SendPasswordResetEmail keeps the code when the email cannot be sent", func(t *testing.T) {
		record := test.stored(t, alice.UserID)

		err := test.service.SendPasswordResetEmail(test.session, &record)
		require.Error(t, err)
		require.Equal(t, "Sending password reset", derp.Message(err))
		require.Len(t, test.stored(t, alice.UserID).PasswordReset.AuthCode, 64)
	})

	t.Run("NotifySigninLockout reports nothing to its caller, and changes no password", func(t *testing.T) {
		before := test.stored(t, alice.UserID)

		test.service.NotifySigninLockout(test.session, alice.UserID)
		test.service.NotifySigninLockout(test.session, primitive.NewObjectID())
		test.service.NotifySigninLockout(test.session, primitive.NilObjectID)

		test.session.fail("User.Load")
		test.service.NotifySigninLockout(test.session, alice.UserID)
		test.session.heal()

		after := test.stored(t, alice.UserID)
		require.Equal(t, before.Password, after.Password)
		require.Equal(t, before.PasswordReset, after.PasswordReset)
	})

	t.Run("QueryBlockedActors never finds a local User", func(t *testing.T) {

		rule := model.NewRule()
		rule.UserID = alice.UserID
		rule.Type = model.RuleTypeActor
		rule.Action = model.RuleActionBlock
		rule.Trigger = bob.UserID.Hex()
		rule.MatchKey = model.RuleMatchKey(rule.Type, rule.Trigger)
		require.NoError(t, test.session.Collection("Rule").Save(&rule, "test setup"))

		// BUG: the User's _id is compared with a list of trigger strings, which no ObjectID equals
		blocked, err := test.service.QueryBlockedActors(test.session, alice.UserID, exp.All())
		require.NoError(t, err)
		require.Empty(t, blocked)

		test.session.fail("Rule.Query")
		defer test.session.heal()
		blocked, err = test.service.QueryBlockedActors(test.session, alice.UserID, exp.All())
		svcaRequireFault(t, err)
		require.Equal(t, "service.User.QueryBlockedActors", derp.Location(err))
		require.Nil(t, blocked)
	})
}

// TestUser_ModelService verifies the generic methods that every model service has
func TestUser_ModelService(t *testing.T) {

	test := newSvcaUserTest(t)

	require.Equal(t, "User", test.service.ObjectType())

	created, ok := test.service.ObjectNew().(*model.User)
	require.True(t, ok)
	require.False(t, created.UserID.IsZero())
	require.Equal(t, model.DefaultNotificationChannels(), created.NotificationChannels)
	require.Equal(t, created.UserID, test.service.ObjectID(created))

	// Any other object has no ID, and is neither saved nor deleted
	wrongType := model.NewStream()
	require.Equal(t, primitive.NilObjectID, test.service.ObjectID(&wrongType))
	require.Equal(t, primitive.NilObjectID, test.service.ObjectID(nil))

	err := test.service.ObjectSave(test.session, &wrongType, "test")
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	require.Equal(t, "service.User.ObjectSave", derp.Location(err))

	err = test.service.ObjectDelete(test.session, &wrongType, "test")
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	require.Equal(t, "service.User.ObjectDelete", derp.Location(err))

	// No one may act on a User through the generic path
	require.True(t, derp.IsUnauthorized(test.service.ObjectUserCan(created, model.Authorization{DomainOwner: true}, "view")))

	// The schema declares no password and no notification email date, so no form can write either
	_, found := test.service.Schema().GetElement("password")
	require.False(t, found)
	_, found = test.service.Schema().GetElement("notificationEmailDate")
	require.False(t, found)
	_, found = test.service.Schema().GetElement("username")
	require.True(t, found)

	// Save, load, query and delete through the generic path
	created.Username = "generic"
	created.EmailAddress = "generic@example.com"
	require.NoError(t, test.service.ObjectSave(test.session, created, "test"))

	loaded, err := test.service.ObjectLoad(test.session, exp.Equal("username", "generic"))
	require.NoError(t, err)
	require.Equal(t, created.UserID, loaded.(*model.User).UserID)

	queried := make([]model.User, 0)
	require.NoError(t, test.service.ObjectQuery(test.session, &queried, exp.Equal("username", "generic")))
	require.Len(t, queried, 1)

	require.NoError(t, test.service.ObjectDelete(test.session, created, "test"))

	missing, err := test.service.ObjectLoad(test.session, exp.Equal("username", "generic"))
	require.True(t, derp.IsNotFound(err))
	require.NotNil(t, missing, "a failed load still returns a new User")
}

// TestUser_ValidateUsername_Rules verifies every username rule, in the order the rules are applied
func TestUser_ValidateUsername_Rules(t *testing.T) {

	service, session := newUserValidateTestService()
	userID := primitive.NewObjectID()
	const format = "Username must contain only: letters, numbers, and underscores."

	// check defines one username that is accepted
	check := func(username string) {
		t.Helper()
		t.Run("accepts "+username, func(t *testing.T) {
			require.NoError(t, service.ValidateUsername(session, userID, username))
		})
	}

	// checkErr defines one username that is refused, and the status and message that refuse it
	checkErr := func(name string, username string, wantMessage string) {
		t.Helper()
		t.Run("refuses "+name, func(t *testing.T) {
			err := service.ValidateUsername(session, userID, username)
			require.Equal(t, wantMessage, derp.Message(err))

			// The format rule answers with the schema's own status, and every other rule with a bad request
			if wantMessage == format {
				require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
				return
			}

			require.True(t, derp.IsBadRequest(err), "%v", err)
		})
	}

	check("abc")
	check("sarah_connor")
	check("T1000")
	check("123")
	check("Admin")
	check(strings.Repeat("a", model.UsernameMaxLength))

	checkErr("an empty name", "", "Username is required")
	checkErr("a name longer than the database stores", strings.Repeat("a", model.UsernameMaxLength+1), usernameTooLongMessage)
	checkErr("one character", "a", "Username must be at least 3 characters")
	checkErr("two characters", "ab", "Username must be at least 3 characters")
	checkErr("one two-byte character, which counts as two", "é", "Username must be at least 3 characters")

	for _, reserved := range []string{"admin", "administrator", "application", "guest", "identity", "me", "owner", "root", "search", "service", "system", "test", "user"} {
		checkErr("the reserved name "+reserved, reserved, "Username is not allowed")
	}

	checkErr("a space", "sarah connor", format)
	checkErr("a dash", "sarah-connor", format)
	checkErr("a dot", "sarah.connor", format)
	checkErr("an at sign", "@sarah", format)
	checkErr("a slash", "sarah/connor", format)
	checkErr("a letter that is not ASCII", "sarahé", format)
	checkErr("an emoji", "sarah🎉", format)
	checkErr("a null byte", "sar\x00ah", format)
	checkErr("invalid UTF-8", "sar\xffah", format)
	checkErr("a line break", "sarah\n", format)
}

// TestUser_CalcNewUsername verifies how a username is derived, and when it is left alone
func TestUser_CalcNewUsername(t *testing.T) {

	service, session := newUserValidateTestService()

	// check defines one User with no username, and the name that is calculated for it
	check := func(name string, displayName string, emailAddress string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			user := model.NewUser()
			user.DisplayName = displayName
			user.EmailAddress = emailAddress
			require.NoError(t, service.CalcNewUsername(session, &user))
			require.Equal(t, want, user.Username)
		})
	}

	check("the display name is lowered, and loses its spaces and dots", "Sarah J. Connor", "sc@example.com", "sarahjconnor")
	check("the email address is used when there is no display name", "", "Kyle.Reese@example.com", "kylereese")
	check("a display name with an at sign is cut there", "T-800 @ Cyberdyne", "", "t-800")
	check("other characters are kept, and left for validation to refuse", "Dr. Silberman, M.D.!", "", "drsilberman,md!")
	check("unicode is kept", "Zoë Ångström", "", "zoëångström")

	t.Run("a User whose display name cleans down to nothing is named by their ID", func(t *testing.T) {
		for _, displayName := range []string{"", " . . ", "@handle"} {
			user := model.NewUser()
			user.DisplayName = displayName
			require.NoError(t, service.CalcNewUsername(session, &user))
			require.Equal(t, user.UserID.Hex(), user.Username, "display name %q", displayName)
		}
	})

	t.Run("a username that is already set is kept", func(t *testing.T) {
		user := model.NewUser()
		user.Username = "Already.Set"
		user.DisplayName = "Something Else"
		require.NoError(t, service.CalcNewUsername(session, &user))
		require.Equal(t, "Already.Set", user.Username)
	})
}

// TestUser_Counts verifies the denormalized follower, following, and rule counts
func TestUser_Counts(t *testing.T) {

	test := newSvcaUserTest(t)
	user := test.save(t, "sarah", nil)
	other := primitive.NewObjectID()

	// Outside a transaction, each count is stored at once
	session := svcaPlainSession{test.session}

	// follower stores one Follower record
	follower := func(parentID primitive.ObjectID, parentType string, mutate func(*model.Follower)) {
		record := model.NewFollower()
		record.ParentID = parentID
		record.ParentType = parentType
		if mutate != nil {
			mutate(&record)
		}
		require.NoError(t, test.session.Collection("Follower").Save(&record, "test setup"))
	}

	follower(user.UserID, model.FollowerTypeUser, nil)
	follower(user.UserID, model.FollowerTypeUser, nil)
	follower(user.UserID, model.FollowerTypeStream, nil)
	follower(other, model.FollowerTypeUser, nil)
	follower(user.UserID, model.FollowerTypeUser, func(record *model.Follower) { record.DeleteDate = 1 })

	for _, userID := range []primitive.ObjectID{user.UserID, user.UserID, user.UserID, other} {
		following := model.NewFollowing()
		following.UserID = userID
		require.NoError(t, test.session.Collection("Following").Save(&following, "test setup"))

		rule := model.NewRule()
		rule.UserID = userID
		rule.Trigger = "https://remote.example/@" + following.FollowingID.Hex()
		rule.MatchKey = model.RuleMatchKey(rule.Type, rule.Trigger)
		require.NoError(t, test.session.Collection("Rule").Save(&rule, "test setup"))
	}

	require.NoError(t, test.service.CalcFollowerCount(session, user.UserID))
	require.NoError(t, test.service.CalcFollowingCount(session, user.UserID))
	require.NoError(t, test.service.CalcRuleCount(session, user.UserID))

	stored := test.stored(t, user.UserID)
	require.Equal(t, 2, stored.FollowerCount, "only live followers of the User, and none of a Stream with the same ID")
	require.Equal(t, 3, stored.FollowingCount)
	require.Equal(t, 3, stored.RuleCount)

	// A zero ID counts nothing for followers and rules, and reads nothing
	failing := svcaMemory(t).failAll("Follower").failAll("Rule").failAll("User")
	require.NoError(t, test.service.CalcFollowerCount(svcaPlainSession{failing}, primitive.NilObjectID))
	require.NoError(t, test.service.CalcRuleCount(svcaPlainSession{failing}, primitive.NilObjectID))

	// This looks wrong: CalcFollowingCount has no such guard, and counts the following of the zero ID
	require.NoError(t, test.service.CalcFollowingCount(session, primitive.NilObjectID))

	// A User that does not exist is updated without error
	require.NoError(t, test.service.CalcFollowerCount(session, primitive.NewObjectID()))

	// checkErr defines one failed count, and the location that wraps it
	checkErr := func(name string, fault string, wantLocation string, calc func(session data.Session) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test.session.fail(fault)
			defer test.session.heal()
			err := calc(session)
			svcaRequireFault(t, err)
			require.Equal(t, wantLocation, derp.Location(err))
		})
	}

	checkErr("a failed follower count", "Follower.Count", "service.User.CalcFollowerCount", func(session data.Session) error {
		return test.service.CalcFollowerCount(session, user.UserID)
	})
	checkErr("a failed following count", "Following.Count", "service.User.CalcFollowingCount", func(session data.Session) error {
		return test.service.CalcFollowingCount(session, user.UserID)
	})
	checkErr("a failed rule count", "Rule.Count", "service.User.CalcRuleCount", func(session data.Session) error {
		return test.service.CalcRuleCount(session, user.UserID)
	})

	t.Run("a count that cannot be written is an error", func(t *testing.T) {
		// A session that is not MongoDB cannot run the update that stores a count
		memory := svcaPlainSession{svcaMemory(t)}
		require.Error(t, test.service.CalcFollowerCount(memory, user.UserID))
		require.Error(t, test.service.CalcFollowingCount(memory, user.UserID))
		require.Error(t, test.service.CalcRuleCount(memory, user.UserID))
	})
}

// TestUser_SetOwner verifies that the configured owner is created or promoted, and that every other owner is demoted
func TestUser_SetOwner(t *testing.T) {

	test := newSvcaUserTest(t)

	// owners returns the usernames of every owner
	owners := func() []string {
		result, err := test.service.Query(test.session, exp.Equal("isOwner", true))
		require.NoError(t, err)
		return svcaUsernames(result)
	}

	// No owner data creates no one
	require.NoError(t, test.service.SetOwner(test.session, config.Owner{}))
	require.Empty(t, owners())

	// The first owner is created from the configuration
	require.NoError(t, test.service.SetOwner(test.session, config.Owner{DisplayName: "Miles Dyson", Username: "miles", EmailAddress: "miles@example.com"}))
	require.Equal(t, []string{"miles"}, owners())

	created := model.NewUser()
	require.NoError(t, test.service.LoadByUsername(test.session, "miles", &created))
	require.Equal(t, "Miles Dyson", created.DisplayName)
	require.Equal(t, "miles@example.com", created.EmailAddress)

	// Naming the same owner again changes nothing
	require.NoError(t, test.service.SetOwner(test.session, config.Owner{DisplayName: "Changed", Username: "miles", EmailAddress: "changed@example.com"}))
	require.Equal(t, []string{"miles"}, owners())
	require.NoError(t, test.service.LoadByUsername(test.session, "miles", &created))
	require.Equal(t, "Miles Dyson", created.DisplayName, "an existing owner's details are not rewritten")

	// Naming an existing member promotes them, and demotes the old owner
	test.save(t, "tarissa", nil)
	require.NoError(t, test.service.SetOwner(test.session, config.Owner{Username: "tarissa", EmailAddress: "tarissa@example.com"}))
	require.Equal(t, []string{"tarissa"}, owners())

	t.Run("a new owner with no email address cannot be saved", func(t *testing.T) {
		err := test.service.SetOwner(test.session, config.Owner{DisplayName: "No Email", Username: "noemail"})
		require.True(t, derp.IsBadRequest(err))
		require.Equal(t, "service.User.SetOwner", derp.Location(err))
		require.Equal(t, []string{}, owners(), "the old owner was demoted before the new one failed")
	})

	t.Run("a failed list of owners is wrapped", func(t *testing.T) {
		test.session.fail("User.Iterator")
		defer test.session.heal()
		err := test.service.SetOwner(test.session, config.Owner{Username: "tarissa", EmailAddress: "tarissa@example.com"})
		svcaRequireFault(t, err)
		require.Equal(t, "Loading owners", derp.Message(err))
	})

	t.Run("a failed save of a changed owner is wrapped", func(t *testing.T) {
		test.session.fail("User.Save")
		defer test.session.heal()
		err := test.service.SetOwner(test.session, config.Owner{Username: "tarissa", EmailAddress: "tarissa@example.com"})
		svcaRequireFault(t, err)
		require.Equal(t, "service.User.SetOwner", derp.Location(err))
	})
}

// TestUser_DeleteImages verifies that an avatar or banner is deleted with its reference
func TestUser_DeleteImages(t *testing.T) {

	test := newSvcaUserTest(t)

	// attach stores one attachment on a User, and returns its ID
	attach := func(user model.User) primitive.ObjectID {
		attachment := model.NewAttachment(model.AttachmentObjectTypeUser, user.UserID)
		attachment.Original = "picture.png"
		require.NoError(t, test.session.Collection("Attachment").Save(&attachment, "test setup"))
		return attachment.AttachmentID
	}

	// live returns the number of the User's attachments that are not deleted
	live := func(user model.User) int64 {
		count, err := test.session.Collection("Attachment").Count(exp.Equal("objectId", user.UserID).AndEqual("deleteDate", 0))
		require.NoError(t, err)
		return count
	}

	user := test.save(t, "sarah", nil)
	user.IconID = attach(user)
	user.ImageID = attach(user)
	require.NoError(t, test.service.Save(test.session, &user, "Pictures added"))

	// The avatar goes, and the banner stays
	require.NoError(t, test.service.DeleteAvatar(test.session, &user, "Avatar removed"))
	require.True(t, user.IconID.IsZero())
	require.False(t, user.ImageID.IsZero())
	require.True(t, test.stored(t, user.UserID).IconID.IsZero())
	require.Equal(t, int64(1), live(user))

	// With no avatar left there is nothing to do, and nothing is read
	test.session.failAll("Attachment")
	require.NoError(t, test.service.DeleteAvatar(test.session, &user, "Again"))

	// A banner that cannot be loaded is an error, and the reference is kept
	err := test.service.DeleteImage(test.session, &user, "Banner removed")
	svcaRequireFault(t, err)
	require.Equal(t, "Deleting banner attachment", derp.Message(err))
	require.False(t, user.ImageID.IsZero())
	test.session.heal()

	// The banner goes
	require.NoError(t, test.service.DeleteImage(test.session, &user, "Banner removed"))
	require.True(t, user.ImageID.IsZero())
	require.True(t, test.stored(t, user.UserID).ImageID.IsZero())
	require.Zero(t, live(user))
	require.NoError(t, test.service.DeleteImage(test.session, &user, "Again"))

	t.Run("an avatar that names no attachment is cleared", func(t *testing.T) {
		other := test.save(t, "kyle", nil)
		other.IconID = primitive.NewObjectID()
		require.NoError(t, test.service.DeleteAvatar(test.session, &other, "Avatar removed"))
		require.True(t, other.IconID.IsZero())
	})

	t.Run("a failed save after the delete is wrapped, and the picture is already gone", func(t *testing.T) {
		other := test.save(t, "miles", nil)
		other.IconID = attach(other)
		other.ImageID = attach(other)

		test.session.fail("User.Save")
		defer test.session.heal()

		err := test.service.DeleteAvatar(test.session, &other, "Avatar removed")
		svcaRequireFault(t, err)
		require.Equal(t, "service.User.DeleteAvatar", derp.Location(err))

		err = test.service.DeleteImage(test.session, &other, "Banner removed")
		svcaRequireFault(t, err)
		require.Equal(t, "service.User.DeleteImage", derp.Location(err))

		require.Zero(t, live(other))
	})
}

// TestUser_CalculateTags verifies which hashtags are read from a profile
func TestUser_CalculateTags(t *testing.T) {

	test := newSvcaUserTest(t)

	// A tag that an administrator has blocked, and one with a canonical spelling
	for name, stateID := range map[string]int{"Blocked": model.SearchTagStateBlocked, "CamelCase": model.SearchTagStateAllowed} {
		tag := model.NewSearchTag()
		tag.Name = name
		tag.Value = model.ToToken(name)
		tag.StateID = stateID
		require.NoError(t, test.session.Collection("SearchTag").Save(&tag, "test setup"))
	}

	user := test.newUser("sarah")
	user.StatusMessage = "<p>#blocked and #camelcase and #Brand_New</p>"
	user.Location = "no tags here"

	test.service.CalculateTags(test.session, &user)
	require.ElementsMatch(t, []string{"CamelCase", "Brand_New"}, []string(user.Hashtags))

	t.Run("a profile with no hashtags gets an empty list", func(t *testing.T) {
		quiet := test.newUser("kyle")
		quiet.Hashtags = sliceof.String{"stale"}
		test.service.CalculateTags(test.session, &quiet)
		require.Empty(t, quiet.Hashtags)
	})

	t.Run("a Template that does not load is reported, and the hashtags are left alone", func(t *testing.T) {
		other := test.newUser("miles")
		other.OutboxTemplate = "missing-template"
		other.StatusMessage = "#ignored"
		other.Hashtags = sliceof.String{"kept"}
		test.service.CalculateTags(test.session, &other)
		require.Equal(t, sliceof.String{"kept"}, other.Hashtags)
	})

	t.Run("a failed tag lookup is reported, and keeps the hashtags as they were written", func(t *testing.T) {
		other := test.newUser("tarissa")
		other.StatusMessage = "#future"
		other.Hashtags = sliceof.String{"lost"}

		test.session.fail("SearchTag.Query")
		defer test.session.heal()

		test.service.CalculateTags(test.session, &other)
		require.Equal(t, sliceof.String{"future"}, other.Hashtags)
	})
}

// TestUser_SearchResult verifies the index entry of a User, and the delete marker of a User who is not listed
func TestUser_SearchResult(t *testing.T) {

	service := &User{host: "https://example.com"}

	user := model.NewUser()
	user.DisplayName = "Sarah Connor"
	user.Username = "sarah"
	user.StatusMessage = "No fate"
	user.ProfileURL = "https://example.com/@" + user.UserID.Hex()
	user.Hashtags = sliceof.String{"Future", "Fate"}
	user.IsPublic = true
	user.IsIndexable.Set(true)

	result := service.SearchResult(&user)
	require.Equal(t, "Person", result.Type)
	require.Equal(t, "Sarah Connor", result.Name)
	require.Equal(t, "@sarah", result.AttributedTo)
	require.Equal(t, "No fate", result.Summary)
	require.Equal(t, user.ProfileURL, result.URL)
	require.Equal(t, user.ActivityPubIconURL(), result.IconURL)
	require.Equal(t, sliceof.String{"Future", "Fate"}, result.Tags)
	require.Equal(t, "Sarah Connor sarah Future Fate", result.Text)
	require.True(t, result.Local)
	require.Zero(t, result.DeleteDate)

	// checkDeleted defines one User who must come back as a delete marker
	checkDeleted := func(name string, mutate func(user *model.User)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			hidden := user
			mutate(&hidden)

			before := time.Now().Unix()
			result := service.SearchResult(&hidden)
			require.Equal(t, hidden.ProfileURL, result.URL)
			require.GreaterOrEqual(t, result.DeleteDate, before)
			require.Empty(t, result.Name)
			require.Empty(t, result.Text)
			require.True(t, result.Local)
		})
	}

	checkDeleted("a User who is not public", func(user *model.User) { user.IsPublic = false })
	checkDeleted("a User who is not indexable", func(user *model.User) { user.IsIndexable.Set(false) })
	checkDeleted("a User who is neither", func(user *model.User) { user.IsPublic = false; user.IsIndexable.Set(false) })

	t.Run("a User with no hashtags leaves a trailing space in the text", func(t *testing.T) {
		plain := user
		plain.Hashtags = nil
		require.Equal(t, "Sarah Connor sarah ", service.SearchResult(&plain).Text)
	})
}

// TestUser_IntentURLs verifies the URL template of each intent endpoint
func TestUser_IntentURLs(t *testing.T) {

	service := &User{host: "https://example.com"}
	const callbacks = "&on-success={on-success}&on-cancel={on-cancel}"

	require.Equal(t, "https://example.com/@me/intent/announce?object={object}"+callbacks, service.AnnounceIntentURL())
	require.Equal(t, "https://example.com/@me/intent/dislike?object={object}"+callbacks, service.DislikeIntentURL())
	require.Equal(t, "https://example.com/@me/intent/follow?object={object}"+callbacks, service.FollowIntentURL())
	require.Equal(t, "https://example.com/@me/intent/like?object={object}"+callbacks, service.LikeIntentURL())
	require.Equal(t, "https://example.com/@me/intent/create?type={type}&name={name}&summary={summary}&content={content}&inReplyTo={inReplyTo}"+callbacks, service.CreateIntentURL())
	require.Equal(t, "https://example.com/@me/settings/following-edit?url={uri}", service.RemoteFollowURL())

	// A service with no host returns relative templates
	require.Equal(t, "/@me/settings/following-edit?url={uri}", (&User{}).RemoteFollowURL())
}

// TestUser_Delete_Failures verifies that each failed step of a delete is wrapped, and stops the delete
func TestUser_Delete_Failures(t *testing.T) {

	test := newSvcaUserTest(t)
	serial := 0

	// newOwner stores a primary owner who has one Follower and one Rule
	newOwner := func(t *testing.T) model.User {
		t.Helper()
		serial++

		user := test.save(t, "owner_"+strconv.Itoa(serial), func(user *model.User) {
			user.IsOwner = true
			user.IsPrimary = true
		})

		follower := model.NewFollower()
		follower.ParentID = user.UserID
		follower.ParentType = model.FollowerTypeUser
		require.NoError(t, test.session.Collection("Follower").Save(&follower, "test setup"))

		rule := model.NewRule()
		rule.UserID = user.UserID
		rule.Trigger = "https://remote.example/@bob"
		rule.MatchKey = model.RuleMatchKey(rule.Type, rule.Trigger)
		require.NoError(t, test.session.Collection("Rule").Save(&rule, "test setup"))

		return user
	}

	// checkErr defines the methods that fail, and the message that Delete wraps the failure in
	checkErr := func(name string, wantMessage string, faults ...string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			user := newOwner(t)

			test.session.fail(faults...)
			defer test.session.heal()

			err := test.service.Delete(test.session, &user, "Deleted")
			svcaRequireFault(t, err)
			require.Equal(t, "service.User.Delete", derp.Location(err))
			require.Equal(t, wantMessage, derp.Message(err))
		})
	}

	checkErr("annotations", "Deleting User's records", "Annotation.Iterator")
	checkErr("folders", "Deleting User's records", "Folder.Iterator", "Folder.Query")
	checkErr("followers", "Deleting User's records", "Follower.Delete", "Follower.HardDelete", "Follower.Save")
	checkErr("following", "Deleting User's records", "Following.Iterator", "Following.Query")
	checkErr("encryption keys", "Deleting User's records", "EncryptionKey.Iterator", "EncryptionKey.Query", "EncryptionKey.HardDelete")
	checkErr("inbox messages", "Deleting User's records", "NewsFeed.Iterator", "NewsFeed.Query", "NewsFeed.HardDelete")
	checkErr("outbox messages", "Deleting User's records", "Outbox.Iterator", "Outbox.Query", "Outbox.HardDelete")
	checkErr("Outbox2 activities", "Deleting User's records", "OutboxItem.Iterator")
	checkErr("responses", "Deleting User's records", "Response.Iterator", "Response.Query", "Response.HardDelete")
	checkErr("rules", "Deleting User's records", "Rule.Iterator")
	checkErr("streams", "Deleting User's records", "Stream.Iterator", "Stream.Query")
	checkErr("external connections", "Deleting User's records", "UserConnection.Iterator", "UserConnection.Query", "UserConnection.HardDelete")
	checkErr("the primary user", "Recording the primary user", "Domain.Load", "Domain.Save")

	t.Run("Deleting User", func(t *testing.T) {
		// A User with no Followers and no Rules, so that no count is written to the failing collection first
		user := test.save(t, "plain", nil)

		test.session.fail("User.Delete")
		defer test.session.heal()

		err := test.service.Delete(test.session, &user, "Deleted")
		svcaRequireFault(t, err)
		require.Equal(t, "Deleting User", derp.Message(err))
	})

	t.Run("a Follower list that cannot be read stops the delete", func(t *testing.T) {
		user := newOwner(t)

		test.session.fail("Follower.Iterator")
		defer test.session.heal()

		svcaRequireFault(t, test.service.Delete(test.session, &user, "Deleted"))
		require.Zero(t, test.stored(t, user.UserID).DeleteDate)

		test.session.heal()
		count, err := test.session.Collection("Follower").Count(exp.Equal("parentId", user.UserID).AndEqual("deleteDate", 0))
		require.NoError(t, err)
		require.Equal(t, int64(1), count)
	})

	// With nothing failing, the User and their records are deleted, and the Domain names no primary user
	user := newOwner(t)
	requireStoredPrimaryUser(t, test.domain, test.session, user.UserID)
	require.NoError(t, test.service.Delete(test.session, &user, "Deleted"))

	missing := model.NewUser()
	require.True(t, derp.IsNotFound(test.service.LoadByID(test.session, user.UserID, &missing)))
	require.NotZero(t, test.stored(t, user.UserID).DeleteDate, "the delete is virtual")
	requireStoredPrimaryUser(t, test.domain, test.session, primitive.NilObjectID)

	count, err := test.session.Collection("Rule").Count(exp.Equal("userId", user.UserID))
	require.NoError(t, err)
	require.Zero(t, count)
}

// TestUser_DatabaseErrors verifies that each plain read returns or wraps a failed call
func TestUser_DatabaseErrors(t *testing.T) {

	service := &User{}

	// checkErr defines one call that must report the failed method, from the named location
	checkErr := func(name string, fault string, wantLocation string, call func(session data.Session) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := call(svcaMemory(t).fail(fault))
			svcaRequireFault(t, err)
			require.Equal(t, wantLocation, derp.Location(err))
		})
	}

	checkErr("Count", "User.Count", "service.svcaSession", func(session data.Session) error {
		_, err := service.Count(session, exp.All())
		return err
	})

	checkErr("Query", "User.Query", "service.svcaSession", func(session data.Session) error {
		result, err := service.Query(session, exp.All())
		require.Empty(t, result)
		return err
	})

	checkErr("ObjectQuery", "User.Query", "service.svcaSession", func(session data.Session) error {
		result := make([]model.User, 0)
		return service.ObjectQuery(session, &result, exp.All())
	})

	checkErr("Range", "User.Iterator", "service.User.Range", func(session data.Session) error {
		result, err := service.RangeAll(session)
		require.Nil(t, result)
		return err
	})

	checkErr("Load", "User.Load", "service.User.Load", func(session data.Session) error {
		user := model.NewUser()
		return service.LoadByEmail(session, "sarah@example.com", &user)
	})

	checkErr("LoadByResetCode", "User.Load", "service.User.LoadByResetCode", func(session data.Session) error {
		user := model.NewUser()
		return service.LoadByResetCode(session, "sarah", "code", &user)
	})

	t.Run("ListOwnersAsSlice reports a failed list", func(t *testing.T) {
		owners, err := service.ListOwnersAsSlice(svcaMemory(t).fail("User.Iterator"))
		require.Error(t, err)
		require.Empty(t, owners)
	})
}

// FuzzUser_ValidateUsername verifies that an accepted username is at least three bytes of letters, digits, and underscores
func FuzzUser_ValidateUsername(f *testing.F) {

	for _, seed := range []string{"", "a", "ab", "abc", "admin", "Admin", "sarah_connor", "sarah connor", "sarah.connor", "é", "sarah🎉", "\xff\xfe\xfd", "me", "user", strings.Repeat("a", 100)} {
		f.Add(seed)
	}

	service, session := newUserValidateTestService()
	accepted := regexp.MustCompile(`^[A-Za-z0-9_]{3,}$`)

	f.Fuzz(func(t *testing.T, username string) {

		err := service.ValidateUsername(session, primitive.NewObjectID(), username)

		if err != nil {
			require.Contains(t, []int{http.StatusBadRequest, http.StatusUnprocessableEntity}, derp.ErrorCode(err), "%q: %v", username, err)
			return
		}

		require.Regexp(t, accepted, username)
	})
}

// FuzzUser_CalcNewUsername verifies that a derived username is lowered, and has no space, dot, or at sign
func FuzzUser_CalcNewUsername(f *testing.F) {

	f.Add("Sarah J. Connor", "sc@example.com")
	f.Add("", "Kyle.Reese@example.com")
	f.Add("", "")
	f.Add(" . . ", "x@example.com")
	f.Add("@handle", "")
	f.Add("\xff", "\x00")
	f.Add("İstanbul", "")

	service, session := newUserValidateTestService()

	f.Fuzz(func(t *testing.T, displayName string, emailAddress string) {

		user := model.NewUser()
		user.DisplayName = displayName
		user.EmailAddress = emailAddress

		// The store is empty, so the first name tried is always free
		require.NoError(t, service.CalcNewUsername(session, &user))

		require.NotContains(t, user.Username, " ")
		require.NotContains(t, user.Username, ".")
		require.NotContains(t, user.Username, "@")
		require.Equal(t, strings.ToLower(user.Username), user.Username)
	})
}

// FuzzUser_LoadByToken verifies that any token is looked up as an ID or a username, and never panics
func FuzzUser_LoadByToken(f *testing.F) {

	for _, seed := range []string{"", "sarah", "5f9b3b3b3b3b3b3b3b3b3b3b", "5F9B3B3B3B3B3B3B3B3B3B3B", "000000000000000000000000", "zzzzzzzzzzzzzzzzzzzzzzzz", "\xff", ".*", "$where"} {
		f.Add(seed)
	}

	service, session := newUserValidateTestService()

	f.Fuzz(func(t *testing.T, token string) {

		user := model.NewUser()

		// The store is empty, so every token is not found, and the reset code is never reached
		require.True(t, derp.IsNotFound(service.LoadByToken(session, token, &user)))
		require.True(t, derp.IsNotFound(service.LoadByResetCode(session, token, "code", &user)))
	})
}

// TestUser_RefreshTagURL copies the outbox Template's tag URL and reports whether it changed
func TestUser_RefreshTagURL(t *testing.T) {

	template := model.NewTemplate("test-outbox", nil)
	template.TagURL = "/home?q="
	service := &User{templateService: &Template{templates: set.Map[model.Template]{"test-outbox": template}}}

	user := model.NewUser()
	user.OutboxTemplate = "test-outbox"
	user.TagURL = "/search?q="

	require.True(t, service.RefreshTagURL(&user))
	require.Equal(t, "/home?q=", user.TagURL)

	require.False(t, service.RefreshTagURL(&user), "a second pass has nothing to change")

	// A blank tag URL is copied too
	template.TagURL = ""
	service.templateService.templates["test-outbox"] = template
	require.True(t, service.RefreshTagURL(&user))
	require.Empty(t, user.TagURL)

	// A missing Template changes nothing
	user.OutboxTemplate = "missing"
	user.TagURL = "/search?q="
	require.False(t, service.RefreshTagURL(&user))
	require.Equal(t, "/search?q=", user.TagURL)
}

// svcaMust returns a function that reads the TRUE/FALSE answer of a lookup, and fails the test if the lookup failed
func svcaMust(t *testing.T) func(bool, error) bool {
	return func(answer bool, err error) bool {
		t.Helper()
		require.NoError(t, err)
		return answer
	}
}
