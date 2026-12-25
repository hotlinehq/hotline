package grafanacloud_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestGrafanaCloud(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Grafana Cloud Suite")
}
