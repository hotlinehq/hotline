package otlpmemory_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestOTLPMemory(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "OTLP Memory Suite")
}
