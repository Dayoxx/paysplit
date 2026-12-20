# PaySplit

PaySplit automatically routes a user's incoming salary to savings and to other people, based on rules the user defines. The split runs every pay cycle, and every movement of money is recorded.

> **Example:** a user earns ₦600,000 a month and sets rules: 10% to one destination, ₦100,000 to their mother, ₦50,000 to their brother, ₦200,000 to savings. Each pay cycle PaySplit sends each amount to the right place and keeps a record of every movement.

- **Live app:** `https://paysplit-ka63.onrender.com`
- **Demo video (3-5 min):** `<add your video link here>`
- **Tool-choice writeup:** [docs/tool-choices.md](docs/tool-choices.md)
- **How the money flows:** [docs/how-money-flows.md](docs/how-money-flows.md)

This project is built to be read and learned from, so the README doubles as a build guide. If you want to understand it, follow [Build it step by step](#build-it-step-by-step) in order.

---

## Contents

1. [What it does](#what-it-does)
2. [The five ideas the app rests on](#the-five-ideas-the-app-rests-on)
3. [Tech stack](#tech-stack)
4. [Project structure](#project-structure)
5. [Run it locally](#run-it-locally)
6. [Build it step by step](#build-it-step-by-step)
7. [Security](#security)
8. [Deploy](#deploy)
9. [Testing](#testing)
10. [Limitations and next steps](#limitations-and-next-steps)

---

## What it does

- Sign up, sign in and manage your account.
- Complete KYC (BVN or NIN plus a liveness check). Unverified users can set things up but cannot send money.
- Get a dedicated collection account. Salary lands there, and a pay-in triggers the split.
- Create a savings wallet, add beneficiaries, and define split rules by fixed amount or percentage.
- The split runs automatically each pay cycle and can also be triggered manually.
- See balances, upcoming and past splits, per-transaction detail, and receipts.
- Get in-app and email notifications when a split completes or a transfer fails.

All payments run in **test mode**. No real money moves.

---

## The five ideas the app rests on

Everything else in the code is ordinary web development. These five ideas are what make a money app trustworthy, so each has one clear home in the code.

| # | Idea | How it is done | Where |
|---|------|----------------|-------|
| 1 | **Money is whole numbers** | Amounts are stored in kobo as `int64`. Never floats. Percentages use basis points (1000 = 10%). | `internal/split/calc.go` |
| 2 | **An append-only ledger is the source of truth** | Every movement is a new row. Rows are never edited or deleted. A balance is the sum of its rows. | `internal/ledger` |
| 3 | **Transfers are idempotent** | Each transfer has a unique `reference`. A database `UNIQUE` constraint means a retry can never pay anyone twice. | `internal/split/run.go` |
| 4 | **One run per pay cycle** | `UNIQUE (user_id, cycle_date)` on `split_runs`. A second run for the same cycle is rejected by the database. | `internal/split/run.go` |
| 5 | **The provider sits behind an interface** | The app talks to a small Go interface. HePaid is one implementation, an in-memory fake is another, used in tests. | `internal/provider` |

---

## Tech stack

| Layer | Choice | Why |
|-------|--------|-----|
| Language | Go | Simple, fast, one binary to deploy |
| Web | `net/http` + `html/template` | No framework to learn; pages are rendered on the server |
| Database | PostgreSQL | Constraints and transactions protect the money logic |
| Styling | Plain CSS | One stylesheet, easy to match the Figma |
| Payments | HePaid sandbox | Dedicated accounts and transfers in test mode |
| KYC | Dojah sandbox | BVN/NIN lookup and liveness check |
| Email | ZeptoMail (SMTP) | Transactional email for notifications |
| Hosting | `<your host>` free tier | Free live URL |

The full reasoning is in [docs/tool-choices.md](docs/tool-choices.md).

---

## Project structure

```
paysplit/
├── cmd/server/main.go        # starts config, DB, scheduler, HTTP server
├── internal/
│   ├── config/               # reads environment variables
│   ├── db/                   # Postgres connection + numbered SQL migrations
│   ├── auth/                 # signup, login, sessions
│   ├── kyc/                  # KYC status + Dojah calls
│   ├── provider/             # interface, HePaid implementation, fake for tests
│   ├── ledger/               # append-only ledger and balances
│   ├── split/                # calc, run, scheduler
│   ├── beneficiary/
│   ├── rules/
│   ├── notify/               # in-app notifications + email
│   ├── receipts/
│   └── web/                  # router, handlers, middleware
├── web/
│   ├── templates/            # HTML pages and partials
│   └── static/               # CSS and images
├── docs/                     # how-money-flows.md, tool-choices.md
├── .env.example
├── Dockerfile
├── Makefile
└── README.md
```

---

## Run it locally

**Requirements:** Go 1.22 or newer, PostgreSQL (local or a free hosted one), and free sandbox accounts for HePaid, Dojah and ZeptoMail.

```bash
# 1. Clone
git clone https://github.com/Dayoxx/paysplit.git
cd paysplit

# 2. Create your environment file and fill in your own values
cp .env.example .env

# 3. Create the database and run migrations
make migrate

# 4. Run the app
make run
```

Open `http://localhost:8080`.

### Environment variables

Set these in `.env` locally and in your host's settings in production. **Never commit `.env`.**

| Variable | Purpose |
|----------|---------|
| `APP_BASE_URL` | Public URL of the app (used in email links and webhooks) |
| `DATABASE_URL` | Postgres connection string |
| `SESSION_SECRET` | Long random string used to sign session cookies |
| `HEPAID_BASE_URL` | HePaid API base URL (from their docs) |
| `HEPAID_SECRET_KEY` | HePaid test secret key |
| `DOJAH_APP_ID` | Dojah sandbox app ID |
| `DOJAH_SECRET_KEY` | Dojah sandbox secret key |
| `SMTP_HOST` | `smtp.zeptomail.com` |
| `SMTP_PORT` | `587` (TLS) or `465` (SSL) |
| `SMTP_USER` | SMTP username |
| `SMTP_PASSWORD` | SMTP password |
| `SMTP_FROM` | Sender address on your verified domain |

`.env.example` lists these names with empty values so others know what to fill in.

---

## Build it step by step

Each step builds on the one before it. After each step there is a **Check** so you know it works before you move on. Steps 1 to 4 need no user interface at all, which is deliberate: get the money logic right first, then put pages on top.

### Step 0: Set up the project

```bash
mkdir paysplit && cd paysplit
go mod init github.com/dayoxx/paysplit
```

Create the folders from the structure above, add a `.gitignore` containing `.env`, and commit before you add any secrets.

**Check:** `git status` never lists `.env`.

### Step 1: Database and migrations

Migrations are numbered `.sql` files in `internal/db/migrations`. Anyone can understand the schema by reading that folder.

Tables you will create across the migrations:

`users`, `kyc`, `accounts`, `beneficiaries`, `rules`, `split_runs`, `transfers`, `ledger_entries`, `notifications`.

The two tables that matter most:

```sql
-- The append-only ledger. Credits are positive, debits are negative, in kobo.
CREATE TABLE ledger_entries (
    id         BIGSERIAL   PRIMARY KEY,
    account_id BIGINT      NOT NULL REFERENCES accounts(id),
    amount     BIGINT      NOT NULL,
    kind       TEXT        NOT NULL,      -- 'pay_in', 'split_out', 'savings_in', ...
    reference  TEXT        NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One run per user per pay cycle.
CREATE TABLE split_runs (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT    NOT NULL REFERENCES users(id),
    cycle_date DATE      NOT NULL,
    status     TEXT      NOT NULL,        -- 'running', 'completed', 'partial'
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, cycle_date)
);
```

**Check:** `make migrate` runs cleanly on an empty database, and running it twice does not fail.

### Step 2: The ledger

`internal/ledger` has two jobs: add an entry, and compute a balance.

```go
// Balance is the sum of every entry for the account. There is no stored balance to drift out of sync.
func Balance(ctx context.Context, db *sql.DB, accountID int64) (int64, error) {
    var total int64
    err := db.QueryRowContext(ctx,
        `SELECT COALESCE(SUM(amount), 0) FROM ledger_entries WHERE account_id = $1`,
        accountID).Scan(&total)
    return total, err
}
```

Write `ledger_test.go`: add a few entries and confirm the balance equals their sum.

**Check:** inserting an entry with a reference that already exists fails.

### Step 3: The split calculation

`internal/split/calc.go` is a **pure function**: numbers in, numbers out, no database and no HTTP. That makes it the easiest file to read and to test.

Rules in this app:

- A fixed rule takes exactly that amount.
- A percentage rule takes `total * basisPoints / 10000`, rounded down.
- Whatever is not allocated, including rounding leftovers, stays in the collection account. Nothing is lost or created.

```go
type Rule struct {
    DestinationID int64
    Fixed         int64 // kobo, 0 if unused
    BasisPoints   int64 // 1000 = 10%, 0 if unused
}

type Part struct {
    DestinationID int64
    Amount        int64
}

// Calculate returns what each destination receives and what is left over.
// Invariant: sum(parts) + leftover == total.
func Calculate(total int64, rules []Rule) (parts []Part, leftover int64, err error) {
    var allocated int64
    for _, r := range rules {
        amount := r.Fixed + total*r.BasisPoints/10000
        allocated += amount
        parts = append(parts, Part{DestinationID: r.DestinationID, Amount: amount})
    }
    if allocated > total {
        return nil, 0, errors.New("rules allocate more than the pay-in")
    }
    return parts, total - allocated, nil
}
```

Write `calc_test.go` with the example from the top of this README, plus awkward amounts such as `₦100,001` split by 33.33%.

**Check:** a test confirms `sum(parts) + leftover == total` for many different totals and rules.

### Step 4: Run a split safely

`internal/split/run.go` ties the ledger, the calculation and the provider together. The order matters:

1. Start a database transaction.
2. Insert a row into `split_runs`. If the `(user_id, cycle_date)` pair already exists, stop: this cycle has already run.
3. Load the rules and call `Calculate`.
4. For each part, create a transfer with a **deterministic reference**, for example `split-<runID>-<destinationID>`. The `UNIQUE` constraint means the same reference can never be created twice.
5. Write the ledger entries for the movement.
6. Commit, then send each pending transfer to the provider using its reference.
7. Mark each transfer `success` or `failed`, and notify the user.

If the provider is slow or fails, the transfer stays `pending` or becomes `failed`. A retry uses the **same reference**, so the provider and your database both see the same transfer, never a new one.

Write `run_test.go` using `provider/fake.go`:

- Running the same cycle twice pays nobody twice.
- A provider failure on one beneficiary does not stop the others.
- A retry after failure does not create a second transfer.

**Check:** all three tests pass without any internet connection.

### Step 5: Accounts and authentication

`internal/auth` handles signup, login and sessions.

- Hash passwords with bcrypt. Never store them in plain text.
- Create a random session token, store it, and send it in an `HttpOnly`, `Secure`, `SameSite=Lax` cookie.
- Add a middleware that redirects unauthenticated visitors to the login page.
- Validate every input on the server: email format, password length, required fields.

**Check:** a logged-out visitor cannot open `/dashboard`, and a user cannot open another user's data by changing an ID in the URL.

### Step 6: KYC

`internal/kyc` records each user's verification status: `not_started`, `pending`, `verified`, `failed`.

- Call the Dojah sandbox for BVN or NIN lookup and the liveness check.
- Store only what you need, and never log full ID numbers.
- Add a middleware, `RequireKYC`, to every route that sends money. Unverified users can build rules and add beneficiaries but cannot disburse.

**Check:** an unverified user who tries to run a split gets a clear message, not an error page.

### Step 7: The HePaid provider

Define the interface first, then write the real implementation.

```go
type Provider interface {
    CreateCollectionAccount(ctx context.Context, user User) (Account, error)
    Transfer(ctx context.Context, req TransferRequest) (TransferResult, error)
    GetTransfer(ctx context.Context, reference string) (TransferResult, error)
}
```

Read the HePaid documentation and test one call in a small script before writing `hepaid.go`. Pass your `reference` on every transfer. Keep the secret key in an environment variable only.

Add a webhook handler for pay-in events. In the sandbox, also add a "simulate pay-in" button so you can demonstrate the flow without waiting for a real event. A pay-in writes a ledger entry and triggers the split.

**Check:** a simulated pay-in creates a ledger credit and starts a split run.

### Step 8: Beneficiaries, savings wallet and rules

- `beneficiary`: add, list and remove beneficiaries (name, bank, account number). Validate the account number format.
- Savings wallet: a second account for the user, with its own ledger entries.
- `rules`: create and validate rules. Reject a rule set where percentages exceed 100%, or where the total could exceed the expected income.

**Check:** the example from the top of this README can be created through the pages.

### Step 9: The automatic schedule

`internal/split/scheduler.go` runs a ticker, for example every minute, that finds users whose pay cycle is due and calls the same `Run` function used by the manual trigger.

Because of the `UNIQUE (user_id, cycle_date)` constraint, it is safe even if the ticker fires twice or the server restarts mid-run.

**Check:** with two instances of the app running, a cycle still runs exactly once.

### Step 10: Notifications

- In-app: write a row to `notifications` and show it on the dashboard.
- Email: send through ZeptoMail SMTP for key events: split completed, transfer failed, KYC result.
- Send email in the background so a slow mail server never blocks a split.

**Check:** a completed split produces one in-app notification and one email.

### Step 11: The pages

Build the pages in `web/templates` to match the Figma: dashboard, rule builder, history, transaction detail, receipt and settings.

- Start with `layout.html` so every page shares the same header and navigation.
- For every list, add an **empty state**. For every failure, add a clear **error message**. Show a **loading** or "pending" status for transfers still in flight.
- Use real `<label>` elements, sensible heading order, visible focus styles and enough colour contrast. This covers most of the accessibility you need.
- Receipts are plain printable pages. Users can print or save them as PDF from the browser.

**Check:** you can complete the whole journey, from signup to receipt, using only the browser.

### Step 12: Harden and polish

- Confirm every secret comes from the environment and none is in the repository history.
- Add CSRF protection to every form that changes data.
- Add rate limiting to login and KYC routes.
- Escape all output (the `html/template` package does this by default; do not bypass it).
- Read through the error messages: none should reveal internals or secrets.

### Step 13: Deploy

See [Deploy](#deploy) below, then record the demo.

---

## Security

- Secrets live only in environment variables. `.env` is git-ignored and `.env.example` holds names only.
- Passwords are hashed with bcrypt.
- Sessions use `HttpOnly`, `Secure`, `SameSite` cookies.
- Every route that touches user data checks the logged-in user owns it.
- Money-sending routes require completed KYC.
- All inputs are validated on the server.
- SQL uses parameterised queries only.
- Sensitive personal data (ID numbers) is stored minimally and never logged.

---

## Deploy

1. Create a free PostgreSQL database and copy its connection string.
2. Create a free web service on your chosen host and connect this repository. The included `Dockerfile` builds the app.
3. Add every variable from the [environment table](#environment-variables) in the host's settings.
4. Run the migrations against the production database (`make migrate` with the production `DATABASE_URL`).
5. Register the pay-in webhook URL, `<APP_BASE_URL>/webhooks/hepaid`, in the HePaid dashboard.
6. Open the live URL and complete one full journey as a test user.

---

## Testing

```bash
make test
```

The most important tests, and what they prove:

| Test | What it proves |
|------|----------------|
| `calc_test.go` | Parts plus leftover always equal the total |
| `ledger_test.go` | Balances equal the sum of entries; duplicate references are rejected |
| `run_test.go` | The same cycle never runs twice and a retry never pays anyone twice |

---

## Limitations and next steps

Honest notes on what is out of scope for this version:

- Test mode only; no real money moves.
- Pay cycles are monthly.
- Failed transfers are retried manually from the history page.
- Possible next steps: weekly or custom cycles, automatic retries with backoff, CSV statements, and a mobile app to match the mobile designs.

---

## Author

Built by `Enoch Adesiji` as a take-home project. Questions or feedback are welcome through GitHub issues.
