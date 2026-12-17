package service

import (
	"context"
	"testing"

	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// unreadableSession is a data.Session whose collections cannot be queried
type unreadableSession struct{}

// Collection returns a collection whose queries fail
func (unreadableSession) Collection(_ string) data.Collection { return unreadableCollection{} }

// Context returns a background context
func (unreadableSession) Context() context.Context { return context.Background() }

// Close does nothing
func (unreadableSession) Close() {}

// unreadableCollection fails every query
type unreadableCollection struct {
	data.Collection
}

// Iterator always fails, as a lost database would
func (unreadableCollection) Iterator(_ exp.Expression, _ ...option.Option) (data.Iterator, error) {
	return nil, derp.Internal("service.unreadableCollection.Iterator", "Synthetic failure")
}

// Query always fails, as a lost database would
func (unreadableCollection) Query(_ any, _ exp.Expression, _ ...option.Option) error {
	return derp.Internal("service.unreadableCollection.Query", "Synthetic failure")
}

// Load always fails, as a lost database would
func (unreadableCollection) Load(_ exp.Expression, _ data.Object, _ ...option.Option) error {
	return derp.Internal("service.unreadableCollection.Load", "Synthetic failure")
}

// TestFollower_DeleteByUserID_QueryFails returns an error when the Followers cannot be read, instead of reporting success
func TestFollower_DeleteByUserID_QueryFails(t *testing.T) {

	service := &Follower{}

	err := service.DeleteByUserID(unreadableSession{}, primitive.NewObjectID(), "test")
	require.Error(t, err, "a User must not be deleted with Followers left behind")
}
