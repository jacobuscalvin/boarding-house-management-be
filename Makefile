# Backend developer shortcuts. Copy .env.example to .env and adjust values first.
# GNU Make on Windows uses cmd.exe for recipes; the targets below work there and
# on Unix-like systems.

ifneq (,$(wildcard ./.env))
include ./.env
export DATABASE_URL TEST_DATABASE_URL APP_ADDR APP_TIMEZONE
export COOKIE_NAME COOKIE_SECURE SESSION_TTL SESSION_IDLE_TTL
export ADMIN_EMAIL ADMIN_PASSWORD
endif

GO ?= go
ifeq ($(OS),Windows_NT)
EXE := .exe
else
EXE :=
endif

.DEFAULT_GOAL := help
.PHONY: help run seed build test test-cover vet fmt tidy check clean

help:
	@echo Available backend targets:
	@echo   make run        Start the API using .env values
	@echo   make seed       Create the local demo admin and seed data (idempotent)
	@echo   make build      Build bhm-api$(EXE) and bhm-seed$(EXE)
	@echo   make test       Run all Go tests; tests reset TEST_DATABASE_URL's schema
	@echo   make test-cover Run tests with a coverage summary
	@echo   make vet        Run go vet across all packages
	@echo   make fmt        Format Go source files
	@echo   make tidy       Tidy go.mod/go.sum
	@echo   make check      Run vet and all tests
	@echo   make clean      Remove built binaries

run:
	$(GO) run ./cmd/api

seed:
	$(GO) run ./cmd/seed

build:
	$(GO) build -o bhm-api$(EXE) ./cmd/api
	$(GO) build -o bhm-seed$(EXE) ./cmd/seed

test:
	@echo Running Go tests. TEST_DATABASE_URL schema will be reset by the suite.
	$(GO) test ./...

test-cover:
	@echo Running Go tests with coverage. TEST_DATABASE_URL schema will be reset.
	$(GO) test -cover ./...

vet:
	$(GO) vet ./...

fmt:
	$(GO) fmt ./...

tidy:
	$(GO) mod tidy

check: vet test

ifeq ($(OS),Windows_NT)
clean:
	-del /Q /F bhm-api.exe 2>NUL
	-del /Q /F bhm-seed.exe 2>NUL
else
clean:
	rm -f bhm-api bhm-seed
endif

