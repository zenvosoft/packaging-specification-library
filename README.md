# Packaging Specification Library

Keeps the valid specification of every packaging component: its dimensions with tolerances, its
materials and weight, the suppliers that may deliver it, and the packs it is used in.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data. It has not been used in production: try it with your
own data first.

## Features

- **Controlled revisions.** Each component has numbered revisions that go from draft to review to
  approved. The person who submits a revision cannot approve it. An approved revision takes effect on a
  date you choose and supersedes the older one on that day without further action.
- **Dimensions** have a nominal value, a lower and an upper tolerance, a unit, a test method and a
  mark for critical ones. They can be imported from CSV and exported in the same format.
- **Materials** are listed by position, by grammage, thickness or weight per piece. The weight of the
  component and its recycled content are calculated.
- **Comparison** of any two revisions of a component, with the change of weight.
- **Suppliers** start on trial for a component. They are approved after they have confirmed the revision
  in force and one of their lots has passed. After a new revision they must confirm again before they
  count as ready to order. They can be suspended with a reason.
- **Lot checks** compare measured values with the revision in force. Critical dimensions must be
  measured. A lot that is out of tolerance on other dimensions can be accepted by concession, by someone
  other than the person who measured it.
- **Pack formats** list components per unit, case and pallet, and give packaging weight per unit, gross
  case and pallet weight, pallet height and area. Layers and heights that cannot fit are refused.
- **Packaging material report**: kilograms per year by material family, with CSV export.
- **Dashboard** with revisions to approve, suppliers that still have to confirm, components without a
  supplier, rejected lots and expiring supplier certificates.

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

Open http://127.0.0.1:8103. On the first start, the console prints a setup code for creating the
administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8103` | Address to listen on. Use `0.0.0.0:8103` to reach it from other computers |
| `DATA_DIR` | `data` | Folder for the database. Back it up, or use "Download backup" |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

## Set up

1. Add the materials. Film and foil need a density.
2. Add the suppliers.
3. Add a component. It opens with a draft of Rev 1. Add dimensions and materials and submit it.
4. A second person with the approver role approves it with an effective date.
5. Add suppliers to the component, record their confirmation, check a first lot, approve them.
6. Build the pack formats from the components.

The CSV import reads the columns `name;unit;nominal;minus;plus;method;critical`, separated by semicolons
or commas. A decimal comma works only with semicolons. If one line is wrong, nothing is imported.

## Rules and formulas

- Revision in force = the approved revision with the highest number whose effective date has been reached,
  by the calendar of the server.
- A revision can be withdrawn until it takes effect. Its number is not used again.
- Weight from grammage = g/m² × cm² ÷ 10,000. Weight from thickness = µm ÷ 10,000 × cm² × density.
  The density is stored with the layer, so later changes to a material do not move released weights.
- Within tolerance: nominal − lower tolerance ≤ value ≤ nominal + upper tolerance.
- Packaging per unit = weight per unit + weight per case ÷ units per case + weight per pallet ÷ units per
  pallet. Packaging per year = that × units per year.
- Gross case = units × (net content + packaging per unit) + packaging per case. Loaded pallet = cases ×
  gross case + packaging per pallet + empty pallet.
- The simple pallet pattern is one block of cases, or two blocks with the cases turned in the second one.
  More cases per layer than that give a warning, because interlocked patterns can hold more.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Components | `/components` | Viewer |
| Revisions | `/specs` | Viewer |
| Pack formats | `/formats` | Viewer |
| Lot checks | `/checks` | Viewer |
| Supply status | `/sources` | Viewer |
| Packaging material | `/reports/material` | Viewer |
| Materials | `/materials` | Viewer |
| Suppliers | `/suppliers` | Viewer |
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
| Viewer | Read everything |
| Technologist | Also manage components, revisions, materials, suppliers and pack formats, record confirmations and lot checks |
| Approver | Also approve and send back revisions, approve and suspend suppliers, accept lots by concession |
| Administrator | Also manage users, API tokens, the audit trail and backups |

## API

An administrator creates tokens under "API tokens". Use a technologist token for a measuring device.

    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8103/api/v1/components?state=nosupplier"
    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8103/api/v1/components/BOT-500/spec
    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8103/api/v1/formats

    curl -X POST http://127.0.0.1:8103/api/v1/checks -H "Authorization: Bearer TOKEN" \
      -d '{"component":"BOT-500","supplier":"BLOW","lot":"L4","ref":"cmm-1","readings":{"Height":[210,210.4]}}'

The names in `readings` are the names of the dimensions. Send a unique `ref` with each check: if it is sent
again, the first check is returned with status 200 and nothing is recorded twice. A refused request answers
422 with an `error` text.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/components` | Viewer |
| GET | `/api/v1/components/{code}/spec` | Viewer |
| GET | `/api/v1/formats` | Viewer |
| POST | `/api/v1/checks` | Technologist |
<!-- /endpoints -->

## Limits

- No drawings, artwork or certificates are stored. A revision names the drawing by number.
- Only numbers can be specified and checked, not colours or attributes such as "no scratches".
- Lots are checked against the revision in force. A lot made to an older revision cannot be checked
  against that one.
- The number of pieces to measure is not worked out. There is no sampling plan such as ISO 2859.
- Material weights are net. Trim waste, inks, varnish and glue count only if you list them as materials.
- The material report is a calculation for your own use. Fees and reporting categories for packaging are
  set by law and differ by country, so check them with your national packaging register.
- The application does not check food contact rules. It stores the name and date of a supplier's certificate.
- No emails are sent. Suppliers do not sign in, so someone records their confirmation.
- Measuring devices can send readings through the API. This was not tested with a real device.
- One server process per data folder. The database is held in memory.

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
