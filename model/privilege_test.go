package model

import (
	"testing"

	"github.com/benpate/rosetta/schema"
)

// TestPrivilegeSchema returns the rosetta schema that describes a TestPrivilege
func TestPrivilegeSchema(t *testing.T) {

	privilege := NewPrivilege()
	s := schema.New(PrivilegeSchema())

	table := []tableTestItem{
		{"privilegeId", "123456781234567812345678", nil},
		{"circleId", "222222222222222222222222", nil},
		{"remotePersonId", "REMOTE-PERSON", nil},
		{"remoteProductId", "REMOTE-PRODUCT", nil},
		{"remotePurchaseId", "REMOTE-PURCHASE", nil},
		{"identifierType", IdentifierTypeEmail, nil},
		{"identifierValue", "person@example.com", nil},
	}

	tableTest_Schema(t, &s, &privilege, table)
}

// A form cannot choose who owns a Privilege, or which Identity it belongs to.
func TestPrivilegeSchema_OwnerIsNotWritable(t *testing.T) {

	privilege := NewPrivilege()
	s := schema.New(PrivilegeSchema())

	for _, path := range []string{"userId", "identityId"} {

		if err := s.Set(&privilege, path, "111111111111111111111111"); err == nil {
			t.Errorf("%s must not be writable through the schema", path)
		}
	}

	if !privilege.UserID.IsZero() || !privilege.IdentityID.IsZero() {
		t.Error("the Privilege's owner must be unchanged")
	}
}
