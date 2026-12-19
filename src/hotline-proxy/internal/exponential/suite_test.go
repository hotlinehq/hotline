package exponential_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestExponential(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Exponential Suite")
}
