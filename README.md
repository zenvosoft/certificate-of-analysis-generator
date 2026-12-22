# Certificate of Analysis Generator

Turns laboratory results into certificates of analysis. Each certificate is checked against the limits that this customer agreed, issued by a second person, and sent out as a PDF with a number and a code that the receiver can verify.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data, and by unit tests of the rounding and limit rules. It has
not been used in production: try it with your own products and limits first.

## Features

- **Specifications in versions**, one standard and one per customer. The page of a customer version shows the standard limits beside its own.
- **Exact decimal rounding** before the comparison, half away from zero or half to even. No binary rounding errors.
- **Results** by form, CSV import or API, with several determinations and values such as `<0.05`.
- **Nothing is overwritten:** a correction voids the first value with a reason. A failing result can only be voided by an approver who did not record it.
- **Periodic tests:** a result of another lot can be used for a set number of days, and the certificate names that lot.
- **Lot release** by an approver, or rejection with a reason.
- **Lot finder:** which released lots meet the limits and the remaining life that a customer demands.
- **Certificates** per customer and delivery, as PDF and for printing, with number, revisions and withdrawal. The content is frozen at issue.
- **Deviations** accepted by the customer are recorded with their reference and printed.
- **Review list:** if a lot is reopened or a result is voided later, every certificate that rests on it is marked.
- **Public check page** where a receiver enters the code and sees whether the certificate is valid, replaced or withdrawn.
- **Reports**, CSV export and a JSON API with PDF download.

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

Needs Go 1.24 or later and nothing else.

    go run .

Open http://127.0.0.1:8061 and enter the setup code printed in the terminal.

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8061` | listen address |
| `DATA_DIR` | `data` | data folder; one running copy per folder |
| `TLS_CERT`, `TLS_KEY` | none | serve HTTPS |
| `COOKIE_SECURE` | none | set to `true` behind an HTTPS proxy |

## Set up

1. Enter your organisation, address and number prefix under Settings.
2. Add the tests with their method and unit. The code of a test is used in imports.
3. Add a product with its shelf life, then a specification version with the limits, and release it.
4. Add customers. If a customer agreed other limits, copy the standard version for this customer and change it.
5. Create at least two users: by default nobody releases a lot or issues a certificate with results of their own.

## Rules and formulas

- Reported result = mean of the valid determinations, rounded to the decimals of the limit.
- The rounded value is compared, and a value equal to a limit conforms. Each single determination must conform as well, so a good mean cannot hide a failing value.
- If one determination is `<` or `>` a number, no mean is calculated and the least favourable one is reported. `<` never proves a minimum above zero, and `>` never proves a maximum.
- A number without limits is printed for information.
- End of life = manufacturing date + shelf life in months. If the target month is shorter, its last day counts. The last day is still valid.
- A periodic test uses the latest result of another lot of the product, tested at most the set number of days before or after the day the lot was made.
- A lot is released against the standard specification. Failing tests need a note with the approved deviation, missing results cannot be passed over.
- A certificate uses the specification of the customer in force on the day of issue, or the standard one. It needs a released lot that has not expired and a result for every test.
- Limits that are not met, and too little remaining life, need a deviation that the customer accepted. It is printed.
- The quantities of all drafts and valid certificates of a lot cannot exceed the quantity made, if you entered one.
- Numbers start again at 0001 each year. A revision keeps the number and adds `-R1`, `-R2`. The old revision stays valid until the new one is issued.

## Import

CSV with comma or semicolon and a header line. Columns in any order, `tested` is optional:

    product,lot,test,result,tested
    CA-50,L2401,ASSAY,99.2,2026-03-31 14:30
    CA-50,L2401,LEAD,<0.5,2026-03-31 15:10
    CA-50,L2401,LOOK,pass,2026-03-31

Times without a zone are local time of the server. If one row is wrong, nothing is imported.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Certificates | `/certificates` | Viewer |
| Find a lot | `/find` | Viewer |
| Lots | `/lots` | Viewer |
| Import results | `/import` | Lab analyst |
| Products | `/products` | Viewer |
| Tests and methods | `/tests` | Viewer |
| Customers | `/customers` | Viewer |
| Reports | `/reports` | Viewer |
| Settings | `/settings` | Quality approver |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
|---|---|
| Viewer | see and download everything, find lots |
| Lab analyst | register lots, record and correct results, prepare certificates and revisions |
| Quality approver | also release lots, issue and withdraw certificates, change products, limits, customers and settings |
| Administrator | also manage users and API tokens |

The check page `/verify` is open to everyone who can reach the server. It shows number, issuer, product, lot and status, and no results.

## API

Create a token under API tokens and send it as a bearer token.

    curl -H "Authorization: Bearer TOKEN" -d '{"product":"CA-50","lot":"L2405","made":"2026-03-30","quantity":250}' http://127.0.0.1:8061/api/v1/lots
    curl -H "Authorization: Bearer TOKEN" -d '{"results":[{"product":"CA-50","lot":"L2405","test":"ASSAY","result":"99.0","tested":"2026-03-31T14:30:00Z"}]}' http://127.0.0.1:8061/api/v1/results
    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8061/api/v1/products/CA-50/lots/L2405
    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8061/api/v1/certificates?order=PO-771"
    curl -H "Authorization: Bearer TOKEN" -o coa.pdf http://127.0.0.1:8061/api/v1/certificates/COA-2026-0001/pdf

The certificate list can be filtered by `order`, `delivery`, `lot`, `customer` and `status`, and returns at most 500. A missing record gives 404, a broken rule 422 with the reason in `error`. The API records data, it cannot release a lot or issue a certificate.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| POST | `/api/v1/lots` | Lab analyst |
| GET | `/api/v1/products/{code}/lots/{lot}` | Viewer |
| POST | `/api/v1/results` | Lab analyst |
| GET | `/api/v1/certificates` | Viewer |
| GET | `/api/v1/certificates/{number}` | Viewer |
| GET | `/api/v1/certificates/{number}/pdf` | Viewer |
<!-- /endpoints -->

## Limits

- No email is sent. Download the PDF and send it, or let your ERP fetch it through the API.
- The PDF has no digital signature in the sense of a certificate-based signature, and no logo. The text "valid without a handwritten signature" is a convention between you and your customer; check whether your customers and your regulator accept it.
- PDF text is limited to Western European characters. If a certificate contains others, the PDF is refused and the page can be printed from the browser. `≤`, `≥` and lowered digits are printed as `<=`, `>=` and normal digits.
- No direct connection to instruments or laboratory systems beyond the CSV import and the API.
- Limits and rounding rules are yours. Take them from the specification, the pharmacopoeia or the food law that applies to the product; none are built in.
- Not validated for you. Rules for medicines, food additives or accredited laboratories also ask for proof that the software works at your site.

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
