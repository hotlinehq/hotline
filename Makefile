.SILENT:

# image builds the Linux programs, then the Docker image from them, for both
# platforms (the image compiles nothing itself).
image:
	for arch in amd64 arm64; do \
		mkdir -p dist/image/linux_$$arch; \
		(cd src/hotline-proxy && CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "-s -w" -o ../../dist/image/linux_$$arch/hotline-proxy ./cmd) || exit 1; \
	done
	docker buildx build -f src/hotline-proxy/Dockerfile --platform linux/amd64,linux/arm64 -t hotline-proxy .

# image-control-plane builds the control plane's Docker image for both
# platforms, from what control-plane-image-files makes, as CI does: the program
# for each platform with the browser app inside, and the package.json of every
# library in the app, so the image's SBOM names them
# (docs/control-plane-docker-image.md).
.PHONY: image-control-plane control-plane-image-files
image-control-plane: control-plane-image-files
	docker buildx build -f src/hotline-control-plane/Dockerfile --platform linux/amd64,linux/arm64 -t hotline-control-plane .

control-plane-image-files: app
	rm -rf dist/image/app-libraries
	mkdir -p dist/image/app-libraries
	# In steps, not in one pipe, which would hide that one of them failed.
	cd src/hotline-control-plane-app && npm ls --omit dev --all --parseable > ../../dist/app-libraries.txt
	cd src/hotline-control-plane-app && sed -n "s#^$$PWD/\(node_modules/.*\)#\1/package.json#p" ../../dist/app-libraries.txt > ../../dist/app-libraries.files
	tar --create --file dist/app-libraries.tar --directory src/hotline-control-plane-app --files-from dist/app-libraries.files
	tar --extract --file dist/app-libraries.tar --directory dist/image/app-libraries
	test -f dist/image/app-libraries/node_modules/react/package.json
	for arch in amd64 arm64; do \
		mkdir -p dist/image/linux_$$arch; \
		(cd src/hotline-control-plane && CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "-s -w" -o ../../dist/image/linux_$$arch/hotline-control-plane ./cmd) || exit 1; \
	done

# postgres starts the PostgreSQL 19 that the control plane's tests need, in
# Docker, on port 54318 (Peter, 2026-12-22). It keeps nothing:
# "docker stop hotline-test-postgres" ends it and its data. CI starts the same
# one as a service of the workflow.
.PHONY: postgres
postgres:
	docker run --detach --rm --name hotline-test-postgres -p 127.0.0.1:54318:5432 \
		-e POSTGRES_HOST_AUTH_METHOD=trust ghcr.io/hotlinehq/mirror/postgres:19 -c fsync=off

# test-postgres runs the tests of the control plane's PostgreSQL adapter, and
# of its program with a real database, on the server of "make postgres". They
# are a suite of their own: no other test needs a database (Peter,
# 2026-12-22). Their coverage is added to that of "make test-control-plane", so
# "make cover-control-plane" needs both, with "make test-control-plane" first.
.PHONY: test-postgres
test-postgres:
	rm -rf postgres-cover
	mkdir -p postgres-cover/data
	go test -tags postgres -count=1 ./src/hotline-control-plane/internal/postgres -coverprofile=./postgres-cover/adapter.out -covermode=atomic -coverpkg=./src/hotline-control-plane/...
	cd src/hotline-control-plane && go build -cover -covermode=atomic -coverpkg=./... -o ../../postgres-cover/hotline-control-plane ./cmd
	# The tests connect a real proxy, whose own code they do not measure.
	cd src/hotline-proxy && go build -o ../../postgres-cover/hotline-proxy ./cmd
	HOTLINE_PROXY=$(CURDIR)/postgres-cover/hotline-proxy HOTLINE_CONTROL_PLANE=$(CURDIR)/postgres-cover/hotline-control-plane GOCOVERDIR=$(CURDIR)/postgres-cover/data \
		go test -tags e2e,postgres -count=1 -run TestEndToEnd ./src/hotline-control-plane/cmd/
	go tool covdata textfmt -i=postgres-cover/data -o postgres-cover/program.out
	test ! -f cover-control-plane.out || tail -q -n +2 postgres-cover/adapter.out postgres-cover/program.out >> cover-control-plane.out

# openbao starts a real OpenBao in Docker, on port 58200, for "make
# test-openbao". It keeps nothing: "docker stop hotline-test-openbao" ends it
# and its data. Its root token is "root", so it is for tests only.
.PHONY: openbao test-openbao
openbao:
	docker run --detach --rm --name hotline-test-openbao -p 127.0.0.1:58200:8200 \
		--add-host host.docker.internal:host-gateway ghcr.io/openbao/openbao:2.7.4 \
		server -dev -dev-tls -dev-root-token-id=root -dev-listen-address=0.0.0.0:8200 -dev-no-store-token

# test-openbao runs the tests of the proxy's OpenBao adapter against the
# OpenBao of "make openbao". The other tests use a stand-in, so these say
# whether a real one works as the stand-in does. They add no coverage.
test-openbao:
	for try in $$(seq 30); do curl -ks https://127.0.0.1:58200/v1/sys/health > /dev/null && break; sleep 1; done
	HOTLINE_OPENBAO_SEES_US_AT=host.docker.internal go test -tags openbao -count=1 ./src/hotline-proxy/internal/openbao/

# app builds the control plane's browser app, which "go build" then puts in
# its program. A program built without it has the API and no app.
.PHONY: app app-demo app-test
app:
	cd src/hotline-control-plane-app && npm ci --no-fund --no-audit && npm run build

# app-demo runs the control plane with everything in memory and sample
# proxies, on http://127.0.0.1:8090. To log in with Google there, give it the
# client file of Google and your email there:
#   make app-demo GOOGLE_FILE=~/.config/hotline/google.json GOOGLE_EMAIL=you@gmail.com
app-demo: app
	go run ./src/hotline-control-plane/testdata/demo \
		$(if $(GOOGLE_FILE),--google-client-file $(GOOGLE_FILE) --google-email '$(GOOGLE_EMAIL)')

# app-test checks the app's code and uses it in a real browser. It needs
# Chromium: "npx playwright install chromium" in the app's folder.
app-test: app
	cd src/hotline-control-plane-app && npm run check && npm test

# check runs lint, the Go tests, the database tests and coverage, in that
# order, so a push does not break a check the repository already has
# (code-review decision 7). It needs "make postgres" running. Each step is
# its own make, so "make -j" cannot run cover before the tests. CI also
# runs app-test and checks that the files of metrics-file, api-code,
# arch-rules and lineage are up to date.
.PHONY: check
check:
	$(MAKE) lint
	$(MAKE) test
	$(MAKE) test-postgres
	$(MAKE) cover

# test needs no database; "make test-postgres" has the tests that do. Each
# program has its own tests and its own coverage, so CI can run only those a
# change can affect (Peter, 2026-12-24).
.PHONY: test test-proxy test-control-plane test-tools
test:
	$(MAKE) test-proxy
	$(MAKE) test-control-plane
	$(MAKE) test-tools

# test-proxy tests the proxy, and the modules that belong to it.
test-proxy:
	rm -f cover-proxy.out .metrics/received.jsonl
	mkdir -p .metrics
	# No test runs with the race detector, which made CI too slow (Peter,
	# 2026-11-11).
	# The feature tests also write down every metric they receive, for make
	# metrics-file.
	HOTLINE_RECEIVED_METRICS=$(CURDIR)/.metrics/received.jsonl \
		go test -count=1 ./src/hotline-proxy/... ./src/hotline-proxy-config/... ./src/hotline-spec/... ./src/hotline-testkit/... -coverprofile=./cover-proxy.out -covermode=atomic \
		-coverpkg=./src/hotline-proxy/...,./src/hotline-proxy-config/...,./src/hotline-spec/...,./src/hotline-testkit/...
	$(MAKE) e2e-proxy
	tail -n +2 e2e-cover/proxy.out >> cover-proxy.out

# test-control-plane tests the control plane and the spec converter, which it
# uses.
test-control-plane:
	rm -f cover-control-plane.out
	go test -count=1 ./src/hotline-control-plane/... -coverprofile=./cover-control-plane.out -covermode=atomic -coverpkg=./src/hotline-control-plane/...
	go test -count=1 ./src/hotline-spec-convert/... -coverprofile=./spec-convert-cover.out -covermode=atomic -coverpkg=./src/hotline-spec-convert/...
	tail -n +2 spec-convert-cover.out >> cover-control-plane.out
	$(MAKE) e2e-control-plane
	tail -n +2 e2e-cover/control-plane.out >> cover-control-plane.out

# test-tools tests what belongs to neither: our tools, the examples, the load
# test, and the metrics packages, which measure all metrics code, as
# digestcompare also covers tdigest and ddsketch.
test-tools:
	go test -count=1 ./src/hotline/... -coverprofile=./cover-tools.out -covermode=atomic -coverpkg=./src/hotline/...
	go test -count=1 ./examples/aws-shop/... ./tools/aws-openapi/... ./tools/stripe-openapi/... \
		./tools/c4-arch-lint/... ./tools/go-lineage/... ./tools/metrics-registry/... ./load/...

# e2e-proxy runs the @e2e scenarios against the built hotline-proxy program,
# and e2e-control-plane the tests of the built hotline-control-plane program.
# The programs are built to record coverage, which lands in e2e-cover/.
.PHONY: e2e e2e-proxy e2e-control-plane
e2e: e2e-proxy e2e-control-plane

e2e-proxy:
	rm -rf e2e-cover/proxy
	mkdir -p e2e-cover/proxy
	cd src/hotline-proxy && go build -cover -covermode=atomic -coverpkg=./...,hotline-proxy-config/...,hotline-spec/... -o ../../e2e-cover/hotline-proxy ./cmd
	HOTLINE_PROXY=$(CURDIR)/e2e-cover/hotline-proxy GOCOVERDIR=$(CURDIR)/e2e-cover/proxy \
		go test -tags e2e -count=1 -run TestEndToEnd ./src/hotline-proxy/internal/proxy/
	go tool covdata textfmt -i=e2e-cover/proxy -o e2e-cover/proxy.out

e2e-control-plane:
	rm -rf e2e-cover/control-plane
	mkdir -p e2e-cover/control-plane
	cd src/hotline-control-plane && go build -cover -covermode=atomic -coverpkg=./... -o ../../e2e-cover/hotline-control-plane ./cmd
	HOTLINE_CONTROL_PLANE=$(CURDIR)/e2e-cover/hotline-control-plane GOCOVERDIR=$(CURDIR)/e2e-cover/control-plane \
		go test -tags e2e -count=1 -run TestEndToEnd ./src/hotline-control-plane/cmd/
	go tool covdata textfmt -i=e2e-cover/control-plane -o e2e-cover/control-plane.out

# load builds the proxy and k6 (make k6) and runs the load test: the fakes,
# the proxy and k6, each call shape at its rates, three repeats
# each, one folder load/results/run-NNN per line below. The proxy is built
# as it ships; the runner turns on its profile pages (telemetry.pprof) so the
# lines marked -profile can also save a
# processor and a memory profile. Every line gives the exporter a disk
# queue, as the proxy runs with one (Peter, 2026-11-27). See load/README.md.
#
# The lines come in three parts of about 30 minutes each, so the workflow
# runs each part as a job of its own and none comes near its time limit
# (Peter, 2026-12-02): load-small, the small call at each rate with the long
# and the outage lines; load-bodies, the bigger, streamed and uploaded
# bodies; load-live, the WebSocket sessions. make load runs all three in turn.
.PHONY: load load-proxy load-small load-bodies load-live
load: load-small load-bodies load-live

load-proxy:
	mkdir -p load/out
	cd src/hotline-proxy && go build -o ../../load/out/hotline-proxy ./cmd

load-small: k6 load-proxy
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape small-json -rate 500
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape small-json -rate 1000
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape small-json -rate 2000
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape small-json -rate 5000 -profile
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape small-json -rate 10000
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape small-json -rate 20000
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape small-json -rate 5000 -duration 120s -label long
	# A short outage of the collector: 20 seconds of 503 in the middle of
	# each 60 second repeat, at 1000 calls a second, so the memory queue
	# fills and the rest goes to disk. The table after it says what was
	# lost (nothing, it should be), the most the disk held, the longest an
	# item waited and how long the proxy took to send it all once the
	# collector was back.
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape small-json -rate 1000 -duration 60s -outage 20s -metric-interval 1s -label outage

load-bodies: k6 load-proxy
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape medium-json -rate 400
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape large-json -rate 200 -profile
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape large-json -rate 400
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape large-json -rate 500
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -shape huge-json -rate 50 -profile
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/s3/2006-03-01.openapi.yaml -shape xml -rate 500 -profile
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -more-specs specs/aws -label all-specs -shape large-json -rate 200
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -more-specs specs/aws -label all-specs -shape huge-json -rate 50
	# Streamed responses: an Anthropic answer of 100 Server-Sent Events, each
	# checked and recorded on its own, so 100 item records per call.
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/anthropic/messages/2023-06-01.openapi.yaml -shape stream-sse -rate 50
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec specs/anthropic/messages/2023-06-01.openapi.yaml -shape stream-sse -rate 100 -profile
	# Multipart uploads: an OpenAI transcription of a 300 KiB audio file,
	# read part by part as it passes, and the same with a 1 MiB prompt, the
	# text part the proxy keeps and checks.
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec $(OPENAI_AUDIO_SPEC) -shape multipart -rate 100
	go run ./load/cmd/load -disk-queue -proxy load/out/hotline-proxy -spec $(OPENAI_AUDIO_SPEC) -shape multipart-long-prompt -rate 50 -profile

load-live: k6 load-proxy
	# WebSockets: Gemini Live sessions, each sending and getting 25 messages
	# of audio a second, so 50 messages a second per session both ways.
	go run ./load/cmd/load -disk-queue -k6 $(K6) -proxy load/out/hotline-proxy -spec $(LIVE_SPEC) -shape live-plain -sessions 20
	go run ./load/cmd/load -disk-queue -k6 $(K6) -proxy load/out/hotline-proxy -spec $(LIVE_SPEC) -shape live-plain -sessions 50
	go run ./load/cmd/load -disk-queue -k6 $(K6) -proxy load/out/hotline-proxy -spec $(LIVE_SPEC) -shape live-plain -sessions 100 -profile
	go run ./load/cmd/load -disk-queue -k6 $(K6) -proxy load/out/hotline-proxy -spec $(LIVE_SPEC) -shape live-alone -sessions 50
	go run ./load/cmd/load -disk-queue -k6 $(K6) -proxy load/out/hotline-proxy -spec $(LIVE_SPEC) -shape live-context -sessions 50 -profile
	# Kraken market data sessions, each pinging 25 times a second, with a
	# pong and a book update for each ping, so 75 messages a second per
	# session both ways. The same counts as the Gemini lines, to compare.
	go run ./load/cmd/load -disk-queue -k6 $(K6) -proxy load/out/hotline-proxy -spec $(KRAKEN_SPEC) -shape kraken-plain -sessions 20
	go run ./load/cmd/load -disk-queue -k6 $(K6) -proxy load/out/hotline-proxy -spec $(KRAKEN_SPEC) -shape kraken-plain -sessions 50
	go run ./load/cmd/load -disk-queue -k6 $(K6) -proxy load/out/hotline-proxy -spec $(KRAKEN_SPEC) -shape kraken-plain -sessions 100 -profile
	go run ./load/cmd/load -disk-queue -k6 $(K6) -proxy load/out/hotline-proxy -spec $(KRAKEN_SPEC) -shape kraken-alone -sessions 50
	go run ./load/cmd/load -disk-queue -k6 $(K6) -proxy load/out/hotline-proxy -spec $(KRAKEN_SPEC) -shape kraken-context -sessions 50 -profile

LIVE_SPEC = load/live/live.openapi.yaml
KRAKEN_SPEC = specs/kraken/spot-websocket/v2.openapi.yaml

# k6 builds the k6 the load test runs: k6 K6_VERSION with load/k6ws added
# (the WebSocket sessions), built by xk6 XK6_VERSION, pinned so every run
# measures with the same k6. Stock k6 cannot pack WebSocket messages
# against earlier ones (see load/README.md).
K6 ?= load/out/k6
K6_VERSION = v1.8.3
XK6_VERSION = v1.5.1
#
# It is built again only when the code it holds has changed.
.PHONY: k6
k6: $(K6)
$(K6): load/k6ws/k6ws.go load/k6ws/go.mod load/go.mod $(wildcard load/live/*.go) load/fakes/live.go load/fakes/kraken.go
	mkdir -p load/out
	GOBIN=$(CURDIR)/load/out go install go.k6.io/xk6/cmd/xk6@$(XK6_VERSION)
	GOWORK=off load/out/xk6 build $(K6_VERSION) \
		--with github.com/hotlinehq/hotline/load/k6ws=./load/k6ws --replace hotline-load=./load --output $(K6)

# load-compare measures two builds in turn, so a fix can be judged against
# main on the same computer in the same job: BASE_PROXY is the built
# hotline-proxy of the other build (default label main; this checkout is
# labelled branch). Each shape and rate runs one repeat of main, one of the
# branch, three times over; nothing is averaged. The table at the end sets
# every repeat side by side and gives the range of change. Each line of
# LOAD_RUNS is a shape, a rate and the spec its calls are checked against.
# The three small-json lines from 5000 a second push the proxy past what it
# can handle, where some changes show and nowhere else (Peter, 2026-11-26).
# compare.txt opens with the two commits measured: CAND_COMMIT is this
# checkout (with -dirty when it has uncommitted changes), BASE_COMMIT the
# other build, which the workflow names.
BASE_LABEL ?= main
CAND_LABEL ?= branch
BASE_COMMIT ?= not given
CAND_COMMIT ?= $(shell git describe --always --dirty --abbrev=40)
SSM_SPEC = specs/aws/ssm/2014-11-06.openapi.yaml
S3_SPEC = specs/aws/s3/2006-03-01.openapi.yaml
OPENAI_AUDIO_SPEC = specs/openai/audio/2026-11-24.openapi.yaml
LOAD_RUNS = "small-json 1000 $(SSM_SPEC)" "medium-json 400 $(SSM_SPEC)" "large-json 200 $(SSM_SPEC)" \
	"large-json 500 $(SSM_SPEC)" "huge-json 50 $(SSM_SPEC)" "xml 500 $(S3_SPEC)" \
	"small-json 5000 $(SSM_SPEC)" "small-json 10000 $(SSM_SPEC)" "small-json 20000 $(SSM_SPEC)"
.PHONY: load-compare
load-compare:
	test -n "$(BASE_PROXY)" || { echo "set BASE_PROXY to the built hotline-proxy of the build to compare with"; exit 1; }
	mkdir -p load/out
	cd src/hotline-proxy && go build -o ../../load/out/hotline-proxy ./cmd
	go build -o load/out/load ./load/cmd/load
	for line in $(LOAD_RUNS); do \
		set -- $$line; \
		for i in 1 2 3; do \
			load/out/load -proxy $(BASE_PROXY) -label $(BASE_LABEL) -spec $$3 -shape $$1 -rate $$2 -repeats 1 || exit 1; \
			load/out/load -proxy load/out/hotline-proxy -label $(CAND_LABEL) -spec $$3 -shape $$1 -rate $$2 -repeats 1 || exit 1; \
		done; \
	done
	# Written to the file first, so a failed comparison fails make, not
	# only the pipe's last command.
	{ echo "measured ($(CAND_LABEL)): $(CAND_COMMIT)"; \
	  echo "compared with ($(BASE_LABEL)): $(BASE_COMMIT)"; echo; \
	  go run ./load/cmd/compare load/results; } > load/results/compare.txt; \
	status=$$?; cat load/results/compare.txt; exit $$status

clean-cache:
	go clean -testcache
	go clean -cache

# cover checks that the tests run every function of each program, from what
# "make test" and "make test-postgres" measured.
.PHONY: cover cover-proxy cover-control-plane cover-tools
cover: cover-proxy cover-control-plane cover-tools

cover-proxy cover-control-plane cover-tools: cover-%:
	test -f $@.out || { echo "$@.out not found, run 'make test-$*' first"; exit 1; }
	go tool cover -func $@.out > $@.func.txt
	-grep -v "100.0" $@.func.txt
	# On a miss, name the lines no test ran, so a line that runs only when
	# timing goes one way is easy to tell from code with no test
	# (docs/flakes.md).
	! grep -q -v "100.0" $@.func.txt || { \
		echo "lines no test ran:"; \
		awk 'NR > 1 { hits[$$1] += $$3 } END { for (b in hits) if (hits[b] == 0) print "  " b }' $@.out | sort; \
		exit 1; }

deps:
	go mod download

# arch-rules builds its files from the C4 model of the proxy's packages
# (docs/architecture/packages.c4) and their Go code (Peter, 2026-12-15): the
# .go-arch-lint.yml of src/hotline-proxy, src/hotline-spec,
# src/hotline-spec-convert and src/hotline-control-plane from the model, so the picture of who may import whom is the rule, and docs/architecture/code.c4, a LikeC4 model diff
# of where the code's imports differ from the model. It fails while that diff
# holds anything; pick the diff "code" in a view to see it. The imports come
# from go list for Linux and macOS, so one behind a build tag is not missed.
# It needs Node for LikeC4, and keeps its work files in .arch-rules/. CI runs
# it and fails when a committed file differs.
arch-rules:
	mkdir -p .arch-rules
	npx --yes likec4@1.61.1 export json --skip-layout -o .arch-rules/model.json docs/architecture >/dev/null
	cd src/hotline-proxy && GOOS=linux go list -json=ImportPath,Imports ./... ../hotline-spec/... ../hotline-spec-convert/... ../hotline-control-plane/... > ../../.arch-rules/packages.json
	cd src/hotline-proxy && GOOS=darwin go list -json=ImportPath,Imports ./... ../hotline-spec/... ../hotline-spec-convert/... ../hotline-control-plane/... >> ../../.arch-rules/packages.json
	go run ./tools/c4-arch-lint -model .arch-rules/model.json -packages .arch-rules/packages.json \
		-module src/hotline-proxy -module src/hotline-spec -module src/hotline-spec-convert -module src/hotline-control-plane -drift docs/architecture/code.c4

# lineage works out, from the proxy's Go code, where every field the proxy
# sends comes from, and writes it as OpenLineage (Peter, 2026-12-15):
# docs/architecture/data/openlineage.json, which the docs site shows. The
# rules it reads the code with are in tools/go-lineage/rules.txt. It fails
# when a source fits no group there. CI runs it and fails when the committed
# file differs.
lineage:
	go run ./tools/go-lineage -module src/hotline-proxy -rules tools/go-lineage/rules.txt -examples tools/go-lineage/examples.txt \
		-out docs/architecture/data

# metrics writes docs/architecture/data/metrics.yaml, the metrics the proxy
# sends in OpenTelemetry's registry format, which the docs site's page
# "Metrics Hotline sends" shows (Peter, 2026-12-20). Names, kinds, units
# and descriptions come from the proxy's Go code; attributes from what the
# feature tests received, which make test and metrics-received write to
# .metrics/received.jsonl. Metrics no test can make are listed by hand in
# tools/metrics-registry/untested.txt. It fails when a metric of the code
# reached no test, and CI fails when the committed file differs.
metrics: metrics-received metrics-file

metrics-received:
	rm -f .metrics/received.jsonl
	mkdir -p .metrics
	cd src/hotline-proxy && HOTLINE_RECEIVED_METRICS=$(CURDIR)/.metrics/received.jsonl \
		go test -count=1 -run TestFeatures ./internal/proxy

metrics-file:
	go run ./tools/metrics-registry -module src/hotline-proxy -received .metrics/received.jsonl \
		-untested tools/metrics-registry/untested.txt -out docs/architecture/data

# api-code writes the Go code of the control plane's OpenAPI files, with
# oapi-codegen through our own templates
# (src/hotline-control-plane/internal/operation/templates; Peter,
# 2026-12-21). CI runs it and fails when a committed file differs.
OAPI_CODEGEN ?= go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0
API_CODE = $(OAPI_CODEGEN) -config internal/operation/oapi-codegen.yaml
.PHONY: api-code
api-code:
	cd src/hotline-control-plane && $(API_CODE) -package adminapi \
		-o internal/adminapi/adminapi.gen.go internal/adminapi/openapi.yaml
	cd src/hotline-control-plane && $(API_CODE) -package sampleapi \
		-o internal/operation/sampleapi/sampleapi.gen.go internal/operation/sampleapi/openapi.yaml

.PHONY: lint lint-proxy lint-control-plane lint-tools
lint: lint-proxy lint-control-plane lint-tools

lint-proxy:
	bash .github/scripts/check-test-waits.sh
	bash .github/scripts/check-goroutines.sh
	bash .github/scripts/check-goroutines.sh src/hotline-spec
	cd src/hotline-proxy && go vet -tags fuzz,e2e,openbao ./... ../hotline-proxy-config/... ../hotline-spec/... ../hotline-testkit/...
	# Outside the workspace, so an import its go.mod does not require fails.
	cd src/hotline-spec && GOWORK=off go vet ./...
	cd src/hotline-proxy && go run github.com/fe3dback/go-arch-lint@v1.19.3 check --project-path .
	cd src/hotline-spec && go run github.com/fe3dback/go-arch-lint@v1.19.3 check --project-path .
	golangci-lint run ./src/hotline-proxy/...
	golangci-lint run ./src/hotline-proxy-config/...
	golangci-lint run ./src/hotline-spec/...
	golangci-lint run ./src/hotline-testkit/...

lint-control-plane:
	bash .github/scripts/check-goroutines.sh src/hotline-control-plane
	bash .github/scripts/check-api-imports.sh
	bash .github/scripts/check-api-rules.sh
	cd src/hotline-spec-convert && GOWORK=off go vet ./...
	cd src/hotline-spec-convert && go run github.com/fe3dback/go-arch-lint@v1.19.3 check --project-path .
	cd src/hotline-control-plane && go run github.com/fe3dback/go-arch-lint@v1.19.3 check --project-path .
	golangci-lint run ./src/hotline-control-plane/...
	golangci-lint run ./src/hotline-spec-convert/...

lint-tools:
	golangci-lint run ./src/hotline/...
	golangci-lint run ./examples/aws-shop/...
	golangci-lint run ./tools/aws-openapi/...
	golangci-lint run ./tools/stripe-openapi/...
	golangci-lint run ./tools/c4-arch-lint/...
	golangci-lint run ./tools/go-lineage/...
	golangci-lint run ./tools/metrics-registry/...
	golangci-lint run ./load/...
	cd load/k6ws && GOWORK=off golangci-lint run ./...
