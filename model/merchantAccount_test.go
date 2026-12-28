package model

import (
	"testing"

	"github.com/benpate/delta"
	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// TestMerchantAccountSchema returns the rosetta schema that describes a TestMerchantAccount
func TestMerchantAccountSchema(t *testing.T) {

	merchantAccount := NewMerchantAccount()
	merchantAccount.StateID.Set(MerchantAccountStatePending)
	s := schema.New(MerchantAccountSchema())

	table := []tableTestItem{
		{"merchantAccountId", "123456781234567812345678", nil},
		{"userId", "876543218765432187654321", nil},
		{"type", ConnectionProviderStripeConnect, nil},
		{"name", "My Shop", nil},
		{"description", "Storefront merchant account", nil},
		{"liveMode", true, nil},
		// note: "vault" values are obscured on read-back by design, so they are not round-trippable here.
	}

	tableTest_Schema(t, &s, &merchantAccount, table)
}

// TestMerchantAccount_EveryStateValidates checks that each named state passes the schema, and that no state does not
func TestMerchantAccount_EveryStateValidates(t *testing.T) {

	s := schema.New(MerchantAccountSchema())

	for _, state := range []string{MerchantAccountStatePending, MerchantAccountStateReady} {

		t.Run(state, func(t *testing.T) {

			merchantAccount := NewMerchantAccount()
			merchantAccount.Type = ConnectionProviderStripeConnect
			merchantAccount.StateID.Set(state)

			require.NoError(t, s.Validate(&merchantAccount))
		})
	}

	// An enum alone admits the empty string, so the property is also Required
	t.Run("empty is not a state", func(t *testing.T) {

		merchantAccount := NewMerchantAccount()
		merchantAccount.Type = ConnectionProviderStripeConnect

		require.Error(t, s.Validate(&merchantAccount))
	})
}

// TestMerchantAccount_StateIsNotWritable checks that no form can write a MerchantAccount's state
func TestMerchantAccount_StateIsNotWritable(t *testing.T) {

	s := schema.New(MerchantAccountSchema())
	merchantAccount := NewMerchantAccount()

	require.Error(t, s.Set(&merchantAccount, "stateId", MerchantAccountStateReady))
	require.Equal(t, "", merchantAccount.StateID.Value())

	value, err := s.Get(&merchantAccount, "stateId")
	require.NoError(t, err)
	require.Equal(t, "", value)
}

// TestMerchantAccount_IsPending checks that only the PENDING state reads as pending
func TestMerchantAccount_IsPending(t *testing.T) {

	table := map[string]bool{
		"":                          false, // saved before states existed, so it must not read as unfinished
		MerchantAccountStatePending: true,
		MerchantAccountStateReady:   false,
	}

	for state, expected := range table {

		merchantAccount := NewMerchantAccount()
		merchantAccount.StateID = delta.NewString(state)

		require.Equal(t, expected, merchantAccount.IsPending(), "state: %q", state)
	}
}
