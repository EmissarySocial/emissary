package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPostReport_IsRefusedForEveryCaller confirms a report is a 422 with an empty Report, whoever files it
func TestPostReport_IsRefusedForEveryCaller(t *testing.T) {

	// The handler never reads its factory, so a nil one is enough
	handler := PostReport(nil)

	check := func(name string, auth model.Authorization, transaction txn.PostReport) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			report, err := handler(auth, transaction)
			require.Equal(t, object.Report{}, report)
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
			require.Equal(t, "Reports are not supported on this server yet", derp.Message(err))
		})
	}

	check("an anonymous, empty report", model.Authorization{}, txn.PostReport{})
	check("a signed-in report naming an account", model.Authorization{UserID: primitive.NewObjectID()}, txn.PostReport{AccountID: primitive.NewObjectID().Hex(), Comment: "spam"})
	check("a domain owner's report", model.Authorization{UserID: primitive.NewObjectID(), DomainOwner: true}, txn.PostReport{AccountID: "not-an-id"})
}
