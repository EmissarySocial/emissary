package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStream_SummarizeByUserHashtag_NoNames counts nothing for an empty list of tag names, against a real MongoDB
func TestStream_SummarizeByUserHashtag_NoNames(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := &Stream{}

	for name, names := range map[string][]string{"Nil": nil, "Empty": {}} {
		t.Run(name, func(t *testing.T) {
			count, newest, err := service.SummarizeByUserHashtag(session, model.NewAuthorization(), primitive.NewObjectID(), names)
			require.NoError(t, err)
			require.Zero(t, count)
			require.Zero(t, newest)
		})
	}
}
