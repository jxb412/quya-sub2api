# Quya Sub2API

Quya Sub2API is the personal maintained distribution of the Sub2API gateway.
It provides account management, API-key authentication, quota billing, model
routing, failover, concurrency control, and an administration console for
OpenAI, Anthropic, Gemini, Grok, and compatible providers.

- Repository: <https://github.com/jxb412/quya-sub2api>
- Upstream source: <https://github.com/Wei-Shaw/sub2api>
- Chinese documentation: [README_CN.md](README_CN.md)

## Scope

This repository contains the gateway backend, Vue frontend, deployment files,
database migrations, and project documentation. It does not include unrelated
proxy, payment-frontend, inspection, or sibling project directories.

The custom distribution includes OpenAI inbound protocol pre-selection,
independent `openai_responses_only` routing, Codex restriction-aware failover,
risk-control filtering by account plan type, release checks against this
repository, and opt-in first-run/database initialization.

## Important Notes

- Do not run `git reset --hard`, `git checkout --`, or destructive data-volume commands against this repository or production deployment.
- Do not reboot or restart production services without an explicit maintenance decision.
- Back up PostgreSQL, Redis, `.env`, configuration files, and Docker data volumes before upgrades.
- Applied migrations are immutable. Add a new migration file instead of editing an applied migration.
- Production defaults are `SETUP_ENABLED=false`, `AUTO_SETUP=false`, and `DATABASE_INITIALIZATION_ENABLED=false`.
- These flags disable first-run installation and startup schema/bootstrap writes; normal application database reads and writes remain enabled.
- If an upstream release adds migrations, temporarily enable `DATABASE_INITIALIZATION_ENABLED=true`, validate the upgrade, then disable it again.

## Deployment

The recommended production deployment is Docker Compose with local data directories:

```bash
cp deploy/.env.example deploy/.env
# Set POSTGRES_PASSWORD, JWT_SECRET, TOTP_ENCRYPTION_KEY, and deployment values.
cd deploy
docker compose -f docker-compose.local.yml up -d
docker compose -f docker-compose.local.yml ps
docker compose -f docker-compose.local.yml logs --tail=100 sub2api
```

For a brand-new installation, explicitly set all three variables in `.env`:

```dotenv
SETUP_ENABLED=true
AUTO_SETUP=true
DATABASE_INITIALIZATION_ENABLED=true
```

After installation, set them back to `false`. Preserve the existing `/app/data`,
PostgreSQL, and Redis volumes in production.

Read [deploy/README.md](deploy/README.md), [deploy/EDGE_SECURITY.md](deploy/EDGE_SECURITY.md),
and [deploy/config.example.yaml](deploy/config.example.yaml) for full deployment,
backup, reverse-proxy, and configuration instructions.

## Release and Update

The GitHub Actions release workflow is triggered by a stable `v*` tag. After CI
passes, create a tag such as `v0.2.2`. The workflow publishes:

```text
ghcr.io/jxb412/sub2api:0.2.2
ghcr.io/jxb412/sub2api:latest
```

Docker servers pull the published image and recreate only the application
container; they do not need to build the image locally. The Compose image must
point to the custom repository. `docker pull` alone does not restart services.

The built-in release checker reads releases from this repository and is intended
for binary/systemd deployments. Docker deployments still pull and recreate the
application image.

To merge upstream changes without replacing custom work:

```bash
git fetch origin
git fetch upstream
git switch -c sync/upstream-YYYY-MM-DD origin/main
git merge --no-ff upstream/main
```

Resolve conflicts explicitly, run the checks, and merge the sync branch only
after review. Never replace `main` with `upstream/main` using a hard reset.

## TypeSafe / Jev Support

Sub2API supports TypeSafe and Ollama Cloud API-key accounts through the native, non-streaming System One protocol.

- Platforms: `typesafe` and `ollama_cloud`; account type: API Key
- Default upstream: `https://api.typesafe.ai` for TypeSafe; Ollama Cloud accounts use their configured Ollama Cloud upstream
- Public endpoint: `POST /v1/systemone`, the native System One protocol endpoint; it is not limited to a single model name
- Models: for TypeSafe accounts, public models are the keys of `credentials.model_mapping` (an empty mapping defaults to `jev-latest`, which `/v1/models` also returns for TypeSafe groups). This allows e.g. `jev-1.16.0` as a public model, or mapping `jev-latest` → `jev-1.16.0`.
- Ollama Cloud API-key accounts can also serve `/v1/systemone` for models declared via `model_mapping` keys or `extra.allowed_models` (for example the System One model `clef-2`).
- Models must be priceable (base, group, or channel pricing); unpriced models are rejected with HTTP `400` before any upstream call.
- Questions: `noul`, `choice`, and `score`

Requests and successful responses retain the native System One JSON structure. This endpoint is not compatible with Chat Completions, Responses, Anthropic Messages, or streaming clients.

Question validation follows the TypeSafe OpenAPI wire schema (also used by SDK v0.5.7). `instructions` may be omitted or `null` for all question types. Noul `criteria` may be omitted or `null`; its `true`/`false` descriptions and Choice descriptions accept strings, objects, arrays, or `null`. Score `criteria` must be a non-empty array of string, object, or array descriptions; a single level is valid. SDK integer-keyed Score maps are normalized to arrays by the SDK before sending.

```bash
curl https://your-sub2api.example.com/v1/systemone \
  -H 'Authorization: Bearer sk-your-sub2api-key' \
  -H 'Content-Type: application/json' \
  --data '{"model":"jev-latest","state":"Text to evaluate","questions":{"safety":{"type":"noul","instructions":"Evaluate whether the text is unsafe"}}}'
```

The built-in price for `jev-latest`, versioned `jev-*` IDs (for example `jev-1.16.0`, `jev-1.14.0`, `jev-1.13.0`), and the `jev-preview` alias is the standard `$0.042` per million input tokens, with `$0` for output tokens; Clef and Clef-2 are `$0.24` per million input tokens, with output free. Base (LiteLLM/fallback), group, or channel pricing can override these prices. Models without pricing on the billing resolution chain are rejected with HTTP `400` before any upstream call. Credential, billing, permission, rate-limit, overload, server, and network failures (`401`, `402`, `403`, `429`, `529`, `5xx`, transport errors) use the existing account error policy (including custom error codes and temporary-unschedulable rules) and fail over to another account; request errors (`400`, `413`, and `422`) are returned without retrying another account and never change account state. TypeSafe groups (and Composite requests routed to TypeSafe) reject Messages, Chat Completions, Responses, and count_tokens requests with `404`.

## Project Layout

```text
backend/       Go gateway, handlers, services, repositories, migrations
frontend/      Vue 3 frontend, API clients, views, stores, i18n
deploy/        Docker Compose, Dockerfiles, environment/config templates
docs/          Feature, payment, API, operations, and security documentation
openspec/      Project proposals and design records
```

## Development Checks

```bash
cd backend
go test -tags=unit ./...
go test -tags=integration ./...
golangci-lint run ./...

cd ../frontend
pnpm install --frozen-lockfile
pnpm typecheck
pnpm test:run
pnpm build
```

Use Go 1.27.5 and pnpm. If a tool is unavailable, report that check as not run.

## Documentation Index

- [Quya customization register, history and upstream merge rules](docs/quya/README.md)
- [Chinese project guide](README_CN.md)
- [Project handoff and operations](docs/PROJECT_HANDOFF_CN.md)
- [Development guide](DEV_GUIDE.md)
- [Deployment guide](deploy/README.md)
- [Docker image notes](deploy/DOCKER.md)
- [Edge security](deploy/EDGE_SECURITY.md)
- [Payment](docs/PAYMENT.md)
- [Composite groups](docs/COMPOSITE_GROUPS.md)
- [Async image tasks](docs/ASYNC_IMAGE_TASKS.md)
- [Admin payment integration API](docs/ADMIN_PAYMENT_INTEGRATION_API.md)

Review [LICENSE](LICENSE) and [docs/legal/](docs/legal/). Operate the service only with
the required upstream authorization and in accordance with applicable laws,
provider terms, privacy obligations, and customer agreements.
