package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestUser_UsernameExists_LookupFails reports a failed lookup, instead of reading it as a free name
func TestUser_UsernameExists_LookupFails(t *testing.T) {

	service := &User{}

	exists, err := service.UsernameExists(unreadableSession{}, primitive.NewObjectID(), "alice")
	require.Error(t, err, "a failed lookup must not read as 'the name is free'")
	require.False(t, exists)
}

// TestUser_ValidateUsername_LookupFails refuses a username it could not check, as an error and not "in use"
func TestUser_ValidateUsername_LookupFails(t *testing.T) {

	service := &User{}

	err := service.ValidateUsername(unreadableSession{}, primitive.NewObjectID(), "alice")
	require.Error(t, err)
	require.Contains(t, err.Error(), "Checking username", "the username check itself must report the failure")
	require.NotContains(t, err.Error(), "already in use")
}
