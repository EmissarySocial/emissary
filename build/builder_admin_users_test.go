package build

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// stubUserFactory satisfies the Factory interface with only a zero-value User service.
// NewQueryBuilder stores the service without calling it; any other Factory call panics.
type stubUserFactory struct {
	Factory
}

// User returns a zero-value User service
func (f stubUserFactory) User() *service.User {
	return &service.User{}
}

// newAdminUserBuilder returns a User builder whose request targets the given URL
func newAdminUserBuilder(target string) User {

	return User{
		_user: &model.User{},
		CommonWithTemplate: CommonWithTemplate{
			Common: Common{
				_factory: stubUserFactory{},
				_request: httptest.NewRequest(http.MethodGet, target, nil),
			},
		},
	}
}

// userGroupIDsField returns the name a User's group memberships are stored under
func userGroupIDsField(t *testing.T) string {

	t.Helper()

	field, ok := reflect.TypeFor[model.User]().FieldByName("GroupIDs")
	require.True(t, ok)

	name, _, _ := strings.Cut(field.Tag.Get("bson"), ",")
	return name
}

// TestUser_Users_GroupIDFiltersStoredField is the regression test for BUG-004106:
// ?groupId= filtered on "groupId", which no User has, so every group listed empty.
func TestUser_Users_GroupIDFiltersStoredField(t *testing.T) {

	groupID := primitive.NewObjectID()
	builder := newAdminUserBuilder("/admin/users/list?groupId=" + groupID.Hex())

	predicates := collectPredicates(builder.Users().criteria)

	predicate, exists := findPredicate(predicates, userGroupIDsField(t), exp.OperatorEqual)
	require.True(t, exists, "groupId must filter on the field User stores its groups in")
	require.Equal(t, groupID, predicate.Value)

	_, filtersMissingField := findPredicate(predicates, "groupId", exp.OperatorEqual)
	require.False(t, filtersMissingField, "no User record has a groupId field")
}

// TestUser_Users_NoGroupFilter verifies that a missing or blank groupId lists every group's users
func TestUser_Users_NoGroupFilter(t *testing.T) {

	// "(All Groups)" in the dropdown submits groupId with an empty value
	for _, target := range []string{"/admin/users/list", "/admin/users/list?groupId="} {

		predicates := collectPredicates(newAdminUserBuilder(target).Users().criteria)

		_, exists := findPredicate(predicates, userGroupIDsField(t), exp.OperatorEqual)
		require.False(t, exists, target)

		_, hasDeleteGuard := findPredicate(predicates, "deleteDate", exp.OperatorEqual)
		require.True(t, hasDeleteGuard, target)
	}
}

// TestUser_Users_MalformedGroupID pins exp-builder's behavior: a groupId that is not an
// ObjectID is dropped, so the list falls back to every user rather than failing.
func TestUser_Users_MalformedGroupID(t *testing.T) {

	for _, value := range []string{"not-an-id", "123", "zzzzzzzzzzzzzzzzzzzzzzzz", "%00"} {

		predicates := collectPredicates(newAdminUserBuilder("/admin/users/list?groupId=" + value).Users().criteria)

		_, exists := findPredicate(predicates, userGroupIDsField(t), exp.OperatorEqual)
		require.False(t, exists, value)

		_, hasDeleteGuard := findPredicate(predicates, "deleteDate", exp.OperatorEqual)
		require.True(t, hasDeleteGuard, value)
	}
}

// TestUser_Users_GroupAndSearchCombine verifies that the group filter and the name search apply together
func TestUser_Users_GroupAndSearchCombine(t *testing.T) {

	groupID := primitive.NewObjectID()
	builder := newAdminUserBuilder("/admin/users/list?groupId=" + groupID.Hex() + "&search=ann")

	predicates := collectPredicates(builder.Users().criteria)

	group, hasGroup := findPredicate(predicates, userGroupIDsField(t), exp.OperatorEqual)
	require.True(t, hasGroup)
	require.Equal(t, groupID, group.Value)

	search, hasSearch := findPredicate(predicates, "displayName", exp.OperatorContains)
	require.True(t, hasSearch)
	require.Equal(t, "ann", search.Value)
}
