package service

import (
	"slices"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newTestPurchase returns a Privilege bought through the provided Product
func newTestPurchase(productID primitive.ObjectID, purchaseID string) model.Privilege {

	privilege := model.NewPrivilege()
	privilege.ProductID = productID
	privilege.RemotePurchaseID = purchaseID

	return privilege
}

// Purchases are counted under the Product they were bought through.
func TestCountPurchasesByProduct_CountsEachProduct(t *testing.T) {

	monthly := primitive.NewObjectID()
	yearly := primitive.NewObjectID()

	privileges := []model.Privilege{
		newTestPurchase(monthly, "sub_1"),
		newTestPurchase(monthly, "sub_2"),
		newTestPurchase(yearly, "sub_3"),
	}

	result := countPurchasesByProduct(slices.Values(privileges))

	require.Equal(t, map[primitive.ObjectID]int{monthly: 2, yearly: 1}, result)
}

// A membership granted by hand, with or without a Product, is not a purchase.
func TestCountPurchasesByProduct_SkipsMemberships(t *testing.T) {

	productID := primitive.NewObjectID()

	privileges := []model.Privilege{
		model.NewPrivilege(),
		newTestPurchase(productID, ""),
	}

	result := countPurchasesByProduct(slices.Values(privileges))

	require.Empty(t, result)
}

// A purchase that names no Product cannot be matched to a checkbox, so it is not counted.
func TestCountPurchasesByProduct_SkipsMissingProduct(t *testing.T) {

	privileges := []model.Privilege{
		newTestPurchase(primitive.NilObjectID, "sub_1"),
	}

	result := countPurchasesByProduct(slices.Values(privileges))

	require.Empty(t, result)
}

// An empty Circle has no purchases.
func TestCountPurchasesByProduct_Empty(t *testing.T) {

	result := countPurchasesByProduct(slices.Values([]model.Privilege{}))

	require.NotNil(t, result)
	require.Empty(t, result)
}
