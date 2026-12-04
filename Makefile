GO ?= $(CURDIR)/.tools/go/bin/go
# The platforms this build is released for; every reading gate reads both.
PLATFORMS ?= linux darwin
GOFMT ?= $(dir $(GO))gofmt
GO_TEST_ENV := python3 -B test/e2e/go_test_environment.py
TEST_TIMEOUT ?= 20m
RACE_TIMEOUT ?= 60m
CHECK_BASE ?= origin/main
CHANGE_CHECK := $(GO_TEST_ENV) python3 -B scripts/test-changed.py --go "$(GO)" --timeout "$(TEST_TIMEOUT)" --base "$(CHECK_BASE)" $(if $(filter 1,$(CHECK_COMMITTED)),--committed)
export GOTOOLCHAIN := local
export GOTELEMETRY := off
export GOCACHE := $(CURDIR)/.cache/go-build
export GOMODCACHE := $(CURDIR)/.cache/go-mod

.PHONY: build test ui-check race race-shard race-shard-check race-rest vet check ci-check ci-check-once check-commit check-fast test-changed test-shard test-rest shard-check scripts-check qualify fmt schemas schemas-check release-ci-check staticcheck-check vuln-check e2e examples release
build:
	$(GO) build -trimpath -buildvcs=false -o bin/prifly ./cmd/prifly
test:
	$(GO_TEST_ENV) $(GO) test -timeout $(TEST_TIMEOUT) ./...
race:
	$(GO_TEST_ENV) $(GO) test -race -timeout $(RACE_TIMEOUT) ./...
# Use the same selection for development, staged commits and PRs.
test-changed:
	$(CHANGE_CHECK)
check-fast:
	$(CHANGE_CHECK) --verify
check-commit:
	python3 -B scripts/ensure-ci-check.py --go "$(GO)" --for-commit --affected
# CI splits the engine's tests across parallel jobs. Each test is in exactly one
# shard; shard-check proves it, so a test that fell out of every shard fails the
# build instead of passing unrun.
SHARDS ?= 3
SHARD ?= 0
RUNTIME_PACKAGE := ./internal/runtime
RACE_SHARDED_PACKAGES := cmd/prifly internal/runtime
RACE_TEST := $(GO_TEST_ENV) $(GO) test -race -timeout $(RACE_TIMEOUT) -count=1 -json
race-shard:
	@set -eu; \
	pattern=$$($(GO_TEST_ENV) python3 -B scripts/test-shard.py --go "$(GO)" --package "./$(RACE_PACKAGE)" --race --shards $(SHARDS) --shard $(SHARD)); \
	$(RACE_TEST) -run "$$pattern" "./$(RACE_PACKAGE)"
race-shard-check:
	$(GO_TEST_ENV) python3 -B scripts/test-shard.py --go "$(GO)" --package "./$(RACE_PACKAGE)" --race --shards $(SHARDS) --shard $(SHARD) --check-log "$(RACE_LOG)"
race-rest:
	@set -eu; \
	all=$$($(GO) list -race ./...); \
	sharded=$$($(GO) list -race $(addprefix ./,$(RACE_SHARDED_PACKAGES))); \
	rest=$$(printf '%s\n' "$$all" | grep -Fxv -e "$$(printf '%s' "$$sharded")"); \
	test -n "$$rest"; \
	$(RACE_TEST) $$rest
test-shard:
	$(GO_TEST_ENV) $(GO) test -timeout $(TEST_TIMEOUT) -run "$$(python3 scripts/test-shard.py --go "$(GO)" --package $(RUNTIME_PACKAGE) --shards $(SHARDS) --shard $(SHARD))" $(RUNTIME_PACKAGE)
test-rest:
	$(GO_TEST_ENV) $(GO) test -timeout $(TEST_TIMEOUT) $$($(GO) list ./... | grep -v '/internal/runtime$$')
shard-check:
	python3 scripts/test-shard.py --go "$(GO)" --package $(RUNTIME_PACKAGE) --shards $(SHARDS) --check
ui-check:
	node cmd/prifly/monitor_ui_test.cjs
	node cmd/prifly/light_ui_test.cjs
scripts-check:
	python3 -B test/e2e/test_fixture_environment.py
	python3 -B -m unittest discover -s scripts -p 'test_*.py'
# Before a release only, on the exact commit that will be tagged: the race
# detector and the full end-to-end suite. scripts/tag-release.py refuses a
# commit GitHub has not qualified.
qualify: race e2e
vet:
	$(GO) vet ./...
# The authority needs cgo to run, but nothing else in this build should need it
# to be readable: a package that cannot be type-checked without the driver is a
# package that has the driver's types in its own contracts.
# A gate that reads only the platform it runs on cannot see a file built for
# the other one. staticcheck joined this gate on 2026-09-17 with its findings
# closed on darwin, and CI was red for eleven hours on a finding in a
# linux-only file that no darwin run could have read. Both released platforms
# are read, and each pass says which one it was.
	@for target in $(PLATFORMS); do \
		CGO_ENABLED=0 GOOS=$$target $(GO) vet ./... || exit 1; \
		echo "vet: $$target read"; \
	done
check: test race ui-check vet fmt-check refusal-check staticcheck-check vuln-check schemas-check release-ci-check scripts-check shard-check
ci-check-once:
	python3 -B scripts/ensure-ci-check.py --go "$(GO)" $(if $(CHECK_CONTEXT),--context "$(CHECK_CONTEXT)") $(if $(filter 1,$(CHECK_FORCE)),--force) $(if $(filter 1,$(CHECK_FOR_COMMIT)),--for-commit)
ci-check: test ui-check vet fmt-check refusal-check staticcheck-check vuln-check schemas-check release-ci-check scripts-check shard-check
fmt:
	$(GO) fmt ./...
# Formatting drifted unnoticed because nothing checked it. A gate that does not
# look is how eleven files ended up unformatted without anyone deciding that.
# A gate that finds nothing and a gate that looked at nothing report the same
# green. Both say how many files they read, so the second cannot hide as the
# first when a path is renamed out from under them.
fmt-check:
	@files=$$(find ./cmd ./internal -name '*.go' -type f | wc -l | tr -d ' '); \
	if [ "$$files" -lt 1 ]; then echo "fmt-check read no Go files under ./cmd ./internal"; exit 1; fi; \
	unformatted=$$($(GOFMT) -l ./cmd ./internal); \
	if [ -n "$$unformatted" ]; then echo "not gofmt-clean:"; echo "$$unformatted"; exit 1; fi; \
	echo "fmt-check: $$files files read, all gofmt-clean"
# A refusal carries its code in a typed Fault, not inside the text of an error
# that every reader has to split apart again. Tests still build text-shaped
# errors on purpose, to prove such an error is still read correctly.
refusal-check:
	@files=$$(find internal cmd -name '*.go' -type f ! -name '*_test.go' | wc -l | tr -d ' '); \
	if [ "$$files" -lt 1 ]; then echo "refusal-check read no Go files under internal cmd"; exit 1; fi; \
	sites=$$(grep -rEn --include='*.go' --exclude='*_test.go' 'errors\.New\("[a-z_]+:|fmt\.Errorf\("[a-z_]+:|usageError\("[a-z][a-z0-9_]*_[a-z0-9_]*:' internal cmd); status=$$?; \
	if [ $$status -ge 2 ]; then echo "refusal-check could not search: grep exited $$status"; exit 1; fi; \
	if [ -n "$$sites" ]; then echo "refusal code inside error text:"; echo "$$sites"; exit 1; fi; \
	echo "refusal-check: $$files files read, no refusal code inside error text"
# Pinned, run from the module cache: a floating @latest would make the gate
# change under a commit that changed nothing. The first real bug staticcheck
# read here (a shadowed err that left a nil plan for the caller) had passed
# vet, the tests and two reviews. Both print what they read, so a run that
# listed no packages cannot pass as a clean one.
STATICCHECK ?= honnef.co/go/tools/cmd/staticcheck@v0.7.0-0.dev.0.20261009230814-452d5bb86b45
GOVULNCHECK ?= golang.org/x/vuln/cmd/govulncheck@v1.9.0
staticcheck-check:
	@packages=$$($(GO) list ./... | wc -l | tr -d ' '); \
	if [ "$$packages" -lt 1 ]; then echo "staticcheck-check listed no packages"; exit 1; fi; \
	$(GO) run $(STATICCHECK) ./... || exit 1; \
	bin="$$(mktemp -d)"; \
	GOBIN="$$bin" $(GO) install $(STATICCHECK) || { rm -rf "$$bin"; exit 1; }; \
	for target in $(PLATFORMS); do \
		CGO_ENABLED=0 GOOS=$$target "$$bin/staticcheck" ./... || { rm -rf "$$bin"; exit 1; }; \
		echo "staticcheck: $$packages packages read for $$target, no findings"; \
	done; \
	rm -rf "$$bin"
vuln-check:
	@packages=$$($(GO) list ./... | wc -l | tr -d ' '); \
	if [ "$$packages" -lt 1 ]; then echo "vuln-check listed no packages"; exit 1; fi; \
	$(GO) run $(GOVULNCHECK) ./... || exit 1; \
	echo "vuln-check: $$packages packages read"
schemas:
	python3 scripts/check-schema.py --go "$(GO)" --write
schemas-check:
	python3 scripts/check-schema.py --go "$(GO)"
release-ci-check:
	python3 -B test/e2e/verify-release-ci.py
# test/e2e/run.sh owns the throwaway HOME and every fixture directory, and
# removes them on exit; a mktemp evaluated here ran on every make invocation
# and its directory was never removed.
e2e: build
	sh test/e2e/run.sh bin/prifly
examples: e2e
release: build
	python3 scripts/release.py --go "$(GO)" --binary bin/prifly
