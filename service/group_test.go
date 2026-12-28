package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * In-Memory Fakes
 *
 * benpate/data-mock cannot match the inline journal's
 * deleteDate that every Group read adds, so these
 * fakes match the Group service's criteria by hand.
 ******************************************/

// groupSession is a data.Session that hands out one groupCollection, and panics on any other call
type groupSession struct {
	data.Session
	collection groupCollection
}

// Collection returns this session's only collection, whatever the name
func (session groupSession) Collection(string) data.Collection {
	return session.collection
}

// groupCollection loads model.Group records by criteria, and panics on any call but Load
type groupCollection struct {
	data.Collection
	records []model.Group
	err     error // When present, every read fails with this error
}

// Load copies the first matching Group into the target
func (collection groupCollection) Load(criteria exp.Expression, target data.Object, _ ...option.Option) error {

	if collection.err != nil {
		return collection.err
	}

	group, isGroup := target.(*model.Group)

	if !isGroup {
		return derp.Internal("test", "unexpected target type")
	}

	for _, record := range collection.records {
		if matchesGroup(criteria, record) {
			*group = record
			return nil
		}
	}

	return derp.NotFound("test", "Group not found")
}

// matchesGroup reports whether a Group satisfies equality criteria on _id, token, and deleteDate
func matchesGroup(criteria exp.Expression, record model.Group) bool {

	return criteria.Match(func(predicate exp.Predicate) bool {

		if predicate.Operator != exp.OperatorEqual {
			return false
		}

		switch predicate.Field {

		case "_id":
			value, ok := predicate.Value.(primitive.ObjectID)
			return ok && record.GroupID == value

		case "token":
			value, ok := predicate.Value.(string)
			return ok && record.Token == value

		case "deleteDate":
			value, ok := predicate.Value.(int)
			return ok && record.DeleteDate == int64(value)
		}

		return false
	})
}

// newTestGroup returns a Group with the provided label and token
func newTestGroup(label string, token string) model.Group {
	group := model.NewGroup()
	group.Label = label
	group.Token = token
	return group
}

/******************************************
 * LoadByToken
 ******************************************/

// TestGroup_LoadByToken_EmptyTokenFindsNothing finds no Group for a blank token, even where
// Groups were saved without one
func TestGroup_LoadByToken_EmptyTokenFindsNothing(t *testing.T) {

	publishers := newTestGroup("Publishers", "")
	subscribers := newTestGroup("Subscribers", "")
	session := groupSession{collection: groupCollection{records: []model.Group{publishers, subscribers}}}
	groupService := NewGroup()

	for _, token := range []string{"", " ", "   ", "\t"} {
		group := model.NewGroup()
		err := groupService.LoadByToken(session, token, &group)

		require.True(t, derp.IsNotFound(err), "token %q: %v", token, err)
		require.NotEqual(t, publishers.GroupID, group.GroupID, "token %q", token)
		require.NotEqual(t, subscribers.GroupID, group.GroupID, "token %q", token)
	}
}

// TestGroup_LoadByToken_FindsByTokenOrID loads a Group by its token, with or without
// surrounding spaces, and by the hex form of its ID
func TestGroup_LoadByToken_FindsByTokenOrID(t *testing.T) {

	publishers := newTestGroup("Publishers", "")
	members := newTestGroup("Members", "members")
	session := groupSession{collection: groupCollection{records: []model.Group{publishers, members}}}
	groupService := NewGroup()

	test := func(token string, expected model.Group) {
		t.Helper()

		group := model.NewGroup()
		require.NoError(t, groupService.LoadByToken(session, token, &group), "token %q", token)
		require.Equal(t, expected.GroupID, group.GroupID, "token %q", token)
	}

	test("members", members)
	test(" members ", members)
	test(members.GroupID.Hex(), members)

	// A Group with no token is still found by its ID
	test(publishers.GroupID.Hex(), publishers)

	// A token that names no Group is not found
	group := model.NewGroup()
	require.True(t, derp.IsNotFound(groupService.LoadByToken(session, "missing", &group)))
}

// TestGroup_LoadByToken_ReadFailureIsNotNotFound returns a failed read as the error it is,
// so that callers do not mistake it for a missing Group
func TestGroup_LoadByToken_ReadFailureIsNotNotFound(t *testing.T) {

	session := groupSession{collection: groupCollection{err: derp.Internal("test", "Database unavailable")}}
	groupService := NewGroup()
	group := model.NewGroup()

	err := groupService.LoadByToken(session, "members", &group)

	require.Error(t, err)
	require.False(t, derp.IsNotFound(err))
}
