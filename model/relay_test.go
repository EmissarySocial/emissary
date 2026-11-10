package model

import (
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// TestRelay verifies that every writable Relay property round-trips through the schema
func TestRelay(t *testing.T) {

	relay := NewRelay()
	s := schema.New(RelaySchema())

	table := []tableTestItem{
		{"relayId", "123412341234123412341234", nil},
		{"label", "Relay Example", nil},
		{"inboxUrl", "https://relay.example/inbox", nil},
		{"isActive", true, nil},
	}

	tableTest_Schema(t, &s, &relay, table)
}

// TestNewRelay pins the constructor: a minted ID, and a relay that starts switched off
func TestNewRelay(t *testing.T) {

	relay := NewRelay()

	require.False(t, relay.RelayID.IsZero())
	require.Equal(t, RelayStateOff, relay.StateID.Value())
	require.False(t, relay.StateID.IsChanged(), "a new Relay must not look like it was just switched")
	require.False(t, relay.IsActive())
	require.Empty(t, relay.FollowActivityID)
}

// TestRelay_EveryStateValidates confirms that every named state passes validation, and an empty one does not
func TestRelay_EveryStateValidates(t *testing.T) {

	s := schema.New(RelaySchema())

	for _, state := range []string{RelayStateOff, RelayStatePending, RelayStateAccepted, RelayStateRejected} {
		relay := NewRelay()
		relay.InboxURL = "https://relay.example/inbox"
		relay.StateID.Set(state)

		_, err := s.Validate(&relay)
		require.NoError(t, err, "state %s must validate", state)
	}

	// An empty state is no state at all, so the enum alone would let it through
	relay := NewRelay()
	relay.InboxURL = "https://relay.example/inbox"
	relay.StateID.Set("")

	_, err := s.Validate(&relay)
	require.Error(t, err)
}

// TestRelay_InboxURLIsRequired confirms that a Relay cannot be saved without somewhere to send the Follow
func TestRelay_InboxURLIsRequired(t *testing.T) {

	s := schema.New(RelaySchema())
	relay := NewRelay()

	_, err := s.Validate(&relay)
	require.Error(t, err)
}

// TestRelay_StateIsReadOnlyThroughTheSchema confirms that a form cannot write a state the relay never sent
func TestRelay_StateIsReadOnlyThroughTheSchema(t *testing.T) {

	s := schema.New(RelaySchema())
	relay := NewRelay()

	require.Error(t, s.Set(&relay, "stateId", RelayStateAccepted))
	require.Equal(t, RelayStateOff, relay.StateID.Value())

	value, err := s.Get(&relay, "stateId")
	require.NoError(t, err)
	require.Equal(t, RelayStateOff, value)
}

// TestRelay_IsActiveDrivesTheState pins every transition that the on/off switch can make
func TestRelay_IsActiveDrivesTheState(t *testing.T) {

	table := []struct {
		name     string
		from     string
		isActive any
		expected string
	}{
		{"on from off", RelayStateOff, true, RelayStatePending},
		{"on from off, as posted", RelayStateOff, "true", RelayStatePending},
		{"on while pending", RelayStatePending, true, RelayStatePending},
		{"on while accepted", RelayStateAccepted, true, RelayStateAccepted},
		{"on while rejected", RelayStateRejected, true, RelayStateRejected},
		{"off from off", RelayStateOff, false, RelayStateOff},
		{"off while pending", RelayStatePending, false, RelayStateOff},
		{"off while accepted", RelayStateAccepted, "false", RelayStateOff},
		{"off while rejected", RelayStateRejected, false, RelayStateOff},
	}

	s := schema.New(RelaySchema())

	for _, test := range table {
		t.Run(test.name, func(t *testing.T) {

			relay := NewRelay()
			relay.StateID.Set(test.from)

			require.NoError(t, s.Set(&relay, "isActive", test.isActive))
			require.Equal(t, test.expected, relay.StateID.Value())
			require.Equal(t, RelayStateOff, relay.StateID.Original(), "the switch must leave the stored state for Save to compare")
		})
	}
}

// TestRelay_SetBoolRejectsOtherNames confirms that SetBool writes only the switch
func TestRelay_SetBoolRejectsOtherNames(t *testing.T) {

	relay := NewRelay()

	require.False(t, relay.SetBool("isAccepted", true))
	require.Equal(t, RelayStateOff, relay.StateID.Value())

	_, ok := relay.GetBoolOK("isAccepted")
	require.False(t, ok)
}

// TestRelay_SetStringRejectsBadIDs confirms that a malformed ID leaves the Relay unchanged
func TestRelay_SetStringRejectsBadIDs(t *testing.T) {

	relay := NewRelay()
	original := relay.RelayID

	require.False(t, relay.SetString("relayId", "not-an-object-id"))
	require.False(t, relay.SetString("label", "Written through GetPointer instead"))
	require.Equal(t, original, relay.RelayID)
}

// TestRelay_InboxURLIsFixedOnceSaved confirms that a form or link can name a new relay's inbox, but never move a saved one
func TestRelay_InboxURLIsFixedOnceSaved(t *testing.T) {

	s := schema.New(RelaySchema())
	relay := NewRelay()

	// An unsaved relay takes any inbox, as often as it is given one
	require.NoError(t, s.Set(&relay, "inboxUrl", "https://first.example/inbox"))
	require.NoError(t, s.Set(&relay, "inboxUrl", "https://second.example/inbox"))
	require.Equal(t, "https://second.example/inbox", relay.InboxURL)

	// A saved relay refuses a different inbox, and accepts its own
	relay.CreateDate = 1
	require.Error(t, s.Set(&relay, "inboxUrl", "https://evil.example/inbox"))
	require.Equal(t, "https://second.example/inbox", relay.InboxURL)
	require.NoError(t, s.Set(&relay, "inboxUrl", "https://second.example/inbox"))

	value, err := s.Get(&relay, "inboxUrl")
	require.NoError(t, err)
	require.Equal(t, "https://second.example/inbox", value)
}

// TestRelay_InboxHost reads the hostname out of the inbox URL
func TestRelay_InboxHost(t *testing.T) {

	relay := NewRelay()
	require.Equal(t, "", relay.InboxHost())

	relay.InboxURL = "https://relay.example:8443/inbox"
	require.Equal(t, "relay.example", relay.InboxHost())

	relay.InboxURL = "://not a url"
	require.Equal(t, "", relay.InboxHost())
}

// TestRelay_WebsiteURL links to the origin of the inbox, and to nothing when the inbox is not a web address
func TestRelay_WebsiteURL(t *testing.T) {

	table := map[string]string{
		"https://relay.example/inbox":                    "https://relay.example",
		"https://relay.example:8443/actor/inbox":         "https://relay.example:8443",
		"http://localhost:8080/inbox":                    "http://localhost:8080",
		"https://user:secret@relay.example/inbox?x=1#me": "https://relay.example",
		"HTTPS://Relay.Example/inbox":                    "https://Relay.Example",
		"":                                               "",
		"://not a url":                                   "",
		"javascript:alert(1)":                            "",
		"ftp://relay.example/inbox":                      "",
		"https:///inbox":                                 "",
		"/inbox":                                         "",
	}

	for inbox, expected := range table {
		relay := NewRelay()
		relay.InboxURL = inbox
		require.Equal(t, expected, relay.WebsiteURL(), "inbox %q", inbox)
	}
}

// TestRelay_StateLabel pins the words the Relays page shows for each state
func TestRelay_StateLabel(t *testing.T) {

	table := map[string]string{
		RelayStateOff:      "Off",
		RelayStatePending:  "Waiting for approval",
		RelayStateAccepted: "Connected",
		RelayStateRejected: "Refused",
		"":                 "Off",
	}

	for state, expected := range table {
		relay := NewRelay()
		relay.StateID.Set(state)
		require.Equal(t, expected, relay.StateLabel(), "state %q", state)
	}
}

// TestRelay_IsAccepted is true only for a relay that accepted the Follow
func TestRelay_IsAccepted(t *testing.T) {

	relay := NewRelay()

	for _, state := range []string{RelayStateOff, RelayStatePending, RelayStateRejected} {
		relay.StateID.Set(state)
		require.False(t, relay.IsAccepted(), state)
	}

	relay.StateID.Set(RelayStateAccepted)
	require.True(t, relay.IsAccepted())
	require.True(t, relay.IsActive())
}

// TestRelay_AccessLister confirms that a Relay grants nothing to anyone but a domain owner
func TestRelay_AccessLister(t *testing.T) {

	relay := NewRelay()
	userID := NewUser().UserID

	require.Equal(t, "default", relay.State())
	require.False(t, relay.IsAuthor(userID))
	require.False(t, relay.IsMyself(userID))
	require.Empty(t, relay.RolesToPrivilegeIDs("owner"))
	require.Equal(t, relay.RelayID.Hex(), relay.ID())
}
