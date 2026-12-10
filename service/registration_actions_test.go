package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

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
