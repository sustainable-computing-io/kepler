# Go parameters
GOCMD=go
GOBUILD=$(GOCMD) build
GOCLEAN=$(GOCMD) clean
GOTEST=$(GOCMD) test
GOGET=$(GOCMD) get
GOMOD=$(GOCMD) mod
GOLINT=golangci-lint
GOVET=$(GOCMD) vet
GOFMT=$(GOCMD) fmt

GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)

CGO_ENABLED ?= 1

# Cross-compilation sysroot auto-detection
# On Fedora, the cross-compiler's default sysroot lacks headers.
# This detects the correct sysroot (e.g. /usr/aarch64-redhat-linux/sys-root/fc43).
NATIVE_GOARCH := $(shell go env GOHOSTARCH)
SYSROOT ?=
ifeq ($(SYSROOT),)
  ifneq ($(GOARCH),$(NATIVE_GOARCH))
    _CC_SYSROOT := $(shell $(CC) --print-sysroot 2>/dev/null)
    ifeq ($(wildcard $(_CC_SYSROOT)/usr/include/stdlib.h),)
      SYSROOT := $(patsubst %/usr/include/stdlib.h,%,$(firstword $(wildcard /usr/*/sys-root/*/usr/include/stdlib.h)))
    endif
  endif
endif
ifneq ($(SYSROOT),)
  export CGO_CFLAGS += --sysroot=$(SYSROOT)
  export CGO_LDFLAGS += --sysroot=$(SYSROOT)
endif

# Project parameters
BINARY_NAME=kepler

PRODUCTION ?= 0
ifeq ($(PRODUCTION), 1)
	# add -release suffix to binary name
	BINARY_NAME:=$(BINARY_NAME)-release
endif

BINARY_DIR=bin
MAIN_GO_PATH=./cmd/kepler
VERSION?=$(shell git describe --tags --always --dirty || echo "dev")
BUILD_TIME=$(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
GIT_BRANCH=$(shell git rev-parse --abbrev-ref HEAD 2>/dev/null)
GIT_COMMIT=$(shell git rev-parse --short HEAD 2>/dev/null)

ifeq ($(GIT_COMMIT),)
$(error GIT_COMMIT cannot be empty)
endif

ifeq ($(GIT_BRANCH),)
$(error GIT_BRANCH cannot be empty)
endif

ifeq ($(VERSION),)
$(error VERSION cannot be empty)
endif


LD_VERSION_FLAGS=\
	-X github.com/sustainable-computing-io/kepler/internal/version.version=$(VERSION) \
	-X github.com/sustainable-computing-io/kepler/internal/version.buildTime=$(BUILD_TIME) \
	-X github.com/sustainable-computing-io/kepler/internal/version.gitBranch=$(GIT_BRANCH) \
	-X github.com/sustainable-computing-io/kepler/internal/version.gitCommit=$(GIT_COMMIT)

ifeq ($(PRODUCTION), 1)
	# strip debug symbols from production builds (to reduce binary size)
	LD_STRIP_DEBUG_SYMBOLS=-s -w
endif

LDFLAGS=-ldflags "$(LD_STRIP_DEBUG_SYMBOLS) $(LD_VERSION_FLAGS)"

BUILD_DEBUG_ARGS ?=

# Docker parameters
IMG_BASE ?= quay.io/sustainable_computing_io
KEPLER_IMAGE ?= $(IMG_BASE)/kepler:$(VERSION)
ADDITIONAL_TAGS ?=
IMAGE_ARCHES ?= amd64 arm64

# Test parameters
TEST_PKGS:= $(shell go list ./... | grep -vE '(cmd|testutil)')
COVER_PROFILE=coverage.out
COVER_HTML=coverage.html


.DEFAULT_GOAL := help

all: clean fmt lint vet build test

# Display help information about available make targets
.PHONY: help
help: ## Show this help message
	@echo 'Usage: make [target]'
	@echo ''
	@echo 'Available targets:'
	@echo ''
	@echo '  Build Targets:'
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## .*Build/ {printf "    %-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@echo ''
	@echo '  Development & Testing:'
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z0-9_-]+:.*?## .*(Test|Quality|Format|Lint|Vet|Clean|Coverage|Dependencies)/ {printf "    %-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@echo ''
	@echo '  Docker & Container:'
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## .*(Docker|Container|Image|Push)/ {printf "    %-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@echo ''
	@echo '  Kubernetes & Deployment:'
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## .*(Cluster|Deploy|K8s|Kubernetes)/ {printf "    %-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@echo ''
	@echo '  Documentation & Utilities:'
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## .*(Documentation|Generate|Run|Help)/ {printf "    %-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@echo ''
	@echo 'Examples:'
	@echo '  make build           # Build binary (set PRODUCTION=1 to build production binary, ./bin/kepler-release)'
	@echo '  make test            # Run tests with coverage'
	@echo '  make cluster-up      # Setup local k8s cluster'
	@echo '  make deploy          # Deploy to k8s cluster'
	@echo ''
	@echo 'Cross-compilation (requires C cross-compiler for CGO):'
	@echo '  make build GOARCH=arm64 CC=aarch64-linux-gnu-gcc   # Build ARM64 binary'
	@echo '  make image GOARCH=arm64                            # Build ARM64 container image'
	@echo '  make image-multi                                   # Build multi-arch images locally (amd64+arm64)'
	@echo '  make push-multi                                    # Push multi-arch images and create manifest'

# Build the application
.PHONY: build
build: ## Build binary
	mkdir -p $(BINARY_DIR)
	GOOS=$(GOOS) GOARCH=$(GOARCH) CGO_ENABLED=$(CGO_ENABLED) CC=$(CC) \
		$(GOBUILD) $(BUILD_ARGS) \
		$(LDFLAGS) \
		-o $(BINARY_DIR)/$(BINARY_NAME) \
		$(MAIN_GO_PATH)

.PHONY: build-debug
build-debug: ## Build debug binary with race detection
	mkdir -p $(BINARY_DIR)
	$(GOBUILD) $(BUILD_ARGS) \
		-race \
		$(LDFLAGS) \
		-o $(BINARY_DIR)/$(BINARY_NAME)-debug \
		$(MAIN_GO_PATH)

# Clean build artifacts
.PHONY: clean
clean: ## Clean build artifacts and coverage files
	$(GOCLEAN)
	rm -rf $(BINARY_DIR)
	rm -f $(COVER_PROFILE) $(COVER_HTML)

# Run tests with coverage
.PHONY: test
test: ## Test with race detection and coverage
	CGO_ENABLED=1 $(GOTEST) -v -race -coverprofile=$(COVER_PROFILE) $(TEST_PKGS)

# Generate coverage report
.PHONY: coverage
coverage: test ## Coverage report generation (HTML)
	$(GOCMD) tool cover -html=$(COVER_PROFILE) -o $(COVER_HTML)

# Build e2e test binary
.PHONY: test-e2e
test-e2e: build ## Test e2e binary build (requires sudo to run)
	@echo "Building e2e test binary..."
	cd test/e2e && CGO_ENABLED=1 $(GOTEST) -race -c -o ../../$(BINARY_DIR)/kepler-e2e.test .
	@echo ""
	@echo "E2E test binary built: $(BINARY_DIR)/kepler-e2e.test"
	@echo ""
	@echo "To run (requires root for RAPL access):"
	@echo "  sudo ./$(BINARY_DIR)/kepler-e2e.test -test.v"
	@echo ""
	@echo "Optional flags:"
	@echo "  -kepler.binary=/path/to/kepler"
	@echo "  -kepler.port=9999"
	@echo "  -kepler.config=/path/to/config"
	@echo ""
	@echo "Prerequisites: Intel RAPL, stress-ng (for workload tests)"

# Guard the e2e overlay ConfigMap: kustomize replaces the whole config.yaml
# string, so this diffs it against production and allows only fake-gpu-meter.enabled.
.PHONY: check-e2e-overlay-config
check-e2e-overlay-config: ## Confirm e2e overlay ConfigMap differs only by fake-gpu-meter.enabled
	python3 ./hack/check-e2e-overlay-config.py

# Build and run k8s e2e tests
.PHONY: test-e2e-k8s
test-e2e-k8s: check-e2e-overlay-config ## Test K8s e2e (requires: make cluster-up image deploy with the e2e overlay)
	@echo "Running K8s e2e tests..."
	@echo "Optional flags:"
	@echo "  -kepler.namespace=kepler"
	@echo "  -kepler.service=kepler"
	@echo "  -kepler.metrics-port=8888"
	@echo "  -kepler.local-port=28282"
	@echo ""
	cd test/e2e-k8s && $(GOTEST) -v -count=1 -timeout=15m .

# Generate metrics documentation
.PHONY: gen-metrics-docs
gen-metrics-docs: ## Documentation generation for metrics
	$(GOCMD) run ./hack/gen-metric-docs/main.go --output docs/user/metrics.md

# Run linting
.PHONY: lint
lint: ## Lint code using golangci-lint
	$(GOLINT) run ./...

# Run go vet
.PHONY: vet
vet: ## Vet code using go vet
	$(GOVET) ./...

# Format code
.PHONY: fmt
fmt: ## Format code using go fmt
	$(GOFMT) ./...

# Tidy and verify dependencies
.PHONY: deps
deps: ## Dependencies management (tidy and verify)
	$(GOMOD) tidy
	$(GOMOD) verify

# Build Docker image
.PHONY: image
image: ## Docker image build
	docker build -t \
		$(KEPLER_IMAGE) \
		--build-arg BUILD_TIME=$(BUILD_TIME) \
		--build-arg VERSION=$(VERSION) \
		--build-arg GIT_COMMIT=$(GIT_COMMIT) \
		--build-arg GIT_BRANCH=$(GIT_BRANCH) \
		--platform=linux/$(GOARCH) .
	$(call docker_tag,$(KEPLER_IMAGE),$(ADDITIONAL_TAGS))

# Build multi-architecture Docker images (local, no push)
.PHONY: image-multi
image-multi: ## Docker multi-arch image build (local)
	@set -e; for arch in $(IMAGE_ARCHES); do \
		$(MAKE) image GOARCH=$$arch KEPLER_IMAGE=$(KEPLER_IMAGE)-$$arch ADDITIONAL_TAGS=; \
	done

# Push Docker image
.PHONY: push
push: ## Docker image push to registry
	$(call docker_push,$(KEPLER_IMAGE),$(ADDITIONAL_TAGS))

# Push multi-architecture Docker images and create manifest
.PHONY: push-multi
push-multi: ## Docker multi-arch manifest push
	@set -e; for arch in $(IMAGE_ARCHES); do \
		docker push $(KEPLER_IMAGE)-$$arch; \
	done
	$(call docker_manifest_push,$(KEPLER_IMAGE),$(ADDITIONAL_TAGS),$(IMAGE_ARCHES))

# Run the application
.PHONY: run
run: ## Run the built binary
	$(BINARY_DIR)/$(BINARY_NAME)

# K8s Development env
CLUSTER_PROVIDER ?= kind
LOCAL_DEV_CLUSTER_VERSION ?= main
GRAFANA_ENABLE ?= false
PROMETHEUS_ENABLE ?= true
KIND_WORKER_NODES ?=2

# setup a cluster for local development
.PHONY: cluster-up
cluster-up: ## K8s cluster setup for local development
	CLUSTER_PROVIDER=$(CLUSTER_PROVIDER) \
	VERSION=$(LOCAL_DEV_CLUSTER_VERSION) \
	GRAFANA_ENABLE=$(GRAFANA_ENABLE) \
	PROMETHEUS_ENABLE=$(PROMETHEUS_ENABLE) \
	KIND_WORKER_NODES=$(KIND_WORKER_NODES) \
	./hack/cluster.sh up

# restart the local development cluster
.PHONY: cluster-restart
cluster-restart: ## K8s cluster restart
	CLUSTER_PROVIDER=$(CLUSTER_PROVIDER) \
	VERSION=$(LOCAL_DEV_CLUSTER_VERSION) \
	GRAFANA_ENABLE=$(GRAFANA_ENABLE) \
	PROMETHEUS_ENABLE=$(PROMETHEUS_ENABLE) \
	KIND_WORKER_NODES=$(KIND_WORKER_NODES) \
	./hack/cluster.sh restart

# delete the local development cluster
.PHONY: cluster-down
cluster-down: ## K8s cluster teardown
	CLUSTER_PROVIDER=$(CLUSTER_PROVIDER) \
	VERSION=$(LOCAL_DEV_CLUSTER_VERSION) \
	./hack/cluster.sh down

# kustomize root for make deploy. Default is production manifests.
# k8s-bm sets this to manifests/overlays/e2e to enable the fake GPU meter.
KUSTOMIZE_DIR ?= manifests/k8s
# Overlay patches live under manifests/k8s/patches/, outside the overlay
# directory, so kustomize needs LoadRestrictionsNone for that path.
KUSTOMIZE_FLAGS ?=

# Deploy Kepler to the K8s cluster
.PHONY: deploy
deploy: ## Deploy Kepler to K8s cluster
	kubectl kustomize $(KUSTOMIZE_FLAGS) $(KUSTOMIZE_DIR) | \
	sed -e "s|<KEPLER_IMAGE>|$(KEPLER_IMAGE)|g" | \
	kubectl apply --server-side --force-conflicts -f -

# Undeploy Kepler from the K8s cluster. Call with ignore-not-found=true to ignore resource not found errors during deletion.
.PHONY: undeploy
undeploy: ## Deploy removal from K8s cluster
	kubectl delete -k manifests/k8s --ignore-not-found=true

# docker_tag accepts an image:tag and a list of additional tags comma-separated
# it tags the image with the additional tags
# E.g. given foo:bar, a,b,c, it will tag foo:bar as foo:a, foo:b, foo:c
define docker_tag
@{ \
	set -eu ;\
	img="$(1)" ;\
	tags="$(2)" ;\
	echo "tagging container image $$img with additional tags: '$$tags'" ;\
	\
	img_path=$${img%:*} ;\
	for tag in $$(echo $$tags | tr -s , ' ' ); do \
		docker tag $$img $$img_path:$$tag ;\
	done \
}
endef

# docker_manifest_push accepts an image:tag, a list of additional tags
# comma-separated and a list of architectures space-separated. The per-arch
# images foo:bar-<arch> must already be pushed. It creates and pushes a manifest
# list for foo:bar and for each additional tag, e.g. foo:a, foo:b
# It uses buildx imagetools because buildx pushes each per-arch image as an
# index with an attestation manifest, which docker manifest create rejects.
define docker_manifest_push
@{ \
	set -eu ;\
	img="$(1)" ;\
	tags="$(2)" ;\
	img_path=$${img%:*} ;\
	tag_args="-t $$img" ;\
	for tag in $$(echo $$tags | tr -s , ' ' ); do \
		tag_args="$$tag_args -t $$img_path:$$tag" ;\
	done ;\
	echo "creating manifest list $$tag_args" ;\
	docker buildx imagetools create $$tag_args $(foreach arch,$(3),$$img-$(arch)) ;\
}
endef

# docker_push accepts an image:tag and a list of additional tags comma-separated
# it pushes the image:tag and all other images with the additional tags
# E.g. given foo:bar, a,b,c, it will push foo:bar, foo:a, foo:b, foo:c
define docker_push
@{ \
	set -eu ;\
	img="$(1)" ;\
	tags="$(2)" ;\
	echo "docker push $$img and additional tags: '$$tags'" ;\
	\
	img_path=$${img%:*} ;\
	docker push $$img ;\
	for tag in $$(echo $$tags | tr -s , ' ' ); do \
		docker push $$img_path:$$tag ;\
	done \
}
endef
