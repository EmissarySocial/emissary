package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFolder_ValidateLabel_LookupFails reports a failed lookup, instead of reading it as a free name
func TestFolder_ValidateLabel_LookupFails(t *testing.T) {

	service := &Folder{}

	err := service.ValidateLabel(unreadableSession{}, primitive.NewObjectID(), primitive.NewObjectID(), "Friends")
	require.Error(t, err, "a failed lookup must not read as 'the name is free'")
}
