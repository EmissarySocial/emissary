package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestNewsFeed_MarkUnmuted moves a muted message back to READ and tries to save it, and leaves
// a message that was never muted alone
func TestNewsFeed_MarkUnmuted(t *testing.T) {

	service := NewNewsFeed()

	// A muted message changes to READ, so it is saved (which fails here, on a broken session)
	muted := model.NewNewsItem()
	muted.StateID = model.NewsItemStateMuted

	require.Error(t, service.MarkUnmuted(brokenSession{}, &muted), "a changed message is saved")
	require.Equal(t, model.NewsItemStateRead, muted.StateID)
	require.True(t, muted.IsRead())

	// An unread message is not muted, so nothing changes and nothing is saved
	unread := model.NewNewsItem()
	unread.StateID = model.NewsItemStateUnread

	require.NoError(t, service.MarkUnmuted(brokenSession{}, &unread))
	require.Equal(t, model.NewsItemStateUnread, unread.StateID)
}
