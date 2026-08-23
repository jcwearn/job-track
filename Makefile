GOLANGCI_VERSION := $(shell cat .golangci-lint-version)
IMAGE ?= ghcr.io/jcwearn/job-track
LOCAL_DSN ?= postgres://jobtrack:jobtrack@localhost:5433/jobtrack?sslmode=disable

# A SEPARATE database, on the same server. The store tests truncate every table
# they touch, so pointing them at the development database means `make test-all`
# silently deletes whatever `make dev` is serving -- which is exactly what
# happened once before this existed.
TEST_DSN ?= postgres://jobtrack:jobtrack@localhost:5433/jobtrack_test?sslmode=disable
CONFIG ?= config.example.json

# 8080 is a busy port on a development machine. Override both if something else
# already has them: `make dev PORT=8090 PROXY_PORT=7341`.
PORT ?= 8080
PROXY_PORT ?= 7331

.PHONY: help
help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

.PHONY: generate
generate: ## Regenerate templ output
	go tool templ generate

.PHONY: build
build: generate ## Build the binary into bin/
	CGO_ENABLED=0 go build -trimpath -o bin/job-track ./cmd/job-track

.PHONY: db
db: ## Start the local Postgres and wait for it
	docker compose up -d postgres
	@until docker compose exec -T postgres pg_isready -U jobtrack >/dev/null 2>&1; do sleep 1; done
	@docker compose exec -T postgres psql -U jobtrack -tAc \
		"SELECT 1 FROM pg_database WHERE datname='jobtrack_test'" | grep -q 1 || \
		docker compose exec -T postgres createdb -U jobtrack jobtrack_test
	@echo "postgres ready on :5433 (dev: jobtrack, tests: jobtrack_test)"

.PHONY: db-down
db-down: ## Stop the local Postgres (keeps the volume)
	docker compose down

.PHONY: migrate
migrate: db ## Apply migrations to the local database
	JOBTRACK_DATABASE_URL="$(LOCAL_DSN)" go run ./cmd/job-track -migrate

.PHONY: seed
seed: migrate ## Alias for `make config`
	JOBTRACK_DATABASE_URL="$(LOCAL_DSN)" go run ./cmd/job-track -config $(CONFIG)

.PHONY: run
run: generate migrate ## Run locally on $(PORT), no reload
	JOBTRACK_DATABASE_URL="$(LOCAL_DSN)" JOBTRACK_ADDR=":$(PORT)" go run ./cmd/job-track

# The development loop: edit a .templ or .go file, see it in the browser.
#
# templ's own watcher does all of it -- regenerate, rebuild, restart, and
# reload the tab -- so there is no third-party reloader here and nothing to
# install. It serves a proxy on $(PROXY_PORT) that injects the reload script and
# forwards to the app on $(PORT); open the proxy, not the app, or nothing
# reloads.
.PHONY: dev
dev: db migrate ## Run with live reload (open http://localhost:$(PROXY_PORT))
	@echo "job-track on http://localhost:$(PROXY_PORT)  (proxying :$(PORT), live reload on)"
	JOBTRACK_DATABASE_URL="$(LOCAL_DSN)" JOBTRACK_ADDR=":$(PORT)" JOBTRACK_LOG_LEVEL=debug \
		go tool templ generate --watch \
			--proxy="http://localhost:$(PORT)" --proxyport=$(PROXY_PORT) \
			--open-browser=false \
			--cmd="go run ./cmd/job-track"

.PHONY: config
config: db migrate ## Apply a config file (CONFIG=path, defaults to the example)
	JOBTRACK_DATABASE_URL="$(LOCAL_DSN)" go run ./cmd/job-track -config $(CONFIG)

.PHONY: test
test: generate ## Run the unit tests with the race detector
	go test -race ./...

# The store tests are the ones that matter, and they are all SQL, so they need a
# real Postgres. `make test` skips them; this target is the one that does not.
.PHONY: test-all
test-all: generate db ## Run every test, including the ones needing Postgres
	JOBTRACK_TEST_DATABASE_URL="$(TEST_DSN)" go test -race ./...

.PHONY: cover
cover: generate db ## Write and open a coverage report
	JOBTRACK_TEST_DATABASE_URL="$(TEST_DSN)" go test -race -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html
	@echo "wrote coverage.html"

# Uses the same version CI does, read from the same file, so "passes locally"
# and "passes in CI" mean the same thing.
.PHONY: lint
lint: generate ## Lint with the pinned golangci-lint
	@command -v golangci-lint >/dev/null 2>&1 || { \
		echo "golangci-lint not installed. Wanted v$(GOLANGCI_VERSION):"; \
		echo "  brew install golangci-lint   # or see https://golangci-lint.run/docs/welcome/install/"; \
		exit 1; }
	@have=$$(golangci-lint version --short 2>/dev/null || golangci-lint --version | awk '{print $$4}'); \
	case "$$have" in \
		$(GOLANGCI_VERSION)*) ;; \
		*) echo "warning: golangci-lint $$have installed, .golangci-lint-version pins $(GOLANGCI_VERSION)" ;; \
	esac
	golangci-lint run ./...

.PHONY: fmt
fmt: ## Rewrite formatting in place
	go tool templ fmt .
	golangci-lint fmt

# Guards against committing anything from a real search into a public repo.
#
# The list of terms lives in private/denylist.txt, which is gitignored, because
# a denylist of the things you must not publish is itself a list of those
# things. One term per line; blank lines and # comments ignored.
#
# This exists because it went wrong: doc comments illustrating the parser's
# message shapes used the real companies they were derived from, and the check
# that would have caught it was chained onto the commit with && rather than
# gating it.
.PHONY: scrub-check
scrub-check: ## Fail if any tracked file matches private/denylist.txt
	@if [ ! -f private/denylist.txt ]; then \
		echo "no private/denylist.txt — nothing to check against"; exit 0; fi
	@terms=$$(grep -vE '^\s*(#|$$)' private/denylist.txt | paste -sd'|' -); \
	hits=0; \
	for f in $$(git ls-files | grep -v '^static/vendor/'); do \
		if grep -inE "$$terms" "$$f" >/dev/null 2>&1; then \
			echo "LEAK $$f"; grep -inE "$$terms" "$$f" | head -3 | sed 's/^/     /'; hits=1; \
		fi; \
	done; \
	if [ $$hits -eq 1 ]; then echo; echo "tracked files match the denylist — do not commit"; exit 1; fi; \
	echo "clean — no tracked file matches the denylist"

.PHONY: tidy
tidy: ## Tidy go.mod and go.sum
	go mod tidy

.PHONY: docker-build
docker-build: ## Build the container image
	docker build -t $(IMAGE):dev .

# htmx is vendored with its version in the filename, so the path is the pin and
# a bump means a new file plus the <script> tag in layout.templ. Renovate
# deliberately does NOT manage this: a regex manager could rewrite the version
# string in the template, but it cannot rename a file, so every bump it opened
# would be a broken build. A few times a year, by hand, is the honest answer.
HTMX_VERSION ?= 2.0.10

.PHONY: vendor-htmx
vendor-htmx: ## Re-vendor htmx (set HTMX_VERSION)
	@set -eu; \
	curl -fsSL -o static/vendor/htmx-$(HTMX_VERSION).min.js \
		https://unpkg.com/htmx.org@$(HTMX_VERSION)/dist/htmx.min.js; \
	echo "vendored htmx $(HTMX_VERSION)"; \
	echo "now update the <script> tag in internal/ui/layout.templ,"; \
	echo "the SHA-384 in static/vendor/VENDOR.md,"; \
	echo "and delete the file this replaces."

.PHONY: clean
clean: ## Remove build output
	rm -rf bin coverage.out coverage.html
