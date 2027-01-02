package openbao_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestOpenBao(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "OpenBao Suite")
}
