package service

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestRuleSave_RefusesEmptyAction confirms that no Rule is stored without an action, now that
// the schema lets a form clear it.
func TestRuleSave_RefusesEmptyAction(t *testing.T) {

	// Every dependency is nil, so reaching the database or the network would panic
	service := Rule{}

	rule := model.NewRule()
	rule.UserID = primitive.NewObjectID()
	rule.Type = model.RuleTypeActor
	rule.Trigger = "https://example.social/@someone"
	rule.Action = ""

	err := service.Save(nil, &rule, "Saved with no action")

	require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
	require.Equal(t, "Choose Label, Mute, or Block for this rule.", derp.Message(err))
}
