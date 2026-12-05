.PHONY: up down logs seed test lint lint-api

up:      ## Start the full local stack
	docker compose up --build

down:    ## Stop the stack and remove volumes
	docker compose down -v

seed:    ## Fill the local database with 500 fake hotels and 90 days of inventory
	docker compose run --rm --entrypoint /seed api -reset

logs:
	docker compose logs -f api

test:    ## Run all tests
	cd api && go test -race ./...
	cd web && npm run lint && npx tsc --noEmit

lint: lint-api
	cd api && golangci-lint run
	cd web && npm run lint

# Lints the OpenAPI contract. Version pinned to match CI.
lint-api:
	cd api && npx --yes @redocly/cli@2.77.0 lint openapi.yaml
