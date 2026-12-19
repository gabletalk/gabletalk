# Top-level developer commands. See deploy/README.md for deployment.
.PHONY: test lint build server-test web-test dev-up dev-down

# Go build tags: "commercial" when this checkout has the commercial modules.
GO_TAGS ?= $(if $(wildcard server/internal/commercial),commercial,)

test: server-test web-test

server-test:
	cd server && go test -tags "$(GO_TAGS)" ./...

web-test:
	pnpm test

lint:
	cd server && go vet -tags "$(GO_TAGS)" ./... && golangci-lint run --build-tags "$(GO_TAGS)" ./...
	pnpm typecheck

build:
	cd server && go build -tags "$(GO_TAGS)" -o bin/app ./cmd/app
	pnpm build

dev-up:
	docker compose -f deploy/docker-compose.dev.yml up -d

dev-down:
	docker compose -f deploy/docker-compose.dev.yml down

# ---- deployment, licenses (added by M0-02 / M0-03 / M8) ----
.PHONY: docker-build licenses licenses-test dev-reset

docker-build:
	docker build -f deploy/Dockerfile -t workspace-app:local .

licenses:
	node scripts/licenses/check.mjs

licenses-test:
	node --test scripts/licenses/check.test.mjs

dev-reset:
	@read -r -p "Delete the development database volume? [y/N] " a; [ "$$a" = "y" ]
	docker compose -f deploy/docker-compose.dev.yml down -v

# ---- end-to-end (needs Docker, Go, Node; see e2e/playwright.config.ts) ----
.PHONY: e2e
e2e:
	pnpm brand
	pnpm --filter e2e exec playwright test

# ---- local development: PostgreSQL + Go server + Vite (see scripts/dev.sh) ----
.PHONY: dev
dev:
	scripts/dev.sh

# ---- the checks every commit and every release export must pass (M0-02; there is no hosted CI) ----
# Needs Docker for a throwaway PostgreSQL and S3 store, and golangci-lint v2 on PATH.
# Their host ports can be moved when something else holds them: CI_PG_PORT=55433 CI_S3_PORT=58334 make ci
CI_PG_PORT ?= 55432
CI_S3_PORT ?= 58333
.PHONY: ci
ci:
	@docker rm -f ci-local-pg ci-local-s3 >/dev/null 2>&1 || true
	docker run -d --rm --name ci-local-pg -p 127.0.0.1:$(CI_PG_PORT):5432 -e POSTGRES_USER=app -e POSTGRES_PASSWORD=ci-only -e POSTGRES_DB=app postgres:16.16-alpine >/dev/null
	docker run -d --rm --name ci-local-s3 -p 127.0.0.1:$(CI_S3_PORT):8333 $$(grep '^SEAWEEDFS_IMAGE=' deploy/versions.env | cut -d= -f2) server -dir=/data -s3 -s3.port=8333 >/dev/null
	@until docker exec ci-local-pg pg_isready -U app -d app >/dev/null 2>&1; do sleep 1; done
	@until curl -s -o /dev/null http://127.0.0.1:$(CI_S3_PORT)/; do sleep 1; done
	@# community build first, then (with the commercial modules) the commercial build on its own database
	cd server && go vet ./... && golangci-lint run ./... && TEST_S3_ENDPOINT=http://127.0.0.1:$(CI_S3_PORT) TEST_DATABASE_URL='postgres://app:ci-only@localhost:$(CI_PG_PORT)/app?sslmode=disable' go test ./... \
	  && if [ -n "$(GO_TAGS)" ]; then docker exec ci-local-pg createdb -U app app_commercial \
	    && go vet -tags "$(GO_TAGS)" ./... && golangci-lint run --build-tags "$(GO_TAGS)" ./... \
	    && TEST_S3_ENDPOINT=http://127.0.0.1:$(CI_S3_PORT) TEST_DATABASE_URL='postgres://app:ci-only@localhost:$(CI_PG_PORT)/app_commercial?sslmode=disable' go test -tags "$(GO_TAGS)" ./...; fi \
	  ; s=$$?; docker rm -f ci-local-pg ci-local-s3 >/dev/null; exit $$s
	pnpm brand && pnpm --filter web icons --check && pnpm typecheck && pnpm test && pnpm build
	node --test scripts/licenses/check.test.mjs && node scripts/licenses/check.mjs
	node --test examples/bot/bot.test.mjs
	$(MAKE) ci-static
	@if [ -f scripts/export/export.test.mjs ]; then node --test scripts/export/export.test.mjs; fi
	@if [ -d apps/mobile ]; then $(MAKE) ci-mobile; fi
	@if [ -f scripts/export/ci.mk ]; then $(MAKE) ci-modules; fi

# Static checks: no secrets in the configuration templates, deploy scripts parse (and pass shellcheck
# when installed), the Caddyfile renders in every mode.
.PHONY: ci-static
ci-static:
	@if grep -E '^[A-Z_]*(PASSWORD|SECRET|KEY)[A-Z_]*=.+' .env.example deploy/bare/app.env.example; then echo "non-empty secret in a configuration template"; exit 1; fi
	@for f in deploy/scripts/*.sh deploy/bare/*.sh deploy/lib/*.sh; do bash -n "$$f" || exit 1; done
	@if command -v shellcheck >/dev/null; then shellcheck -x deploy/scripts/*.sh deploy/bare/*.sh deploy/lib/*.sh; else echo "warning: shellcheck not installed, skipped (brew install shellcheck)"; fi
	@bash deploy/lib/lib.test.sh

# Dart SDK and Flutter app (commercial edition only; skipped when apps/mobile is absent).
.PHONY: ci-mobile
ci-mobile:
	cd packages/client_sdk_dart && dart pub get && dart analyze && dart test
	cd apps/mobile && node tool/gen_icons.mjs --check && node tool/gen_push_strings.mjs --check && flutter pub get && flutter analyze && flutter test

# Everything, including the slow parts: browser end-to-end tests and the production image.
.PHONY: ci-full
ci-full: ci e2e docker-build

# Checks that exist only in the main repository.
-include scripts/export/ci.mk
