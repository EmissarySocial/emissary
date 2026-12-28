package mastodon

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFilterFromRule confirms how hashtag Rules appear as Mastodon Filters
func TestFilterFromRule(t *testing.T) {

	muted := model.Rule{Trigger: "politics", Action: model.RuleActionMute}
	require.Equal(t, "hide", filterFromRule(muted).FilterAction)

	labeled := model.Rule{Trigger: "spoilers", Action: model.RuleActionLabel}
	require.Equal(t, "warn", filterFromRule(labeled).FilterAction)
}

// TestFilterFromRule_Title confirms a hashtag shows with exactly one "#", however it was saved
func TestFilterFromRule_Title(t *testing.T) {
	require.Equal(t, "#spoilers", filterFromRule(model.Rule{Trigger: "spoilers"}).Title)
	require.Equal(t, "#spoilers", filterFromRule(model.Rule{Trigger: "#spoilers"}).Title)
}

// TestFilterFromRule_Details confirms a hashtag Filter applies in every context, with the hashtag as its keyword
func TestFilterFromRule_Details(t *testing.T) {

	filter := filterFromRule(model.Rule{Trigger: "spoilers"})

	require.ElementsMatch(t, []string{"home", "notifications", "public", "thread", "account"}, filter.Context)
	require.Nil(t, filter.ExpiresAt)
	require.Len(t, filter.Keywords, 1)
	require.Equal(t, "#spoilers", filter.Keywords[0].Keyword)
	require.True(t, filter.Keywords[0].WholeWord)
}

// TestApplyFilter_Create confirms a new filter's title becomes the Rule's hashtag, action, label and expiry
func TestApplyFilter_Create(t *testing.T) {

	rule := model.Rule{Type: model.RuleTypeTag}
	require.NoError(t, applyFilter(&rule, "politics", nil, "warn", 3600, 1000))

	require.Equal(t, "#politics", rule.Trigger)
	require.Equal(t, model.RuleActionLabel, rule.Action)
	require.Equal(t, "#politics", rule.Label, "a LABEL Rule needs label text")
	require.Equal(t, int64(4600), rule.ExpireDate)
	require.Equal(t, "hide", filterFromRule(model.Rule{Trigger: "x", Action: model.RuleActionMute}).FilterAction)
}

// TestApplyFilter_Update confirms an update keeps what it doesn't change, and a keyword names the hashtag
func TestApplyFilter_Update(t *testing.T) {

	rule := model.Rule{Type: model.RuleTypeTag, Trigger: "#testlabel", Action: model.RuleActionLabel, Label: "my label", ExpireDate: 99}

	require.NoError(t, applyFilter(&rule, "", nil, "hide", 0, 1000))
	require.Equal(t, "#testlabel", rule.Trigger)
	require.Equal(t, model.RuleActionMute, rule.Action)
	require.Equal(t, "my label", rule.Label)
	require.Zero(t, rule.ExpireDate, "no expires_in means never")

	require.NoError(t, applyFilter(&rule, "Some title", []string{"#cats"}, "", 0, 1000))
	require.Equal(t, "#cats", rule.Trigger)
	require.Equal(t, model.RuleActionMute, rule.Action)
}

// TestApplyFilter_RenameMovesDefaultLabel renames a label that named the old hashtag, and keeps one the User wrote
func TestApplyFilter_RenameMovesDefaultLabel(t *testing.T) {

	rule := model.Rule{Type: model.RuleTypeTag}
	require.NoError(t, applyFilter(&rule, "gardening", nil, "warn", 0, 1000))
	require.Equal(t, "#gardening", rule.Label)

	require.NoError(t, applyFilter(&rule, "cooking", nil, "", 0, 1000))
	require.Equal(t, "#cooking", rule.Trigger)
	require.Equal(t, "#cooking", rule.Label, "a label that named the old hashtag follows the rename")

	rule.Label = "spoilers"
	require.NoError(t, applyFilter(&rule, "baking", nil, "", 0, 1000))
	require.Equal(t, "spoilers", rule.Label, "a label the User wrote is kept")
}

// TestApplyFilter_Rejects confirms text that isn't one hashtag, and unknown actions, are refused
func TestApplyFilter_Rejects(t *testing.T) {
	require.Error(t, applyFilter(&model.Rule{}, "two words", nil, "hide", 0, 0))
	require.Error(t, applyFilter(&model.Rule{}, "", nil, "hide", 0, 0))
	require.Error(t, applyFilter(&model.Rule{}, "cats", nil, "explode", 0, 0))
}

// TestFilterFromRule_Expiry confirms an expiring Rule reports when it expires
func TestFilterFromRule_Expiry(t *testing.T) {
	filter := filterFromRule(model.Rule{Trigger: "x", ExpireDate: 86400})
	require.NotNil(t, filter.ExpiresAt)
	require.Equal(t, "1970-01-02T00:00:00Z", *filter.ExpiresAt)
}

// TestFilterHashtag covers which titles and keywords name one hashtag
func TestFilterHashtag(t *testing.T) {

	check := func(name string, text string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			hashtag, err := filterHashtag(text)
			require.NoError(t, err)
			require.Equal(t, want, hashtag)
		})
	}

	checkRefused := func(name string, text string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			hashtag, err := filterHashtag(text)
			require.Empty(t, hashtag)
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
			require.Equal(t, "Filters on this server match one hashtag, such as #politics", derp.Message(err))
		})
	}

	check("a bare word gets its hashtag sign", "politics", "#politics")
	check("a hashtag is kept", "#politics", "#politics")
	check("spaces around it are trimmed", "  #politics\n", "#politics")
	check("capital letters are kept", "#CatsOfMastodon", "#CatsOfMastodon")
	check("unicode is kept", "#日本語", "#日本語")
	check("punctuation is kept", "c++", "#c++")
	check("an at sign is kept", "@bob", "#@bob")

	// Only spaces, tabs and new lines split words here, so these odd values pass
	check("a carriage return inside is kept", "a\rb", "#a\rb")
	check("a non-breaking space inside is kept", "a b", "#a b")

	checkRefused("an empty value", "")
	checkRefused("only spaces", " \t\n")
	checkRefused("only a hashtag sign", "#")
	checkRefused("two words", "two words")
	checkRefused("two hashtags", "#cats #dogs")
	checkRefused("two hashtags run together", "#cats#dogs")
	checkRefused("a doubled hashtag sign", "##cats")
	checkRefused("a tab inside", "a\tb")
	checkRefused("a new line inside", "a\nb")
	checkRefused("a space after the hashtag sign", "# cats")
}

// TestApplyFilter_Cases covers how the title, keywords, action and expiry each land on a Rule
func TestApplyFilter_Cases(t *testing.T) {

	t.Run("the first keyword that is not blank wins over the title and later keywords", func(t *testing.T) {
		rule := model.Rule{}
		require.NoError(t, applyFilter(&rule, "title", []string{"", "  ", "first", "second"}, "hide", 0, 0))
		require.Equal(t, "#first", rule.Trigger)
	})

	t.Run("blank keywords fall back to the title", func(t *testing.T) {
		rule := model.Rule{}
		require.NoError(t, applyFilter(&rule, "title", []string{"", "\t"}, "hide", 0, 0))
		require.Equal(t, "#title", rule.Trigger)
	})

	t.Run("a keyword that is not one hashtag is refused, even with a good title", func(t *testing.T) {
		rule := model.Rule{Trigger: "#kept"}
		err := applyFilter(&rule, "title", []string{"two words"}, "hide", 0, 0)
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Equal(t, "#kept", rule.Trigger)
		require.Empty(t, rule.Action, "nothing is copied once the hashtag is refused")
	})

	t.Run("a blank title on a new Rule is refused", func(t *testing.T) {
		rule := model.Rule{}
		require.Error(t, applyFilter(&rule, "   ", nil, "hide", 0, 0))
		require.Empty(t, rule.Trigger)
	})

	t.Run("a blank title on a Rule that has a hashtag leaves it", func(t *testing.T) {
		rule := model.Rule{Trigger: "#kept", Action: model.RuleActionMute}
		require.NoError(t, applyFilter(&rule, "  ", []string{" "}, "", 0, 0))
		require.Equal(t, "#kept", rule.Trigger)
		require.Equal(t, model.RuleActionMute, rule.Action, "an empty action changes nothing")
	})

	checkAction := func(name string, filterAction string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			rule := model.Rule{}
			require.NoError(t, applyFilter(&rule, "cats", nil, filterAction, 0, 0))
			require.Equal(t, want, rule.Action)
		})
	}

	checkAction("hide mutes", "hide", model.RuleActionMute)
	checkAction("warn labels", "warn", model.RuleActionLabel)
	checkAction("blur labels", "blur", model.RuleActionLabel)
	checkAction("no action leaves a new Rule with none", "", "")

	t.Run("an unknown action is refused after the hashtag has changed", func(t *testing.T) {

		rule := model.Rule{Trigger: "#old", Action: model.RuleActionMute, Label: "kept", ExpireDate: 50}
		err := applyFilter(&rule, "new", nil, "HIDE", 100, 1000)

		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Equal(t, "filter_action must be hide, warn, or blur", derp.Message(err))

		// The Rule is left half changed, which is safe only because no caller saves it after an error
		require.Equal(t, "#new", rule.Trigger)
		require.Equal(t, model.RuleActionMute, rule.Action)
		require.Equal(t, int64(50), rule.ExpireDate)
	})

	t.Run("a Rule with no label takes its hashtag as the label, even when it mutes", func(t *testing.T) {
		rule := model.Rule{}
		require.NoError(t, applyFilter(&rule, "cats", nil, "hide", 0, 0))
		require.Equal(t, "#cats", rule.Label)
	})

	t.Run("renaming the hashtag leaves the old label", func(t *testing.T) {
		rule := model.Rule{Trigger: "#old", Label: "#old"}
		require.NoError(t, applyFilter(&rule, "new", nil, "warn", 0, 0))
		require.Equal(t, "#new", rule.Trigger)
		require.Equal(t, "#old", rule.Label, "the warning apps show still names the old hashtag")
	})

	checkExpiry := func(name string, expiresIn int, now int64, want int64) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			rule := model.Rule{ExpireDate: 12345}
			require.NoError(t, applyFilter(&rule, "cats", nil, "hide", expiresIn, now))
			require.Equal(t, want, rule.ExpireDate)
		})
	}

	checkExpiry("no expiry clears a stored one", 0, 1000, 0)
	checkExpiry("a negative expiry clears a stored one", -60, 1000, 0)
	checkExpiry("one second from now", 1, 1000, 1001)
	checkExpiry("the largest 32-bit expiry", math.MaxInt32, 1000, 1000+math.MaxInt32)
	checkExpiry("an expiry counted from time zero", 60, 0, 60)
}

// TestFilterFromRule_Cases covers the IDs, title, action and expiry a Rule is described with
func TestFilterFromRule_Cases(t *testing.T) {

	ruleID := primitive.NewObjectID()

	t.Run("the Filter and its one keyword both have the Rule's ID", func(t *testing.T) {

		filter := filterFromRule(model.Rule{RuleID: ruleID, Trigger: "#cats", Action: model.RuleActionMute})

		require.Equal(t, ruleID.Hex(), filter.ID)
		require.Equal(t, object.NonNullSlice[object.FilterKeyword]{{ID: ruleID.Hex(), Keyword: "#cats", WholeWord: true}}, filter.Keywords)
		require.Equal(t, "#cats", filter.Title)
		require.Equal(t, object.NonNullSlice[string](labelFilterContexts), filter.Context)
		require.Empty(t, filter.Statuses)
	})

	t.Run("a zero Rule is a hidden filter named only with a hashtag sign", func(t *testing.T) {

		filter := filterFromRule(model.Rule{})

		require.Equal(t, "000000000000000000000000", filter.ID)
		require.Equal(t, "#", filter.Title)
		require.Equal(t, "hide", filter.FilterAction)
		require.Nil(t, filter.ExpiresAt)
	})

	t.Run("only one leading hashtag sign is folded", func(t *testing.T) {
		require.Equal(t, "##cats", filterFromRule(model.Rule{Trigger: "##cats"}).Title)
	})

	checkAction := func(name string, action string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, filterFromRule(model.Rule{Trigger: "x", Action: action}).FilterAction)
		})
	}

	checkAction("a block shows as hide", model.RuleActionBlock, "hide")
	checkAction("an unknown action shows as hide", "EXPLODE", "hide")
	checkAction("no action shows as hide", "", "hide")
	checkAction("a label shows as warn", model.RuleActionLabel, "warn")

	t.Run("a negative expiry date is reported as never", func(t *testing.T) {
		require.Nil(t, filterFromRule(model.Rule{Trigger: "x", ExpireDate: -1}).ExpiresAt)
	})

	t.Run("an expiry date is reported in UTC to the second", func(t *testing.T) {
		filter := filterFromRule(model.Rule{Trigger: "x", ExpireDate: 1790380800})
		require.NotNil(t, filter.ExpiresAt)
		require.Equal(t, "2026-09-26T00:00:00Z", *filter.ExpiresAt)
	})
}

// TestFilterStubs covers the keyword, status and V1 endpoints, which read nothing and answer the same for everyone
func TestFilterStubs(t *testing.T) {

	// None of these handlers reads its factory, so a nil one is enough
	auth := m2User()

	checkCode := func(name string, want int, message string, call func() error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := call()
			require.Equal(t, want, derp.ErrorCode(err))
			require.Equal(t, message, derp.Message(err))
		})
	}

	t.Run("a filter's keywords are an empty list", func(t *testing.T) {
		keywords, err := GetFilter_Keywords(nil)(auth, txn.GetFilter_Keywords{FilterID: "1"})
		require.NoError(t, err)
		require.Equal(t, []string{}, keywords)
	})

	t.Run("one keyword is an empty keyword", func(t *testing.T) {
		keyword, err := GetFilter_Keyword(nil)(auth, txn.GetFilter_Keyword{ID: "1"})
		require.NoError(t, err)
		require.Equal(t, object.FilterKeyword{}, keyword)
	})

	t.Run("a filter's statuses are an empty list", func(t *testing.T) {
		statuses, err := GetFilter_Statuses(nil)(auth, txn.GetFilter_Statuses{})
		require.NoError(t, err)
		require.Equal(t, []object.FilterStatus{}, statuses)
	})

	t.Run("one filter status is an empty status", func(t *testing.T) {
		status, err := GetFilter_Status(nil)(auth, txn.GetFilter_Status{})
		require.NoError(t, err)
		require.Equal(t, object.FilterStatus{}, status)
	})

	t.Run("the V1 list is an empty page", func(t *testing.T) {
		filters, pageInfo, err := GetFilters_V1(nil)(auth, txn.GetFilters_V1{})
		require.NoError(t, err)
		require.Equal(t, []object.Filter{}, filters)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("one V1 filter is an empty filter", func(t *testing.T) {
		filter, err := GetFilter_V1(nil)(model.Authorization{}, txn.GetFilter_V1{})
		require.NoError(t, err)
		require.Equal(t, object.Filter{}, filter)
	})

	checkCode("adding a keyword is refused", http.StatusUnprocessableEntity, "Extra filter keywords are not supported on this server yet", func() error {
		_, err := PostFilter_Keyword(nil)(auth, txn.PostFilter_Keyword{FilterID: "1", Keyword: "cats"})
		return err
	})

	checkCode("changing a keyword is not found", http.StatusNotFound, "Filter keyword not found", func() error {
		keyword, err := PutFilter_Keyword(nil)(auth, txn.PutFilter_Keyword{})
		require.Equal(t, object.FilterKeyword{}, keyword)
		return err
	})

	checkCode("removing a keyword is not found", http.StatusNotFound, "Filter keyword not found", func() error {
		_, err := DeleteFilter_Keyword(nil)(auth, txn.DeleteFilter_Keyword{})
		return err
	})

	checkCode("adding a filter status is refused", http.StatusUnprocessableEntity, "Filters are not supported on this server yet", func() error {
		status, err := PostFilter_Status(nil)(auth, txn.PostFilter_Status{})
		require.Equal(t, object.FilterStatus{}, status)
		return err
	})

	checkCode("removing a filter status is not found", http.StatusNotFound, "Filter status not found", func() error {
		_, err := DeleteFilter_Status(nil)(auth, txn.DeleteFilter_Status{})
		return err
	})

	checkCode("creating a V1 filter is refused", http.StatusUnprocessableEntity, "Filters are not supported on this server yet", func() error {
		filter, err := PostFilter_V1(nil)(auth, txn.PostFilter_V1{})
		require.Equal(t, object.Filter{}, filter)
		return err
	})

	checkCode("changing a V1 filter is refused", http.StatusUnprocessableEntity, "Filters are not supported on this server yet", func() error {
		filter, err := PutFilter_V1(nil)(auth, txn.PutFilter_V1{})
		require.Equal(t, object.Filter{}, filter)
		return err
	})

	checkCode("removing a V1 filter is not found", http.StatusNotFound, "Filter not found", func() error {
		_, err := DeleteFilter_V1(nil)(auth, txn.DeleteFilter_V1{})
		return err
	})
}

// m2PostFilter builds a "create filter" request from the JSON body an app would send
func m2PostFilter(t *testing.T, host string, body string) txn.PostFilter {

	t.Helper()

	result := txn.PostFilter{}
	require.NoError(t, json.Unmarshal([]byte(body), &result))
	result.Host = host

	return result
}

// m2PutFilter builds an "update filter" request from the JSON body an app would send
func m2PutFilter(t *testing.T, host string, filterID string, body string) txn.PutFilter {

	t.Helper()

	result := txn.PutFilter{}
	require.NoError(t, json.Unmarshal([]byte(body), &result))
	result.Host = host
	result.ID = filterID

	return result
}

// TestFilters_UnknownHost confirms every database-backed filter endpoint answers 421 for a host this server does not serve
func TestFilters_UnknownHost(t *testing.T) {

	live := m2NewLive(t)
	auth := m2User()
	host := "not-served.example"
	ruleID := primitive.NewObjectID().Hex()

	check := func(name string, call func() error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := call()
			require.Equal(t, http.StatusMisdirectedRequest, derp.ErrorCode(err))
			require.Equal(t, "Unrecognized Domain", derp.Message(err))
		})
	}

	check("listing filters", func() error {
		filters, err := GetFilters(live.server)(auth, txn.GetFilters{Host: host})
		require.Equal(t, []object.Filter{}, filters)
		return err
	})

	check("listing filters with no host at all", func() error {
		_, err := GetFilters(live.server)(auth, txn.GetFilters{})
		return err
	})

	check("reading a filter", func() error {
		_, err := GetFilter(live.server)(auth, txn.GetFilter{Host: host, ID: ruleID})
		return err
	})

	check("creating a filter", func() error {
		_, err := PostFilter(live.server)(auth, m2PostFilter(t, host, `{"title":"cats","filter_action":"hide"}`))
		return err
	})

	check("changing a filter", func() error {
		_, err := PutFilter(live.server)(auth, m2PutFilter(t, host, ruleID, `{"title":"cats"}`))
		return err
	})

	check("removing a filter", func() error {
		_, err := DeleteFilter(live.server)(auth, txn.DeleteFilter{Host: host, ID: ruleID})
		return err
	})

	// The "Creating session" branch of each handler cannot run: data-mongo's Server.Session
	// never returns an error or a nil session, so service.Factory.Session never fails.
}

// TestFilters_DatabaseFailure confirms each filter endpoint reports a lost database as an error, not as "no filters"
func TestFilters_DatabaseFailure(t *testing.T) {

	live := m2NewDisconnectedLive(t)
	auth := m2User()
	ruleID := primitive.NewObjectID().Hex()

	check := func(name string, message string, call func() error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := call()
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
			require.Equal(t, message, derp.Message(err))
		})
	}

	check("listing filters", "Loading hashtag rules", func() error {
		filters, err := GetFilters(live.server)(auth, txn.GetFilters{Host: live.host})
		require.Equal(t, []object.Filter{}, filters)
		return err
	})

	check("reading a filter", "Loading hashtag rule", func() error {
		_, err := GetFilter(live.server)(auth, txn.GetFilter{Host: live.host, ID: ruleID})
		return err
	})

	check("creating a filter", "Saving hashtag rule", func() error {
		_, err := PostFilter(live.server)(auth, m2PostFilter(t, live.host, `{"title":"cats","filter_action":"hide"}`))
		return err
	})

	check("changing a filter", "Loading hashtag rule", func() error {
		_, err := PutFilter(live.server)(auth, m2PutFilter(t, live.host, ruleID, `{"title":"cats"}`))
		return err
	})

	check("removing a filter", "Loading hashtag rule", func() error {
		_, err := DeleteFilter(live.server)(auth, txn.DeleteFilter{Host: live.host, ID: ruleID})
		return err
	})
}

// TestFilters_Live runs the list, read, create, update and delete endpoints against a real domain
func TestFilters_Live(t *testing.T) {

	live := m2NewLive(t)
	session := live.m2Session(t)

	// create saves one filter for a User and returns it
	create := func(t *testing.T, auth model.Authorization, body string) object.Filter {
		t.Helper()
		filter, err := PostFilter(live.server)(auth, m2PostFilter(t, live.host, body))
		require.NoError(t, err)
		return filter
	}

	// loadRule reads the Rule behind a Filter straight from the database
	loadRule := func(t *testing.T, auth model.Authorization, filterID string) model.Rule {
		t.Helper()
		ruleID, err := primitive.ObjectIDFromHex(filterID)
		require.NoError(t, err)
		rule := model.NewRule()
		require.NoError(t, live.factory.Rule().LoadByID(session, auth.UserID, ruleID, &rule))
		return rule
	}

	// saveRule stores a Rule that is not a hashtag Rule for a User
	saveDomainRule := func(t *testing.T, auth model.Authorization, hostname string) model.Rule {
		t.Helper()
		rule := model.NewRule()
		rule.UserID = auth.UserID
		rule.Type = model.RuleTypeDomain
		rule.Trigger = hostname
		rule.Action = model.RuleActionBlock
		require.NoError(t, live.factory.Rule().Save(session, &rule, "test"))
		return rule
	}

	t.Run("a User with no Rules has an empty list of filters", func(t *testing.T) {
		filters, err := GetFilters(live.server)(m2User(), txn.GetFilters{Host: live.host})
		require.NoError(t, err)
		require.Equal(t, []object.Filter{}, filters)
	})

	t.Run("creating a filter saves a hashtag Rule owned by the caller", func(t *testing.T) {

		auth := m2User()
		before := time.Now().Unix()
		filter := create(t, auth, `{"title":"Politics","context":["home"],"filter_action":"warn","expires_in":3600}`)

		require.Equal(t, "#Politics", filter.Title)
		require.Equal(t, "warn", filter.FilterAction)
		require.Equal(t, object.NonNullSlice[string](labelFilterContexts), filter.Context, "the requested contexts are ignored")
		require.Equal(t, object.NonNullSlice[object.FilterKeyword]{{ID: filter.ID, Keyword: "#Politics", WholeWord: true}}, filter.Keywords)
		require.NotNil(t, filter.ExpiresAt)

		rule := loadRule(t, auth, filter.ID)
		require.Equal(t, auth.UserID, rule.UserID)
		require.Equal(t, model.RuleTypeTag, rule.Type)
		require.Equal(t, "#Politics", rule.Trigger)
		require.Equal(t, model.RuleActionLabel, rule.Action)
		require.Equal(t, "#Politics", rule.Label)
		require.InDelta(t, before+3600, rule.ExpireDate, 5)
		require.Equal(t, time.Unix(rule.ExpireDate, 0).UTC().Format(time.RFC3339), *filter.ExpiresAt)
	})

	t.Run("a keyword names the hashtag instead of the title", func(t *testing.T) {
		auth := m2User()
		filter := create(t, auth, `{"title":"My muted words","filter_action":"hide","keywords_attributes":[{"keyword":" "},{"keyword":"#cats","whole_word":false},{"keyword":"dogs"}]}`)
		require.Equal(t, "#cats", filter.Title)
		require.Equal(t, "hide", filter.FilterAction)
		require.Nil(t, filter.ExpiresAt)
		require.Equal(t, "#cats", loadRule(t, auth, filter.ID).Trigger)
	})

	t.Run("creating a second filter for the same hashtag updates the first", func(t *testing.T) {

		auth := m2User()
		first := create(t, auth, `{"title":"cats","filter_action":"hide"}`)
		second := create(t, auth, `{"title":"#CATS","filter_action":"warn"}`)

		require.Equal(t, first.ID, second.ID)

		filters, err := GetFilters(live.server)(auth, txn.GetFilters{Host: live.host})
		require.NoError(t, err)
		require.Len(t, filters, 1)
		require.Equal(t, "warn", filters[0].FilterAction)
		require.Equal(t, "#CATS", filters[0].Title)
	})

	checkCreateRefused := func(name string, body string, code int, message string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			auth := m2User()
			filter, err := PostFilter(live.server)(auth, m2PostFilter(t, live.host, body))

			require.Equal(t, object.Filter{}, filter)
			require.Equal(t, code, derp.ErrorCode(err))
			require.Equal(t, message, derp.Message(err))

			filters, err := GetFilters(live.server)(auth, txn.GetFilters{Host: live.host})
			require.NoError(t, err)
			require.Empty(t, filters, "nothing is saved")
		})
	}

	checkCreateRefused("a filter with no title or keyword is refused", `{"filter_action":"hide"}`, http.StatusUnprocessableEntity, "Reading filter")
	checkCreateRefused("a title of two words is refused", `{"title":"two words","filter_action":"hide"}`, http.StatusUnprocessableEntity, "Reading filter")
	checkCreateRefused("an unknown action is refused", `{"title":"cats","filter_action":"delete"}`, http.StatusUnprocessableEntity, "Reading filter")

	t.Run("a filter created with no action takes the action a new Rule starts with", func(t *testing.T) {
		auth := m2User()
		filter := create(t, auth, `{"title":"cats"}`)
		require.Equal(t, "hide", filter.FilterAction)
		require.Equal(t, model.NewRule().Action, loadRule(t, auth, filter.ID).Action)
	})

	t.Run("a caller with no User ID creates a Rule that belongs to no User", func(t *testing.T) {

		// A Rule with a zero UserID is a server-wide Rule, so this looks wrong. The Authorizer
		// refuses such a token before it gets here (requireGrant loads the grant by User).
		filter, err := PostFilter(live.server)(model.Authorization{}, m2PostFilter(t, live.host, `{"title":"nobody","filter_action":"hide"}`))
		require.NoError(t, err)
		require.Equal(t, "#nobody", filter.Title)

		ruleID, err := primitive.ObjectIDFromHex(filter.ID)
		require.NoError(t, err)

		rule := model.NewRule()
		require.NoError(t, live.factory.Rule().LoadServerWideByID(session, ruleID, &rule))
		require.True(t, rule.UserID.IsZero())

		// The same caller cannot read it back, because loading a Rule needs a User ID
		_, err = GetFilter(live.server)(model.Authorization{}, txn.GetFilter{Host: live.host, ID: filter.ID})
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
	})

	t.Run("the list shows only the caller's hashtag Rules", func(t *testing.T) {

		auth := m2User()
		other := m2User()

		mine := create(t, auth, `{"title":"mine","filter_action":"hide"}`)
		alsoMine := create(t, auth, `{"title":"alsomine","filter_action":"warn"}`)
		create(t, other, `{"title":"theirs","filter_action":"hide"}`)
		saveDomainRule(t, auth, "spam.example")

		filters, err := GetFilters(live.server)(auth, txn.GetFilters{Host: live.host})
		require.NoError(t, err)

		ids := make([]string, 0, len(filters))
		for _, filter := range filters {
			ids = append(ids, filter.ID)
		}

		require.ElementsMatch(t, []string{mine.ID, alsoMine.ID}, ids)
	})

	t.Run("reading a filter returns the caller's own hashtag Rule", func(t *testing.T) {
		auth := m2User()
		created := create(t, auth, `{"title":"cats","filter_action":"warn"}`)
		filter, err := GetFilter(live.server)(auth, txn.GetFilter{Host: live.host, ID: created.ID})
		require.NoError(t, err)
		require.Equal(t, created, filter)
	})

	// checkMissing runs one by-ID endpoint against the IDs that must all look like "no such filter"
	checkMissing := func(name string, call func(auth model.Authorization, filterID string) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			auth := m2User()
			other := m2User()
			theirs := create(t, other, `{"title":"theirs","filter_action":"hide"}`)
			domainRule := saveDomainRule(t, auth, "spam.example")

			for label, filterID := range map[string]string{
				"an ID that is not hex":         "not-an-id",
				"an empty ID":                   "",
				"an ID that is too short":       "abc123",
				"an ID with a path in it":       "../" + theirs.ID,
				"an unknown ID":                 primitive.NewObjectID().Hex(),
				"another User's filter":         theirs.ID,
				"the caller's own domain Rule":  domainRule.RuleID.Hex(),
				"an upper case hex ID":          strings.ToUpper(primitive.NewObjectID().Hex()),
				"an ID of all zeroes":           primitive.NilObjectID.Hex(),
				"an ID followed by white space": theirs.ID + " ",
			} {
				err := call(auth, filterID)
				require.Error(t, err, label)

				if filterID == primitive.NilObjectID.Hex() {
					require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err), "a zero ID is refused by the Rule service as invalid")
					continue
				}

				require.Equal(t, http.StatusNotFound, derp.ErrorCode(err), label)
				require.Equal(t, "Loading hashtag rule", derp.Message(err), label)
			}

			// The other User's filter and the domain Rule are untouched
			require.Equal(t, "#theirs", loadRule(t, other, theirs.ID).Trigger)
			require.Equal(t, "spam.example", loadRule(t, auth, domainRule.RuleID.Hex()).Trigger)
		})
	}

	checkMissing("reading a filter the caller does not have is not found", func(auth model.Authorization, filterID string) error {
		filter, err := GetFilter(live.server)(auth, txn.GetFilter{Host: live.host, ID: filterID})
		require.Equal(t, object.Filter{}, filter)
		return err
	})

	checkMissing("changing a filter the caller does not have is not found", func(auth model.Authorization, filterID string) error {
		filter, err := PutFilter(live.server)(auth, m2PutFilter(t, live.host, filterID, `{"title":"stolen","filter_action":"hide"}`))
		require.Equal(t, object.Filter{}, filter)
		return err
	})

	checkMissing("removing a filter the caller does not have is not found", func(auth model.Authorization, filterID string) error {
		_, err := DeleteFilter(live.server)(auth, txn.DeleteFilter{Host: live.host, ID: filterID})
		return err
	})

	t.Run("a domain owner cannot read another User's filter", func(t *testing.T) {
		theirs := create(t, m2User(), `{"title":"theirs","filter_action":"hide"}`)
		owner := model.Authorization{UserID: primitive.NewObjectID(), DomainOwner: true}
		_, err := GetFilter(live.server)(owner, txn.GetFilter{Host: live.host, ID: theirs.ID})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
	})

	t.Run("an update changes the action and expiry and keeps the hashtag", func(t *testing.T) {

		auth := m2User()
		created := create(t, auth, `{"title":"cats","filter_action":"hide","expires_in":600}`)

		filter, err := PutFilter(live.server)(auth, m2PutFilter(t, live.host, created.ID, `{"filter_action":"blur"}`))
		require.NoError(t, err)
		require.Equal(t, created.ID, filter.ID)
		require.Equal(t, "#cats", filter.Title)
		require.Equal(t, "warn", filter.FilterAction, "blur is stored as a label, which reads back as warn")
		require.Nil(t, filter.ExpiresAt, "an update with no expires_in clears the expiry")

		rule := loadRule(t, auth, created.ID)
		require.Equal(t, model.RuleActionLabel, rule.Action)
		require.Zero(t, rule.ExpireDate)
	})

	t.Run("an update renames the hashtag from a keyword and skips keywords being removed", func(t *testing.T) {

		auth := m2User()
		created := create(t, auth, `{"title":"cats","filter_action":"hide"}`)

		filter, err := PutFilter(live.server)(auth, m2PutFilter(t, live.host, created.ID, `{"title":"ignored","keywords_attributes":[{"keyword":"gone","_destroy":true},{"keyword":"dogs"}]}`))
		require.NoError(t, err)
		require.Equal(t, created.ID, filter.ID)
		require.Equal(t, "#dogs", filter.Title)
		require.Equal(t, "hide", filter.FilterAction)

		rule := loadRule(t, auth, created.ID)
		require.Equal(t, "#dogs", rule.Trigger)
		require.Equal(t, "#cats", rule.Label, "the label still names the old hashtag")
	})

	t.Run("an update whose only keyword is being removed takes the hashtag from the title", func(t *testing.T) {
		auth := m2User()
		created := create(t, auth, `{"title":"cats","filter_action":"hide"}`)
		filter, err := PutFilter(live.server)(auth, m2PutFilter(t, live.host, created.ID, `{"title":"birds","keywords_attributes":[{"keyword":"gone","_destroy":true}]}`))
		require.NoError(t, err)
		require.Equal(t, "#birds", filter.Title)
	})

	t.Run("renaming onto a hashtag that already has a filter is refused, and both are kept", func(t *testing.T) {

		auth := m2User()
		cats := create(t, auth, `{"title":"cats","filter_action":"hide"}`)
		dogs := create(t, auth, `{"title":"dogs","filter_action":"warn"}`)

		filter, err := PutFilter(live.server)(auth, m2PutFilter(t, live.host, dogs.ID, `{"title":"#Cats"}`))
		require.Equal(t, object.Filter{}, filter)
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Equal(t, "You already have a filter for #Cats", derp.Message(err))

		require.Equal(t, "#cats", loadRule(t, auth, cats.ID).Trigger)
		require.Equal(t, "#dogs", loadRule(t, auth, dogs.ID).Trigger)
	})

	t.Run("renaming onto a hashtag another User filters is allowed", func(t *testing.T) {
		auth := m2User()
		create(t, m2User(), `{"title":"shared","filter_action":"hide"}`)
		mine := create(t, auth, `{"title":"mine","filter_action":"hide"}`)
		filter, err := PutFilter(live.server)(auth, m2PutFilter(t, live.host, mine.ID, `{"title":"shared"}`))
		require.NoError(t, err)
		require.Equal(t, "#shared", filter.Title)
	})

	t.Run("an update that changes only the capitals of the hashtag is saved", func(t *testing.T) {
		auth := m2User()
		created := create(t, auth, `{"title":"cats","filter_action":"hide"}`)
		filter, err := PutFilter(live.server)(auth, m2PutFilter(t, live.host, created.ID, `{"title":"CATS"}`))
		require.NoError(t, err)
		require.Equal(t, created.ID, filter.ID)
		require.Equal(t, "#CATS", filter.Title)
	})

	checkUpdateRefused := func(name string, body string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			auth := m2User()
			created := create(t, auth, `{"title":"cats","filter_action":"hide"}`)

			filter, err := PutFilter(live.server)(auth, m2PutFilter(t, live.host, created.ID, body))
			require.Equal(t, object.Filter{}, filter)
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
			require.Equal(t, "Reading filter", derp.Message(err))

			rule := loadRule(t, auth, created.ID)
			require.Equal(t, "#cats", rule.Trigger)
			require.Equal(t, model.RuleActionMute, rule.Action)
		})
	}

	checkUpdateRefused("an update to a title of two words is refused", `{"title":"two words"}`)
	checkUpdateRefused("an update to an unknown action is refused", `{"filter_action":"explode"}`)

	t.Run("a hashtag longer than a Rule allows is refused when it is saved", func(t *testing.T) {

		auth := m2User()
		long := strings.Repeat("x", 300)

		_, err := PostFilter(live.server)(auth, m2PostFilter(t, live.host, `{"title":"`+long+`","filter_action":"hide"}`))
		require.Equal(t, "Saving hashtag rule", derp.Message(err))

		created := create(t, auth, `{"title":"cats","filter_action":"hide"}`)
		filter, err := PutFilter(live.server)(auth, m2PutFilter(t, live.host, created.ID, `{"title":"`+long+`"}`))
		require.Equal(t, object.Filter{}, filter)
		require.Equal(t, "Saving hashtag rule", derp.Message(err))
		require.Equal(t, "#cats", loadRule(t, auth, created.ID).Trigger)
	})

	t.Run("a filter whose Rule was published is removed like any other", func(t *testing.T) {

		auth := m2User()
		created := create(t, auth, `{"title":"cats","filter_action":"hide"}`)
		rule := loadRule(t, auth, created.ID)
		rule.PublishDate = 1
		live.m2Save(t, "Rule", &rule)

		_, err := DeleteFilter(live.server)(auth, txn.DeleteFilter{Host: live.host, ID: created.ID})
		require.NoError(t, err)

		_, err = GetFilter(live.server)(auth, txn.GetFilter{Host: live.host, ID: created.ID})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
	})

	// Two failures cannot be reached here: DeleteFilter's "Deleting hashtag rule" and PutFilter's
	// "Checking for an existing hashtag rule" both need the database to fail just after it answered.

	t.Run("removing a filter deletes the Rule, and a second removal is not found", func(t *testing.T) {

		auth := m2User()
		created := create(t, auth, `{"title":"cats","filter_action":"hide"}`)

		_, err := DeleteFilter(live.server)(auth, txn.DeleteFilter{Host: live.host, ID: created.ID})
		require.NoError(t, err)

		_, err = GetFilter(live.server)(auth, txn.GetFilter{Host: live.host, ID: created.ID})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))

		_, err = DeleteFilter(live.server)(auth, txn.DeleteFilter{Host: live.host, ID: created.ID})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))

		filters, err := GetFilters(live.server)(auth, txn.GetFilters{Host: live.host})
		require.NoError(t, err)
		require.Empty(t, filters)
	})

	t.Run("the hostname is matched without its case, port, or leading www", func(t *testing.T) {
		auth := m2User()
		create(t, auth, `{"title":"cats","filter_action":"hide"}`)
		filters, err := GetFilters(live.server)(auth, txn.GetFilters{Host: "WWW." + strings.ToUpper(live.host) + ":443"})
		require.NoError(t, err)
		require.Len(t, filters, 1)
	})
}

// FuzzFilterHashtag confirms any text is either refused or becomes one hashtag that reads back unchanged
func FuzzFilterHashtag(f *testing.F) {

	for _, seed := range []string{"", "politics", "#politics", "  #politics\n", "##cats", "two words", "a\tb", "#", "#日本語", "a\rb", "\xff\xfe", "# cats"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, text string) {

		hashtag, err := filterHashtag(text)

		if err != nil {
			require.Empty(t, hashtag)
			return
		}

		require.True(t, strings.HasPrefix(hashtag, "#"))
		require.Greater(t, len(hashtag), 1)
		require.False(t, strings.ContainsAny(hashtag[1:], " \t\n#"), "hashtag %q", hashtag)
		require.Equal(t, hashtag, filterFromRule(model.Rule{Trigger: hashtag}).Title)
	})
}

// FuzzApplyFilter confirms any request either fails or leaves a Rule with one hashtag, a label, and a sane expiry
func FuzzApplyFilter(f *testing.F) {

	f.Add("politics", "", "hide", 0, int64(1000))
	f.Add("", "#cats", "warn", 3600, int64(1000))
	f.Add("two words", " ", "blur", -5, int64(0))
	f.Add("x", "y", "explode", math.MaxInt32, int64(math.MaxInt32))
	f.Add("\xff", "\x00", "", 1, int64(-1))

	f.Fuzz(func(t *testing.T, title string, keyword string, filterAction string, expiresIn int, now int64) {

		rule := model.Rule{}

		if err := applyFilter(&rule, title, []string{keyword}, filterAction, expiresIn, now); err != nil {
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
			return
		}

		require.True(t, strings.HasPrefix(rule.Trigger, "#"))
		require.Equal(t, rule.Trigger, rule.Label)
		require.Contains(t, []string{"", model.RuleActionMute, model.RuleActionLabel}, rule.Action)

		if expiresIn > 0 {
			require.Equal(t, now+int64(expiresIn), rule.ExpireDate)
		} else {
			require.Zero(t, rule.ExpireDate)
		}
	})
}
