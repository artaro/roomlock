.PHONY: up down logs seed test lint lint-api check-specs check-pr-body review-patterns ci-timings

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
	cd web && npm run lint && npx tsc --noEmit && npm test

lint: lint-api check-specs
	cd api && golangci-lint run
	cd web && npm run lint

# Checks that every requirement in the specs names a test that exists.
check-specs:
	python3 scripts/check_spec_tests.py
	python3 scripts/test_check_spec_tests.py
	python3 scripts/test_ci_changes.py

# Checks a PR body's word limits (ADR 0006): make check-pr-body < body.md
check-pr-body:
	python3 scripts/check_pr_body.py
	python3 scripts/test_check_pr_body.py

# CI wall times by kind of PR (spec 007 R1, R2). Needs the gh CLI.
ci-timings:
	python3 scripts/ci_timings.py

# Fails on malformed review-log rows and on repeating patterns not yet triaged in CONTRIBUTING.md.
review-patterns:
	python3 scripts/review_patterns.py
	python3 scripts/test_review_patterns.py

# Lints the OpenAPI contract. Version pinned to match CI.
lint-api:
	cd api && npx --yes @redocly/cli@2.77.0 lint openapi.yaml
