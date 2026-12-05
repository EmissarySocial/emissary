package service

import (
	"slices"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/form"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests pin the SearchTag service against a throwaway database in the local replica set,
// and skip without one.

// svcbStoreTag saves and returns a SearchTag with the given name, group, and state
func svcbStoreTag(t *testing.T, service *SearchTag, session data.Session, name string, group string, stateID int) model.SearchTag {

	t.Helper()

	searchTag := model.NewSearchTag()
	searchTag.Name = name
	searchTag.Group = group
	searchTag.StateID = stateID

	require.NoError(t, service.Save(session, &searchTag, "test"))
	return searchTag
}

// svcbTagNames returns the names of a list of SearchTags, in order
func svcbTagNames(searchTags []model.SearchTag) []string {

	result := make([]string, 0, len(searchTags))

	for _, searchTag := range searchTags {
		result = append(result, searchTag.Name)
	}

	return result
}

// TestSearchTag_Lifecycle pins that Refresh records the factory's hostname, and that Close changes nothing
func TestSearchTag_Lifecycle(t *testing.T) {

	factory := &Factory{}
	factory.config.Hostname = "example.com"

	service := NewSearchTag()
	require.Equal(t, SearchTag{}, service)

	service.Refresh(factory)
	require.Equal(t, "example.com", service.host)

	service.Close()
	require.Equal(t, "example.com", service.host)
}

// TestSearchTag_ModelService pins the fixed answers of the ModelService methods
func TestSearchTag_ModelService(t *testing.T) {

	service := NewSearchTag()

	t.Run("ObjectType names the collection", func(t *testing.T) {
		require.Equal(t, "SearchTag", service.ObjectType())
	})

	t.Run("ObjectNew returns a waiting SearchTag with an ID of its own", func(t *testing.T) {
		first, ok := service.ObjectNew().(*model.SearchTag)
		require.True(t, ok)
		require.False(t, first.SearchTagID.IsZero())
		require.Equal(t, model.SearchTagStateWaiting, first.StateID)

		second, ok := service.ObjectNew().(*model.SearchTag)
		require.True(t, ok)
		require.NotEqual(t, first.SearchTagID, second.SearchTagID)
	})

	t.Run("ObjectID reads a SearchTag's ID", func(t *testing.T) {
		searchTag := model.NewSearchTag()
		require.Equal(t, searchTag.SearchTagID, service.ObjectID(&searchTag))
	})

	t.Run("ObjectID is zero for any other object", func(t *testing.T) {
		user := model.NewUser()
		require.Equal(t, primitive.NilObjectID, service.ObjectID(&user))
		require.Equal(t, primitive.NilObjectID, service.ObjectID(nil))
	})

	t.Run("ObjectUserCan refuses everyone", func(t *testing.T) {
		searchTag := model.NewSearchTag()
		owner := model.Authorization{DomainOwner: true}

		for _, action := range []string{"", "view", "edit", "delete"} {
			require.True(t, derp.IsUnauthorized(service.ObjectUserCan(&searchTag, owner, action)), "action %q", action)
		}

		require.True(t, derp.IsUnauthorized(service.ObjectUserCan(nil, model.NewAuthorization(), "view")))
	})

	t.Run("ObjectSave refuses any other object", func(t *testing.T) {
		user := model.NewUser()
		require.True(t, derp.IsInternalServerError(service.ObjectSave(brokenSession{}, &user, "test")))
		require.True(t, derp.IsInternalServerError(service.ObjectSave(brokenSession{}, nil, "test")))
	})

	t.Run("ObjectDelete refuses any other object", func(t *testing.T) {
		user := model.NewUser()
		require.True(t, derp.IsInternalServerError(service.ObjectDelete(brokenSession{}, &user, "test")))
		require.True(t, derp.IsInternalServerError(service.ObjectDelete(brokenSession{}, nil, "test")))
	})

	t.Run("Schema validates a named SearchTag", func(t *testing.T) {
		searchTag := model.NewSearchTag()
		searchTag.Name = "Jazz"
		_, err := service.Schema().Validate(&searchTag)
		require.NoError(t, err)
	})
}

// TestSearchTag_Save pins that Save calculates the value from the name, and refuses a record its schema refuses
func TestSearchTag_Save(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := NewSearchTag()

	// check saves a SearchTag with the given name and compares the value stored for it
	check := func(name string, tagName string, expectedValue string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			searchTag := model.NewSearchTag()
			searchTag.Name = tagName
			searchTag.Value = "overwritten-by-save"
			require.NoError(t, service.Save(session, &searchTag, "test"))
			require.Equal(t, expectedValue, searchTag.Value)

			loaded := model.NewSearchTag()
			require.NoError(t, service.LoadByID(session, searchTag.SearchTagID, &loaded))
			require.Equal(t, tagName, loaded.Name)
			require.Equal(t, expectedValue, loaded.Value)
			require.Equal(t, model.SearchTagStateWaiting, loaded.StateID)
		})
	}

	check("the value is the lower case name", "Jazz", "jazz")
	check("spaces and punctuation become one dash", "Hip Hop!!R&B", "hip-hop-r-b")
	check("a name that is not UTF-8 is stored", "\xff", "\ufffd")
	check("leading and trailing punctuation is dropped", "#Rock & Roll!", "rock-roll")
	check("unicode letters are kept", "Café Ünïcode", "café-ünïcode")
	check("a name of punctuation alone has an empty value", "#!?", "")

	// checkErr confirms that Save refuses the SearchTag, and stores nothing
	checkErr := func(name string, mutate func(*model.SearchTag)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			searchTag := model.NewSearchTag()
			searchTag.Name = "Valid"
			mutate(&searchTag)
			require.Error(t, service.Save(session, &searchTag, "test"))

			loaded := model.NewSearchTag()
			require.True(t, derp.IsNotFound(service.LoadByID(session, searchTag.SearchTagID, &loaded)))
		})
	}

	checkErr("an empty name is refused", func(searchTag *model.SearchTag) { searchTag.Name = "" })
	checkErr("a name with two spaces together is refused", func(searchTag *model.SearchTag) { searchTag.Name = "Hip  Hop" })
	checkErr("a name with a leading space is refused", func(searchTag *model.SearchTag) { searchTag.Name = " Jazz" })
	checkErr("a name with a line break is refused", func(searchTag *model.SearchTag) { searchTag.Name = "Jazz\nFunk" })
	checkErr("a name with a tab is refused", func(searchTag *model.SearchTag) { searchTag.Name = "Jazz\tFunk" })
	checkErr("a name with markup is refused", func(searchTag *model.SearchTag) { searchTag.Name = "<b>Jazz</b>" })
	checkErr("a name with an angle bracket is refused", func(searchTag *model.SearchTag) { searchTag.Name = "a<b" })
	checkErr("a name over 64 characters is refused", func(searchTag *model.SearchTag) { searchTag.Name = strings.Repeat("a", 65) })
	checkErr("a group over 64 characters is refused", func(searchTag *model.SearchTag) { searchTag.Group = strings.Repeat("g", 65) })
	checkErr("an unknown state is refused", func(searchTag *model.SearchTag) { searchTag.StateID = 99 })
	checkErr("a color that is not a color is refused", func(searchTag *model.SearchTag) { searchTag.Colors = []string{"not-a-color"} })
	checkErr("notes over 2048 characters are refused", func(searchTag *model.SearchTag) { searchTag.Notes = strings.Repeat("n", 2049) })

	t.Run("a database failure is returned", func(t *testing.T) {
		searchTag := model.NewSearchTag()
		searchTag.Name = "Valid"
		svcbRequireFault(t, service.Save(svcbFailing(session, "SearchTag.Save"), &searchTag, "test"))
	})

	t.Run("a second save updates the same record", func(t *testing.T) {
		searchTag := svcbStoreTag(t, &service, session, "Before", "", model.SearchTagStateWaiting)
		searchTag.Name = "After"
		require.NoError(t, service.Save(session, &searchTag, "renamed"))

		loaded := model.NewSearchTag()
		require.NoError(t, service.LoadByID(session, searchTag.SearchTagID, &loaded))
		require.Equal(t, "After", loaded.Name)
		require.Equal(t, "after", loaded.Value)

		count, err := service.Count(session, exp.Equal("_id", searchTag.SearchTagID))
		require.NoError(t, err)
		require.Equal(t, int64(1), count)
	})
}

// TestSearchTag_Reads pins the reads: none returns a deleted SearchTag
func TestSearchTag_Reads(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := NewSearchTag()

	jazz := svcbStoreTag(t, &service, session, "Jazz", "GENRE", model.SearchTagStateAllowed)
	rock := svcbStoreTag(t, &service, session, "Rock", "GENRE", model.SearchTagStateFeatured)
	happy := svcbStoreTag(t, &service, session, "Happy", "MOOD", model.SearchTagStateWaiting)
	spam := svcbStoreTag(t, &service, session, "Spam", "", model.SearchTagStateBlocked)
	gone := svcbStoreTag(t, &service, session, "Gone", "GONE", model.SearchTagStateAllowed)
	require.NoError(t, service.Delete(session, &gone, "test"))

	t.Run("Count", func(t *testing.T) {
		count, err := service.Count(session, exp.All())
		require.NoError(t, err)
		require.Equal(t, int64(4), count)

		count, err = service.Count(session, exp.Equal("group", "GENRE"))
		require.NoError(t, err)
		require.Equal(t, int64(2), count)
	})

	t.Run("Query", func(t *testing.T) {
		searchTags, err := service.Query(session, exp.All(), option.SortAsc("value"))
		require.NoError(t, err)
		require.Equal(t, []string{"Happy", "Jazz", "Rock", "Spam"}, svcbTagNames(searchTags))

		searchTags, err = service.Query(session, exp.Equal("group", "NONE"))
		require.NoError(t, err)
		require.NotNil(t, searchTags)
		require.Empty(t, searchTags)
	})

	t.Run("List", func(t *testing.T) {
		iterator, err := service.List(session, exp.Equal("group", "MOOD"))
		require.NoError(t, err)

		searchTag := model.NewSearchTag()
		require.True(t, iterator.Next(&searchTag))
		require.Equal(t, happy.SearchTagID, searchTag.SearchTagID)
		require.False(t, iterator.Next(&searchTag))
		require.NoError(t, iterator.Close())
	})

	t.Run("ObjectQuery", func(t *testing.T) {
		result := make([]model.SearchTag, 0)
		require.NoError(t, service.ObjectQuery(session, &result, exp.Equal("group", "GENRE"), option.SortDesc("value")))
		require.Equal(t, []string{"Rock", "Jazz"}, svcbTagNames(result))
	})

	t.Run("Load and LoadByID", func(t *testing.T) {
		loaded := model.NewSearchTag()
		require.NoError(t, service.Load(session, exp.Equal("name", "Jazz"), &loaded))
		require.Equal(t, jazz.SearchTagID, loaded.SearchTagID)

		loaded = model.NewSearchTag()
		require.NoError(t, service.LoadByID(session, rock.SearchTagID, &loaded))
		require.Equal(t, "Rock", loaded.Name)
		require.Equal(t, "GENRE", loaded.Group)
		require.Equal(t, model.SearchTagStateFeatured, loaded.StateID)

		require.True(t, derp.IsNotFound(service.LoadByID(session, gone.SearchTagID, &loaded)))
		require.True(t, derp.IsNotFound(service.LoadByID(session, primitive.NilObjectID, &loaded)))
	})

	t.Run("ObjectLoad", func(t *testing.T) {
		object, err := service.ObjectLoad(session, exp.Equal("_id", spam.SearchTagID))
		require.NoError(t, err)
		require.Equal(t, spam.ID(), object.ID())

		object, err = service.ObjectLoad(session, exp.Equal("_id", gone.SearchTagID))
		require.True(t, derp.IsNotFound(err))
		require.NotNil(t, object, "a failed load still returns the empty record it tried to fill")
	})

	t.Run("LoadByValue ignores case and punctuation", func(t *testing.T) {
		for _, value := range []string{"jazz", "JAZZ", "#Jazz", " jazz ", "Jazz!"} {
			loaded := model.NewSearchTag()
			require.NoError(t, service.LoadByValue(session, value, &loaded), "value %q", value)
			require.Equal(t, jazz.SearchTagID, loaded.SearchTagID, "value %q", value)
		}
	})

	t.Run("LoadByValue answers NotFound for an unknown or deleted tag", func(t *testing.T) {
		loaded := model.NewSearchTag()
		require.True(t, derp.IsNotFound(service.LoadByValue(session, "polka", &loaded)))
		require.True(t, derp.IsNotFound(service.LoadByValue(session, "gone", &loaded)))
		require.True(t, derp.IsNotFound(service.LoadByValue(session, "", &loaded)))
	})

	t.Run("LoadWithOptions takes the first row of the sort", func(t *testing.T) {
		loaded := model.NewSearchTag()
		require.NoError(t, service.LoadWithOptions(session, exp.Equal("group", "GENRE"), &loaded, option.SortDesc("value")))
		require.Equal(t, "Rock", loaded.Name)

		require.NoError(t, service.LoadWithOptions(session, exp.Equal("group", "GENRE"), &loaded, option.SortAsc("value")))
		require.Equal(t, "Jazz", loaded.Name)
	})

	t.Run("ListGroups returns each group that is not empty, once", func(t *testing.T) {
		groups := service.ListGroups(session)

		// The distinct query reads the collection directly, so a deleted tag's group is still listed
		slices.SortFunc(groups, func(a form.LookupCode, b form.LookupCode) int { return strings.Compare(a.Value, b.Value) })
		require.Equal(t, []form.LookupCode{
			{Value: "GENRE", Label: "GENRE"},
			{Value: "GONE", Label: "GONE"},
			{Value: "MOOD", Label: "MOOD"},
		}, groups)
	})

	t.Run("FindAllowedTags returns the allowed and featured values a query names", func(t *testing.T) {
		values, err := service.FindAllowedTags(session, "#Jazz #ROCK #happy #spam #gone #polka")
		require.NoError(t, err)
		slices.Sort(values)
		require.Equal(t, []string{"jazz", "rock"}, values)
	})

	t.Run("FindAllowedTags finds nothing in an empty query", func(t *testing.T) {
		for _, query := range []string{"", "   ", "###", "\xff"} {
			values, err := service.FindAllowedTags(session, query)
			require.NoError(t, err, "query %q", query)
			require.Empty(t, values, "query %q", query)
		}
	})

	t.Run("QueryAllowedByPrefix lists allowed and featured tags alphabetically", func(t *testing.T) {
		searchTags, err := service.QueryAllowedByPrefix(session, "", 10)
		require.NoError(t, err)
		require.Equal(t, []string{"Jazz", "Rock"}, svcbTagNames(searchTags))

		searchTags, err = service.QueryAllowedByPrefix(session, "JA", 10)
		require.NoError(t, err)
		require.Equal(t, []string{"Jazz"}, svcbTagNames(searchTags))

		searchTags, err = service.QueryAllowedByPrefix(session, "", 1)
		require.NoError(t, err)
		require.Equal(t, []string{"Jazz"}, svcbTagNames(searchTags))

		searchTags, err = service.QueryAllowedByPrefix(session, "ha", 10)
		require.NoError(t, err)
		require.Empty(t, searchTags, "a waiting tag is not offered")

		searchTags, err = service.QueryAllowedByPrefix(session, ".*", 10)
		require.NoError(t, err)
		require.Equal(t, []string{"Jazz", "Rock"}, svcbTagNames(searchTags), "punctuation is dropped from the prefix, so this one is empty")
	})

	t.Run("QueryByValue returns tags in every state", func(t *testing.T) {
		searchTags, err := service.QueryByValue(session, []string{"jazz", "spam", "gone", "polka"}, option.SortAsc("value"))
		require.NoError(t, err)
		require.Equal(t, []string{"Jazz", "Spam"}, svcbTagNames(searchTags))

		searchTags, err = service.QueryByValue(session, []string{})
		require.NoError(t, err)
		require.Empty(t, searchTags)

		// MongoDB refuses $in without a list, so a nil list is an error where an empty one is not
		_, err = service.QueryByValue(session, nil)
		require.Error(t, err)
	})
}

// TestSearchTag_Delete pins that a deleted SearchTag is hidden from reads, through either delete method
func TestSearchTag_Delete(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := NewSearchTag()

	first := svcbStoreTag(t, &service, session, "First", "", model.SearchTagStateAllowed)
	second := svcbStoreTag(t, &service, session, "Second", "", model.SearchTagStateAllowed)

	require.NoError(t, service.Delete(session, &first, "test"))
	require.NoError(t, service.ObjectDelete(session, &second, "test"))

	count, err := service.Count(session, exp.All())
	require.NoError(t, err)
	require.Zero(t, count)

	third := model.NewSearchTag()
	third.Name = "Third"
	require.NoError(t, service.ObjectSave(session, &third, "test"))
	require.Equal(t, "third", third.Value)

	svcbRequireFault(t, service.Delete(svcbFailing(session, "SearchTag.Delete"), &third, "test"))
}

// TestSearchTag_Upsert pins that a tag is created once, in the waiting state, however its name is spelled
func TestSearchTag_Upsert(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := NewSearchTag()

	require.NoError(t, service.Upsert(session, "Hip Hop"))
	require.NoError(t, service.Upsert(session, "hip-hop"))
	require.NoError(t, service.Upsert(session, "#HIP_HOP"))

	searchTags, err := service.Query(session, exp.All())
	require.NoError(t, err)
	require.Len(t, searchTags, 1)
	require.Equal(t, "Hip Hop", searchTags[0].Name, "the first spelling is kept")
	require.Equal(t, "hip-hop", searchTags[0].Value)
	require.Equal(t, model.SearchTagStateWaiting, searchTags[0].StateID)

	t.Run("an empty name is refused by the schema", func(t *testing.T) {
		require.Error(t, service.Upsert(session, ""))
	})

	t.Run("a name over 64 characters is refused by the schema", func(t *testing.T) {
		require.Error(t, service.Upsert(session, strings.Repeat("a", 65)))
	})

	t.Run("a failed lookup is returned", func(t *testing.T) {
		svcbRequireFault(t, service.Upsert(svcbFailing(session, "SearchTag.Query"), "Jazz"))
	})

	t.Run("a failed save is returned", func(t *testing.T) {
		svcbRequireFault(t, service.Upsert(svcbFailing(session, "SearchTag.Save"), "Brand New"))
	})

	t.Run("a blocked tag is left alone", func(t *testing.T) {
		blocked := svcbStoreTag(t, &service, session, "Spam", "", model.SearchTagStateBlocked)
		require.NoError(t, service.Upsert(session, "spam"))

		loaded := model.NewSearchTag()
		require.NoError(t, service.LoadByValue(session, "spam", &loaded))
		require.Equal(t, blocked.SearchTagID, loaded.SearchTagID)
		require.Equal(t, model.SearchTagStateBlocked, loaded.StateID)
	})
}

// TestSearchTag_NormalizeTags pins how a list of tag names is checked against the stored tags
func TestSearchTag_NormalizeTags(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := NewSearchTag()

	svcbStoreTag(t, &service, session, "Jazz Music", "", model.SearchTagStateAllowed)
	svcbStoreTag(t, &service, session, "Rock", "", model.SearchTagStateFeatured)
	svcbStoreTag(t, &service, session, "Quiet", "", model.SearchTagStateWaiting)
	svcbStoreTag(t, &service, session, "Spam", "", model.SearchTagStateBlocked)

	// check normalizes a list of names and compares both results
	check := func(name string, tagNames []string, expectedNames []string, expectedValues []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			names, values, err := service.NormalizeTags(session, tagNames...)
			require.NoError(t, err)
			require.Equal(t, expectedNames, []string(names))
			require.Equal(t, expectedValues, []string(values))
		})
	}

	check("no names return two empty lists", nil, []string{}, []string{})
	check("a stored tag is returned under its canonical name", []string{"jazz-music"}, []string{"Jazz Music"}, []string{"jazz-music"})
	check("a waiting tag is returned", []string{"QUIET"}, []string{"Quiet"}, []string{"quiet"})
	check("a blocked tag is left out", []string{"spam", "SPAM", "#Spam"}, []string{}, []string{})
	check("an unknown tag keeps the name it was given", []string{"Brand New"}, []string{"Brand New"}, []string{"brand-new"})
	check("a name of punctuation alone is returned with an empty value", []string{"!!!"}, []string{"!!!"}, []string{""})
	check("an empty name is returned with an empty value", []string{""}, []string{""}, []string{""})

	check("names are sorted, and values are sorted separately",
		[]string{"rock", "Zebra", "jazz music", "spam"},
		[]string{"Zebra", "Jazz Music", "Rock"},
		[]string{"jazz-music", "rock", "zebra"})

	// Each spelling is looked up on its own, so a tag named twice is returned twice.  This looks wrong.
	check("a tag named twice is returned twice",
		[]string{"rock", "ROCK", "Rock"},
		[]string{"Rock", "Rock", "Rock"},
		[]string{"rock", "rock", "rock"})

	t.Run("the caller's slice is sorted in place", func(t *testing.T) {
		tagNames := []string{"zebra", "apple"}
		_, _, err := service.NormalizeTags(session, tagNames...)
		require.NoError(t, err)
		require.Equal(t, []string{"apple", "zebra"}, tagNames)
	})

	t.Run("a database failure returns two empty lists", func(t *testing.T) {
		names, values, err := service.NormalizeTags(svcbFailing(session, "SearchTag.Query"), "rock")
		svcbRequireFault(t, err)
		require.Empty(t, names)
		require.Empty(t, values)
		require.NotNil(t, names)
		require.NotNil(t, values)
	})
}

// TestSearchTag_DatabaseErrors pins that each read returns the error its collection returns
func TestSearchTag_DatabaseErrors(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := NewSearchTag()

	t.Run("Count", func(t *testing.T) {
		_, err := service.Count(svcbFailing(session, "SearchTag.Count"), exp.All())
		svcbRequireFault(t, err)
	})

	t.Run("Query still returns an empty slice", func(t *testing.T) {
		searchTags, err := service.Query(svcbFailing(session, "SearchTag.Query"), exp.All())
		svcbRequireFault(t, err)
		require.NotNil(t, searchTags)
		require.Empty(t, searchTags)
	})

	t.Run("List", func(t *testing.T) {
		_, err := service.List(svcbFailing(session, "SearchTag.Iterator"), exp.All())
		svcbRequireFault(t, err)
	})

	t.Run("Load", func(t *testing.T) {
		searchTag := model.NewSearchTag()
		svcbRequireFault(t, service.Load(svcbFailing(session, "SearchTag.Load"), exp.All(), &searchTag))
	})

	t.Run("LoadWithOptions", func(t *testing.T) {
		searchTag := model.NewSearchTag()
		svcbRequireFault(t, service.LoadWithOptions(svcbFailing(session, "SearchTag.Query"), exp.All(), &searchTag))
	})

	t.Run("ObjectQuery", func(t *testing.T) {
		result := make([]model.SearchTag, 0)
		svcbRequireFault(t, service.ObjectQuery(svcbFailing(session, "SearchTag.Query"), &result, exp.All()))
	})

	t.Run("FindAllowedTags returns an empty list", func(t *testing.T) {
		values, err := service.FindAllowedTags(svcbFailing(session, "SearchTag.Query"), "jazz")
		svcbRequireFault(t, err)
		require.NotNil(t, values)
		require.Empty(t, values)
	})

	t.Run("QueryAllowedByPrefix", func(t *testing.T) {
		_, err := service.QueryAllowedByPrefix(svcbFailing(session, "SearchTag.Query"), "j", 10)
		svcbRequireFault(t, err)
	})

	t.Run("ListGroups reports the failure and returns an empty list", func(t *testing.T) {
		capture := captureReports(t)

		// The distinct query needs a MongoDB collection, which a wrapped collection is not
		groups := service.ListGroups(svcbFailing(session, "SearchTag.Query"))
		require.NotNil(t, groups)
		require.Empty(t, groups)
		require.Len(t, capture.reported(), 1)
	})
}

// FuzzSearchTag_NormalizeTags checks that any names normalize without a panic when no tag is stored
func FuzzSearchTag_NormalizeTags(f *testing.F) {

	f.Add("rock", "Jazz Music")
	f.Add("", "")
	f.Add("!!!", "#Spam")
	f.Add("\xff\xfe", "Café")
	f.Add("same", "SAME")

	service := NewSearchTag()

	f.Fuzz(func(t *testing.T, first string, second string) {

		// The broken session lists no records, so every name is returned as a new tag
		names, values, err := service.NormalizeTags(brokenSession{}, first, second)
		require.NoError(t, err)
		require.Len(t, names, 2)
		require.Len(t, values, 2)
		require.True(t, slices.IsSorted(names))
		require.True(t, slices.IsSorted(values))

		expected := []string{model.ToToken(first), model.ToToken(second)}
		slices.Sort(expected)
		require.Equal(t, expected, []string(values))
	})
}

// FuzzSearchTag_FindAllowedTags checks that any query string is split and looked up without a panic
func FuzzSearchTag_FindAllowedTags(f *testing.F) {

	f.Add("#Jazz #ROCK")
	f.Add("")
	f.Add("###")
	f.Add("\xff\xfe \t\n")

	service := NewSearchTag()

	f.Fuzz(func(t *testing.T, query string) {
		values, err := service.FindAllowedTags(brokenSession{}, query)
		require.NoError(t, err)
		require.Empty(t, values)
	})
}
