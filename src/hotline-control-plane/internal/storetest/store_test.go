package storetest_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/storetest"
)

func TestStoreTest(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Store In Memory Suite")
}

var _ = Describe("The store in memory", func() {
	storetest.KeepsAccounts(func() accounts.Store { return storetest.NewStore() })
})
