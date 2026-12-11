package build

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/benpate/form/widget"
	"github.com/stretchr/testify/require"
)

// TestStepEditTemplate_Get_NoBlankOption verifies that the dialog does not offer an empty
// Template, which the User could not save (BUG-003783)
func TestStepEditTemplate_Get_NoBlankOption(t *testing.T) {

	widget.UseAll()

	user := model.NewUser()
	request := httptest.NewRequest(http.MethodGet, "/@me/edit-template", nil)
	builder := newEditTemplateBuilder(&user, request)

	step := StepEditTemplate{Title: "Choose Profile Template", Paths: []string{"inboxTemplate", "outboxTemplate"}}

	var buffer bytes.Buffer
	result := applyBehavior(step.Get(builder, &buffer))

	require.Nil(t, result.Error)
	require.Contains(t, buffer.String(), `name="inboxTemplate"`)
	require.Contains(t, buffer.String(), `name="outboxTemplate"`)
	require.NotContains(t, buffer.String(), `<option value="">`)
}

// TestStepEditTemplate_Post_RejectsTemplateNotOffered verifies that a Template the dialog
// does not offer is refused with a 400, and the User keeps the Template it had (BUG-003783)
func TestStepEditTemplate_Post_RejectsTemplateNotOffered(t *testing.T) {

	step := StepEditTemplate{Paths: []string{"inboxTemplate"}}

	for _, templateID := range []string{"", "not-a-template"} {

		user := model.NewUser()
		user.InboxTemplate = "user-inbox"

		request := newEditTemplatePost("/@me/edit-template", url.Values{"inboxTemplate": {templateID}})
		builder := newEditTemplateBuilder(&user, request)
		result := applyBehavior(step.Post(builder, io.Discard))

		require.True(t, result.Halt, "templateID: %q", templateID)
		require.Error(t, result.Error, "templateID: %q", templateID)
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(result.Error), "templateID: %q", templateID)
		require.Equal(t, "user-inbox", user.InboxTemplate, "templateID: %q", templateID)
	}
}

// TestStepEditTemplate_Post_IgnoresQueryString verifies that the step reads the posted form
// body only, so a crafted link cannot supply a Template (BUG-006019)
func TestStepEditTemplate_Post_IgnoresQueryString(t *testing.T) {

	const fromQuery = "template-from-query"

	user := model.NewUser()
	request := newEditTemplatePost("/@me/edit-template?inboxTemplate="+fromQuery, url.Values{})
	builder := newEditTemplateBuilder(&user, request)

	step := StepEditTemplate{Paths: []string{"inboxTemplate"}}
	result := applyBehavior(step.Post(builder, io.Discard))

	require.Error(t, result.Error)
	secretcheck.RequireAbsent(t, result.Error, fromQuery)
}

// newEditTemplateBuilder returns an Outbox builder for the provided request,
// backed by a Template service that offers no Templates
func newEditTemplateBuilder(user *model.User, request *http.Request) Outbox {

	templateService := service.NewTemplate(service.Filesystem{}, nil, nil, nil, nil, nil, nil)

	return Outbox{
		_user: user,
		CommonWithTemplate: CommonWithTemplate{
			_template: model.NewTemplate("user-outbox", nil),
			Common: Common{
				_factory: stubTemplateFactory{template: templateService},
				_request: request,
			},
		},
	}
}

// newEditTemplatePost returns a form POST of the provided values to the provided target
func newEditTemplatePost(target string, values url.Values) *http.Request {
	request := httptest.NewRequest(http.MethodPost, target, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}
