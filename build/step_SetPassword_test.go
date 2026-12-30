package build

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/steranko"
	"github.com/benpate/steranko/plugin/hash"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests run StepSetPassword.Post through a stub builder, and a ModelService
// that records each save instead of writing it, so no database is needed.

// stubPasswordUserService satisfies steranko.UserService. ValidatePassword never calls any of these
// methods, so every method is a no-op / error stub that exists only to satisfy the interface.
type stubPasswordUserService struct{}

// New implements the steranko.UserService interface. Unused by these tests.
func (stubPasswordUserService) New() steranko.User { return nil }

// Load implements the steranko.UserService interface. Unused by these tests.
func (stubPasswordUserService) Load(string, steranko.User) error { return nil }

// LoadBySubject implements the steranko.UserService interface. Unused by these tests.
func (stubPasswordUserService) LoadBySubject(string, steranko.User) error { return nil }

// Save implements the steranko.UserService interface. Unused by these tests.
func (stubPasswordUserService) Save(steranko.User, string) error { return nil }

// Delete implements the steranko.UserService interface. Unused by these tests.
func (stubPasswordUserService) Delete(steranko.User, string) error { return nil }

// RequestPasswordReset implements the steranko.UserService interface. Unused by these tests.
func (stubPasswordUserService) RequestPasswordReset(steranko.User) error { return nil }

// Claims implements the steranko.UserService interface. Unused by these tests.
func (stubPasswordUserService) Claims(steranko.User) (jwt.Claims, error) {
	authorization := model.NewAuthorization()
	return &authorization, nil
}

// Close implements the steranko.UserService interface. The stub holds no resources to release.
func (stubPasswordUserService) Close() {}

// NewClaims implements the steranko.UserService interface, returning an empty Authorization to parse into
func (stubPasswordUserService) NewClaims() jwt.Claims {
	authorization := model.NewAuthorization()
	return &authorization
}

// stubPasswordKeyService satisfies steranko.KeyService with a single fixed HMAC secret.
type stubPasswordKeyService struct{}

// GetCurrentKey implements the steranko.KeyService interface, returning the fixed test secret
func (stubPasswordKeyService) GetCurrentKey() (string, any, error) {
	return "test", []byte("test-secret"), nil
}

// FindKey implements the steranko.KeyService interface, returning the fixed test secret
func (stubPasswordKeyService) FindKey(*jwt.Token) (any, error) {
	return []byte("test-secret"), nil
}

// stubPasswordFactory is a build.Factory whose only working method is Steranko.
// Every other method is inherited from the embedded nil interface, and StepSetPassword calls none of them.
type stubPasswordFactory struct {
	Factory
	steranko *steranko.Steranko
}

// Steranko implements the build.Factory interface, returning a Steranko backed by the stub services
func (f stubPasswordFactory) Steranko(data.Session) *steranko.Steranko { return f.steranko }

// recordingModelService is a service.ModelService that records each object it is asked to save.
type recordingModelService struct {
	service.ModelService
	saved   []data.Object
	saveErr error
}

// ObjectSave implements the service.ModelService interface, recording the object instead of writing it
func (s *recordingModelService) ObjectSave(_ data.Session, object data.Object, _ string) error {
	s.saved = append(s.saved, object)
	return s.saveErr
}

// stubPasswordBuilder is a build.Builder exposing only the methods StepSetPassword.Post reaches.
type stubPasswordBuilder struct {
	Builder
	req          *http.Request
	res          http.ResponseWriter
	factoryValue Factory
	auth         model.Authorization
	objectValue  data.Object
	serviceValue service.ModelService
}

// request implements the Builder interface, returning this stub's request
func (b stubPasswordBuilder) request() *http.Request { return b.req }

// response implements the Builder interface, returning this stub's response recorder
func (b stubPasswordBuilder) response() http.ResponseWriter { return b.res }

// factory implements the Builder interface, returning this stub's factory
func (b stubPasswordBuilder) factory() Factory { return b.factoryValue }

// session implements the Builder interface. The stub owns no database session.
func (b stubPasswordBuilder) session() data.Session { return nil }

// authorization implements the Builder interface, returning this stub's Authorization
func (b stubPasswordBuilder) authorization() model.Authorization { return b.auth }

// object implements the Builder interface, returning the object this stub's page holds
func (b stubPasswordBuilder) object() data.Object { return b.objectValue }

// objectType implements the Builder interface, naming the stub's object type in errors
func (b stubPasswordBuilder) objectType() string { return "Stub" }

// service implements the Builder interface, returning this stub's ModelService
func (b stubPasswordBuilder) service() service.ModelService { return b.serviceValue }

// newFastSteranko returns a steranko that hashes with bcrypt's minimum cost, to keep these tests quick.
func newFastSteranko() *steranko.Steranko {
	return steranko.New(stubPasswordUserService{}, stubPasswordKeyService{}, steranko.WithPasswordHasher(hash.BCrypt(4)))
}

// postForm builds a urlencoded POST carrying the provided form values.
func postForm(values url.Values) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}

// passwordFixture is a signed-in User on their own page, with the service that records their saves.
type passwordFixture struct {
	builder  stubPasswordBuilder
	user     *model.User
	saves    *recordingModelService
	steranko *steranko.Steranko
}

// newPasswordFixture signs in a new User, gives them currentPassword (none if empty),
// and posts the form to a page that holds that User.
func newPasswordFixture(t *testing.T, currentPassword string, form url.Values) passwordFixture {
	t.Helper()

	st := newFastSteranko()

	// Create the User, with a password only when one is given
	user := model.NewUser()
	user.UserID = primitive.NewObjectID()

	if currentPassword != "" {
		require.NoError(t, st.SetPassword(&user, currentPassword), "hashing %q", currentPassword)
	}

	// Sign the same User in
	authorization := model.NewAuthorization()
	authorization.UserID = user.UserID

	saves := &recordingModelService{}

	return passwordFixture{
		builder: stubPasswordBuilder{
			req:          postForm(form),
			res:          httptest.NewRecorder(),
			factoryValue: stubPasswordFactory{steranko: st},
			auth:         authorization,
			objectValue:  &user,
			serviceValue: saves,
		},
		user:     &user,
		saves:    saves,
		steranko: st,
	}
}

// runSetPassword runs StepSetPassword.Post and returns the pipeline result it produces.
func runSetPassword(builder stubPasswordBuilder) PipelineResult {

	result := NewPipelineResult()

	if behavior := (StepSetPassword{}).Post(builder, io.Discard); behavior != nil {
		behavior(&result)
	}

	return result
}

// requirePassword fails the test unless hashedValue is the hash of plaintext.
func requirePassword(t *testing.T, st *steranko.Steranko, plaintext string, hashedValue string) {
	t.Helper()

	match, _ := st.ComparePassword(plaintext, hashedValue)
	require.True(t, match, "the stored hash must verify %q", plaintext)
}

// A User with no password sets one, on the same User the page holds, so a later save step writes it.
func TestStepSetPassword_Post_SetsThePagesUser(t *testing.T) {

	fixture := newPasswordFixture(t, "", url.Values{"new_password": {"correct horse battery"}})

	// Earlier steps in the pipeline have edited the page's User without saving it
	fixture.user.DisplayName = "Edited By The Form"
	fixture.user.StateID = "LIVE"

	result := runSetPassword(fixture.builder)

	require.False(t, result.Halt, "a valid new password must not halt the pipeline")
	require.NoError(t, result.Error)

	// The object a later save step writes is the one that now holds the password
	pageUser, isUser := fixture.builder.object().(*model.User)
	require.True(t, isUser)
	requirePassword(t, fixture.steranko, "correct horse battery", pageUser.Password)

	// The step saved that same object, with the earlier edits on it
	require.Len(t, fixture.saves.saved, 1)
	require.Same(t, fixture.user, fixture.saves.saved[0], "the step must save the page's own User, not a copy")
	require.Equal(t, "Edited By The Form", pageUser.DisplayName)
	require.Equal(t, "LIVE", pageUser.StateID)
}

// A User with a password changes it by giving the current one.
func TestStepSetPassword_Post_ChangesAnExistingPassword(t *testing.T) {

	fixture := newPasswordFixture(t, "old password", url.Values{
		"current_password": {"old password"},
		"new_password":     {"new password"},
		"confirm_password": {"new password"},
	})

	result := runSetPassword(fixture.builder)

	require.False(t, result.Halt)
	require.Len(t, fixture.saves.saved, 1)
	requirePassword(t, fixture.steranko, "new password", fixture.user.Password)

	oldMatch, _ := fixture.steranko.ComparePassword("old password", fixture.user.Password)
	require.False(t, oldMatch, "the old password must no longer verify")
}

// Every refused request halts, saves nothing, and leaves the page's User as it was.
func TestStepSetPassword_Post_Refusals(t *testing.T) {

	check := func(name string, currentPassword string, form url.Values, adjust func(*passwordFixture)) {
		t.Helper()

		fixture := newPasswordFixture(t, currentPassword, form)

		if adjust != nil {
			adjust(&fixture)
		}

		before := fixture.user.Password
		result := runSetPassword(fixture.builder)

		require.True(t, result.Halt, "%s: must halt the pipeline", name)
		require.ErrorAs(t, result.Error, new(InlineError), "%s: must roll back whatever earlier steps wrote", name)
		require.Empty(t, fixture.saves.saved, "%s: must save nothing", name)
		require.Equal(t, before, fixture.user.Password, "%s: must not change the password", name)
	}

	newOnly := url.Values{"new_password": {"correct horse battery"}}

	check("a password below the policy minimum", "", url.Values{"new_password": {"a"}}, nil)

	check("a confirmation that does not match", "", url.Values{
		"new_password":     {"correct horse battery"},
		"confirm_password": {"correct horse staple"},
	}, nil)

	check("a visitor who is not signed in", "", newOnly, func(fixture *passwordFixture) {
		fixture.builder.auth = model.NewAuthorization()
	})

	check("a missing current password", "old password", newOnly, nil)

	check("a wrong current password", "old password", url.Values{
		"current_password": {"wrong password"},
		"new_password":     {"correct horse battery"},
	}, nil)

	check("a domain owner on another User's page", "", newOnly, func(fixture *passwordFixture) {
		fixture.builder.auth.UserID = primitive.NewObjectID()
		fixture.builder.auth.DomainOwner = true
	})
}

// A page that holds no User halts with an error instead of panicking, and saves nothing.
func TestStepSetPassword_Post_PageWithoutAUser(t *testing.T) {

	check := func(name string, object data.Object) {
		t.Helper()

		fixture := newPasswordFixture(t, "", url.Values{"new_password": {"correct horse battery"}})
		fixture.builder.objectValue = object

		var result PipelineResult

		require.NotPanics(t, func() { result = runSetPassword(fixture.builder) }, name)
		require.True(t, result.Halt, "%s: must halt the pipeline", name)
		require.Error(t, result.Error, "%s: must report the misconfigured Template", name)
		require.Empty(t, fixture.saves.saved, "%s: must save nothing", name)
	}

	stream := model.NewStream()
	var nilUser *model.User

	check("a Stream", &stream)
	check("a typed nil User", nilUser)
	check("no object at all", nil)
}

// A form with no new password is a no-op, even on a page that holds no User.
func TestStepSetPassword_Post_EmptyNewPassword(t *testing.T) {

	fixture := newPasswordFixture(t, "", url.Values{"displayName": {"Someone"}})
	fixture.builder.objectValue = nil

	result := runSetPassword(fixture.builder)

	require.False(t, result.Halt, "an empty new password must let the pipeline continue")
	require.Empty(t, fixture.saves.saved)
}

// A failed save halts the pipeline.
func TestStepSetPassword_Post_SaveFails(t *testing.T) {

	fixture := newPasswordFixture(t, "", url.Values{"new_password": {"correct horse battery"}})
	fixture.saves.saveErr = errors.New("database unavailable")

	result := runSetPassword(fixture.builder)

	require.True(t, result.Halt, "a failed save must halt the pipeline")
	require.Len(t, fixture.saves.saved, 1)
}

// An 8-character password satisfies steranko's default policy, which the form's minLength mirrors.
func TestStepSetPassword_Post_AcceptsCompliantPassword(t *testing.T) {

	require.Nil(t,
		steranko.New(stubPasswordUserService{}, stubPasswordKeyService{}).ValidatePassword("abcdefgh"),
		"an 8-character password must satisfy steranko's default policy",
	)
}
