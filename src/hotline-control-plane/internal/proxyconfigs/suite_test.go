package proxyconfigs_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestProxyConfigs(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Proxy Configs Suite")
}
