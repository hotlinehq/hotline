package browserapp_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestBrowserapp(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Browser App Suite")
}
