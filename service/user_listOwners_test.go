package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestUser_ListOwnersAsSlice_QueryFails reports a failed query, instead of an empty list of owners
func TestUser_ListOwnersAsSlice_QueryFails(t *testing.T) {

	service := &User{}

	owners, err := service.ListOwnersAsSlice(unreadableSession{})
	require.Error(t, err, "a failed query must not read as 'no owners'")
	require.Empty(t, owners)
}
