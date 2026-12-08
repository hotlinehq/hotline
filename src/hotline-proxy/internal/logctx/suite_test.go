package logctx_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestLogctx(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Logctx Suite")
}
