package openid_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestOpenID(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "OpenID Suite")
}
