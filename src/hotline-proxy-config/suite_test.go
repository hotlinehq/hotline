package proxyconfig_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestProxyconfig(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Proxyconfig Suite")
}
