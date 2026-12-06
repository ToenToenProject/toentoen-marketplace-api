# ToenToen Backend — Engineering & AI Agent Standards

**Project:** `webapi-go` | **Document:** `AGENTS.md` | **Version:** 2.1

This document complements [GEMINI.md](GEMINI.md) (4-stage deployment workflow, multi-environment servers, identity rules, and Bruno sync). It defines mandatory engineering, architecture, security, database, testing, and AI agent standards for all contributors.

## Core Principles

1. **System Integrity Over Speed:** Never sacrifice existing system integrity to finish faster.
2. **Inspect Before Modifying:** Trace existing handler-service-repository flows and dependencies before editing.
3. **Explicit Over Implicit:** Enforce explicit validation, authorization, error handling, and transaction boundaries.
4. **Single Source of Truth:** Never duplicate business rules, authorization checks, or visibility scopes.
5. **Secure by Default:** Validate every external input, request, and resource access.
6. **Minimal & Focused Changes:** Modify only what is needed for the task; avoid unrelated refactors.
7. **Verified, Not Assumed:** Never claim a build, test, or deploy works without running and observing verification.
8. **Backward Compatibility:** Do not break existing Flutter/Web consumers unintentionally.

---

## 1. Architecture & Layer Boundaries

### 1.1 Canonical Project Structure

```text
cmd/
  api/                  # HTTP server entrypoint, route wiring, legal & deep link routes
  automigrate/          # Explicit schema migration helper
  delete_account/       # Internal CLI-only destructive account deletion
  meilisync/            # Bulk Meilisearch sync CLI
  seeder/               # Idempotent master data & region/occupation seeders
internal/
  config/               # Env loading, Redis connection (REDIS_DB), app config
  constants/            # Standard API response codes & domain constants
  domain/<module>/      # Feature modules: handler.go -> service.go -> repository.go
  domain/shared/
    middlewares/        # RequireAuth, OptionalAuth, AllowRoles, RequireEmailVerified, RequireKYC, BusinessAccessGuard
    models/             # GORM entities, request inputs, response DTOs
    scopes/             # Canonical visibility scopes (ApprovedBusinessScope, etc.)
    permissions/        # RBAC permission helpers
pkg/
  database/             # PostgreSQL connection & schema migration helpers
  meilisearch/          # Search client, index naming (MEILI_INDEX_PREFIX), document sync
  storage/              # S3 presigned URLs & upload helpers
  crypto/, utils/       # Encryption, blind index, JWT/HTTP response helpers
```

Preserve existing conventions; do not reorganize directories unnecessarily.

### 1.2 Strict Layer Responsibilities

- **Handler (`handler.go`):** Parse Fiber params/query/body, validate input format, extract requester identity, call `Service`, and return `utils.SendResponse(...)` or `utils.HandleServiceError(...)`. **No** direct DB queries, business logic, Redis/Meilisearch calls, or duplicated DTO mapping.
- **Service (`service.go`):** Implement domain logic, validation, resource ownership checks, transaction boundaries, and orchestration across repositories/Redis/Meilisearch/S3. **Must not** depend on `*fiber.Ctx` or construct HTTP responses/status codes.
- **Repository (`repository.go`):** Execute PostgreSQL/GORM and Redis persistence operations. **Must not** return HTTP status codes, build API responses, or make authorization decisions.

### 1.3 Dependency Direction & Coupling

Flow: `Handler -> Service -> Repository -> PostgreSQL / Redis`.

- No circular imports between `internal/domain/` modules; shared contracts belong in `internal/domain/shared/`.
- Prefer explicit dependency injection over mutable package-level globals.
- Do not query another domain's tables ad hoc when an existing domain service/repository contract exists.

### 1.4 Single Source of Truth — Public Business Visibility

All public business/discovery queries (explore, profiles, products, posts, reviews) **must** use:
- `scopes.ApprovedBusinessScope`
- `scopes.IsBusinessApproved`
- `scopes.ApprovedBusinessWhereSQL`

Never manually rewrite `verification_status = 'approved'`. Note that **business visibility** (public listing eligibility) is separate from **resource authorization** (who may edit/access a resource).

---

## 2. Go Quality & Concurrency Standards

- **Formatting & Clarity:** Run `gofmt`; use idiomatic Go naming, early returns, shallow nesting, and concise comments explaining *why*, not *what*.
- **Nil-Slice JSON Safety:** Always initialize array fields (`make([]T, 0)` or `if s == nil { s = []T{} }`) so JSON returns `[]` instead of `null`. Preserve `null` only where the API contract explicitly expects nullable semantics.
- **Explicit Error Handling:** Never discard critical DB/transaction errors with `_ = ...`. Wrap errors with `%w` where helpful and never leak stack traces or raw SQL to clients. Map HTTP codes accurately: `400` validation, `401` unauthenticated, `403` unauthorized role/ownership, `404` not found/unavailable, `409` conflict, `422` domain validation (where used), `429` rate limit, `500` internal error.
- **Context & Goroutines:** Propagate `context.Context` with reasonable timeouts for DB/external calls; do not retain `*fiber.Ctx` in goroutines; ensure background goroutines handle errors and have bounded lifecycles.
- **Concurrency Safety:** Protect shared mutable state; never rely solely on read-then-write in Go for counters/state transitions (e.g., like/bookmark counts, promotion state, business ownership transfer, moderation updates). Use atomic SQL updates or transactions.
- **No Duplication:** Extract repeated DTO mapping (e.g., `mapPostToResponse`) and validation into shared helpers.

---

## 3. Security Engineering (Secure by Default)

- **Explicit Route Guards (`cmd/api/main.go`):**
  - Customer private/interactive routes: `RequireAuth`, `AllowRoles("customer")`, and `RequireEmailVerified` as needed.
  - Merchant routes: `RequireAuth` + `BusinessAccessGuard()` (+ `RequireKYC` for sensitive actions like store open/live toggles).
  - Public routes with optional user context (e.g., `is_liked_by_me`): `OptionalAuth`.
- **Resource Ownership & IDOR Prevention:** Never trust client-supplied `user_id`/`business_id` without verifying ownership or assignment in the service layer. Test cross-user and cross-business access.
- **Input Validation & Mass Assignment:** Bind into dedicated input DTOs, never directly into GORM entities. Validate enums, pagination bounds, coordinates, and sort allowlists. Never trust client-supplied prices, discounts, verification statuses, or roles.
- **Secrets & Sensitive Data:** Zero hardcoded keys, passwords, or secrets in code or `.env.example`. Never log passwords, OTPs, JWTs, `Authorization` headers, private keys, or PII. Reviewer OTP bypass (`123456`) must remain disabled automatically when `APP_ENV=production`.
- **SQL Safety:** Always use parameterized queries (`db.Where("business_id = ?", id)`); never concatenate untrusted strings into SQL.
- **CORS, WebSocket & Headers:**
  - In `APP_ENV=production`, CORS must use an explicit origin allowlist (never `*`) and never expose `X-Internal-Secret`.
  - WebSocket `/api/v1/ws` prioritizes `Authorization: Bearer <token>` (keeping `?token=` only for legacy transition; never log query tokens).
- **Rate Limiting, Uploads & Webhooks:** Rate-limit auth/OTP/password-reset/expensive endpoints. Validate upload size, MIME, and extensions using server-generated S3 keys and short-lived presigned URLs. Verify webhook signatures and keep webhook handlers idempotent.
- **Production Safeguards:** Destructive internal actions (`ForceDeleteAccount`) belong exclusively in CLI tools (`cmd/delete_account`), never exposed via public HTTP.

---

## 4. Database, Migrations & Infrastructure

- **PostgreSQL & Transactions:** Wrap multi-table/atomic updates in transactions, roll back on error, keep transactions short (no external HTTP calls inside), and verify affected rows on conditional updates.
- **Idempotency:** Retried operations and webhook/event handlers must be idempotent.
- **Migrations & Seeders (Current Project Reality):**
  - `webapi-go` currently manages schema evolution via idempotent SQL in `pkg/database/postgres.go` and `cmd/automigrate`, and master data via idempotent seeders in `cmd/seeder`.
  - All schema SQL and seeders must be repeatable (`IF NOT EXISTS`, slug/key-based upserts).
  - `ENABLE_AUTO_MIGRATE` must remain `false` in PROD. Before promoting schema changes, verify table, column, constraint, index, and sequence parity between `toentoendb_dev` (DEV) and `toentoendb` (PROD), and require explicit approval for PROD schema execution.
- **Redis & Caching:**
  - Isolate via `REDIS_DB` (`0` = PROD, `1` = DEV).
  - Always set intentional TTLs, handle cache misses/failures gracefully, and invalidate affected keys on DB writes. Never treat cache as authoritative over DB state.
- **Meilisearch:**
  - Always use `meilisearch.BusinessesIndexName()` and `meilisearch.ProductsIndexName()` (reading `MEILI_INDEX_PREFIX`). Never hardcode `"businesses"` or `"products"`.
  - Revalidate critical visibility/authorization against PostgreSQL; handle sync failures without corrupting core transactions.

---

## 5. API Contracts, Logging, Testing & Bruno

- **API Backward Compatibility:** Prefer additive changes; do not rename/remove JSON fields, flip nullable types, or break existing Flutter app versions without coordination. Enforce bounded pagination (`page`, `limit`, `cursor`).
- **Observability (Target Standard for New/Updated Code):** Prefer structured logging with module/operation context over `fmt.Println()`, never leak internal infra details in HTTP responses, and keep health endpoints free of secrets.
- **Testing Expectations:**
  - Cover business rules, validation, DTO mapping, error paths, and authorization (unauthenticated `401`, wrong role `403`, cross-owner IDOR, unapproved business `404`).
  - Add regression tests for bug fixes where practical; never weaken assertions just to pass.
- **Bruno API Collection (`D:\ToenToen\toentoen-api-collection`):**
  - Format is **OpenCollection `.yml`**.
  - Any new/modified endpoint, route param, query param, or body must be synced in the corresponding `.yml` file, including a clear `description:` on every query param (valid enum values/variations, or descriptive purpose for pagination/coordinates).

---

## 6. AI Agent Operating Protocol & Change Risk

### 6.1 Mandatory Pre-Edit Inspection
Read `AGENTS.md` and `GEMINI.md`, trace the existing `handler -> service -> repository` flow, inspect models/scopes/middlewares/tests, and verify actual symbols in the codebase before editing.

### 6.2 Change Risk Classification
- **Low Risk:** Docs, comments, isolated DTO mapping, non-breaking local cleanup.
- **Medium Risk:** New endpoints, service/repository logic, caching, Meilisearch sync, non-destructive schema additions.
- **High Risk:** Auth/authorization, ownership checks, data deletion, PROD config/secrets, destructive migrations, security-sensitive infra.

### 6.3 Prohibited Autonomous Actions
Without explicit user approval, never deploy to PROD, run destructive PROD SQL, delete PROD records, modify PROD secrets, disable production safeguards, weaken auth/ownership checks, or rewrite shared Git history. Implementing a feature does **not** implicitly authorize PROD deployment.

### 6.4 Verification & Reporting
1. Run `gofmt` on changed files, build, and test affected packages (full suite before PROD promotion):
   ```powershell
   $env:CGO_ENABLED = "0"
   go build -p 1 -ldflags="-s -w" ./cmd/api
   go test -p 1 -ldflags="-s -w" ./...
   go vet ./...
   ```
2. **Reporting:** For **Low Risk** tasks, provide a concise summary and verified command outputs. For **Medium/High Risk** tasks, include: Summary, Files Changed, Architecture/DB/API/Security Impact, Verification Results, and any Known Issues/Unverified Areas.
3. **Deployment (`GEMINI.md`):** Always deploy and verify on **DEV** (`dev-api.toentoen.com`) first; never deploy to **PROD** (`api.toentoen.com`) without explicit approval and post-deploy verification.
