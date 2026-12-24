# Define the Go binary and output directory
GO ?= go
OUTPUT_DIR ?= ./bin
PROJECT_NAME ?= gitlab-achievements
MAIN_FILE ?= .
DOCKERFILE ?= Containerfile
DOCKER_ENGINE ?= podman
GO_BUILD_FLAGS ?= -buildvcs=true
# Version stamped into the binary (make build version=v1.2.3). Unset, it is
# read from the VCS build info at runtime.
version ?=
LDFLAGS ?= $(if $(version),-X github.com/boxboxjason/gitlab-achievements/cmd.version=$(version))
CHART_DIR ?= chart
# Placeholder values for the settings the chart requires, so it can be
# rendered without a real instance behind it.
CHART_TEST_VALUES ?= --set config.gitlabUrl=https://gitlab.example.com \
	--set config.achievementsNamespace=achievements \
	--set config.publicUrl=https://achievements.example.com \
	--set secrets.existingSecret=credentials

# Versions of the Go tools installed on demand by the targets below.
# Kept as annotated variables so Renovate bumps them (see renovate.json customManagers).
# renovate: datasource=go depName=gotest.tools/gotestsum
gotestsum_version := v1.13.0
# renovate: datasource=go depName=github.com/golangci/golangci-lint/v2
golangci_lint_version := v2.16.0
# renovate: datasource=go depName=golang.org/x/vuln
govulncheck_version := v1.11.0
# renovate: datasource=go depName=github.com/norwoodj/helm-docs
helm_docs_version := v1.16.1

# Default target
.DEFAULT_GOAL := build

# Frontend. `make build` compiles whatever web/dist holds, which is only a
# placeholder until web/build has run, so a Go-only checkout still builds
# (it serves the API alone). `make build/all` builds both, as the image does.
WEB_DIR ?= web
NPM ?= npm

web/deps:
	cd $(WEB_DIR) && $(NPM) ci --no-audit --no-fund

web/build: web/deps
	cd $(WEB_DIR) && $(NPM) run build

web/test: web/deps
	cd $(WEB_DIR) && $(NPM) run typecheck && $(NPM) test

# The frontend against fixture data, no GitLab needed: http://localhost:5173
web/dev: web/deps
	cd $(WEB_DIR) && $(NPM) run dev:mock

# The Go build must not start until web/dist holds the build it embeds,
# which listing both as prerequisites wouldn't guarantee under make -j.
build/all: web/build
	$(MAKE) build

# Download dependencies
deps:
	@echo "Downloading dependencies..."
	$(GO) mod download

# Build target
build: deps
	@echo "Building the binary..."
	$(GO) build $(GO_BUILD_FLAGS) -ldflags '$(LDFLAGS)' -o $(OUTPUT_DIR)/$(PROJECT_NAME) $(MAIN_FILE)

# Lint target
lint: deps
	@command -v golangci-lint >/dev/null 2>&1 || { echo "Installing golangci-lint..."; go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(golangci_lint_version); }
	@echo "Running golangci-lint..."
	golangci-lint run ./...

# Vulnerability check: known vulnerabilities reachable from this module's code
vulncheck: deps
	@command -v govulncheck >/dev/null 2>&1 || { echo "Installing govulncheck..."; go install golang.org/x/vuln/cmd/govulncheck@$(govulncheck_version); }
	govulncheck ./...

dependency-check:
	@echo "Running dependency-check..."
	dependency-check --nvdApiKey $(NVD_API_KEY) --scan ./ --format ALL --out dependency-check/ --enableExperimental

# Test target
test: deps
	@command -v gotestsum >/dev/null 2>&1 || { echo "Installing gotestsum..."; go install gotest.tools/gotestsum@$(gotestsum_version); }
	@mkdir -p codequality
	gotestsum --junitfile codequality/unit-tests.xml --format-icons octicons -- -coverprofile=codequality/coverage.out -covermode=atomic ./...
	@echo "Coverage report generated: codequality/coverage.html"


# The invariant proofs and their Go checks, see _proofs/README.md
proofs: proofs/lean proofs/go

# Build the Lean proofs and check the links to them (needs elan)
proofs/lean:
	./_proofs/check.sh

# Run the Go checks of the proofs
proofs/go: deps
	./_proofs/run.sh

# Regenerate the documentation pages derived from the CLI definition (docs/content/docs/cli-reference.md).
# `make test` fails when the committed page is stale.
docs-generate:
	@echo "Regenerating the generated documentation pages..."
	UPDATE_DOCS=1 $(GO) test ./cmd -run '^TestCLIReference$$' -count=1

# Build the documentation site into docs/public (needs the extended Hugo, see CONTRIBUTING.md).
docs: docs-generate
	@command -v hugo >/dev/null 2>&1 || { echo "hugo (extended) is required, see https://gohugo.io/installation/"; exit 1; }
	hugo --source docs --gc --minify

# Serve the documentation site with live reload.
docs-serve:
	@command -v hugo >/dev/null 2>&1 || { echo "hugo (extended) is required, see https://gohugo.io/installation/"; exit 1; }
	hugo server --source docs

# Docker target
package:
	@echo "Building Docker image..."
	$(DOCKER_ENGINE) build -t $(PROJECT_NAME):dev -f $(DOCKERFILE) .

# Helm chart targets. chart-lint renders every optional piece too, since a
# template that only breaks when an Ingress or the backfill Job is enabled
# still breaks somebody's install.
helm/lint:
	@echo "Linting the Helm chart..."
	helm lint $(CHART_DIR) $(CHART_TEST_VALUES)
	@helm template release $(CHART_DIR) $(CHART_TEST_VALUES) \
		--set ingress.enabled=true \
		--set config.backfill.mode=off \
		--set backfillJob.enabled=true > /dev/null
	@echo "Chart renders."

helm/template:
	@echo "Packaging the Helm chart..."
	helm template gitlab-achievements --debug $(CHART_DIR)

# Generate the chart README from the values.yaml comments
helm/docs:
	@command -v helm-docs >/dev/null 2>&1 || { echo "Installing helm-docs..."; go install github.com/norwoodj/helm-docs/cmd/helm-docs@$(helm_docs_version); }
	helm-docs --chart-search-root $(CHART_DIR)

# Phony targets
.PHONY: deps build build/all lint vulncheck dependency-check test proofs proofs/lean proofs/go docs-generate docs docs-serve package helm/lint helm/template helm/docs web/deps web/build web/test web/dev
