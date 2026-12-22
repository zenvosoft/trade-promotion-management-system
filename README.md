# Trade Promotion Management System

For a manufacturer or importer that pays retailers for price offers, leaflets and displays. Plan a promotion, see what it
really costs before you agree to it, keep to the budget, check the retailer's claims, and measure what came back.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run through its
pages, forms and API with test data, and by unit tests of the calculations. It has not been used in production: compare
a few promotions with your own calculation before you rely on it.

## Features

- **The whole cost first.** A discount is also given on units that sell anyway. The plan shows that part, the fee, the
  margin of the extra units, the expected return, and the uplift that is needed to break even.
- **Baselines from real weeks.** The normal weekly sales come from the weeks before the start, without the weeks that
  already had a promotion. A plan also shows how the last promotions of the same product at the same customer went.
- **Funds with a limit.** A fund belongs to one customer or to all, for a period. Approved plans reserve money, closed
  promotions use what was really spent, and the rest goes back. A plan above the rest of its fund is refused.
- **Approval by someone else.** The planner cannot approve the own plan. Above a limit, an administrator decides. Plans
  below the target return, below cost, in each other's way or asked for after the start need a written reason.
- **Calendar** of 13 weeks per customer, so that offers do not collide.
- **Claims and deductions.** A claim is matched with its promotion and compared with the units sold, the agreed fee and
  what was already settled. The same document number is refused twice. Paying above the tolerance needs a manager.
- **Result** as soon as sales weeks arrive: uplift, dip in the weeks afterwards, sales lost by other products of the
  brand, profit and return, next to the plan.
- **What worked:** results by mechanic, customer, brand or size of the discount, so the next plan starts from facts.
- **Money still to come:** what customers can still claim, as a figure for your accruals. Lists have a CSV export.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later. There are no other dependencies.

    go run .

Open http://127.0.0.1:8127. On the first start, the console prints a setup code for creating the administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8127` | Address to listen on. Use `0.0.0.0:8127` to reach it from other devices |
| `DATA_DIR` | `data` | Folder for the database |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

## Set up

1. Check the settings: weeks for the baseline, weeks watched afterwards, approval limit, tolerance and target return.
2. Add products with the price the retailer pays you and the variable cost, and customers with their account manager.
3. Add a fund for the year.
4. Import the weekly sales of the last months at "Weekly sales", then every week the new ones:

        customer,product,week,units
        MART,CHOC,2026-03-30,412

   Comma, semicolon or tab can separate the columns. The week is any day of it, weeks begin on Monday. Use units that
   shoppers bought, not units you delivered: retailers stock up before an offer. A known week is replaced.

## How a promotion moves

Draft → waiting for approval → approved → running → to evaluate → closed. The dates move it from approved to "to
evaluate" by themselves. A draft can be changed, a submitted or approved plan has to be sent back first. A running
promotion can be ended early. It is closed when each claim is decided. Cancelled plans stay in the list.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Calendar | `/calendar` | Viewer |
| Promotions | `/promotions` | Viewer |
| Claims | `/claims` | Viewer |
| Money still to come | `/liabilities` | Viewer |
| What worked | `/results` | Viewer |
| Funds | `/funds` | Viewer |
| Weekly sales | `/sales` | Viewer |
| Customers | `/customers` | Viewer |
| Products | `/products` | Viewer |
| Settings | `/settings` | Sales director |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
| --- | --- |
| Viewer | Read everything except the settings |
| Account manager | Also plan, submit, copy and cancel promotions, import sales, register, match, dispute and settle claims |
| Sales director | Also approve, send back, end and close promotions, reject claims, settle above the tolerance, manage funds, customers, products and settings |
| Administrator | Also approve above the limit, manage users, API tokens, the audit trail and backups |

## API

An administrator creates tokens under "API tokens". Reading needs the role "Viewer", sending "Account manager".

    curl -X POST http://127.0.0.1:8127/api/v1/sales -H "Authorization: Bearer TOKEN" \
      -d '{"rows":[{"customer":"MART","product":"CHOC","week":"2026-03-30","units":412}]}'

    curl -X POST http://127.0.0.1:8127/api/v1/claims -H "Authorization: Bearer TOKEN" \
      -d '{"customer":"MART","document":"R-200","date":"2026-04-20","amount":130.00,"promotion":"TP-0001","deducted":true}'

    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8127/api/v1/promotions?on=2026-04-01&customer=MART"
    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8127/api/v1/funds

`on` returns the approved promotions of a day with the discount for each product, for a pricing or invoicing system.
`promotion` may be left out of a claim. A refused request answers 422 with an `error` text.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| POST | `/api/v1/sales` | Account manager |
| POST | `/api/v1/claims` | Account manager |
| GET | `/api/v1/promotions` | Viewer |
| GET | `/api/v1/promotions/{id}` | Viewer |
| GET | `/api/v1/funds` | Viewer |
<!-- /endpoints -->

## How the numbers are worked out

- Normal week = average units of the last weeks before the start (8 in the default settings) that have figures and had no
  promotion of the product at this customer. With fewer than 3 such weeks, type the number yourself.
- Plan: normal units = normal week × days ÷ 7. Extra units = normal units × uplift.
  Cost = (normal + extra units) × discount + fee. Extra margin = extra units × (price − cost of the unit).
- Return = (extra margin − cost) ÷ cost × 100. 0% means the money came back, nothing more.
- Break-even uplift = cost at zero uplift ÷ (normal units × (unit margin − discount)). If the discount eats the whole
  margin, no uplift is enough and the page says "never".
- Result: a week that is only partly in the promotion counts its other days as normal sales. Dip = units in the weeks
  afterwards − normal units. Lost sales = the same for products of the brand that were not promoted, only if they sold less.
- Allowed claim = units sold × discount + fee, or only the fee if the discount is on your invoices.
- Final cost of a closed promotion = settled claims, plus the discount on the invoices where it was given there.

## Limits

- The normal week is a plain average. It knows nothing about season, holidays, weather, price changes or offers of
  competitors. Type the baseline yourself when such weeks are near. Uplift shows a difference, not its cause.
- Lost sales of the brand are only seen in products whose weekly figures are imported.
- One currency, which is not named, and amounts without tax. Prices per customer are not kept: plans use the product price.
- One discount per unit and product. "3 for 2" or a voucher has to be turned into a discount per unit.
- Nothing is paid or booked here, and documents of the customer are not stored. Use the CSV exports or the API.
- The rules for price offers, below-cost sales and equal treatment of retailers depend on the country. The application
  does not check them.
- One server process per data folder. The records are held in memory.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
