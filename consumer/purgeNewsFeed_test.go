package consumer

import (
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/stretchr/testify/require"
)

// TestNewsFeedRetention_OutlastsThePollHorizon pins that a purged post is too old to be polled
// back in, because a row purged before the horizon passes returns as unread on the next poll
func TestNewsFeedRetention_OutlastsThePollHorizon(t *testing.T) {
	require.Greater(t, newsFeedRetention, service.NewsItemPollHorizon)
}
