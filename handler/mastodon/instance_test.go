package mastodon

import (
	"crypto/sha256"
	"net/http"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestInstance_FixedAnswers covers the endpoints that answer the same empty value for every caller
func TestInstance_FixedAnswers(t *testing.T) {

	// These handlers never read their factory, so none is needed
	auth := model.Authorization{UserID: primitive.NewObjectID()}

	t.Run("peers", func(t *testing.T) {
		peers, err := GetInstance_Peers(nil)(auth, txn.GetInstance_Peers{Host: m0UnknownHost})
		require.NoError(t, err)
		require.Equal(t, []string{}, peers, "an empty array, never null")
	})

	t.Run("activity", func(t *testing.T) {
		activity, err := GetInstance_Activity(nil)(auth, txn.GetInstance_Activity{})
		require.NoError(t, err)

		// This looks wrong: Mastodon answers an array of weeks, and this is an object
		require.Equal(t, map[string]any{}, activity)
	})

	t.Run("rules", func(t *testing.T) {
		rules, err := GetInstance_Rules(nil)(model.Authorization{}, txn.GetInstance_Rules{})
		require.NoError(t, err)
		require.Equal(t, []object.Rule{}, rules, "an empty array, never null")
	})
}

// TestInstanceVersion confirms the version begins with the Mastodon release that apps read
func TestInstanceVersion(t *testing.T) {

	version := instanceVersion()

	require.Regexp(t, `^4\.0\.0 \(compatible; Emissary.*\)$`, version)
	require.Equal(t, version, instanceVersion(), "the version never changes while the program runs")
}

// TestInstance runs every instance handler that reads the Domain against one site
func TestInstance(t *testing.T) {

	site := m0NewSite(t)
	broken := m0BrokenSite(t)

	// Describe the Domain in its stored record, then reload the cached copy the handlers read
	session := site.session(t)
	domain := model.NewWritableDomain()
	require.NoError(t, site.factory.Domain().Load(session, &domain))
	domain.Label = "Pinned & Proper"
	domain.Description = "First <b>line</b>\n\nSecond line"
	site.insert(t, "Domain", &domain)
	require.NoError(t, site.factory.Domain().Start())
	require.Eventually(t, func() bool { return !m0GoroutineRunning("service.(*Domain).Start") }, 60*time.Second, 20*time.Millisecond)

	t.Run("hosts this server does not serve", func(t *testing.T) {
		_, err := GetInstance(site.server)(model.Authorization{}, txn.GetInstance{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)

		_, err = GetInstance_V1(site.server)(model.Authorization{}, txn.GetInstance_V1{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)

		blocks, err := GetInstance_DomainBlocks(site.server)(model.Authorization{}, txn.GetInstance_DomainBlocks{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)
		require.Nil(t, blocks)

		_, err = GetInstance_ExtendedDescription(site.server)(model.Authorization{}, txn.GetInstance_ExtendedDescription{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)
	})

	t.Run("v2 with no owner has an empty contact account", func(t *testing.T) {
		instance, err := GetInstance(site.server)(model.Authorization{}, txn.GetInstance{Host: site.host})
		require.NoError(t, err)

		require.Equal(t, site.host, instance.Domain)
		require.Equal(t, "Pinned & Proper", instance.Title)
		require.Equal(t, instanceVersion(), instance.Version)
		require.Equal(t, "https://github.com/EmissarySocial/emissary", instance.SourceURL)
		require.Equal(t, "First <b>line</b>\n\nSecond line", instance.Description, "the description is sent as stored")
		require.Equal(t, site.factory.Host()+"/.themes/global/resources/emissary/Emissary-Icon-Black.svg", instance.Thumbnail.URL)
		require.Equal(t, instanceConfiguration(), instance.Configuration)
		require.Equal(t, []object.Rule{}, instance.Rules)
		require.Equal(t, object.Account{}, instance.Contact.Account)
		require.Nil(t, instance.Languages)
	})

	t.Run("the host is echoed as the client sent it", func(t *testing.T) {
		host := "WWW." + site.host + ":8443"
		instance, err := GetInstance(site.server)(model.Authorization{}, txn.GetInstance{Host: host})
		require.NoError(t, err)
		require.Equal(t, host, instance.Domain)

		v1, err := GetInstance_V1(site.server)(model.Authorization{}, txn.GetInstance_V1{Host: host})
		require.NoError(t, err)
		require.Equal(t, host, v1.URI)
	})

	t.Run("v1 with no owner", func(t *testing.T) {
		instance, err := GetInstance_V1(site.server)(model.Authorization{}, txn.GetInstance_V1{Host: site.host})
		require.NoError(t, err)

		require.Equal(t, site.host, instance.URI)
		require.Equal(t, "Pinned & Proper", instance.Title)
		require.Equal(t, instanceVersion(), instance.Version)
		require.Equal(t, "First <b>line</b>\n\nSecond line", instance.Description)
		require.Equal(t, site.factory.Host()+"/.themes/global/resources/emissary/Emissary-Icon-Black.svg", instance.Thumbnail)
		require.Equal(t, instanceConfigurationV1(), instance.Configuration)
		require.Equal(t, []object.Rule{}, instance.Rules)
		require.Equal(t, object.Account{}, instance.ContactAccount)
	})

	t.Run("the extended description is escaped and split into paragraphs", func(t *testing.T) {
		before := time.Now().Add(-time.Second)
		description, err := GetInstance_ExtendedDescription(site.server)(model.Authorization{}, txn.GetInstance_ExtendedDescription{Host: site.host})
		require.NoError(t, err)

		require.Equal(t, "<p>First &lt;b&gt;line&lt;/b&gt;</p><p>Second line</p>", description.Content)

		updated, err := time.Parse(time.RFC3339, description.UpdatedAt)
		require.NoError(t, err)
		require.WithinRange(t, updated, before, time.Now().Add(time.Second), "the date is the time of the request")
	})

	t.Run("no domain blocks", func(t *testing.T) {
		blocks, err := GetInstance_DomainBlocks(site.server)(model.Authorization{}, txn.GetInstance_DomainBlocks{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, blocks)
	})

	t.Run("only the Domain's own blocks of whole domains are listed, by name", func(t *testing.T) {

		_, alice := site.user(t, "blocker")

		// rule inserts one Rule
		rule := func(userID primitive.ObjectID, ruleType string, action string, trigger string, summary string) {
			record := model.NewRule()
			record.UserID = userID
			record.Type = ruleType
			record.Action = action
			record.Trigger = trigger
			record.MatchKey = model.RuleMatchKey(ruleType, trigger)
			record.Summary = summary
			site.insert(t, "Rule", &record)
		}

		rule(primitive.NilObjectID, model.RuleTypeDomain, model.RuleActionBlock, "zebra.test", "Stripes")
		rule(primitive.NilObjectID, model.RuleTypeDomain, model.RuleActionBlock, "aardvark.test", "")
		rule(primitive.NilObjectID, model.RuleTypeDomain, model.RuleActionMute, "muted.test", "only muted")
		rule(primitive.NilObjectID, model.RuleTypeActor, model.RuleActionBlock, "https://actor.test/users/x", "one actor")
		rule(alice.UserID, model.RuleTypeDomain, model.RuleActionBlock, "personal.test", "one User's own block")

		blocks, err := GetInstance_DomainBlocks(site.server)(model.Authorization{}, txn.GetInstance_DomainBlocks{Host: site.host})
		require.NoError(t, err)
		require.Len(t, blocks, 2)

		aardvark := sha256.Sum256([]byte("aardvark.test"))
		zebra := sha256.Sum256([]byte("zebra.test"))

		require.Equal(t, []object.DomainBlock{
			{Domain: "aardvark.test", Digest: string(aardvark[:]), Severity: object.DomainBlockSeveritySuspend},
			{Domain: "zebra.test", Digest: string(zebra[:]), Severity: object.DomainBlockSeveritySuspend, Comment: "Stripes"},
		}, blocks)

		// This looks wrong: Mastodon's digest is hex text, and these are the 32 raw bytes
		require.Len(t, blocks[0].Digest, sha256.Size)
		require.False(t, utf8.ValidString(blocks[0].Digest))
	})

	t.Run("the first owner is the contact account", func(t *testing.T) {

		owner := model.NewUser()
		owner.DisplayName = "Olive Owner"
		owner.Username = "olive"
		owner.EmailAddress = "olive@example.com"
		owner.IsOwner = true
		require.NoError(t, site.factory.User().Save(site.session(t), &owner, "Created by test"))

		instance, err := GetInstance(site.server)(model.Authorization{}, txn.GetInstance{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, owner.UserID.Hex(), instance.Contact.Account.ID)
		require.Equal(t, "olive", instance.Contact.Account.Username)
		require.Equal(t, "Olive Owner", instance.Contact.Account.DisplayName)
		require.Equal(t, 0, instance.Contact.Account.StatusesCount)
		require.Equal(t, "", instance.Contact.Account.LastStatusAt)

		v1, err := GetInstance_V1(site.server)(model.Authorization{}, txn.GetInstance_V1{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, instance.Contact.Account, v1.ContactAccount)

		require.Equal(t, instance.Contact.Account, contactAccount(site.factory, site.session(t)))
	})

	t.Run("a failing database", func(t *testing.T) {

		// The Domain record is cached and the owner lookup fails quietly, so both still answer
		instance, err := GetInstance(broken.server)(model.Authorization{}, txn.GetInstance{Host: broken.host})
		require.NoError(t, err)
		require.Equal(t, object.Account{}, instance.Contact.Account)

		v1, err := GetInstance_V1(broken.server)(model.Authorization{}, txn.GetInstance_V1{Host: broken.host})
		require.NoError(t, err)
		require.Equal(t, object.Account{}, v1.ContactAccount)

		_, err = GetInstance_ExtendedDescription(broken.server)(model.Authorization{}, txn.GetInstance_ExtendedDescription{Host: broken.host})
		require.NoError(t, err, "the extended description never opens a session")

		blocks, err := GetInstance_DomainBlocks(broken.server)(model.Authorization{}, txn.GetInstance_DomainBlocks{Host: broken.host})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Nil(t, blocks)
	})
}
