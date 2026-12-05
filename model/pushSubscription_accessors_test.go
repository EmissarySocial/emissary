package model

import (
	"strings"
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// pinModelValidPushSubscription returns a PushSubscription that passes PushSubscriptionSchema.
func pinModelValidPushSubscription() PushSubscription {
	sub := NewPushSubscription()
	sub.Endpoint = "https://push.example.com/subscription/abc123"
	sub.P256DH = "BNNL5ZaTfK81qhXOx23-wewhigUeFb632jN6LvRWCFH1ubQr77FE"
	sub.Auth = "tBHItJI5svbpez7KI4CCXg"
	return sub
}

// TestPushSubscriptionSchema_Validate confirms the schema accepts a complete record and rejects bad values.
func TestPushSubscriptionSchema_Validate(t *testing.T) {

	s := schema.New(PushSubscriptionSchema())

	// checkValid defines one change that still passes validation
	checkValid := func(name string, change func(*PushSubscription)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			sub := pinModelValidPushSubscription()
			change(&sub)
			_, err := s.Validate(&sub)
			require.NoError(t, err)
		})
	}

	// checkInvalid defines one change that fails validation
	checkInvalid := func(name string, change func(*PushSubscription)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			sub := pinModelValidPushSubscription()
			change(&sub)
			_, err := s.Validate(&sub)
			require.Error(t, err)
		})
	}

	checkValid("the baseline record", func(sub *PushSubscription) {})
	checkValid("the MOBILE format", func(sub *PushSubscription) { sub.Format = PushSubscriptionFormatMobile })
	checkValid("a user agent of exactly 512 bytes", func(sub *PushSubscription) { sub.UserAgent = strings.Repeat("a", 512) })
	checkValid("keys of exactly 256 bytes", func(sub *PushSubscription) {
		sub.P256DH = strings.Repeat("a", 256)
		sub.Auth = strings.Repeat("b", 256)
	})

	checkInvalid("a missing endpoint", func(sub *PushSubscription) { sub.Endpoint = "" })
	checkInvalid("an endpoint longer than 2048 bytes", func(sub *PushSubscription) {
		sub.Endpoint = "https://push.example.com/" + strings.Repeat("a", 2048)
	})
	checkInvalid("a missing p256dh key", func(sub *PushSubscription) { sub.P256DH = "" })
	checkInvalid("a p256dh key of 257 bytes", func(sub *PushSubscription) { sub.P256DH = strings.Repeat("a", 257) })
	checkInvalid("a missing auth secret", func(sub *PushSubscription) { sub.Auth = "" })
	checkInvalid("an auth secret of 257 bytes", func(sub *PushSubscription) { sub.Auth = strings.Repeat("a", 257) })
	checkInvalid("a user agent of 513 bytes", func(sub *PushSubscription) { sub.UserAgent = strings.Repeat("a", 513) })
	checkInvalid("a format outside the enum", func(sub *PushSubscription) { sub.Format = "DESKTOP" })
	checkInvalid("the MOBILE format in lower case", func(sub *PushSubscription) { sub.Format = "mobile" })
}

// TestPushSubscription_GetPointer confirms each string field is exposed by pointer and ID fields are not.
func TestPushSubscription_GetPointer(t *testing.T) {

	sub := PushSubscription{
		Endpoint:  "endpoint-value",
		P256DH:    "p256dh-value",
		Auth:      "auth-value",
		UserAgent: "userAgent-value",
		Format:    "format-value",
	}

	for _, name := range []string{"endpoint", "p256dh", "auth", "userAgent", "format"} {
		pointer, ok := sub.GetPointer(name)
		require.True(t, ok, "name %q", name)

		value, isString := pointer.(*string)
		require.True(t, isString, "name %q", name)
		require.Equal(t, name+"-value", *value)

		// Writing through the pointer changes the subscription
		*value = name + "-changed"
	}

	require.Equal(t, PushSubscription{
		Endpoint:  "endpoint-changed",
		P256DH:    "p256dh-changed",
		Auth:      "auth-changed",
		UserAgent: "userAgent-changed",
		Format:    "format-changed",
	}, sub)

	for _, name := range []string{"", "pushSubscriptionId", "userId", "oauthUserTokenId", "Endpoint", "p256DH", "useragent", "unknown"} {
		pointer, ok := sub.GetPointer(name)
		require.False(t, ok, "name %q", name)
		require.Nil(t, pointer, "name %q", name)
	}
}

// TestPushSubscription_GetStringOK confirms the three ID fields read back as hex and other names are refused.
func TestPushSubscription_GetStringOK(t *testing.T) {

	sub := PushSubscription{
		PushSubscriptionID: objectID("111111111111111111111111"),
		UserID:             objectID("222222222222222222222222"),
		OAuthUserTokenID:   objectID("333333333333333333333333"),
		Endpoint:           "https://push.example.com",
	}

	expected := map[string]string{
		"pushSubscriptionId": "111111111111111111111111",
		"userId":             "222222222222222222222222",
		"oauthUserTokenId":   "333333333333333333333333",
	}

	for name, want := range expected {
		value, ok := sub.GetStringOK(name)
		require.True(t, ok, "name %q", name)
		require.Equal(t, want, value, "name %q", name)
	}

	for _, name := range []string{"", "endpoint", "auth", "format", "PushSubscriptionID", "userid", "oauthUserTokenID", "unknown"} {
		value, ok := sub.GetStringOK(name)
		require.False(t, ok, "name %q", name)
		require.Empty(t, value, "name %q", name)
	}

	// A zero ID still reports as found
	value, ok := (&PushSubscription{}).GetStringOK("oauthUserTokenId")
	require.True(t, ok)
	require.Equal(t, "000000000000000000000000", value)
}

// TestPushSubscription_SetString confirms ID fields accept only valid hex and unknown names are refused.
func TestPushSubscription_SetString(t *testing.T) {

	const replacement = "aaaaaaaaaaaaaaaaaaaaaaaa"

	original := PushSubscription{
		PushSubscriptionID: objectID("111111111111111111111111"),
		UserID:             objectID("222222222222222222222222"),
		OAuthUserTokenID:   objectID("333333333333333333333333"),
	}

	t.Run("each ID field takes a valid hex value", func(t *testing.T) {
		sub := original
		require.True(t, sub.SetString("pushSubscriptionId", replacement))
		require.Equal(t, replacement, sub.PushSubscriptionID.Hex())
		require.Equal(t, original.UserID, sub.UserID)

		sub = original
		require.True(t, sub.SetString("userId", replacement))
		require.Equal(t, replacement, sub.UserID.Hex())
		require.Equal(t, original.PushSubscriptionID, sub.PushSubscriptionID)

		sub = original
		require.True(t, sub.SetString("oauthUserTokenId", replacement))
		require.Equal(t, replacement, sub.OAuthUserTokenID.Hex())
		require.Equal(t, original.UserID, sub.UserID)
	})

	t.Run("each ID field refuses a malformed value and keeps what it had", func(t *testing.T) {
		for _, name := range []string{"pushSubscriptionId", "userId", "oauthUserTokenId"} {
			for _, value := range []string{"", "abc", "zzzzzzzzzzzzzzzzzzzzzzzz", replacement + "aa", " " + replacement, "\xff\xff"} {
				sub := original
				require.False(t, sub.SetString(name, value), "name %q value %q", name, value)
				require.Equal(t, original, sub, "name %q value %q", name, value)
			}
		}
	})

	t.Run("other names are refused", func(t *testing.T) {
		for _, name := range []string{"", "endpoint", "p256dh", "auth", "userAgent", "format", "unknown", "USERID"} {
			sub := original
			require.False(t, sub.SetString(name, replacement), "name %q", name)
			require.Equal(t, original, sub, "name %q", name)
		}
	})
}
