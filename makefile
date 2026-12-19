.PHONY: run test build docker-build migrate

run:
	go run ./cmd/server

test:
	go test ./...

build:
	go build -o bin/paysplit ./cmd/server

docker-build:
	docker build -t paysplit .

migrate:
	@for f in $$(ls internal/db/migrations/*.sql | sort); do \
		echo "running $$f"; \
		psql "$(DATABASE_URL)" -v ON_ERROR_STOP=1 -f $$f || exit 1; \
	done