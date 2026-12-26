package backendapis_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestBackendAPIs(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Backend APIs Suite")
}
