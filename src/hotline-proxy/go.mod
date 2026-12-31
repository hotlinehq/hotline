module hotline-proxy

go 1.27.4

require (
	github.com/cucumber/godog v0.16.0
	github.com/gorilla/websocket v1.5.3
	github.com/jpgomesr/netchaos v0.0.0-20261214131506-244a13c8b730
	github.com/onsi/ginkgo/v2 v2.41.1
	github.com/onsi/gomega v1.47.7
	github.com/open-telemetry/opamp-go v0.26.0
	github.com/refraction-networking/utls v1.8.2
	go.opentelemetry.io/contrib/instrumentation/runtime v0.73.0
	go.opentelemetry.io/otel v1.48.0
	go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp v1.48.0
	go.opentelemetry.io/otel/log v1.48.0
	go.opentelemetry.io/otel/metric v1.48.0
	go.opentelemetry.io/otel/sdk v1.48.0
	go.opentelemetry.io/otel/sdk/metric v1.48.0
	go.opentelemetry.io/otel/trace v1.48.0
	go.opentelemetry.io/proto/slim/otlp v1.12.0
	go.yaml.in/yaml/v3 v3.0.6
	golang.org/x/net v0.65.0
	golang.org/x/sync v0.25.0
	golang.org/x/sys v0.51.0
	google.golang.org/protobuf v1.36.12
	hotline-proxy-config v0.0.0
	hotline-spec v0.0.0
	hotline-testkit v0.0.0
)

require (
	github.com/Masterminds/semver/v3 v3.5.0 // indirect
	github.com/andybalholm/brotli v1.3.0 // indirect
	github.com/cenkalti/backoff/v4 v4.3.0 // indirect
	github.com/cenkalti/backoff/v7 v7.1.5 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/cucumber/gherkin/go/v42 v42.0.1 // indirect
	github.com/cucumber/messages/go/v34 v34.2.1 // indirect
	github.com/dlclark/regexp2 v1.11.4 // indirect
	github.com/elastic/proxy-connect-dialer-go v0.1.1 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/go-task/slim-sprig/v3 v3.0.0 // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	github.com/google/pprof v0.0.0-20261230204839-d7239a2d8d7f // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/hashicorp/go-immutable-radix v1.3.1 // indirect
	github.com/hashicorp/go-memdb v1.3.5 // indirect
	github.com/hashicorp/golang-lru v1.0.2 // indirect
	github.com/klauspost/compress v1.21.0 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	github.com/speakeasy-api/jsonpath v0.7.1 // indirect
	github.com/spf13/pflag v1.1.0 // indirect
	github.com/stretchr/testify v1.12.1 // indirect
	github.com/tidwall/gjson v1.22.3 // indirect
	github.com/tidwall/sjson v1.2.14 // indirect
	go.opentelemetry.io/auto/sdk v1.2.2 // indirect
	go.opentelemetry.io/otel/metric/x v0.70.0 // indirect
	golang.org/x/crypto v0.62.0 // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/tools v0.54.0 // indirect
)

replace github.com/santhosh-tekuri/jsonschema/v6 => github.com/petercipov/jsonschema/v6 v6.0.0-20261206122544-f63d32e141d3

replace github.com/jpgomesr/netchaos => github.com/petercipov/netchaos v0.0.0-20261214131506-244a13c8b730

replace (
	hotline-proxy-config => ../hotline-proxy-config
	hotline-spec => ../hotline-spec
	hotline-testkit => ../hotline-testkit
)
