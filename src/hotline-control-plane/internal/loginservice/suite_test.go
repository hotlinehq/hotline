package loginservice_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestLoginService(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Login Service Suite")
}
