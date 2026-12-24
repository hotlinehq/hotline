package inmemory_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/storetest"
)

func TestInMemory(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "In Memory Suite")
}

var _ = Describe("The store in memory", func() {
	empty := func() accounts.Store { return inmemory.New() }
	storetest.KeepsAccounts(empty)
	storetest.KeepsLogins(empty)
	storetest.KeepsMembers(empty)
	storetest.KeepsLinks(empty)
	storetest.KeepsLoginServices(empty)
	both := func() storetest.AccountsAndProxies { return inmemory.New() }
	storetest.KeepsProxyTokens(both)
	storetest.KeepsProxies(both)
	shops := func() storetest.AccountsAndIntegrations { return inmemory.New() }
	storetest.KeepsAPIs(shops)
	storetest.KeepsIntegrations(shops)
	storetest.KeepsProxyConfigs(func() storetest.AccountsAndProxyConfigs { return inmemory.New() })
	storetest.KeepsAPIKeys(func() storetest.AccountsAndAPIKeys { return inmemory.New() })
	storetest.KeepsSecrets(func() storetest.AccountsAndSecrets { return inmemory.New() })
	storetest.KeepsSpecs(func() storetest.AccountsAndSpecs { return inmemory.New() })
})
