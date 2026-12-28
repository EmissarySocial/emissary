package service

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/stretchr/testify/require"
)

// TestRegistration_Add_EmbeddedRegistrationsLoad loads every embedded registration, so an
// action with no steps fails here instead of rendering an empty page (BUG-006164)
func TestRegistration_Add_EmbeddedRegistrationsLoad(t *testing.T) {

	root := "../_embed/templates"
	entries, err := os.ReadDir(root)
	require.NoError(t, err)

	found := 0

	for _, entry := range entries {

		if !strings.HasPrefix(entry.Name(), "registration-") {
			continue
		}

		dir := filepath.Join(root, entry.Name())
		definition, err := os.ReadFile(filepath.Join(dir, "registration.hjson")) // nolint:gosec // test-only, fixed root
		require.NoError(t, err, entry.Name())

		service := NewRegistration(testFuncMap())
		require.NoError(t, service.Add(entry.Name(), os.DirFS(dir), definition), entry.Name())
		found++
	}

	require.Equal(t, 4, found, "every embedded registration is checked")
}

// TestRegistration_Add_StripeAndWebhookViewSteps pins the steps that BUG-006164 restored
func TestRegistration_Add_StripeAndWebhookViewSteps(t *testing.T) {

	test := func(folder string, registrationID string, stepName string) {

		dir := filepath.Join("../_embed/templates", folder)
		definition, err := os.ReadFile(filepath.Join(dir, "registration.hjson")) // nolint:gosec // test-only, fixed root
		require.NoError(t, err)

		service := NewRegistration(testFuncMap())
		require.NoError(t, service.Add(folder, os.DirFS(dir), definition))

		registration, err := service.Load(registrationID)
		require.NoError(t, err)

		action, ok := registration.Action("view")
		require.True(t, ok, registrationID)
		require.Len(t, action.Steps, 1, registrationID)
		require.Equal(t, stepName, action.Steps[0].Name(), registrationID)
	}

	test("registration-stripe", "register-stripe", "view-html")
	test("registration-webhook", "register-webhook", "redirect-to")
}

// TestRegistration_AddToGroup_SavesWhereRegistrationReads saves each form's "Add to Group..." choice
// through its schema, as the settings screen does, and confirms that registration joins it (BUG-006145)
func TestRegistration_AddToGroup_SavesWhereRegistrationReads(t *testing.T) {

	test := func(folder string, registrationID string) {

		dir := filepath.Join("../_embed/templates", folder)
		definition, err := os.ReadFile(filepath.Join(dir, "registration.hjson")) // nolint:gosec // test-only, fixed root
		require.NoError(t, err)

		service := NewRegistration(testFuncMap())
		require.NoError(t, service.Add(folder, os.DirFS(dir), definition))

		registration, err := service.Load(registrationID)
		require.NoError(t, err)

		// The form's field names the key that setUserData reads
		element, found := findFormElement(registration.Form, "addGroups")
		require.True(t, found, registrationID)
		require.Equal(t, "Add to Group...", element.Label, registrationID)

		// Save the choice through the schema, as step_EditRegistration does
		members := newTestGroup("Members", "")
		readOnlyDomain := model.NewDomain()
		require.NoError(t, registration.Schema.SetURLValues(&readOnlyDomain.RegistrationData, url.Values{"addGroups": {members.GroupID.Hex()}}), registrationID)

		// Registration joins the chosen Group
		session := groupSession{collection: groupCollection{records: []model.Group{members}}}
		groupService := NewGroup()
		user := model.NewUser()
		service.setUserData(session, &groupService, &readOnlyDomain, &user, newTestRegistrationTxn(), registration.AllowedFields)
		require.Equal(t, id.Slice{members.GroupID}, user.GroupIDs, registrationID)
	}

	test("registration-simple", "register-simple")
	test("registration-invite-code", "register-invite-code")
}

// TestRegistration_Add_RefusesActionWithNoSteps refuses the one-line action form, whose
// step is never read (BUG-006164)
func TestRegistration_Add_RefusesActionWithNoSteps(t *testing.T) {

	test := func(action string) error {
		definition := "{\n\tregistrationId: \"register-test\"\n\tactions: {\n\t\tview: " + action + "\n\t}\n}"
		service := NewRegistration(testFuncMap())
		return service.Add("register-test", fstest.MapFS{}, []byte(definition))
	}

	require.ErrorContains(t, test(`{"roles":["anonymous"], "do":"view-html"}`), "has no steps")
	require.ErrorContains(t, test(`{"roles":["anonymous"], "steps":[]}`), "has no steps")
	require.NoError(t, test(`{"roles":["anonymous"], "steps":[{"do":"view-html"}]}`))
}
