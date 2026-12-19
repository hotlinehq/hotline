package callmetrics_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestCallmetrics(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Callmetrics Suite")
}
