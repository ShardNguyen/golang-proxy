# Common commands. `make` alone lists them.

ADMIN := http://127.0.0.1:9090
EDGE1 := http://localhost:8080
EDGE2 := http://localhost:8081
APPS  := admin edge origin

.DEFAULT_GOAL := help
.PHONY: help build test fmt deps up down logs ps seed demo clean

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-7s %s\n", $$1, $$2}'

build: ## build bin/admin, bin/edge, bin/origin
	@mkdir -p bin
	@for app in $(APPS); do go build -o bin/$$app ./cmd/$$app || exit 1; done
	@ls bin

test: ## what every PR must pass: gofmt, vet, race tests
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo "run: make fmt" && exit 1)
	go vet ./...
	go test -race ./...

fmt: ## format all Go files
	gofmt -w .

deps: ## start only Postgres and Redis, for `go run ./cmd/...` on the host
	docker compose up -d --wait postgres redis

up: ## build images and run everything: stores, origin, admin, 2 edges
	docker compose up -d --build --wait

down: ## stop and remove all containers (data is not kept)
	docker compose down

logs: ## follow logs; pick services with s="edge1 origin"
	docker compose logs -f $(s)

ps: ## show containers
	docker compose ps

seed: ## add a route "/" -> origin with a 60s cache (for `make up`)
	curl -sS --retry 10 --retry-connrefused -X POST $(ADMIN)/api/routes \
	  -d '{"prefix":"/","upstream":"http://origin:9000","cache_ttl":60}'
	@echo

demo: seed ## show MISS, HIT-LOCAL, HIT-SHARED, then purge
	@sleep 1
	@for url in $(EDGE1)/hello $(EDGE1)/hello $(EDGE2)/hello; do \
	  printf '%-30s ' $$url; \
	  curl -s -o /dev/null -D - $$url | grep -i '^x-cache' | tr -d '\r'; \
	done
	@curl -s -X POST '$(ADMIN)/api/cache/purge?prefix=/hello'; echo

clean: ## remove built binaries
	rm -rf bin
