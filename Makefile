.PHONY: run test bench up down
run:            ## zero-infra demo on an in-memory bus -> http://localhost:8080
	go run ./cmd/fleetstream -role=all -bus=memory
test:
	go test -race ./...
bench:
	go test -bench=. -benchmem ./internal/dispatch
up:             ## Kafka + services -> console :8080, Kafka UI :8081
	docker compose up --build
down:
	docker compose down -v
