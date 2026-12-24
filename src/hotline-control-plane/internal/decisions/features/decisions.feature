Feature: The control plane still follows the decision log
  Each file in docs/decisions ends with a Confirmation line, which says how to
  check that the code still follows that decision. Each scenario here is such a
  check of the control plane and its browser app, named after its file, so a
  pull request that goes back on a decision fails here. The proxy's checks, and
  those of what belongs to neither program, are in
  src/hotline-proxy/internal/proxy/features/decisions.feature
  (tripwires decision 3).

  A file is named by its path from the repository's root.

  Scenario: control-plane. The API code is made from its file and uses the standard library alone
    Then the file .github/workflows/control-plane.yml holds "make api-code"
    And the file .github/workflows/control-plane.yml holds ".github/scripts/check-api-imports.sh"
    And the file .github/workflows/control-plane.yml holds ".github/scripts/check-api-rules.sh"

  Scenario: control-plane. The schema is changed by a command, and CI checks who imports whom
    Then the file .github/workflows/control-plane.yml holds "make test-postgres"
    And the file src/hotline-control-plane/cmd/main.go holds "return migrate(ctx, store, logger)"
    And the file src/hotline-control-plane/internal/postgres/schema.go holds "goose.NewProvider"
    And the file .github/workflows/control-plane.yml holds "package arrows of the control plane"

  Scenario: control-plane. Passwords are hashed with Argon2id, and logs go to OpenTelemetry too
    Then the file src/hotline-control-plane/internal/accounts/password.go holds "argon2.IDKey"
    And the file src/hotline-control-plane/internal/adminapi/login.go holds "__Host-hotline-session"
    And the file src/hotline-control-plane/cmd/logs.go holds "slog.NewMultiHandler"

  Scenario: control-plane. The API file states who may call what, and users join with one-time tokens
    Then the file src/hotline-control-plane/internal/adminapi/openapi.yaml holds "security: [{ session: [admin], organization: [] }]"
    And the file src/hotline-control-plane/internal/adminapi/safety_test.go holds "operationsOfFile()"
    And the file src/hotline-control-plane/internal/accounts/invitation.go holds "linkLife = 24 * time.Hour"

  Scenario: control-plane. A call names its organization in a header, and an API key says it itself
    Then the file src/hotline-control-plane/internal/adminapi/openapi.yaml holds "name: X-Org"
    And the file src/hotline-control-plane/internal/adminapi/login.go holds "X-Org"
    And the file src/hotline-control-plane-app/src/api.ts holds "X-Org"

  Scenario: control-plane. A proxy that asks about an ID gets an answer
    Then the file src/hotline-control-plane/internal/opampserver/asking.go holds "io.github.hotlinehq.integrations"

  Scenario: control-plane. The number of proxies in each state goes to the collector
    Then the file src/hotline-control-plane/cmd/metrics.go holds "hotline.control_plane.proxies"
    And the file src/hotline-control-plane/internal/postgres/proxies.go holds "GROUP BY organization_id, state"

  Scenario: control-plane. Users log in with Google, which is believed only for its own emails
    Then the file src/hotline-control-plane/cmd/main.go holds "google-client-file"
    And the file src/hotline-control-plane/internal/openid/openid.go holds "github.com/coreos/go-oidc/v3/oidc"
    And the file src/hotline-control-plane/internal/googlelogin/googlelogin.go holds "@gmail.com"
    And the file src/hotline-control-plane/internal/postgres/schema/00001_accounts.sql holds "google_id text"

  Scenario: control-plane. A proxy token is known by its start, and only its hash is stored
    Then the file src/hotline-control-plane/internal/proxies/token.go holds "hotline_proxy_"
    And the file src/hotline-control-plane/internal/postgres/schema/00001_accounts.sql holds "secret_hash bytea"

  Scenario: control-plane. Proxies connect over OpAMP on a port of their own, and deleted tokens are looked for
    Then the file src/hotline-control-plane/cmd/main.go holds "127.0.0.1:4320"
    And the file src/hotline-control-plane/cmd/main.go holds "proxiesFollowEvery = 5 * time.Second"
    And the file src/hotline-control-plane/internal/opampserver/opampserver.go holds "github.com/open-telemetry/opamp-go/server"

  Scenario: control-plane. A proxy config is checked with the proxy's own rules, and holds no secrets
    Then the file src/hotline-control-plane/internal/proxyconfigs/settings.go holds "proxyconfig.ValidateWithoutMachine"
    And the file src/hotline-control-plane/internal/proxyconfigs/settings.go holds "the value of a header may be a secret"
    And the file src/hotline-control-plane/internal/adminapi/openapi.yaml holds "/api/v1/proxy-configs/{proxyConfigId}/versions"

  Scenario: control-plane. The image is one Go program, and its SBOM names the browser app's libraries
    Then the file src/hotline-control-plane/Dockerfile holds "FROM gcr.io/distroless/static-debian13:nonroot@sha256:"
    And the file .github/workflows/control-plane-image-build.yml holds "check-image-sbom.sh hotline-control-plane.tar pkg:golang/github.com/jackc/pgx pkg:npm/react@"
    And the file .github/workflows/control-plane-image-release.yml holds ".github/scripts/smoke-control-plane-image.sh"

  Scenario: control-plane. An organization's secrets are encrypted by us, with a key that is not in the database
    Then the file src/hotline-control-plane/internal/secrets/secrets.go holds "cipher.NewGCM"
    And the file src/hotline-control-plane/cmd/main.go holds "change-secrets-key"
    And the file src/hotline-control-plane/internal/postgres/schema/00001_accounts.sql holds "encrypted bytea NOT NULL"

  Scenario: control-plane. An organization's own login service opens that organization alone
    Then the file src/hotline-control-plane/internal/postgres/schema/00001_accounts.sql holds "CREATE TABLE login_services"
    And the file src/hotline-control-plane/internal/postgres/schema/00001_accounts.sql holds "CREATE TABLE recovery_codes"
    And the file src/hotline-control-plane/internal/accounts/sessionkey.go holds "func (c Caller) Opens("
    And the file src/hotline-control-plane/cmd/main.go holds "loginservice.New(users, secrets.New("
    And the file src/hotline-control-plane/cmd/main.go holds "specfetch.PublicOnly()"
    And the file src/hotline-control-plane/internal/adminapi/openapi.yaml holds "/api/v1/login-services/{loginName}/recovery-session"
