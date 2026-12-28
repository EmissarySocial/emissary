package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// fakeActorLoader is a stub actorLoader that records whether GetActor was called and returns either a
// document whose id is `result`, or `err`. It lets resolveMatchKey be tested without the network.
type fakeActorLoader struct {
	result string
	err    error
	called bool
}

// GetActor implements the actor-loader interface, returning this stub's canned document or error
func (loader *fakeActorLoader) GetActor(address string) (streams.Document, error) {
	loader.called = true

	if loader.err != nil {
		return streams.NilDocument(), loader.err
	}

	return streams.NewDocument(mapof.Any{vocab.PropertyID: loader.result}), nil
}

// TestResolveMatchKeyTrigger_HandleResolved proves the core fix: a hand-typed webfinger handle is
// resolved to the canonical actor URL for the MATCH KEY, while the Trigger the user typed is left
// untouched (friendly display value preserved).
func TestResolveMatchKeyTrigger_HandleResolved(t *testing.T) {

	const canonical = "https://alice.local/@6a536bfc"

	loader := &fakeActorLoader{result: canonical}
	service := &Rule{activityStreamService: loader}

	rule := model.NewRule()
	rule.Type = model.RuleTypeActor
	rule.Trigger = "@david@alice.local"

	matchKey, err := service.resolveMatchKey(&rule)

	require.Nil(t, err)
	require.True(t, loader.called)
	require.Equal(t, model.RuleMatchKey(model.RuleTypeActor, canonical), matchKey) // keyed on the canonical id
	require.Equal(t, "@david@alice.local", rule.Trigger)                           // the user's input is NOT rewritten
}

// TestResolveMatchKeyTrigger_MatchesInboundActivity is the regression proof: BEFORE resolution the
// handle keys to something no activity produces (inert -- the reported bug); AFTER resolution the
// derived key IS among the inbound activity's own keys, all while Trigger stays the friendly handle.
func TestResolveMatchKeyTrigger_MatchesInboundActivity(t *testing.T) {

	const canonical = "https://alice.local/@6a536bfc"

	// The keys an inbound activity from this actor produces.
	inbound := model.DocumentMatchKeys(streams.NewDocument(mapof.Any{vocab.PropertyActor: canonical}))

	// Keying on the raw handle produces a value NOT among them -- the rule would never match.
	rawKey := model.RuleMatchKey(model.RuleTypeActor, "@david@alice.local")
	require.NotContains(t, inbound, rawKey)

	// Keying on the resolved value produces a key that IS among the inbound activity's keys.
	loader := &fakeActorLoader{result: canonical}
	service := &Rule{activityStreamService: loader}

	rule := model.NewRule()
	rule.Type = model.RuleTypeActor
	rule.Trigger = "@david@alice.local"

	matchKey, err := service.resolveMatchKey(&rule)
	require.Nil(t, err)
	require.Contains(t, inbound, matchKey)
	require.Equal(t, "@david@alice.local", rule.Trigger) // still the friendly value
}

// TestResolveMatchKeyTrigger_UnresolvableRefused proves an address that will not resolve is REFUSED
// with a Validation (422) error -- never saved inert.
func TestResolveMatchKeyTrigger_UnresolvableRefused(t *testing.T) {

	loader := &fakeActorLoader{err: derp.NotFound("test", "no such actor")}
	service := &Rule{activityStreamService: loader}

	rule := model.NewRule()
	rule.Type = model.RuleTypeActor
	rule.Trigger = "@ghost@nowhere.invalid"

	matchKey, err := service.resolveMatchKey(&rule)

	require.NotNil(t, err)
	require.Equal(t, 422, derp.ErrorCode(err))
	require.Equal(t, "", matchKey)
}

// TestResolveMatchKeyTrigger_NonActorNoop proves DOMAIN and TAG rules never touch the network: the
// loader is not called and the Trigger is returned unchanged. (A loader that would error confirms it.)
func TestResolveMatchKeyTrigger_NonActorNoop(t *testing.T) {

	for _, ruleType := range []string{model.RuleTypeDomain, model.RuleTypeTag} {

		loader := &fakeActorLoader{err: derp.Internal("test", "must not be called")}
		service := &Rule{activityStreamService: loader}

		rule := model.NewRule()
		rule.Type = ruleType
		rule.Trigger = "example.com"

		matchKey, err := service.resolveMatchKey(&rule)

		require.Nil(t, err)
		require.False(t, loader.called)
		require.Equal(t, model.RuleMatchKey(ruleType, "example.com"), matchKey)
		require.Equal(t, "example.com", rule.Trigger)
	}
}

// TestResolveMatchKeyTrigger_EmptyTriggerNoop proves an empty ACTOR trigger is left to schema
// validation rather than sent to the network resolver.
func TestResolveMatchKeyTrigger_EmptyTriggerNoop(t *testing.T) {

	loader := &fakeActorLoader{err: derp.Internal("test", "must not be called")}
	service := &Rule{activityStreamService: loader}

	rule := model.NewRule()
	rule.Type = model.RuleTypeActor
	rule.Trigger = ""

	matchKey, err := service.resolveMatchKey(&rule)

	require.Nil(t, err)
	require.False(t, loader.called)
	require.Equal(t, "", matchKey)
}

// TestFallbackMatchKey_ProfileURL proves an unresolvable profile URL is keyed on the URL as typed
func TestFallbackMatchKey_ProfileURL(t *testing.T) {

	rule := model.NewRule()
	rule.Type = model.RuleTypeActor
	rule.Trigger = "https://MissingServer.social/@username"

	matchKey, isFallback := fallbackMatchKey(rule, model.Rule{})

	require.True(t, isFallback)
	require.Equal(t, "ACTOR:https://missingserver.social/@username", matchKey)
}

// TestFallbackMatchKey_HandleRefused proves an unresolvable handle on a new rule has no fallback
func TestFallbackMatchKey_HandleRefused(t *testing.T) {

	rule := model.NewRule()
	rule.Type = model.RuleTypeActor
	rule.Trigger = "@username@missingserver.social"

	matchKey, isFallback := fallbackMatchKey(rule, model.Rule{})

	require.False(t, isFallback)
	require.Equal(t, "", matchKey)
}

// TestFallbackMatchKey_UnchangedTriggerKeepsStoredKey proves an edit that leaves the Trigger alone
// keeps the canonical key stored earlier, for both handles and profile URLs.
func TestFallbackMatchKey_UnchangedTriggerKeepsStoredKey(t *testing.T) {

	const storedKey = "ACTOR:https://mastodon.social/users/username"

	for _, trigger := range []string{"@username@mastodon.social", "https://mastodon.social/@username"} {

		previous := model.NewRule()
		previous.Type = model.RuleTypeActor
		previous.Trigger = trigger
		previous.MatchKey = storedKey

		rule := previous
		rule.Note = "edited while the server is offline"

		matchKey, isFallback := fallbackMatchKey(rule, previous)

		require.True(t, isFallback)
		require.Equal(t, storedKey, matchKey)
	}
}

// TestFallbackMatchKey_ChangedTriggerIgnoresStoredKey proves a new Trigger does not inherit the
// key stored for the old one.
func TestFallbackMatchKey_ChangedTriggerIgnoresStoredKey(t *testing.T) {

	previous := model.NewRule()
	previous.Type = model.RuleTypeActor
	previous.Trigger = "@username@mastodon.social"
	previous.MatchKey = "ACTOR:https://mastodon.social/users/username"

	// A changed handle has no fallback
	rule := previous
	rule.Trigger = "@other@missingserver.social"

	_, isFallback := fallbackMatchKey(rule, previous)
	require.False(t, isFallback)

	// A changed profile URL keys on itself
	rule.Trigger = "https://missingserver.social/@other"

	matchKey, isFallback := fallbackMatchKey(rule, previous)
	require.True(t, isFallback)
	require.Equal(t, "ACTOR:https://missingserver.social/@other", matchKey)
}

// TestIsProfileURL proves only absolute http and https URLs with a host count as profile URLs
func TestIsProfileURL(t *testing.T) {

	tests := map[string]bool{
		"https://missingserver.social/@username": true,
		"http://bob.local:8082/@6a631e4db1":      true,
		"  HTTPS://missingserver.social/@user  ": true,
		"@username@missingserver.social":         false,
		"username@missingserver.social":          false,
		"missingserver.social/@username":         false,
		"ftp://missingserver.social/@username":   false,
		"https:///@username":                     false,
		"":                                       false,
	}

	for value, expected := range tests {
		require.Equal(t, expected, isProfileURL(value), value)
	}
}
