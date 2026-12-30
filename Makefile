VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

GOBIN := $(shell go env GOPATH)/bin
export PATH := $(PATH):$(GOBIN)

.PHONY: help fmt fmt-fix lint test build vuln clean dev up down public password backup backup-test android-test android-build

help: ## Show targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "%-12s %s\n", $$1, $$2}'

fmt: ## Fail if any Go file is not gofmt-formatted
	@out="$$(gofmt -l $$(git ls-files -co --exclude-standard '*.go'))"; if [ -n "$$out" ]; then echo "not formatted:"; echo "$$out"; exit 1; fi

fmt-fix: ## Format Go files in place
	gofmt -w $$(git ls-files -co --exclude-standard '*.go')

lint: ## go vet + golangci-lint
	go vet ./...
	golangci-lint run ./...

test: ## Tests with race detector and coverage
	go test -race -count=1 -coverprofile=coverage.out ./...

build: ## Build every binary under cmd/ into dist/
	@mkdir -p dist
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o dist/ ./cmd/...

dev: ## Run the server on the host
	go run ./cmd/server

up: ## Run the server in Docker and wait until it is healthy
	VERSION=$(VERSION) docker compose up -d --build --wait

public: ## Run the server and its Cloudflare Tunnel (needs a token in .env)
	@test -f .env || { echo "no .env: run scripts/init_env.sh first" >&2; exit 1; }
	@grep -Eq '^CLOUDFLARE_TUNNEL_TOKEN=.+' .env || { echo "CLOUDFLARE_TUNNEL_TOKEN is empty in .env" >&2; exit 1; }
	VERSION=$(VERSION) docker compose --profile public up -d --build --wait

down: ## Stop the Docker stack, including the tunnel
	docker compose --profile public down

password: ## Set a password in the running stack (ACCOUNT=lider or reserva)
	scripts/set_password.sh "$(ACCOUNT)"

backup: ## Upload a backup of the running database (settings in .env)
	scripts/backup.sh

backup-test: ## Test backup and restore against a local S3 stand-in (Docker)
	scripts/backup_test.sh

vuln: ## Known vulnerabilities in the module and the standard library
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

android-test android-build: export ANDROID_HOME ?= $(HOME)/Android/Sdk

# Gradle needs a JDK, and the java on PATH may be only a runtime.
android-test android-build: export JAVA_HOME ?= $(patsubst %/bin/javac,%,$(shell readlink -f "$$(command -v javac)"))

android-test: ## Unit tests and lint of the Android apps
	cd android && ./gradlew test lint

android-build: ## Debug APK of the Android apps
	cd android && ./gradlew assembleDebug

clean: ## Remove build output
	rm -rf dist coverage.out
