package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestGetAnnouncements_IsAlwaysAnEmptyList confirms the list is empty for every caller, and never nil
func TestGetAnnouncements_IsAlwaysAnEmptyList(t *testing.T) {

	// The handler never reads its factory, so a nil one is enough
	handler := GetAnnouncements(nil)

	check := func(name string, auth model.Authorization) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			announcements, err := handler(auth, txn.GetAnnouncements{})
			require.NoError(t, err)
			require.NotNil(t, announcements, "apps decode an array, not null")
			require.Empty(t, announcements)
		})
	}

	check("an anonymous caller gets no announcements", model.Authorization{})
	check("a signed-in caller gets no announcements", model.Authorization{UserID: primitive.NewObjectID()})
	check("a domain owner gets no announcements", model.Authorization{UserID: primitive.NewObjectID(), DomainOwner: true})
}

// TestAnnouncementWrites_AreNotFound confirms dismissing or reacting to an announcement is a 404
func TestAnnouncementWrites_AreNotFound(t *testing.T) {

	check := func(name string, call func() error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := call()
			require.Error(t, err)
			require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
			require.Equal(t, "Announcement not found", derp.Message(err))
		})
	}

	owner := model.Authorization{UserID: primitive.NewObjectID(), DomainOwner: true}

	check("dismissing an announcement is not found", func() error {
		_, err := PostAnnouncement_Dismiss(nil)(owner, txn.PostAnnouncement_Dismiss{ID: "1"})
		return err
	})

	check("dismissing with no ID is not found", func() error {
		_, err := PostAnnouncement_Dismiss(nil)(model.Authorization{}, txn.PostAnnouncement_Dismiss{})
		return err
	})

	check("adding a reaction is not found", func() error {
		_, err := PutAnnouncement_Reaction(nil)(owner, txn.PutAnnouncement_Reaction{ID: "1", Name: "🎉"})
		return err
	})

	check("adding a reaction with no ID is not found", func() error {
		_, err := PutAnnouncement_Reaction(nil)(model.Authorization{}, txn.PutAnnouncement_Reaction{})
		return err
	})

	check("removing a reaction is not found", func() error {
		_, err := DeleteAnnouncement_Reaction(nil)(owner, txn.DeleteAnnouncement_Reaction{ID: "1", Name: "🎉"})
		return err
	})

	check("removing a reaction with no ID is not found", func() error {
		_, err := DeleteAnnouncement_Reaction(nil)(model.Authorization{}, txn.DeleteAnnouncement_Reaction{})
		return err
	})
}
