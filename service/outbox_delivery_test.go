package service

import (
	"iter"
	"slices"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

/******************************************
 * deliveryRecipients
 ******************************************/

// TestDeliveryRecipients verifies that each recipient is delivered to once, in the order given, and
// that neither the sender nor the Public address is ever delivered to
func TestDeliveryRecipients(t *testing.T) {

	const actorURL = "https://example.com/@sender"

	// test filters the provided ProfileURLs and requires exactly the expected ones, in order
	test := func(name string, profileURLs []string, expected []string) {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, profileURLsOf(deliveryRecipients(actorURL, followersAt(profileURLs...))))
		})
	}

	test("keeps every distinct recipient", []string{"https://a.example/@a", "https://b.example/@b"}, []string{"https://a.example/@a", "https://b.example/@b"})
	test("skips the sender", []string{actorURL, "https://a.example/@a"}, []string{"https://a.example/@a"})
	test("skips the Public address", []string{vocab.NamespaceActivityStreamsPublic, "https://a.example/@a"}, []string{"https://a.example/@a"})
	test("skips the short Public address", []string{vocab.NamespaceASPublic}, []string{})
	test("skips the bare Public address", []string{vocab.NamespacePublic}, []string{})
	test("sends one copy to a recipient named twice", []string{"https://a.example/@a", "https://b.example/@b", "https://a.example/@a"}, []string{"https://a.example/@a", "https://b.example/@b"})
	test("keeps distinct email addresses", []string{"a@example.com", "b@example.com", "a@example.com"}, []string{"a@example.com", "b@example.com"})
	test("passes an unidentified recipient once, for the rules to refuse", []string{"", ""}, []string{""})
	test("yields nothing for no recipients", []string{}, []string{})
}

// TestDeliveryRecipients_KeepsTheFirstRecord verifies that a recipient who is both a Follower and an
// addressee is delivered to through the Follower record, which carries the inbox URL
func TestDeliveryRecipients_KeepsTheFirstRecord(t *testing.T) {

	follower := model.NewFollower()
	follower.Actor.ProfileURL = "https://a.example/@a"
	follower.Actor.InboxURL = "https://a.example/@a/inbox"

	recipients := joinIterators(slices.Values([]model.Follower{follower}), followersAt("https://a.example/@a"))

	result := slices.Collect(deliveryRecipients("https://example.com/@sender", recipients))
	require.Len(t, result, 1)
	require.Equal(t, "https://a.example/@a/inbox", result[0].Actor.InboxURL)
}

// TestDeliveryRecipients_StopsEarly verifies that the iterator stops when its caller stops reading
func TestDeliveryRecipients_StopsEarly(t *testing.T) {

	recipients := deliveryRecipients("https://example.com/@sender", followersAt("https://a.example/@a", "https://b.example/@b"))

	for follower := range recipients {
		require.Equal(t, "https://a.example/@a", follower.Actor.ProfileURL)
		break
	}
}

/******************************************
 * resolveInboxURL
 ******************************************/

// TestFollowerDelivery_ResolveInboxURL_WithoutActivityStream verifies that a delivery loop built
// without an ActivityStream service resolves no inbox, and does not panic
func TestFollowerDelivery_ResolveInboxURL_WithoutActivityStream(t *testing.T) {

	delivery := followerDelivery{}

	require.Empty(t, delivery.resolveInboxURL("https://a.example/@a"))
	require.Empty(t, delivery.resolveInboxURL(""))
}

/******************************************
 * Helpers
 ******************************************/

// followersAt returns one Follower for each provided ProfileURL, in order and with repeats kept
func followersAt(profileURLs ...string) iter.Seq[model.Follower] {

	return func(yield func(model.Follower) bool) {
		for _, profileURL := range profileURLs {
			follower := model.NewFollower()
			follower.Actor.ProfileURL = profileURL

			if !yield(follower) {
				return
			}
		}
	}
}

// profileURLsOf collects the ProfileURL of every Follower in the sequence
func profileURLsOf(followers iter.Seq[model.Follower]) []string {

	result := make([]string, 0)

	for follower := range followers {
		result = append(result, follower.Actor.ProfileURL)
	}

	return result
}
