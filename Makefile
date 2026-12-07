.PHONY: build build-web build-go run dev-go dev-web test clean docker-build docker-up docker-down docker-logs

GO := GO111MODULE=on go

build-web:
	cd web && npm install && npm run build

build-go:
	$(GO) build -o bin/logsentinel ./cmd/server

build: build-web build-go

run: build
	./bin/logsentinel

dev-go:
	$(GO) run ./cmd/server

dev-web:
	cd web && npm run dev

test:
	$(GO) test -v ./...

docker-build:
	docker compose build

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f logsentinel

clean:
	rm -rf bin/ web/dist/
