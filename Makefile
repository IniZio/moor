YIELD_PROCESSORS_TO_TASKS := $(if $(filter 0,$(MOOR_HOST_NICE)),,$(shell renice -n 19 -p $$PPID >/dev/null 2>&1))
export GOFLAGS := $(strip $(filter-out -trimpath,$(GOFLAGS)) -trimpath)
GOLANGCI_LINT_VERSION := 2.13.2
GOVULNCHECK_VERSION := 1.8.0

# make ci runs test-store when a Docker daemon answers, or when MOOR_TEST_POSTGRES_DSN names a server.
STORE_TESTS := $(if $(or $(MOOR_TEST_POSTGRES_DSN),$(shell docker info >/dev/null 2>&1 && echo docker)),test-store)
# make ci runs test-docker when a Docker daemon answers, unless MOOR_SKIP_DOCKER_TESTS is set.
DOCKER_TESTS := $(if $(MOOR_SKIP_DOCKER_TESTS),,$(shell docker info >/dev/null 2>&1 && echo test-docker))
IMAGES := box desk relay proxy
RELEASE_IMAGES := $(IMAGES) phone boxhost boxvm vmhost runner
PHONE_VERSION := $(shell cat images/phone/VERSION)
KUBECONFORM_VERSION := 0.8.0
YQ_VERSION := 4.54.3
KUBECONFORM := .tools/bin/kubeconform-$(KUBECONFORM_VERSION)
YQ := .tools/bin/yq-$(YQ_VERSION)
CHART_TESTS := $(if $(shell command -v helm 2>/dev/null),chart-lint)
IMAGE_PREFIX ?= moor-fresh-
IMAGE_TAG ?= dev
CI_JOBS ?= 4
MOOR_TEST_PARALLEL ?= 4
PORTAL_IMAGE ?= $(IMAGE_PREFIX)portal:$(IMAGE_TAG)
PUSH_TAGS ?= $(IMAGE_TAG)
PUSH_IMAGES ?= portal $(IMAGES)
CACHE_TAG ?= buildcache
BUILD_FLAGS ?=
VERSION ?= $(shell git describe --tags --always --dirty)
CHART_DIR := deploy/chart
ACTIONLINT_VERSION := 1.7.12
WORKFLOW_LINT := $(if $(shell command -v actionlint 2>/dev/null),workflow-lint,workflow-lint-skipped)

CI_STATIC := audit lint lint-selftest $(WORKFLOW_LINT) $(CHART_TESTS)
CHECKS := $(CI_STATIC) test
# CI runs ci-static, ci-unit and ci-store on one runner each, so a check in none of the three lists does not run.
CI_UNIT := $(if $(STORE_TESTS),test-no-portal,test)
CI_STORE := $(STORE_TESTS) $(DOCKER_TESTS)
UNIT_PART ?=
RACE ?= 1
export RACE
RACE_FLAG := $(if $(filter 0,$(RACE)),,-race)
UNIT_HEAVY := ./e2e ./cmd/runner ./internal/adapter/docker ./internal/adapter/shadowforge
STORE_SHARD ?=

.PHONY: test-changed test-map test-map-held guard-test-map scripts-selftest guard-test guard-test-no-portal guard-test-store guard-test-docker guard-check guard-ci guard-ci-unit guard-ci-store terms setup setup-golangci-lint setup-govulncheck setup-actionlint setup-modules tailwind idiomorph os-ui generate generate-check assets lint lint-held lint-selftest format audit test test-held test-no-portal test-quick test-store test-docker test-docker-held binaries relay-binary runner-binary vmhost-binary images release-images push-images check check-held ci ci-held ci-static ci-static-held ci-unit ci-unit-held ci-store ci-store-held warm warm-held herdr-golden image chart-tools chart-lint chart-schemas-fetch chart-package runner-dist cli-dist workflow-lint workflow-lint-skipped cluster-test clean-images

# Raise a tool's version and all four checksums together, from the release's checksums file.
TOOL := $(shell uname -s | tr A-Z a-z)-$(shell uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
GO_BIN = $(or $(shell go env GOBIN),$(shell go env GOPATH)/bin)
INSTALL_TOOL := sh scripts/install-tool.sh
GOLANGCI_LINT_SHA256_linux-amd64 := 2277d43b98ec0054280f2ac26b53268bae97682444678a59a657dd565da021d6
GOLANGCI_LINT_SHA256_linux-arm64 := a2a4e0065aa41be71f7c5ac90f271b61751331e5d04314e62afe4027855f0893
GOLANGCI_LINT_SHA256_darwin-amd64 := 8a13aaf9cbbb1dee52824e862cf0d0720e5bb97c1f4260d1e51623a09492b57b
GOLANGCI_LINT_SHA256_darwin-arm64 := f4bf83f0b64f055c42b28fc9a38861839f69c096e61c788e72dfaae412011789
ACTIONLINT_SHA256_linux-amd64 := 8aca8db96f1b94770f1b0d72b6dddcb1ebb8123cb3712530b08cc387b349a3d8
ACTIONLINT_SHA256_linux-arm64 := 325e971b6ba9bfa504672e29be93c24981eeb1c07576d730e9f7c8805afff0c6
ACTIONLINT_SHA256_darwin-amd64 := 5b44c3bc2255115c9b69e30efc0fecdf498fdb63c5d58e17084fd5f16324c644
ACTIONLINT_SHA256_darwin-arm64 := aba9ced2dee8d27fecca3dc7feb1a7f9a52caefa1eb46f3271ea66b6e0e6953f
KUBECONFORM_SHA256_linux-amd64 := 9bc2bffbf71f261128533edaf912153948b7ff238f9a531ae6d34466ec287883
KUBECONFORM_SHA256_linux-arm64 := 1f53fc8e81258197a35e8603054162a5af1de8c5af13746c71ab680d9534ed87
KUBECONFORM_SHA256_darwin-amd64 := 71dbc87ac9f24099a62b93570e65aa06312ba6ac8aea63b7f86e9d999edf5a92
KUBECONFORM_SHA256_darwin-arm64 := f84f4dfbebf4a6b0b230385fa065a39ea35e02608c2b50d025dcf64775a69d67
YQ_SHA256_linux-amd64 := 129534601871538efe0ba4c5e62a34fb1d5f469bcb975c4fddeb467d82974973
YQ_SHA256_linux-arm64 := 89f69310b61b68d1245065a1241d1fc843f7a36cd6103ffd77ad987613bd1b67
YQ_SHA256_darwin-amd64 := 96d5105ffd693d6845c54fbd825b2d1bbdb8619e0a2ce6af95e5654e841e0984
YQ_SHA256_darwin-arm64 := a2aebb93b5bdcb61bb76f630e42a0ef6a3ee10842a6516cd7b9e4080786ec593

setup:
	@$(MAKE) --no-print-directory -j4 setup-golangci-lint setup-govulncheck setup-actionlint setup-modules
	@echo "setup: golangci-lint $(GOLANGCI_LINT_VERSION), govulncheck $(GOVULNCHECK_VERSION), actionlint $(ACTIONLINT_VERSION)"

setup-golangci-lint:
	@golangci-lint version 2>/dev/null | grep -q 'version $(GOLANGCI_LINT_VERSION) ' || \
		$(INSTALL_TOOL) "$(GO_BIN)/golangci-lint" https://github.com/golangci/golangci-lint/releases/download/v$(GOLANGCI_LINT_VERSION)/golangci-lint-$(GOLANGCI_LINT_VERSION)-$(TOOL).tar.gz "$(GOLANGCI_LINT_SHA256_$(TOOL))" golangci-lint-$(GOLANGCI_LINT_VERSION)-$(TOOL)/golangci-lint github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v$(GOLANGCI_LINT_VERSION)

setup-govulncheck:
	@govulncheck -version 2>/dev/null | grep -q 'govulncheck@v$(GOVULNCHECK_VERSION)$$' || \
		GOTOOLCHAIN=auto go install golang.org/x/vuln/cmd/govulncheck@v$(GOVULNCHECK_VERSION)

setup-actionlint:
	@actionlint -version 2>/dev/null | head -n 1 | grep -qx '$(ACTIONLINT_VERSION)' || \
		$(INSTALL_TOOL) "$(GO_BIN)/actionlint" https://github.com/rhysd/actionlint/releases/download/v$(ACTIONLINT_VERSION)/actionlint_$(ACTIONLINT_VERSION)_$(subst -,_,$(TOOL)).tar.gz "$(ACTIONLINT_SHA256_$(TOOL))" actionlint github.com/rhysd/actionlint/cmd/actionlint@v$(ACTIONLINT_VERSION)

setup-modules:
	go mod download

# Raise the Tailwind version and all four checksums together, from the release's sha256sums.txt.
TAILWIND_VERSION := 4.3.5
TAILWIND_PLATFORM := $(shell uname -s | tr A-Z a-z | sed 's/darwin/macos/')-$(shell uname -m | sed 's/x86_64/x64/; s/aarch64/arm64/')
TAILWIND_SHA256_linux-x64 := e47695cee3f0d90623a91f3939b08bdee610eb5ad99340adff9d4145b284d6cc
TAILWIND_SHA256_linux-arm64 := ffcd0d21dbd7c605dc12743ff0c0b47debc963c86b399674084c1c8f2c96ecad
TAILWIND_SHA256_macos-x64 := a63702686a3ed048b3135d84a73be49ea9d47f880c9b20e54b3ef60934ad8cdf
TAILWIND_SHA256_macos-arm64 := f3f4f5d1727e2b693b8f1c9a1492b5dd87008c86ea286bee1589cb458e6235fc
TAILWIND := .tools/bin/tailwindcss-$(TAILWIND_VERSION)-$(TAILWIND_PLATFORM)

# One verified binary per machine; each worktree's .tools links to it instead of downloading 109 MB again.
TAILWIND_CACHE ?= $(or $(XDG_CACHE_HOME),$(HOME)/.cache)/moor/tools

$(TAILWIND):
	@test -n "$(TAILWIND_SHA256_$(TAILWIND_PLATFORM))" || { echo "tailwind: no pinned binary for $(TAILWIND_PLATFORM)" >&2; exit 1; }
	@mkdir -p $(@D) $(TAILWIND_CACHE)
	@cached=$(TAILWIND_CACHE)/$(notdir $@); \
	[ -x "$$cached" ] || { \
		tmp=$$cached.$$$$.tmp; \
		curl -fsSLo $$tmp https://github.com/tailwindlabs/tailwindcss/releases/download/v$(TAILWIND_VERSION)/tailwindcss-$(TAILWIND_PLATFORM) || { rm -f $$tmp; exit 1; }; \
		got=$$( (sha256sum $$tmp 2>/dev/null || shasum -a 256 $$tmp) | cut -d' ' -f1); \
		[ "$$got" = "$(TAILWIND_SHA256_$(TAILWIND_PLATFORM))" ] || { rm -f $$tmp; echo "tailwind: checksum of the download differs from the pin" >&2; exit 1; }; \
		chmod +x $$tmp && mv $$tmp $$cached; }; \
	ln -f $$cached $@ 2>/dev/null || cp $$cached $@

tailwind: $(TAILWIND)

OSUI_COMMIT := b4027fde8adbd95ff0c1d7167bba3bc1f4718414
OSUI_SHA256 := \
	da3c03931fd4ecb8615493229487fe67d1d64ba3f2ef635d1bfa7dda2ea2bcd7 os.css \
	fcddc69514a73d2d84e8ae8d2b103067f9c56afa8de79edcb053fbdb16912443 os.js \
	075ed1aaa97befd9794d09cc460119b8c6d8d75e72f6e9b41834dcd1285e016a icons.svg

os-ui:
	@set -e; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	curl -fsSL https://pkg.pr.new/IniZio/ui/@iniz/ui@$(OSUI_COMMIT) | tar -xzf - -C "$$tmp" package/dist/os.css package/dist/os.js package/dist/icons.svg; \
	printf '%s  %s\n' $(OSUI_SHA256) >"$$tmp/sums"; \
	cd "$$tmp/package/dist"; \
	sum=sha256sum; command -v sha256sum >/dev/null || sum="shasum -a 256"; \
	$$sum -c --quiet "$$tmp/sums" || { echo "os-ui: checksum of the download differs from the pin" >&2; exit 1; }; \
	cp os.css os.js icons.svg "$(CURDIR)/internal/web/static/os/"

CSS := internal/web/static/app.css
$(CSS): $(TAILWIND) $(wildcard internal/web/ui/*.css) $(wildcard internal/web/*.templ)
	cd internal/web/ui && ../../../$(TAILWIND) -i app.css -o ../static/app.css --minify --silent

generate: $(CSS)
	go tool templ generate
	go run ./internal/adapter/yamlfile/schemagen internal/web/static/schema

# generate-check fails when a template or a Go type disagrees with its generated file. It leaves the regenerated file in place.
generate-check:
	@sum() { find internal \( -name '*_templ.go' -o -name '*.schema.json' \) | sort | xargs -r sha256sum; }; \
	before=$$(sum); $(MAKE) --no-print-directory generate >/dev/null; after=$$(sum); \
	[ "$$before" = "$$after" ] || { echo "generate-check: a template or a schema type changed its generated file, run make generate and commit it" >&2; exit 1; }

IDIOMORPH_VERSION := 0.8.0
IDIOMORPH_SHA256 := 5811b9a7eda14878b7dab4378bf60432e1bb6f11fcfb970cc26540642650181e
IDIOMORPH := internal/web/static/idiomorph-ext.min.js

idiomorph:
	curl -fsSLo $(IDIOMORPH).tmp https://raw.githubusercontent.com/bigskysoftware/idiomorph/v$(IDIOMORPH_VERSION)/dist/idiomorph-ext.min.js
	@got=$$( (sha256sum $(IDIOMORPH).tmp 2>/dev/null || shasum -a 256 $(IDIOMORPH).tmp) | cut -d' ' -f1); \
	[ "$$got" = "$(IDIOMORPH_SHA256)" ] || { rm -f $(IDIOMORPH).tmp; echo "idiomorph: checksum of the download differs from the pin" >&2; exit 1; }
	@mv $(IDIOMORPH).tmp $(IDIOMORPH)

assets: idiomorph
	cd assets && npm ci && npm run build

lint:
	@$(IN_SLOT) lint-held

lint-held: $(CSS)
	go list -f '{{.Dir}}' ./... | xargs -P 4 -n 10 golangci-lint fmt --diff
	go vet ./...
	go vet -tags realrun ./e2e/
	go vet -tags browser ./e2e/
	golangci-lint run --allow-parallel-runners --concurrency $(LINT_JOBS) ./...

lint-selftest: scripts-selftest
	sh lint/selftest.sh

scripts-selftest:
	sh scripts/host-slot-selftest.sh
	sh scripts/whole-guard-selftest.sh
	sh scripts/agent-test-guard-selftest.sh
	sh scripts/test-map-selftest.sh
	sh scripts/test-changed-selftest.sh
	sh scripts/ci-matrix-check.sh
	sh scripts/docker-scope-selftest.sh
	sh scripts/clean-images-selftest.sh

format:
	golangci-lint fmt ./...

audit:
	govulncheck ./...
	go mod verify
	go mod tidy -diff

WHOLE ?=
export WHOLE
WHOLE_GUARD = sh scripts/whole-guard.sh $(if $(filter 0,$(MAKELEVEL)),,--nested)
guard-test guard-check guard-ci: guard-%:
	@$(WHOLE_GUARD) $*
guard-test-no-portal guard-ci-unit: guard-%:
	@$(WHOLE_GUARD) $* '$(UNIT_PART)'
guard-test-store guard-ci-store: guard-%:
	@$(WHOLE_GUARD) $* '$(STORE_SHARD)'
guard-test-docker:
	@$(WHOLE_GUARD) test-docker '$(RUN)$(SHARD)'

test: guard-test
	@$(IN_SLOT) test-held
test-held: $(CSS)
	sh scripts/no-leftovers.sh go test $(RACE_FLAG) -count=1 ./...

test-no-portal: guard-test-no-portal $(CSS)
	$(if $(filter heavy,$(UNIT_PART)),go build ./... &&) sh scripts/no-leftovers.sh go test $(RACE_FLAG) -count=1 $$(sh scripts/unit-pkgs.sh '$(UNIT_PART)' $(UNIT_HEAVY))

# Store tests need a Postgres. make test skips them, test-store runs them and fails on any skip.
test-store: guard-test-store $(CSS)
	STORE_SHARD='$(STORE_SHARD)' sh scripts/test-store.sh

# test-quick is for iteration: Go's test cache on, no -race, and a Postgres container that stays up on one port, so a package nothing changed under is not run again. make ci is the gate.
QUICK_PKGS ?= ./...
test-quick:
	@sh scripts/test-quick.sh $(QUICK_PKGS)

test-changed:
	@MAKE="$(MAKE)" DOCKER_TEST_PKGS='$(DOCKER_TEST_PKGS)' RUN='$(RUN)' BASE='$(BASE)' LINT_JOBS='$(LINT_JOBS)' sh scripts/test-changed.sh

MAP_PKGS ?= ./cmd/portal ./internal/web ./internal/adapter/store ./internal/domain
guard-test-map:
	@$(WHOLE_GUARD) test-map '$(if $(filter command line,$(origin MAP_PKGS)),$(MAP_PKGS))'
test-map: guard-test-map
	@$(IN_SLOT) test-map-held
test-map-held: $(CSS)
	@MAKE="$(MAKE)" sh scripts/test-map.sh build $(MAP_PKGS)

binaries: relay-binary
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -o images/proxy/moor-proxy ./cmd/proxy
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -o images/desk/publish ./cmd/publish
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -o images/desk/box ./cmd/box

RELAY_BIN := cmd/runner/relaybin/ssh-relay
RELAY_BUILD := go build -trimpath -buildvcs=false -ldflags "-s -w" -o $(RELAY_BIN) ./cmd/sshrelay
relay-binary:
	CGO_ENABLED=0 $(RELAY_BUILD)

runner-binary: relay-binary
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -tags relay -o images/runner/moor-runner ./cmd/runner

vmhost-binary:
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -o images/vmhost/moor-vmhost ./cmd/vmhost

IMAGE_CACHE_FROM ?=
IMAGE_BUILDER ?=
comma := ,
IMAGE_BUILD = $(if $(IMAGE_CACHE_FROM),docker buildx build --builder $(IMAGE_BUILDER) --load -q --cache-from type=registry$(comma)ref=$(IMAGE_CACHE_FROM)$$i:$(CACHE_TAG),docker build -q --network host)

images: binaries
	@pids=; for i in $(IMAGES); do $(IMAGE_BUILD) $(BUILD_FLAGS) -t $(IMAGE_PREFIX)$$i:$(IMAGE_TAG) images/$$i & pids="$$pids $$!"; done; \
	rc=0; for p in $$pids; do wait $$p || rc=1; done; exit $$rc
	@echo "images: built $(IMAGES:%=$(IMAGE_PREFIX)%:$(IMAGE_TAG))"
	@[ -n "$(KEEP_BUILD_CACHE)" ] || { out=$$(docker builder prune -f --filter until=48h 2>&1) && echo "images: pruned build cache unused for 48h, reclaimed $$(echo "$$out" | sed -n 's/^Total[^:]*:[[:space:]]*//p' | tail -n 1)" || echo "images: build cache prune failed, ignored: $$out"; }

# clean-images removes $(IMAGE_PREFIX)* images of other tags that no container uses. DRY=1 lists them and removes nothing.
clean-images:
	@used=$$(docker ps -aq | xargs -r docker inspect --format '{{.Image}}'); n=0; \
	for l in $$(docker images --no-trunc --format '{{.ID}}={{.Repository}}:{{.Tag}}'); do id=$${l%%=*}; ref=$${l#*=}; \
		case $$ref in $(IMAGE_PREFIX)*:$(IMAGE_TAG)) continue;; $(IMAGE_PREFIX)*) ;; *) continue;; esac; \
		echo "$$used" | grep -qxF "$$id" && continue; \
		if [ -n "$(DRY)" ]; then echo "would remove $$ref"; elif docker rmi "$$ref" >/dev/null 2>&1; then echo "removed $$ref"; else continue; fi; n=$$((n+1)); \
	done; echo "clean-images: $$n image(s) $(if $(DRY),would be removed,removed)"

SMALL_IDS := --build-arg BOX_UID=1000 --build-arg BOX_SUBUID=1001:64535

release-images: binaries runner-binary vmhost-binary
	@for i in $(RELEASE_IMAGES); do docker buildx build $(BUILD_FLAGS) $$(case $$i in \
		boxvm) echo --build-arg BOXHOST=$(IMAGE_PREFIX)boxhost:$(firstword $(PUSH_TAGS));; \
		vmhost) echo --build-arg BOXVM=$(IMAGE_PREFIX)boxvm:$(firstword $(PUSH_TAGS));; esac) \
		--cache-from type=registry,ref=$(IMAGE_PREFIX)$$i:$(CACHE_TAG) \
		--cache-to type=registry,ref=$(IMAGE_PREFIX)$$i:$(CACHE_TAG),mode=max,ignore-error=true \
		$(PUSH_TAGS:%=-t $(IMAGE_PREFIX)$$i:%) $$([ $$i != phone ] || echo -t $(IMAGE_PREFIX)phone:$(PHONE_VERSION)) --push images/$$i || exit 1; done
	@for i in box desk; do docker buildx build $(BUILD_FLAGS) $(SMALL_IDS) \
		--cache-from type=registry,ref=$(IMAGE_PREFIX)$$i-pod:$(CACHE_TAG) \
		--cache-to type=registry,ref=$(IMAGE_PREFIX)$$i-pod:$(CACHE_TAG),mode=max,ignore-error=true \
		$(PUSH_TAGS:%=-t $(IMAGE_PREFIX)$$i-pod:%) --push images/$$i || exit 1; done

# push-images pushes the images built here. PUSH_IMAGES narrows them, for a release whose task images release-images pushed.
push-images:
	@for i in $(PUSH_IMAGES); do for t in $(PUSH_TAGS); do \
		docker tag $(IMAGE_PREFIX)$$i:$(IMAGE_TAG) $(IMAGE_PREFIX)$$i:$$t && docker push -q $(IMAGE_PREFIX)$$i:$$t || exit 1; \
	done; done

# Docker tests start real task containers. make test skips them, test-docker runs them and fails on any skip.
DOCKER_TEST_PKGS := ./internal/adapter/docker/... ./cmd/runner/... ./e2e/...
DOCKER_TEST_TAGS := browser
TEST_IMAGE_TAG ?= t$(shell printf '%s' '$(CURDIR)' | sha256sum | cut -c1-12)
IN_SLOT := sh scripts/host-slot.sh $(MAKE)
LINT_JOBS ?= $(if $(CI),0,$(shell n=$$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4); s=$${HOST_SLOTS:-$${MOOR_HOST_SLOTS:-3}}; echo $$(((n + s - 1) / s))))
TEST_IMAGES = $(IMAGES) $(if $(RUN),,$(shell { [ -z '$(SHARD)' ] || sh scripts/test-shard.sh '$(SHARD)' --holds TestBoxPhone; } && echo phone))
test-docker: guard-test-docker
	@$(IN_SLOT) test-docker-held
test-docker-held: IMAGE_TAG = $(TEST_IMAGE_TAG)
ROOTLESS = $(findstring rootless,$(shell docker info --format '{{.SecurityOptions}}' 2>/dev/null))
test-docker-held: BUILD_FLAGS += $(if $(ROOTLESS),$(SMALL_IDS))
test-docker-held: $(CSS)
	@$(if $(ROOTLESS),export GOFLAGS="$$GOFLAGS -ldflags=-X=github.com/IniZio/moor/internal/adapter/docker.DefaultBoxUID=1000";) \
	trap 'for i in $(RELEASE_IMAGES:%=$(IMAGE_PREFIX)%:$(IMAGE_TAG)); do docker ps -aq --filter ancestor=$$i | xargs -r docker rm -f; docker rmi $$i; done >/dev/null 2>&1 || true' EXIT; trap 'exit 130' INT TERM; \
	(go build ./cmd/portal ./cmd/runner && go test $(RACE_FLAG) -count=1 -tags '$(DOCKER_TEST_TAGS)' -run '^$$' -exec true $(DOCKER_TEST_PKGS)) >/dev/null 2>&1 & warm=$$!; \
	$(MAKE) -s images IMAGE_TAG=$(IMAGE_TAG) IMAGES='$(TEST_IMAGES)' BUILD_FLAGS='$(BUILD_FLAGS)' && { wait $$warm || :; } && \
	MOOR_IMAGE_TAG=$(IMAGE_TAG) MOOR_TEST_PARALLEL=$(MOOR_TEST_PARALLEL) DOCKER_TEST_PKGS='$(DOCKER_TEST_PKGS)' DOCKER_TEST_TAGS='$(DOCKER_TEST_TAGS)' SHARD='$(SHARD)' RUN='$(RUN)' sh scripts/test-docker.sh

terms:
	@go run ./internal/terms/termscheck

check: guard-check
	@$(IN_SLOT) check-held
check-held: terms generate-check
	@MAKE="$(MAKE)" CI_JOBS=$(CI_JOBS) sh scripts/ci.sh $(CHECKS)

ci: guard-ci
	@$(IN_SLOT) ci-held
ci-held: terms generate-check
	@MAKE="$(MAKE)" CI_JOBS=$(CI_JOBS) sh scripts/ci.sh $(CI_STATIC) $(CI_UNIT) $(CI_STORE)

ci-static:
	@$(IN_SLOT) ci-static-held
ci-static-held: terms generate-check
	@MAKE="$(MAKE)" CI_JOBS=$(CI_JOBS) sh scripts/ci.sh $(CI_STATIC)

ci-unit: guard-ci-unit
	@$(IN_SLOT) ci-unit-held
ci-unit-held:
	@MAKE="$(MAKE)" CI_JOBS=$(CI_JOBS) sh scripts/ci.sh $(CI_UNIT)

ci-store: guard-ci-store
	@test -n "$(CI_STORE)" || { echo "ci-store: no store or Docker test can run here, set MOOR_TEST_POSTGRES_DSN" >&2; exit 1; }
	@$(IN_SLOT) ci-store-held
ci-store-held:
	@MAKE="$(MAKE)" CI_JOBS=$(CI_JOBS) sh scripts/ci.sh $(CI_STORE)

warm: $(CSS)
	@$(IN_SLOT) warm-held
warm-held:
	go build ./...
	go test $(RACE_FLAG) -count=1 -run '^$$' -exec true ./...

herdr-golden:
	go test -tags herdrgolden -run TestRecordTranscripts -count=1 ./internal/adapter/herdr/

image:
	docker build -q --network host --provenance=false $(BUILD_FLAGS) -f deploy/Dockerfile --build-arg VERSION=$(VERSION) -t $(PORTAL_IMAGE) .

# workflow-lint checks the workflows with actionlint, which runs shellcheck on their scripts when it is installed.
workflow-lint:
	actionlint

workflow-lint-skipped:
	@echo "workflow-lint: skipped, actionlint is not installed (make setup installs it)"

RUNNER_DIST_BUILD := go build -trimpath -buildvcs=false -tags relay
runner-dist:
	@mkdir -p dist/runner
	@for arch in amd64 arm64; do \
		bin=dist/runner-$$arch; mkdir -p $$bin && rm -f $(RELAY_BIN) && \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(RELAY_BUILD) && \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(RUNNER_DIST_BUILD) -ldflags "-s -w -buildid=" -o $$bin/plain ./cmd/runner && \
		content=$$(sha256sum $$bin/plain) && content=$${content%% *} && \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(RUNNER_DIST_BUILD) -ldflags "-s -w -X main.version=$(VERSION) -X main.content=$$content" -o $$bin/moor-runner ./cmd/runner && \
		tar -czf dist/runner/moor-runner-$(VERSION)-linux-$$arch.tar.gz -C $$bin moor-runner && \
		echo "$$content" > dist/runner/moor-runner-$(VERSION)-linux-$$arch.tar.gz.content && \
		(cd dist/runner && sha256sum moor-runner-$(VERSION)-linux-$$arch.tar.gz > moor-runner-$(VERSION)-linux-$$arch.tar.gz.sha256) && \
		rm -r $$bin $(RELAY_BIN) || exit 1; \
	done
	@echo "runner-dist: built $$(ls dist/runner | tr '\n' ' ')"

cli-dist:
	@mkdir -p dist/runner
	@for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do \
		os=$${target%/*}; arch=$${target#*/}; bin=dist/moor-$$os-$$arch; mkdir -p $$bin && \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "-s -w" -o $$bin/moor ./cmd/moor && \
		tar -czf dist/runner/moor-$(VERSION)-$$os-$$arch.tar.gz -C $$bin moor && \
		(cd dist/runner && sha256sum moor-$(VERSION)-$$os-$$arch.tar.gz > moor-$(VERSION)-$$os-$$arch.tar.gz.sha256) && \
		rm -r $$bin || exit 1; \
	done
	@echo "cli-dist: built $$(ls dist/runner | grep '^moor-[0-9v]' | tr '\n' ' ')"

chart-package:
	@mkdir -p dist/chart
	helm package $(CHART_DIR) --version $(VERSION) --app-version $(VERSION) --destination dist/chart

$(KUBECONFORM):
	@$(INSTALL_TOOL) $@ https://github.com/yannh/kubeconform/releases/download/v$(KUBECONFORM_VERSION)/kubeconform-$(TOOL).tar.gz "$(KUBECONFORM_SHA256_$(TOOL))" kubeconform github.com/yannh/kubeconform/cmd/kubeconform@v$(KUBECONFORM_VERSION)

$(YQ):
	@$(INSTALL_TOOL) $@ https://github.com/mikefarah/yq/releases/download/v$(YQ_VERSION)/yq_$(subst -,_,$(TOOL)) "$(YQ_SHA256_$(TOOL))" - github.com/mikefarah/yq/v4@v$(YQ_VERSION)

chart-tools: $(KUBECONFORM) $(YQ)

chart-lint: chart-tools
	helm lint deploy/chart -f deploy/chart/ci/values.yaml
	helm template portal deploy/chart -f deploy/chart/ci/values.yaml | KUBECONFORM=$(CURDIR)/$(KUBECONFORM) sh deploy/chart-schemas.sh lint
	YQ=$(CURDIR)/$(YQ) sh deploy/chart-test.sh

chart-schemas-fetch:
	sh deploy/chart-schemas.sh fetch $(NAMES)

cluster-test: image
	@echo "cluster-test is not in make ci: it pulls a node image of about 1 GB, starts three containers and takes minutes, so it proves a deploy rather than gating each commit"
	sh deploy/cluster-test.sh
