export CGO_ENABLED=0

APP_NAME := ctrld-ai
# version/buildDate live in package main: -X needs the literal "main" prefix.
PKG := main

TAG_NAME := $(shell git tag -l --contains HEAD 2>/dev/null)
SHA := $(shell git rev-parse --short HEAD 2>/dev/null)
VERSION := $(if $(TAG_NAME),$(TAG_NAME),$(if $(SHA),$(SHA),dev))
BUILDTIME := $(shell date -u +'%Y-%m-%dT%H:%M:%SZ')

LDFLAGS := -s -w -X "$(PKG).version=$(VERSION)" -X "$(PKG).buildDate=$(BUILDTIME)"

GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK ?= govulncheck

.PHONY: all build test lint vuln fmt check image version clean

all: build

build:
	go build -trimpath -o $(APP_NAME) -ldflags '$(LDFLAGS)' ./cmd/ctrld-ai

# The race detector needs cgo.
test:
	CGO_ENABLED=1 go test -race -count=1 ./...

lint:
	$(GOLANGCI_LINT) run ./...

vuln:
	$(GOVULNCHECK) ./...

fmt:
	gofmt -w $$(git ls-files '*.go')

# Mirrors the CI go job.
check:
	@test -z "$$(gofmt -l $$(git ls-files '*.go'))" || { gofmt -l $$(git ls-files '*.go'); exit 1; }
	go vet ./...
	$(GOLANGCI_LINT) run ./...
	CGO_ENABLED=1 go test -race -count=1 ./...
	$(MAKE) build

# Local image for the current platform; releases are built by CI.
image:
	docker buildx build --load --build-arg VERSION=$(VERSION) --build-arg BUILD_DATE=$(BUILDTIME) -t $(APP_NAME):dev .

version:
	@echo $(VERSION)

clean:
	rm -f $(APP_NAME)
