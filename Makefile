.PHONY: web run dev test bench up down

web:            ## build the React console into the Go binary's embed dir
	cd web && npm ci && npm run build

run: web        ## everything in one process on an in-memory bus -> http://localhost:8080
	go run ./cmd/fleetstream -role=all -bus=memory

dev:            ## hot-reloading console on :5173 (run `go run ./cmd/fleetstream` alongside)
	cd web && npm run dev

test:
	go test -race ./...
	cd web && npm test

bench:
	go test -bench=. -benchmem ./internal/dispatch

up:             ## Kafka + services -> console :8080, Kafka UI :8081
	docker compose up --build

down:
	docker compose down -v
