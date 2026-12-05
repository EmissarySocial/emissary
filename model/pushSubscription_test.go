package model

import (
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// TestPushSubscription verifies that every PushSubscription property round-trips through the schema
func TestPushSubscription(t *testing.T) {

	sub := NewPushSubscription()

	s := schema.New(PushSubscriptionSchema())

	table := []tableTestItem{
		{"pushSubscriptionId", "123412341234123412341234", nil},
		{"userId", "123456781234567812345678", nil},
		{"endpoint", "https://push.example.com/subscription/abc123", nil},
		{"p256dh", "BNNL5ZaTfK81qhXOx23-wewhigUeFb632jN6LvRWCFH1ubQr77FE", nil},
		{"auth", "tBHItJI5svbpez7KI4CCXg", nil},
		{"userAgent", "Mozilla/5.0", nil},
		{"format", PushSubscriptionFormatMobile, nil},
		{"oauthUserTokenId", "6ad9127ea62129923157497c", nil},
	}

	tableTest_Schema(t, &s, &sub, table)
}

// TestNewPushSubscription confirms the constructor mints a unique ID and defaults to the web format.
func TestNewPushSubscription(t *testing.T) {

	first := NewPushSubscription()
	second := NewPushSubscription()

	require.False(t, first.PushSubscriptionID.IsZero())
	require.NotEqual(t, first.PushSubscriptionID, second.PushSubscriptionID)
	require.True(t, first.UserID.IsZero())
	require.True(t, first.OAuthUserTokenID.IsZero())
	require.Equal(t, PushSubscriptionFormatWeb, first.Format)
	require.False(t, first.IsMobile())
}

// TestPushSubscription_ID confirms ID returns the hex form of the PushSubscriptionID.
func TestPushSubscription_ID(t *testing.T) {
	sub := PushSubscription{PushSubscriptionID: objectID("0123456789abcdef01234567")}
	require.Equal(t, "0123456789abcdef01234567", sub.ID())
	require.Equal(t, "000000000000000000000000", PushSubscription{}.ID())
}

// TestPushSubscription_IsMobile confirms only the exact MOBILE format counts as a mobile subscription.
func TestPushSubscription_IsMobile(t *testing.T) {

	require.Equal(t, "", PushSubscriptionFormatWeb)
	require.Equal(t, "MOBILE", PushSubscriptionFormatMobile)

	require.True(t, PushSubscription{Format: PushSubscriptionFormatMobile}.IsMobile())

	for _, format := range []string{"", "mobile", "Mobile", " MOBILE", "WEB", "MOBILE "} {
		require.False(t, PushSubscription{Format: format}.IsMobile(), "format %q", format)
	}
}
