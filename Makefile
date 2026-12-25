.PHONY: run worker fmt test vet build check sqlc migrate-up migrate-down swagger

SQLC_IMAGE ?= sqlc/sqlc:1.28.0

run:
	go run ./cmd/api

worker:
	go run ./cmd/worker

fmt:
	gofmt -w .

test:
	go test ./...

vet:
	go vet ./...

build:
	go build ./...

swagger:
	swag init -g cmd/api/main.go -o docs --outputTypes go

sqlc:
	@if command -v sqlc >/dev/null 2>&1; then \
		sqlc generate; \
	else \
		docker run --rm -v "$(CURDIR):/src" -w /src $(SQLC_IMAGE) generate; \
	fi

migrate-up:
	migrate -path migrations -database "$(DATABASE_URL)" up

migrate-down:
	migrate -path migrations -database "$(DATABASE_URL)" down 1

check: test vet build

.PHONY: init generate seed dev lint test-integration benchmark

init:
	go run ./tools/init --name "$(name)" --module "$(module)" $(args)

generate:
	go run ./tools/generator --module "$(module)" $(args)

seed:
	go run ./tools/seed $(args)

dev:
	go run github.com/air-verse/air@v1.63.0 -c .air.toml

lint: vet
	gofmt -l .

test-integration benchmark: export TEST_DATABASE_URL := $(TEST_DATABASE_URL)

test-integration:
	$(if $(strip $(TEST_DATABASE_URL)),,$(error Set TEST_DATABASE_URL to a disposable database))
	go test -count=1 ./...

benchmark:
	$(if $(strip $(TEST_DATABASE_URL)),,$(error Set TEST_DATABASE_URL to a disposable database))
	go test ./internal/modules/users -run "^$$" -bench BenchmarkGetUserByID -benchmem
