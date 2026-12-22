package opampserver_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestOpampserver(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "OpAMP Server Suite")
}
