package mastodon

import (
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// https://docs.joinmastodon.org/methods/lists/

// https://docs.joinmastodon.org/methods/lists/#get
func GetLists(serverFactory *server.Factory) func(model.Authorization, txn.GetLists) ([]object.List, error) {

	const location = "handler.mastodon.GetLists"

	return func(auth model.Authorization, t txn.GetLists) ([]object.List, error) {

		// Get the factory for this Domain
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return nil, derp.Wrap(err, location, "Invalid Domain Name", t.Host)
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return nil, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()
		// Get all folders
		folderService := factory.Folder()
		folders, err := folderService.QueryByUserID(session, auth.UserID)

		if err != nil {
			return nil, derp.Wrap(err, location, "Querying database")
		}

		return getSliceOfToots(folders), nil
	}
}

// https://docs.joinmastodon.org/methods/lists/#get-one
func GetList(serverFactory *server.Factory) func(model.Authorization, txn.GetList) (object.List, error) {

	const location = "handler.mastodon.GetList"

	return func(auth model.Authorization, t txn.GetList) (object.List, error) {

		// Collect Arguments
		folderID, err := primitive.ObjectIDFromHex(t.ID)

		if err != nil {
			return object.List{}, derp.NotFound(location, "List not found", t.ID)
		}

		// Get the factory for this Domain
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.List{}, derp.Wrap(err, location, "Invalid Domain Name", t.Host)
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.List{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Get the Folder from the Database
		folderService := factory.Folder()
		folder := model.NewFolder()

		if err := folderService.LoadByID(session, auth.UserID, folderID, &folder); err != nil {
			return object.List{}, derp.Wrap(err, location, "Loading folder")
		}

		// Reply with a Toot!
		return folder.Toot(), nil
	}
}

// https://docs.joinmastodon.org/methods/lists/#create
func PostList(serverFactory *server.Factory) func(model.Authorization, txn.PostList) (object.List, error) {

	const location = "handler.mastodon.PostList"

	return func(auth model.Authorization, t txn.PostList) (object.List, error) {

		// Get the factory for this Domain
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.List{}, derp.Wrap(err, location, "Invalid Domain Name", t.Host)
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.List{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Create a New Folder
		folder := model.NewFolder()
		folder.UserID = auth.UserID
		folder.Label = t.Title

		// Save it to the database
		folderService := factory.Folder()
		if err := folderService.Save(session, &folder, "Created via Mastodon API"); err != nil {
			return object.List{}, derp.Wrap(err, location, "Saving folder")
		}

		// Return a Toot!
		return folder.Toot(), nil
	}
}

// https://docs.joinmastodon.org/methods/lists/#update
func PutList(serverFactory *server.Factory) func(model.Authorization, txn.PutList) (object.List, error) {

	const location = "handler.mastodon.PutList"

	return func(auth model.Authorization, t txn.PutList) (object.List, error) {

		// Collect Arguments
		folderID, err := primitive.ObjectIDFromHex(t.ID)

		if err != nil {
			return object.List{}, derp.NotFound(location, "List not found", t.ID)
		}

		// Get the factory for this Domain
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.List{}, derp.Wrap(err, location, "Invalid Domain Name", t.Host)
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.List{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Get the Folder from the Database
		folderService := factory.Folder()
		folder := model.NewFolder()

		if err := folderService.LoadByID(session, auth.UserID, folderID, &folder); err != nil {
			return object.List{}, derp.Wrap(err, location, "Loading folder")
		}

		// Update Folder Data
		folder.Label = t.Title

		// Save it to the database
		if err := folderService.Save(session, &folder, "Created via Mastodon API"); err != nil {
			return object.List{}, derp.Wrap(err, location, "Saving folder")
		}

		// Return a Toot!
		return folder.Toot(), nil
	}
}

// DeleteList implements the Mastodon "delete list" endpoint
func DeleteList(serverFactory *server.Factory) func(model.Authorization, txn.DeleteList) (struct{}, error) {

	const location = "handler.mastodon.DeleteList"

	return func(auth model.Authorization, t txn.DeleteList) (struct{}, error) {

		// Collect Arguments
		folderID, err := primitive.ObjectIDFromHex(t.ID)

		if err != nil {
			return struct{}{}, derp.NotFound(location, "List not found", t.ID)
		}

		// Get the factory for this Domain
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return struct{}{}, derp.Wrap(err, location, "Invalid Domain Name", t.Host)
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return struct{}{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Load the Folder from the Database
		folderService := factory.Folder()
		folder := model.NewFolder()

		if err := folderService.LoadByID(session, auth.UserID, folderID, &folder); err != nil {
			return struct{}{}, derp.Wrap(err, location, "Loading folder")
		}

		// Delete the Folder
		if err := folderService.Delete(session, &folder, "Deleted via Mastodon API"); err != nil {
			return struct{}{}, derp.Wrap(err, location, "Deleting folder")
		}

		// Return a successful response
		return struct{}{}, nil
	}
}

// https://docs.joinmastodon.org/methods/lists/#accounts
func GetList_Accounts(serverFactory *server.Factory) func(model.Authorization, txn.GetList_Accounts) ([]object.Account, toot.PageInfo, error) {

	const location = "handler.mastodon.GetList_Accounts"

	return func(auth model.Authorization, t txn.GetList_Accounts) ([]object.Account, toot.PageInfo, error) {

		// Collect Arguments
		folderID, err := primitive.ObjectIDFromHex(t.ID)

		if err != nil {
			return nil, toot.PageInfo{}, derp.NotFound(location, "List not found", t.ID)
		}

		// Get the factory for this Domain
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Invalid Domain Name", t.Host)
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Query all Following records in this Folder
		followingService := factory.Following()
		criteria := queryExpression(t)
		followingSummaries, err := followingService.QueryByFolderAndExp(session, auth.UserID, folderID, criteria, listAccountsOptions(t.Limit)...)

		if err != nil {
			return nil, toot.PageInfo{}, derp.Wrap(err, location, "Querying database")
		}

		// Convert the results to a slice of objects
		result := slice.Map(followingSummaries, func(following model.FollowingSummary) object.Account {
			return listAccountToot(following, factory.Host())
		})

		// Return results to caller
		return result, getPageInfo(followingSummaries), nil
	}
}

// listAccountToot returns a followed account in a list as a Mastodon Account
func listAccountToot(following model.FollowingSummary, host string) object.Account {

	// The account is named by its profile URL, as every other surface names it, so apps can act on it
	profileURL := following.ProfileURL

	if profileURL == "" {
		profileURL = following.URL
	}

	return model.RemoteActorAccount(profileURL, following.Label, following.IconURL, time.UnixMilli(following.CreateDate), host)
}

// listAccountsOptions limits a page of list accounts as Mastodon does: no limit returns them all, and 80 at most
func listAccountsOptions(limit int64) []option.Option {

	if limit <= 0 {
		return nil
	}

	return []option.Option{option.MaxRows(min(limit, 80))}
}

// https://docs.joinmastodon.org/methods/lists/#accounts-add
//
// A "list" is a Folder; adding an account moves its Following into it. Not following the
// account is skipped, not an error.
func PostList_Accounts(serverFactory *server.Factory) func(model.Authorization, txn.PostList_Accounts) (struct{}, error) {

	const location = "handler.mastodon.PostList_Accounts"

	return func(auth model.Authorization, t txn.PostList_Accounts) (struct{}, error) {
		return moveListAccounts(serverFactory, auth, t.Host, "", t.ID, t.AccountIDs, location)
	}
}

// https://docs.joinmastodon.org/methods/lists/#accounts-remove
//
// Clears the Following back to the caller's default Folder -- un-lists, doesn't unfollow.
func DeleteList_Accounts(serverFactory *server.Factory) func(model.Authorization, txn.DeleteList_Accounts) (struct{}, error) {

	const location = "handler.mastodon.DeleteList_Accounts"

	return func(auth model.Authorization, t txn.DeleteList_Accounts) (struct{}, error) {
		return moveListAccounts(serverFactory, auth, t.Host, t.ID, "", t.AccountIDs, location)
	}
}

// moveListAccounts files each account's Following record into the named Folder (folderID), or
// back to the caller's default Folder when folderID is empty. A fromListID moves only accounts in that list.
func moveListAccounts(serverFactory *server.Factory, auth model.Authorization, host string, fromListID string, folderID string, accountIDs []string, location string) (struct{}, error) {

	factory, session, cancel, err := statusSession(serverFactory, host, location)

	if err != nil {
		return struct{}{}, err
	}

	defer cancel()

	folderObjectID := primitive.NilObjectID

	if folderID != "" {
		var err error
		if folderObjectID, err = primitive.ObjectIDFromHex(folderID); err != nil {
			return struct{}{}, derp.NotFound(location, "List not found", folderID)
		}
	}

	fromFolderID := primitive.NilObjectID

	if fromListID != "" {
		var err error
		if fromFolderID, err = primitive.ObjectIDFromHex(fromListID); err != nil {
			return struct{}{}, derp.NotFound(location, "List not found", fromListID)
		}
	}

	followingService := factory.Following()

	for _, accountID := range accountIDs {

		accountURL, err := resolveAccountURL(factory, session, accountID)

		if err != nil {
			continue
		}

		following := model.NewFollowing()

		if err := followingService.LoadByURL(session, auth.UserID, accountURL, &following); err != nil {
			continue
		}

		// RULE: Removing from one list leaves an account that sits in a different list where it is
		if !followingInList(following, fromFolderID) {
			continue
		}

		following.FolderID.Set(folderObjectID)

		if err := followingService.Save(session, &following, "Updated via Mastodon API"); err != nil {
			return struct{}{}, derp.Wrap(err, location, "Saving following", accountID)
		}
	}

	return struct{}{}, nil
}

// followingInList returns TRUE if the Following is filed in the list, or if no list is named (listID is zero)
func followingInList(following model.Following, listID primitive.ObjectID) bool {
	return listID.IsZero() || following.FolderID.Value() == listID
}

// GetAccount_Lists answers the lists that contain an account: the Folder it is followed into, or none
// https://docs.joinmastodon.org/methods/accounts/#lists
func GetAccount_Lists(serverFactory *server.Factory) func(model.Authorization, txn.GetAccount_Lists) ([]object.List, error) {

	// A followed account sits in exactly one Folder

	const location = "handler.mastodon.GetAccount_Lists"

	return func(auth model.Authorization, t txn.GetAccount_Lists) ([]object.List, error) {

		factory, session, cancel, err := statusSession(serverFactory, t.Host, location)

		if err != nil {
			return []object.List{}, err
		}

		defer cancel()

		accountURL, err := resolveAccountURL(factory, session, t.ID)

		if err != nil {
			return []object.List{}, nil
		}

		following := model.NewFollowing()

		if err := factory.Following().LoadByURL(session, auth.UserID, accountURL, &following); err != nil {
			return []object.List{}, nil
		}

		if following.FolderID.IsZero() {
			return []object.List{}, nil
		}

		folder := model.NewFolder()

		if err := factory.Folder().LoadByID(session, auth.UserID, following.FolderID.Value(), &folder); err != nil {
			return []object.List{}, nil
		}

		return []object.List{folder.Toot()}, nil
	}
}
