package logfields_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestLogfields(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Logfields Suite")
}
