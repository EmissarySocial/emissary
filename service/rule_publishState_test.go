package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestRestorePublishState keeps the stored publish state, whatever the incoming Rule claims
func TestRestorePublishState(t *testing.T) {

	t.Run("NewRuleCannotClaimToBePublished", func(t *testing.T) {
		rule := model.NewRule()
		rule.PublishDate = 1234567890
		rule.PublishedAction = model.RuleActionBlock

		restorePublishState(&rule, model.Rule{})

		require.Zero(t, rule.PublishDate, "nothing was published, so nothing is retracted")
		require.Empty(t, rule.PublishedAction)
	})

	t.Run("PublishedRuleCannotBeErased", func(t *testing.T) {
		previous := model.NewRule()
		previous.PublishDate = 1234567890
		previous.PublishedAction = model.RuleActionBlock

		rule := model.NewRule()

		restorePublishState(&rule, previous)

		require.Equal(t, int64(1234567890), rule.PublishDate, "a live activity is still retracted")
		require.Equal(t, model.RuleActionBlock, rule.PublishedAction)
	})
}
