# AGENTS.md — Backend (bhm-be-go)

Go + PostgreSQL backend for the boarding house management system. This repo currently implements the **Interactive 2D Room Floor Plan** feature slice plus staff inventory/tenant/maintenance operations and session auth. It is a real application, not a mock.

## Workspace layout and docs

This repository is one of three siblings. If the docs folder is missing, clone it next to this repo first:

```powershell
git clone https://github.com/jacobuscalvin/boarding-house-management-docs.git ../docs
```

- `../bhm-be-go` — this repository (`https://github.com/jacobuscalvin/boarding-house-management-be`)
- `../bhm-fe-react` — React frontend (`https://github.com/jacobuscalvin/boarding-house-management-fe`)
- `../docs` — architecture and contracts (`https://github.com/jacobuscalvin/boarding-house-management-docs`)

**Read before changing behavior:**

1. `../docs/floor-plan-feature.md` — current implemented slice, contract, known limitations. Start here.
2. `../docs/architecture.md` — Release 1 target architecture, domains, business rules.
3. `../docs/api-specification.md` — full REST contract baseline.
4. `../docs/database-design.md` — schema, invariants, transactions/locking.
5. `../docs/development-roadmap.md` — phased plan; check what is actually in scope.

The architecture/API/database/roadmap documents are the **target design**; the code and `floor-plan-feature.md` define **current behavior**. Do not implement or claim unimplemented features from the baseline without checking the roadmap/limitations.

## Commands

```powershell
make help        # list targets
make run         # run API with .env
make seed        # idempotent demo seed (needs ADMIN_EMAIL / ADMIN_PASSWORD, >= 12 chars)
make build       # build bhm-api / bhm-seed
make test        # all tests; DROPS/RECREATES public schema at TEST_DATABASE_URL
make vet / make fmt / make tidy
make check       # vet + tests
```

Requires Go 1.26+, PostgreSQL 16+ (tested 18), optional GNU Make. API applies embedded migrations on startup.

- `TEST_DATABASE_URL` must point to a **dedicated test database** — tests reset the schema. Never point it at the dev or production DB.
- Copy `.env.example` to `.env` for local config. `.env` is gitignored — never commit real credentials or secrets.

## Non-negotiable rules

- **Auth:** opaque server-side session token in an `HttpOnly`, `SameSite=Lax` cookie (production: `Secure`, `__Host-` prefix); DB stores only the SHA-256 hash. Argon2id for passwords; no default admin password. CSRF token is returned in login/session JSON, held in frontend memory only, and required as `X-CSRF-Token` on every authenticated unsafe request. State-changing requests validate `Origin`.
- **Authorization:** `ADMIN` and property-scoped `MANAGER`. The backend is authoritative; hide-nothing authorization. Unassigned property/floor/room actions return `404` (not `403`). Re-check current role/assignment on each request.
- **API shape:** base `/api/v1`; success `{ "data": ... }`, error `{ "error": { code, message, fields?, requestId } }`. Timestamps UTC RFC 3339, dates `YYYY-MM-DD`, money whole-IDR integers. Follow the error/status catalogues in the API spec and the slice contract.
- **Floor plan:** layout saves are versioned and immutable; `baseVersion` must match latest or return `409 VERSION_CONFLICT`. Saving creates a new draft version; publishing atomically moves the public pointer to the latest saved version; guests see the last published version. Canvas fixed at `1000 × 700`; validate geometry, floor membership, one placement per room, duplicates; min width/height 40. Removing a block never deletes the room.
- **Room status is derived**, never persisted as a column: from room lifecycle, active leases, approved reservations, and open maintenance.
- **Public endpoints** return public-safe projections only: never tenant identities, contacts, invoices, payments, profile/internal notes. Private properties, inactive floors, and unpublished versions return `404`.
- **Billing/data rules:** follow the invariants, locking, and conditional-update patterns in `database-design.md` (e.g. single-use token consumption, user-row locks, partial unique indexes). Do not duplicate business rules in the frontend.
- **Tests:** real PostgreSQL integration tests; keep schema/migration changes in sync with tests and docs. Run relevant tests for any change you make.
- **Docs in sync:** when you change implemented behavior, update `../docs/floor-plan-feature.md` (or the matching design doc) in the same change.
