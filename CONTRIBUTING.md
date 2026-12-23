# Contributing

Thanks for looking at Agentgram. For anything non-trivial, **open an issue first** so we can agree on the approach.

## Development

```bash
make install
make docker-up    # API, mock agent, Redis, Postgres, web
make test
make lint
```

Laptop mode (embedded Redis + Postgres):

```bash
cd api && CONFIG_PATH=configs/config.laptop.yaml go run ./cmd/server
```

## End-to-end tests

The Playwright suite in `web/e2e` runs against a stack built from source, with
auth off (every request is the anonymous admin) and a deterministic upstream MCP
server, `api/test/mock-mcp`, that exposes `search_logs`, `get_pod_logs`,
`delete_pod` and `restart_deployment` and echoes its arguments, plus a mock
REST agent, `api/test/mock-agent`, that streams tool calls and an echo reply
(and fails on `/chat/error`). Playwright's `e2e/seed.setup.ts` registers the
agents and the LLM model the specs need through the admin API, so the suite is
self-contained:

```bash
docker compose -f docker/e2e/docker-compose.yaml up -d --build --wait
cd web && npx playwright install chromium   # first time only
E2E_EXTERNAL=1 npx playwright test
docker compose -f docker/e2e/docker-compose.yaml down -v
```

The web listens on `:3000`, the API on `:8080` and the mock on `:9100`
(reachable from the API as `http://mock-mcp:9100/mcp`). If those ports are
taken, set `E2E_WEB_PORT`, `E2E_API_PORT` and `E2E_MOCK_PORT` for compose and
`E2E_BASE_URL=http://localhost:<E2E_WEB_PORT>` and
`E2E_API_URL=http://localhost:<E2E_API_PORT>` for Playwright.

CI runs this suite on every pull request, next to the Go and web unit tests. If it
fails, the run's `playwright-report` artifact has the report and the traces.

## Pull requests

- Keep PRs focused.
- Conventional Commits: `feat:`, `fix:`, `docs:`, `test:`, `chore:`.
- Run `make test` and `make lint` before pushing.
- Add or update tests for behaviour you change.

## Good first issues

Look for the `good-first-issue` label. If none are open, documentation and getting-started gaps are always welcome.

## Code of conduct

Be kind. Harassment is not tolerated. The maintainers may refuse or revert contributions that violate that.
