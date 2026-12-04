package panics_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestPanics(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Panics Suite")
}
