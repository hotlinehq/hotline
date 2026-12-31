module hotline-spec

go 1.27.4

require (
	github.com/onsi/ginkgo/v2 v2.41.1
	github.com/onsi/gomega v1.47.7
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	github.com/speakeasy-api/jsonpath v0.7.1
	go.yaml.in/yaml/v3 v3.0.6
	hotline-testkit v0.0.0
)

require (
	github.com/Masterminds/semver/v3 v3.5.0 // indirect
	github.com/dlclark/regexp2 v1.11.4 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-task/slim-sprig/v3 v3.0.0 // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	github.com/google/pprof v0.0.0-20261230204839-d7239a2d8d7f // indirect
	github.com/tidwall/gjson v1.22.3 // indirect
	github.com/tidwall/sjson v1.2.14 // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/tools v0.54.0 // indirect
)

replace github.com/santhosh-tekuri/jsonschema/v6 => github.com/petercipov/jsonschema/v6 v6.0.0-20261206122544-f63d32e141d3

replace hotline-testkit => ../hotline-testkit
