package observabilitysource_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestObservabilitySource(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Observability Source Suite")
}
