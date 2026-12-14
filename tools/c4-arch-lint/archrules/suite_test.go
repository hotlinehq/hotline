package archrules_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestArchrules(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Archrules Suite")
}
