package apikeys_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestAPIKeys(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "API Keys Suite")
}
