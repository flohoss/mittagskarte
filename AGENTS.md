# Agent Guidance

Read before making changes. Rule-oriented and self-contained.

## Stack

- **Backend:** Go + PocketBase v0.39 on `:8090`. Serves frontend dist, `/api/restaurants/scrape`, `sitemap.xml`.
- **Frontend:** Vue 3 + Vite + Tailwind v4 + daisyUI. Built to `frontend/dist`, served by backend. UI is hardcoded German.
- **Auth:** Email/password via PocketBase `users` collection. No OIDC.
- **Scraping:** Playwright (Go) for browser-based scraping, SnapOtter for image/PDF → WebP. Cron-driven per-restaurant.

## Architecture

- `main` — entry only. `config` — env (`caarlos0/env`). `api` — HTTP routes, rate limits, SSR-lite template injection.
- `internal/mittag` — orchestrator (cron, scrape queue, menu pipeline). `internal/restaurant` — domain model, data access, slugs.
- `internal/{sitemap,snapotter,web,placeholder}` — sitemap/robots, SnapOtter client, Playwright wrapper, placeholder images.
- `pkg/` — `checksum` (CRC32 dedup), `curl` (HTTP), `fsutil` (fs utils), `pdfinfo` (poppler-utils), `snapotter` (ogen-generated, do not edit).
- `migrations/` — PocketBase migrations (auto-run on serve).
- Frontend: `backendClient.ts` (PB SDK, auth, realtime), `config.ts`, `router.ts`, `stores/` (`useFavorites`, `useLogin`, `useRestaurants`), `composables/` (`useNow`, `usePrefersDark`), `models/`, `utils/` (pure, vitest tests), `views/` (`HomeView`, `RestaurantView`, `PrivacyView`).
- Icons: `@iconify/tailwind4` plugin, CSS classes `icon-[<set>--<name>]`.

## Principles

- **CLEAN code.** Small functions, single responsibility, descriptive names, no dead code, no overengineering.
- **No comments.** Use descriptive function or service names instead.
- **No code markers** like `// ... existing code ...` in edits.
- Go imports: stdlib → external → internal (`github.com/flohoss/mittagskarte/...`), each block alphabetical.
- Never edit generated files (`backend/pkg/snapotter/`).

## Conventions

### PocketBase rules

- `nil` = superuser-only. `""` = public (avoid unless intentional).
- `publicRule()` → `""` (public read). `authRule()` → `@request.auth.id != ""` (authed).
- Expose minimum rules. Server-side-only collections: leave Create/Update/Delete as `nil`.
- `@request.auth.isAdmin` is invalid. Use `nil` for superuser-only.
- `users.CreateRule` is `nil` (superuser-only) so there is no self signup; superusers create accounts.

### Dev vs prod

`!Dev` toggles prod-only features. `Dev` from `DEV` env (`false` default). Prod: SMTP, gzip (non-admin), trusted proxy, rate limiting, OTP/MFA. `SkipSuccessActivityLog` on `/health`, `/sitemap.xml`, `/robots.txt`, frontend.

### Frontend serving (SSR-lite)

Backend parses `dist/index.html` as Go `text/template`, injects `window.__RESTAURANTS__` (JSON), `window.__EMAIL__` (base64) and `window.__BUYMEACOFFEE__` (URL). Frontend hydrates from globals, then subscribes to realtime.

### Scrape pipeline

1. Cron → `Scraper.Enqueue` (dedup + cooldown)
2. Single-worker queue: `scrape` (Playwright) / `download` (HTTP) / `upload` (manual)
3. `processToWebp`: PDF → SnapOtter → PNG → stitch → WebP; or image → WebP
4. CRC32 vs latest hash → reject unchanged (`ErrMenuUnchanged`)
5. Store menu → retention cleanup (`restaurants.menus` MaxSelect)
6. Realtime broadcast: `restaurants/status` → `{id, status, coolDownSeconds}`

Screenshots are captured with `DeviceScaleFactor: 2`, so scraped HTML menus keep readable text when the stored WebP is scaled down. Uploads are never upscaled: SnapOtter only shrinks, so a small source image (e.g. a 720x1280 phone photo) stays at its native resolution.

Before converting, `processToWebp` may skip unchanged PDFs via `pdfinfo` metadata — but only when the PDF exposes `CreationDate`/`ModDate` (`pdfMetadataIdentifiesContent`). Template PDFs without those timestamps (e.g. Da Mamma) keep constant metadata across new editions, so metadata alone is never treated as proof the content is unchanged and the CRC32 check stays authoritative.

All SnapOtter calls go through `internal/snapotter/transport.go`: it retries transport errors and `429`/`5xx` statuses up to three attempts with exponential backoff plus jitter, caps each request at `RequestTimeout`, and spools multipart bodies to a temp file so uploads replay in full on retry. Non-retryable errors (`400`, `401`, `413`, `422`) return immediately, so a genuinely broken file still fails fast.

## Tooling — always via Docker Compose, never on the host

- **Dev server:** `docker compose up --build --force-recreate` (separate backend and frontend containers).
  - URLs: frontend `:5173`, backend `:8090`, dashboard `:8090/_/`, SnapOtter `:1349`.
  - Services: `backend` (air hot reload), `frontend` (Vite), `snapotter`, `snapotter-schema`, `ogen`, `go`, `npm`, `release`.
- **Code generation:** `docker compose run --rm ogen` — generates the SnapOtter client via [ogen](https://github.com/ogen-go/ogen) from OpenAPI spec (filtered to `/api/v1/(tools|download|pipeline|admin|features)`), output in `backend/pkg/snapotter/api/` (gitignored).
- **Tests (backend):** `docker compose --profile test run --rm test-backend sh -c "go generate ./pkg/snapotter && go test ./..."`
- **Coverage:** `docker compose --profile test run --rm test-backend sh -c "go generate ./pkg/snapotter && ./coverage/coverage.sh"` — writes `backend/coverage.out` and strips generated files (ogen API, detected by the `// Code generated ... DO NOT EDIT.` marker).
- **Coverage badge:** `sh backend/coverage/coverage-badge.sh backend/coverage.out` — writes `backend/coverage/coverage.svg`, which CI commits to `main` when the value changes.
- **Format (Go):** `docker compose run --rm go fmt ./...`
- **Format (all non-Go files):** `docker compose run --rm format`

Run formatting after every code change, even small edits. Only commit if all pass.

## Common Commands

```sh
docker compose run --rm npm install
docker compose run --rm --entrypoint npx npm --yes npm-check-updates -u && docker compose run --rm npm install
docker compose run --rm go get -u ./...
docker compose run --rm go mod tidy
docker compose run --rm go fmt ./...
docker compose run --rm npm run build
```

### Playwright driver version

`playwright-go` in `go.mod` and `V_PLAYWRIGHT` in `compose.yml` must match. After `go get -u`, if `playwright-go` was upgraded, update `V_PLAYWRIGHT` to the same version and rebuild:

```sh
docker compose up --build --force-recreate backend
```

A mismatch causes: `could not start playwright: please install the driver (vX.Y.Z) first`.

### TypeScript major

`vue-tsc` breaks on TS majors it doesn't support yet (`ERR_PACKAGE_PATH_NOT_EXPORTED` for `./lib/tsc`). After `npm-check-updates -u`, if `typescript` was bumped to a new major, check if `vue-tsc` supports it (`docker compose run --rm npm run build`). If not, revert `typescript` in `frontend/package.json` to the previous major before installing.

**Root cause (TS 7):** `typescript@7` added an `exports` map that hides `./lib/tsc`, which vue-tsc needs via `require.resolve('typescript/lib/tsc')`. The file still ships; it's just not exported.

**Quick check whether a new TS major is ready (fast, no build needed):**

1. `npm view typescript@<new-major>.x exports` — if `lib/tsc` (or a `./lib/*` wildcard) is missing from the exports map, stock vue-tsc cannot use it yet.
2. `npm view @typescript/typescript7 version` — a published `typescript7` alias means Vue tooling runs the new checker. Not published = still on the old (v6) checker under the hood.
3. If the build is the real gate, run `docker compose run --rm npm run build`.

**TS 7 migration mechanism (vue-tsc 3.3.8+):** alias `"typescript": "npm:@typescript/typescript6@6.0.2"`. vue-tsc's `resolveTscPath` detects `@typescript/typescript6` and redirects to the bundled `@typescript/old/lib/tsc` (real TS 6.0.3). This adopts the new `@typescript/*` package layout but **still compiles with TS 6** — it does not give you the TS 7 checker. Only worth doing when `@typescript/typescript7` exists.

## Git

- Do not commit automatically — wait until explicitly asked.
- Never add a `Co-authored-by` trailer, including for Copilot or any other agent.
- One commit per concern — never batch unrelated changes.
- Title only, no body. Capitalize first letter after the prefix:
  - `[fix]` bug fix
  - `[feature]` new functionality
  - `[improve]` improvement to existing functionality
  - `[refactor]` formatting, renaming, structural-only
  - `[meta]` deployment, CI
  - `[docs]` documentation
