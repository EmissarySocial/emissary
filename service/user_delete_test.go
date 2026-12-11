package service

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// userDeleteExceptions names each model with a userId field that User.Delete reaches some other way, and why
var userDeleteExceptions = map[string]string{
	"CollectionItem": "deleted with its Collection",
	"ImportItem":     "deleted with its Import",
	"PersonLink":     "a byline: cleared on Streams (Stream.attributedTo), kept in other Users' Followers and Notifications",
	"RuleSummary":    "a projection of Rule, not a stored record",
}

// TestUser_DeleteReachesEveryUserIDModel fails when a model gains a userId field that no deletion step handles
func TestUser_DeleteReachesEveryUserIDModel(t *testing.T) {

	modelTypes, userIDTypes := scanModelUserIDs(t)
	require.NotEmpty(t, userIDTypes, "the scan found no userId fields, so it is broken")
	t.Logf("models with a userId field: %v", userIDTypes)

	// Collect every model that a deletion step names
	service := User{}
	handled := map[string]bool{}

	for _, record := range slices.Concat(service.ownedRecords(), service.deletedUserRecords(&model.User{})) {

		typeName, _, _ := strings.Cut(record.name, ".")

		// RULE: A step names a real model, so a renamed model cannot leave a stale step behind
		require.True(t, modelTypes[typeName], "step %q names no model type", record.name)
		handled[typeName] = true
	}

	// Every model with a userId is handled by a step or listed as an exception
	for _, typeName := range userIDTypes {
		_, excepted := userDeleteExceptions[typeName]
		require.True(t, handled[typeName] || excepted, "model.%s has a userId field, but no step in user_delete.go removes it", typeName)
	}

	// RULE: An exception is not also a step, and still names a model with a userId
	for typeName := range userDeleteExceptions {
		require.False(t, handled[typeName], "model.%s is both a step and an exception", typeName)
		require.Contains(t, userIDTypes, typeName, "exception %q no longer has a userId field", typeName)
	}
}

// TestUser_OwnedRecordsOrder pins the orderings that User.Delete depends on
func TestUser_OwnedRecordsOrder(t *testing.T) {

	service := User{}
	names := recordNames(service.ownedRecords())

	// Access for apps and devices ends before anything else is touched
	require.Equal(t, []string{"OAuthUserToken", "PushSubscription"}, names[:2])

	// Deleting an imported Rule writes a RuleSuppression, so suppressions are cleared after Rules
	require.Greater(t, slices.Index(names, "RuleSuppression"), slices.Index(names, "Rule"))

	// No step runs twice
	require.Len(t, names, len(uniqueNames(names)))

	// Streams are cleared of the User's ID only after the profile's own Streams are deleted
	deleted := recordNames(service.deletedUserRecords(&model.User{}))
	require.Greater(t, slices.Index(deleted, "Stream.attributedTo"), slices.Index(deleted, "Stream"))
}

// TestUser_DeleteOwnedRecords_RefusesZeroUserID confirms that the zero UserID, which names the domain tier, deletes nothing
func TestUser_DeleteOwnedRecords_RefusesZeroUserID(t *testing.T) {

	service := User{}
	err := service.DeleteOwnedRecords(nil, primitive.NilObjectID, "test")

	require.Error(t, err)
	require.Equal(t, 500, derp.ErrorCode(err))
}

// TestUser_RecordStepsAreComplete confirms that every step has a name and a remove function
func TestUser_RecordStepsAreComplete(t *testing.T) {

	service := User{}

	for _, record := range slices.Concat(service.ownedRecords(), service.deletedUserRecords(&model.User{})) {
		require.NotEmpty(t, record.name)
		require.NotNil(t, record.remove, record.name)
	}
}

// recordNames returns the name of each step, in order
func recordNames(records []ownedRecord) []string {

	result := make([]string, 0, len(records))

	for _, record := range records {
		result = append(result, record.name)
	}

	return result
}

// uniqueNames returns the distinct names, in order of first appearance
func uniqueNames(names []string) []string {

	result := make([]string, 0, len(names))

	for _, name := range names {
		if !slices.Contains(result, name) {
			result = append(result, name)
		}
	}

	return result
}

// scanModelUserIDs parses the model package and returns every struct type it declares, and the sorted
// names of those with a field stored as "userId"
func scanModelUserIDs(t *testing.T) (map[string]bool, []string) {

	t.Helper()

	filenames, err := filepath.Glob("../model/*.go")
	require.NoError(t, err)

	fileSet := token.NewFileSet()
	modelTypes := map[string]bool{}
	userIDTypes := make([]string, 0)

	for _, filename := range filenames {

		if strings.HasSuffix(filename, "_test.go") {
			continue
		}

		file, err := parser.ParseFile(fileSet, filename, nil, 0)
		require.NoError(t, err)

		for _, declaration := range file.Decls {

			general, ok := declaration.(*ast.GenDecl)

			if !ok {
				continue
			}

			for _, spec := range general.Specs {

				typeSpec, ok := spec.(*ast.TypeSpec)

				if !ok {
					continue
				}

				structType, ok := typeSpec.Type.(*ast.StructType)

				if !ok {
					continue
				}

				modelTypes[typeSpec.Name.Name] = true

				if structHasUserID(structType) {
					userIDTypes = append(userIDTypes, typeSpec.Name.Name)
				}
			}
		}
	}

	slices.Sort(userIDTypes)
	return modelTypes, userIDTypes
}

// structHasUserID returns TRUE if any field of the struct is stored under the bson name "userId"
func structHasUserID(structType *ast.StructType) bool {

	for _, field := range structType.Fields.List {

		if field.Tag == nil {
			continue
		}

		tag, err := strconv.Unquote(field.Tag.Value)

		if err != nil {
			continue
		}

		bsonName, _, _ := strings.Cut(reflect.StructTag(tag).Get("bson"), ",")

		if bsonName == "userId" {
			return true
		}
	}

	return false
}
