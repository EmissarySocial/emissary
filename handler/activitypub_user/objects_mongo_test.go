package activitypub_user

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
)

// TestGetObject_BlindRecipients confirms that an Object is served without its `bto` and `bcc`, and that
// the stored Object keeps them
func TestGetObject_BlindRecipients(t *testing.T) {

	session, _ := hndNewSession(t)
	factory := hndNewFactory(t, "example.com")

	user := model.NewUser()
	user.Username = "alice"
	require.NoError(t, session.Collection("User").Save(&user, "test"))

	const recipient, secret = "https://remote.example/@bob", "https://remote.example/@hidden"

	object := model.NewObject()
	object.UserID = user.UserID
	object.Permissions = sliceof.String{recipient}
	object.Value = mapof.Any{
		vocab.PropertyType: vocab.ObjectTypeNote,
		vocab.PropertyTo:   []string{recipient},
		vocab.PropertyBTo:  []string{secret},
		vocab.PropertyBCC:  []string{secret},
	}
	require.NoError(t, session.Collection("Object").Save(&object, "test"))

	ctx, recorder := hndContext(http.MethodGet, "/", "", "")
	ctx.SetParamNames("userId", "objectId")
	ctx.SetParamValues(user.UserID.Hex(), object.ObjectID.Hex())
	actorID := recipient

	require.NoError(t, GetObject(ctx, factory, session, &actorID))
	require.Contains(t, recorder.Body.String(), recipient)
	require.NotContains(t, recorder.Body.String(), secret)

	stored := model.NewObject()
	require.NoError(t, factory.Object().LoadByID(session, user.UserID, object.ObjectID, &stored))
	require.Contains(t, stored.Value, vocab.PropertyBCC, "an Update still delivers to the blind recipients")
}
