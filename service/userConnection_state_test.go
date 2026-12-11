package service

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/delta"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// newStateTestConnection returns a stored-looking connection in the provided state, which then moves to another
func newStateTestConnection(isActive bool, hasAudience bool, from string, to string) model.UserConnection {

	userConnection := model.NewUserConnection()
	userConnection.Type = model.UserConnectionTypeMailchimp
	userConnection.IsActive = delta.NewBool(isActive)
	userConnection.StateID = delta.NewString(from)

	if hasAudience {
		userConnection.Data.SetString(model.UserConnectionDataAudienceID, "abc123")
	}

	userConnection.StateID.Set(to)
	return userConnection
}

// TestUserConnection_CalcTransition pins every move between the three states, and what each one requires
func TestUserConnection_CalcTransition(t *testing.T) {

	const (
		pending   = model.UserConnectionStatePending
		ready     = model.UserConnectionStateReady
		reconnect = model.UserConnectionStateReconnect
	)

	table := []struct {
		name        string
		isActive    bool
		hasAudience bool
		from        string
		to          string
		allowed     bool
	}{
		{"unchanged", true, true, ready, ready, true},
		{"unchanged, even when off", false, false, ready, ready, true},

		{"set up", true, true, pending, ready, true},
		{"set up with a new key", true, true, reconnect, ready, true},
		{"set up while off", false, true, pending, ready, false},
		{"set up with nowhere to sync to", true, false, pending, ready, false},

		{"refused", true, true, ready, reconnect, true},
		{"refused before setup", true, false, pending, reconnect, true},
		{"refused while off", false, true, ready, reconnect, false},

		{"switched off", false, true, ready, pending, true},
		{"switched off while refused", false, true, reconnect, pending, true},
		{"key works, no audience", true, false, reconnect, pending, true},

		{"from no state", true, true, "", ready, false},
		{"to no state", true, true, ready, "", false},
	}

	for _, test := range table {

		t.Run(test.name, func(t *testing.T) {

			service := UserConnection{}
			userConnection := newStateTestConnection(test.isActive, test.hasAudience, test.from, test.to)

			err := service.calcTransition(&userConnection)

			if test.allowed {
				require.NoError(t, err)
				return
			}

			require.Error(t, err)
			require.True(t, derp.IsBadRequest(err))
		})
	}
}

// TestUserConnection_RecordConnectError pins the state each kind of failure leaves behind, and
// which failures are retried instead
func TestUserConnection_RecordConnectError(t *testing.T) {

	const sentence = "A sentence written for the User."

	table := []struct {
		name      string
		err       error
		retried   bool
		state     string
		message   string
		keepsList bool
	}{
		{"refused key", derp.Internal("mailchimp", sentence, derp.WithCode(http.StatusUnauthorized)), false, model.UserConnectionStateReconnect, sentence, true},
		{"forbidden key", derp.Internal("mailchimp", sentence, derp.WithCode(http.StatusForbidden)), false, model.UserConnectionStateReconnect, sentence, true},
		{"no such audience", derp.NotFound("mailchimp", sentence), false, model.UserConnectionStatePending, sentence, false},
		{"malformed value", derp.Validation(sentence), false, model.UserConnectionStatePending, sentence, true},
		{"other refusal", derp.BadRequest("mailchimp", "Mailchimp's own words"), false, model.UserConnectionStatePending, userConnectionMessageRefusedSetup, true},
		{"rate limited", derp.TooManyRequests("mailchimp", sentence), true, model.UserConnectionStateReady, "", true},
		{"outage", derp.BadGateway("mailchimp", sentence), true, model.UserConnectionStateReady, "", true},
	}

	for _, test := range table {

		t.Run(test.name, func(t *testing.T) {

			service := UserConnection{}

			userConnection := model.NewUserConnection()
			userConnection.IsActive = delta.NewBool(true)
			userConnection.StateID = delta.NewString(model.UserConnectionStateReady)
			userConnection.Data.SetString(model.UserConnectionDataAudienceID, "abc123")
			userConnection.Data.SetString(model.UserConnectionDataAudienceName, "Newsletter")

			// The service wraps every error before this sees it, so the test does too
			wrapped := derp.Wrap(test.err, "service.UserConnection.mailchimp_connect", "Unable to connect")
			expected := error(nil)

			if test.retried {
				expected = wrapped
			}

			require.Equal(t, expected, service.recordConnectError(&userConnection, wrapped))

			require.Equal(t, test.state, userConnection.StateID.Value())
			require.Equal(t, test.message, userConnection.StateMessage)
			require.Equal(t, test.keepsList, userConnection.Data.GetString(model.UserConnectionDataAudienceID) != "", "only a missing audience is forgotten")
			require.Equal(t, test.keepsList, userConnection.Data.GetString(model.UserConnectionDataAudienceName) != "")
		})
	}
}
