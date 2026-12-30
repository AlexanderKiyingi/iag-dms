# iag-dms

Distribution Management Service — headless domain microservice on the IAG platform. The browser UI lives in the separate `dmsiag` repo and talks to this service through the gateway.

## Stack

- **Gin** REST API under `/v1`
- **Postgres** persistence (migrations in `db/migrations/`) or **in-memory** store (`STORE_MODE=memory`)
- **Platform JWT** — every request requires Bearer token with `aud=iag.dms`
- **Kafka** events on `iag.operations` (outbox) when `EVENT_BUS_ENABLED=true`
- **Kafka consumer** on `iag.commercial` for CRM bridge events
- **Headless JSON API** — no bundled UI; `GET /` returns a small service descriptor

## Run locally

```bash
cd services/operations/dms
go mod tidy
go run .
```

The API is reachable directly at `http://localhost:4010/v1/...` or via the gateway at `http://localhost:8080/api/v1/dms/v1/...`. `GET http://localhost:4010/` returns a JSON service descriptor.

### With Postgres

```bash
set DATABASE_URL=postgres://user:pass@localhost:5432/iag_platform?sslmode=disable
go run .
```

## API map

| Page | Endpoints |
|------|-----------|
| `overview` | `GET /v1/overview` |
| `network` | `GET /v1/distributors` |
| `outlets` | `GET/POST /v1/outlets` |
| `orders` | `GET /v1/orders/board`, `PATCH /v1/orders/:id/status` |
| `routes` | `GET /v1/beats` |
| `checkin` | `POST /v1/field/check-ins`, `POST /v1/field/visit-reports` |
| `finance` | `GET /v1/finance/summary`, `GET/POST /v1/invoices` |
| Search | `GET /v1/search?q=` |
| Writes | `PATCH /v1/outlets/:id`, `POST /v1/orders`, `POST /v1/dispatch`, `POST /v1/reports/run`, `POST /v1/exports/:page` |

Health: `GET /healthz`, `GET /ready` (Postgres ping when DB enabled).

Platform wiring: [`docs/PLATFORM_INTEGRATION.md`](docs/PLATFORM_INTEGRATION.md)  
Production: [`docs/PRODUCTION_CHECKLIST.md`](docs/PRODUCTION_CHECKLIST.md)

## Next.js integration

```bash
# .env.local
NEXT_PUBLIC_DMS_API_URL=http://localhost:8080/api/v1/dms/v1
```

Obtain a user token from `POST /api/v1/authentication/oauth/token` (audiences must include `iag.gateway` and `iag.dms`), then:

```ts
import { dmsApi } from "./docs/dms-api";

const boot = await dmsApi.bootstrap(accessToken);
const outlets = await dmsApi.outlets(accessToken, { limit: 20 });
```

- Paginated lists use `{ items, data, meta }` — see [`docs/dms-api.ts`](docs/dms-api.ts).
- Full frontend guide (auth, RBAC gating, endpoint reference, events): [`docs/FRONTEND_INTEGRATION.md`](docs/FRONTEND_INTEGRATION.md).
- React Query hooks: [`docs/dms-react-query.ts`](docs/dms-react-query.ts).
- Set `FINANCE_URL` to proxy finance summary/invoices from iag-finance.
- Set `CONSUMER_ENABLED=true` to ingest CRM events into DMS signals.

## Production

Use [`config/.env.production.example`](config/.env.production.example): explicit `ALLOWED_ORIGINS` (no `*`), `AUTO_MIGRATE=false`, `SEED_ON_EMPTY=false`, and `SERVICE_CLIENT_SECRET` from your secret store. The image applies pending migrations on every boot before the API starts (`scripts/docker-entrypoint.sh` runs `cmd/migrate`, as MES does), so a deploy carrying a migration needs no manual step. A Railway custom start command must stay empty (or call the entrypoint), or the migrate step is skipped. Traces export via `OTEL_EXPORTER_OTLP_ENDPOINT`.

Registry: [`subrepos.json`](../../../subrepos.json) · Dev port: **4010** (gateway: `/api/v1/dms`)

## Finance credit holds

`FINANCE_CREDIT_HOLD_ENABLED=true` blocks new orders for a customer Finance holds (iag.finance events). A dunning hold always blocks and only Finance releasing it lifts it.

A customer held **only for being over its credit limit** can still place an order Finance has allowed: a customer-level hold cannot see a per-order override, so with `FINANCE_CREDIT_CHECK_ENABLED=true` (default off) and `FINANCE_URL` set, the check moves to submitting the order:

- `POST /v1/orders`: a credit-limit-only hold saves the draft and the 201 carries a `creditWarning` ("...Finance's credit check will run when it is submitted"). A dunning hold (alone or with the limit) still refuses with 409.
- `PATCH /v1/orders/:id/status` moving a draft out of draft: Finance is asked (`POST /v1/ar/customers/{code}/credit-check`, service token, `source: "dms"`, `orderRef` = the order's own `SO-` number, `amountUgx` in UGX, the user's email as `raisedBy`). Allowed (an override for that `SO-` number covers it, or exposure has fallen): the move goes ahead. Refused: 409 with the "over its credit limit; ask Finance for a credit override" message. Unreachable or an error: 503 "The credit check ... couldn't be done just now ... try again" (fail closed, credit-limit holds only). A dunning hold blocks here too.

With the check off, or no `FINANCE_URL`, orders are refused at create as before and submitting is not checked. A local database error reading the hold still lets the order through (fail open).

## Tax and sales to Finance

Nothing about tax or accounting is fixed in the code. An admin chooses it on the app's **Sales settings** page (`GET`/`PUT /v1/sales-settings`), and everything starts off:

- **Tax** (`taxFromFinance`): each line takes the product's tax code and rate from Finance, or `defaultTaxCode` for a product without one. `pricesIncludeTax` says whether the price already holds the tax. Tax sent by a caller is ignored. If Finance can't be reached a new invoice is refused with 503 rather than issued untaxed. An issued invoice keeps the tax it was issued with. `POST /v1/secondary-invoices/tax-preview` works it out without saving.
- **Sales to Finance** (`sendToFinance`, from `financeFrom`): only IAG's own sales go. An outlet with a `financeCustomerCode` is IAG's own customer; otherwise its distributor's `salesOwner` decides (`own`, `independent`, or empty for `defaultSalesOwner`). A sale that can't go yet is listed as waiting, with the reason.
- `paymentAccounts` maps each payment method to a Finance bank or cash account. A sale with a payment by a method left out waits, with the reason, until an admin chooses one; no account is assumed.

Each change to a sale sends `distribution.sale.changed` with the **whole sale as it stands** (invoice, payments, credited returns, void) and a growing `revision`; Finance books the difference. A sweep every 5 minutes sends anything missed. Needs `FINANCE_URL`, `SERVICE_CLIENT_SECRET` and `EVENT_BUS_ENABLED=true`, and a Finance version that serves `/v1/ar/distribution-sales`.
