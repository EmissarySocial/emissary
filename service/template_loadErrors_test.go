package service

import (
	"fmt"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/EmissarySocial/emissary/tools/set"
	"github.com/benpate/derp"
	"github.com/benpate/derp/reporters"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
)

// TestTemplateLoad_ErrorsNameFoldersWithoutCredentials requires that a template location that
// fails to load is reported by its label, and never with the keys in its folder map
func TestTemplateLoad_ErrorsNameFoldersWithoutCredentials(t *testing.T) {

	reporter := &capturingReporter{}
	derp.SetReporters(reporter)
	t.Cleanup(func() { derp.SetReporters(reporters.JSON{}) })

	// An adapter that does not exist fails at "Getting filesystem adapter"
	unknownAdapter := mapof.String{
		"adapter":   "BOGUS",
		"location":  "templates",
		"secretKey": "SECRET-KEY-OF-AN-UNKNOWN-ADAPTER",
	}

	// An S3 location that refuses the connection fails at "Reading directory"
	refusedS3 := mapof.String{
		"adapter":   "S3",
		"location":  "http://127.0.0.1:1",
		"accessKey": "ACCESS-KEY-OF-A-REFUSED-S3",
		"secretKey": "SECRET-KEY-OF-A-REFUSED-S3",
		"token":     "SESSION-TOKEN-OF-A-REFUSED-S3",
		"region":    "us-east-1",
		"bucket":    "templates",
		"path":      "/",
	}

	theme := NewTheme(nil, nil, nil)
	templateService := &Template{
		templates:    make(set.Map[model.Template]),
		locations:    sliceof.Object[mapof.String]{unknownAdapter, refusedS3},
		themeService: &theme,
	}

	// Load as Refresh does, holding the reload lock
	templateService.reloadLock.Lock()
	templateService.loadTemplates(false)
	templateService.reloadLock.Unlock()

	// Keep only the load's own reports, since other tests may report through the same plugins
	reported := make([]error, 0, 2)

	reporter.lock.Lock()
	for _, err := range reporter.errors {
		if derp.Location(err) == "service.Template.loadTemplates" {
			reported = append(reported, err)
		}
	}
	reporter.lock.Unlock()

	require.Len(t, reported, 2, "one report for each location that failed")

	// RULE: No secret from either folder map reaches any report
	for _, err := range reported {
		secretcheck.RequireAbsent(t, err, unknownAdapter["secretKey"])
		secretcheck.RequireAbsent(t, err, refusedS3["accessKey"])
		secretcheck.RequireAbsent(t, err, refusedS3["secretKey"])
		secretcheck.RequireAbsent(t, err, refusedS3["token"])
	}

	// Each report names its folder by the label
	require.Contains(t, fmt.Sprint(derp.Details(reported[0])), "BOGUS templates")
	require.Contains(t, fmt.Sprint(derp.Details(reported[1])), "S3 http://127.0.0.1:1")
}
