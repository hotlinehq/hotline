package tricky_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestTricky(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Tricky Suite")
}
