# Boarding House Management — Go Backend

This repository currently implements the backend vertical slice for the **Interactive 2D Room Floor Plan** feature. It is a real Go/PostgreSQL application, not a mock: rooms, leases/reservations, maintenance, invoices, payments, and session auth are stored in PostgreSQL, and floor plan status is derived from those records.

The full architecture and contract baseline live in the workspace [`docs/`](../docs/) folder. The scope amendment for this slice is documented in [floor-plan-feature.md](../docs/floor-plan-feature.md).

## Related repositories

This project is developed as three sibling folders; clone them side by side so the `../docs/` links work:

| Folder | Repository | Purpose |
| --- | --- | --- |
| `bhm-be-go` | <https://github.com/jacobuscalvin/boarding-house-management-be> | This Go backend |
| `bhm-fe-react` | <https://github.com/jacobuscalvin/boarding-house-management-fe> | React frontend |
| `docs` | <https://github.com/jacobuscalvin/boarding-house-management-docs> | Architecture, API, database, and roadmap documents |

If the docs folder is missing: `git clone https://github.com/jacobuscalvin/boarding-house-management-docs.git ../docs`. Working agreements for contributors and AI agents are in [AGENTS.md](AGENTS.md).

## What is implemented

- Opaque cookie sessions (`HttpOnly`, `SameSite=Lax`, configurable `Secure`) with CSRF protection for every authenticated unsafe request.
- `ADMIN` and property-scoped `MANAGER` authorization; unassigned property/floor/room actions return `404`.
- Properties, floors, and a minimal room inventory with room type, monthly rent, facilities, images, notes, and active/inactive lifecycle.
- Property/floor/room onboarding APIs: admin property create/update and public toggle, property-scoped floor create/list, and room list/create with duplicate and same-property floor validation.
- Versioned, transactional floor layout saves with duplicate-room protection and geometry validation on a fixed `1000 × 700` grid.
- Immutable layout versions; saving creates a new draft version, publishing the latest version atomically moves the public pointer, and previous published versions remain available for the admin until superseded.
- Public read-only properties/floors/layouts/rooms with explicit public-safe projections.
- Admin room detail with current tenant, contact/profile, invoices, payment history, outstanding balance, previous tenants/leases, and maintenance history.
- Admin actions: edit room, add tenant, record a pending reservation, approve reservation, check-in, check-out, create/resolve maintenance.
- Argon2id password hashing and a seed command that never embeds a default password.

## Prerequisites

- Go 1.26 or newer (the module was resolved with Go 1.26).
- PostgreSQL 16 or newer (tested with PostgreSQL 18).
- GNU Make (optional, for the shortcuts in the [Makefile](Makefile)).

## Environment and Make shortcuts

Copy [.env.example](.env.example) to `.env` and fill in local values. `.env` is ignored by Git. The checked-out workspace already has a local `.env` for the demo database; do not reuse its demo admin password outside local development.

The Makefile includes `.env` automatically and exports its values to recipes. The most useful targets:

| Command | Action |
| --- | --- |
| `make help` | List targets |
| `make run` | Start the API with `.env` |
| `make seed` | Create/seed the local demo data (idempotent) |
| `make build` | Build `bhm-api` / `bhm-seed` (`.exe` on Windows) |
| `make test` | Run all tests; resets the schema at `TEST_DATABASE_URL` |
| `make test-cover` | Run tests with coverage |
| `make vet` / `make fmt` / `make tidy` | Static checks / formatting / module tidy |
| `make check` | `vet` followed by all tests |
| `make clean` | Remove built binaries |

`TEST_DATABASE_URL` must point to a dedicated test database, never the development or production database. The test suite drops and recreates its `public` schema.

## Run locally

Create the databases once (the test database is separate because tests reset its schema):

```powershell
$env:PGPASSWORD="postgres"
& "C:\Program Files\PostgreSQL\18\bin\createdb.exe" -h 127.0.0.1 -U postgres bhm_feature
& "C:\Program Files\PostgreSQL\18\bin\createdb.exe" -h 127.0.0.1 -U postgres bhm_feature_test
```

Seed the demo dataset. Choose your own admin password; it must be at least 12 characters:

```powershell
$env:DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/bhm_feature?sslmode=disable"
$env:ADMIN_EMAIL="admin@bhm.local"
$env:ADMIN_PASSWORD="replace-with-a-strong-password"
go run ./cmd/seed
```

The demo seed creates:

- **Kost Melati** — public property, Ground Floor published plan (Occupied, Available, Reserved, Maintenance), Second Floor with an unpublished draft, a paid tenant on room 202, and a pending reservation on room 204.
- **Kost Anggrek** — private property with an unpublished draft, proving private-property endpoints stay hidden.

Start the API:

```powershell
$env:DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/bhm_feature?sslmode=disable"
$env:APP_ADDR="127.0.0.1:8080"
go run ./cmd/api
```

The API applies embedded migrations on startup. Use `COOKIE_SECURE=true` and `COOKIE_NAME=__Host-bhm_session` behind HTTPS in production; the frontend and API must be served from the same origin through a reverse proxy.

## Configuration

See [.env.example](.env.example). Important variables:

| Variable | Purpose |
| --- | --- |
| `DATABASE_URL` | PostgreSQL DSN (required) |
| `APP_ADDR` | HTTP listen address, default `:8080` |
| `APP_TIMEZONE` | IANA timezone for business dates, default `Asia/Jakarta` |
| `COOKIE_NAME` / `COOKIE_SECURE` | Session cookie name and Secure flag |
| `SESSION_TTL` / `SESSION_IDLE_TTL` | Absolute and idle session limits |
| `ADMIN_EMAIL` / `ADMIN_PASSWORD` | Used only by `cmd/seed` |

## API surface

All paths below are under `/api/v1`. JSON responses use `{ "data": ... }`; errors use `{ "error": { code, message, fields?, requestId } }`.

| Method | Path | Access | Purpose |
| --- | --- | --- | --- |
| `POST` | `/auth/login` | Public | Create an opaque session cookie and return the CSRF token |
| `GET` | `/auth/session` | Auth | Restore the current session and CSRF token |
| `POST` | `/auth/logout` | Auth + CSRF | Revoke the session |
| `GET` | `/properties` | Auth | Properties visible to the current user (all for admin, assigned for manager) |
| `POST` / `PATCH` | `/properties` / `/properties/{propertyId}` | Admin + CSRF | Create/update property profile and public visibility |
| `GET` / `POST` | `/properties/{propertyId}/floors` | Property access (+ CSRF for POST) | List / create floors |
| `GET` / `POST` | `/properties/{propertyId}/rooms` | Property access (+ CSRF for POST) | List all property rooms / create a room under a floor; new rooms stay unplaced until added to a layout |
| `GET` / `PUT` | `/floors/{floorId}/layout` | Property access (+ CSRF for PUT) | Read latest layout / save a new draft version |
| `POST` | `/floors/{floorId}/layout/publish` | Property access + CSRF | Publish the latest saved version |
| `GET` | `/rooms/{roomId}` | Property access | Admin room detail (tenant, finance, history) |
| `PATCH` | `/rooms/{roomId}` | Property access + CSRF | Edit room master data |
| `POST` | `/rooms/{roomId}/tenants` | Property access + CSRF | Add a tenant and create a reserved (upcoming) lease |
| `POST` | `/rooms/{roomId}/reservations` | Property access + CSRF | Record a pending reservation |
| `POST` | `/rooms/{roomId}/maintenance` | Property access + CSRF | Open a maintenance record |
| `POST` | `/maintenance/{maintenanceId}/resolve` | Property access + CSRF | Resolve maintenance |
| `POST` | `/leases/{leaseId}/approve` | Property access + CSRF | Approve a pending reservation |
| `POST` | `/leases/{leaseId}/check-in` | Property access + CSRF | Check in an approved reservation |
| `POST` | `/leases/{leaseId}/check-out` | Property access + CSRF | End an active lease |
| `POST` | `/leases/{leaseId}/cancel` | Property access + CSRF | Cancel a pending or reserved lease without creating occupancy history |
| `GET` | `/public/properties` | Public | Public properties with a published active floor |
| `GET` | `/public/properties/{propertyId}/floors` | Public | Published floors for a public property |
| `GET` | `/public/floors/{floorId}/layout` | Public | Published layout with public-safe room data |
| `GET` | `/public/rooms/{roomId}` | Public | Public room detail; never includes tenant, contract, finance, or notes |

The full wire-level contract for the slice is in [floor-plan-feature.md](../docs/floor-plan-feature.md). The older [api-specification.md](../docs/api-specification.md) remains the broader architecture baseline and is not yet fully implemented.

### Layout save request

`PUT /api/v1/floors/{floorId}/layout`

```json
{
  "baseVersion": 1,
  "placements": [
    {
      "roomId": "00000000-0000-0000-0000-000000000000",
      "label": "Corner Suite",
      "positionX": 60,
      "positionY": 60,
      "width": 280,
      "height": 200,
      "rotation": 0
    }
  ]
}
```

- `baseVersion` must equal the latest saved version; stale writes return `409 VERSION_CONFLICT`.
- `positionX/Y` and `width/height` are logical canvas units. Width/height are at least 40 units; a rotated block’s bounding footprint must stay inside `1000 × 700`.
- Every room must belong to the floor and appear once.
- Saving writes a complete immutable version snapshot; it does not mutate the previous version. Removing a block never deletes the room.
- Publishing accepts only the latest saved version. Public guests see the last published version until the next publish.

## Tests

The integration suite uses a real PostgreSQL database and **drops/recreates its `public` schema for every test**. Use only a dedicated test database.

```powershell
$env:TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/bhm_feature_test?sslmode=disable"
go test ./...
```

Coverage includes:

- CSRF/auth/property scope, assigned vs unassigned managers, admin-only property writes.
- Public visibility only for public properties, active floors, and published versions; private/unpublished resources return `404`.
- Public responses containing no tenant identities, contacts, invoices, payments, profile notes, or internal notes.
- Layout versioning, stale-version conflicts, publishing only the latest version, draft-vs-published separation, duplicate placements, floor-membership checks, coordinate/canvas/rotation validation.
- Room status derived from room lifecycle, active leases, approved reservations, and open maintenance; no status column exists in layout tables.
- Tenant/reservation actions and room detail finance/history, including check-in invoice creation and payment status.
- Property onboarding, public visibility toggling, property-scoped room list/create, duplicate room rejection, wrong-floor rejected, manager/admin authorization, and inventory not silently changing saved/published layout versions.
- Geometry unit tests and billing period clamping tests.

## Scope limits (not fake implementations)

This repository does not yet implement the entire Release 1 architecture. Notable omissions: invitation/user-management UI and APIs, password reset, recurring monthly billing worker, invoice void/credit notes, allocation/refund ledger, online payments, audit event table/UI, notifications, exports, resident portal, and multi-currency. Invoices in this slice are created at check-in with one rent line and receipts are linked directly to an invoice; the richer allocation/refund model remains future work. Property/floor/room deletion or archiving, floor reassignment, and richer maintenance assignment/work-order workflow are also absent. These limits are recorded in [floor-plan-feature.md](../docs/floor-plan-feature.md#9-remaining-work-and-known-limitations).
