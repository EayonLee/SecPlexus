# Agent Guidelines for SecPlexus

Keep lasting rules here, product behavior in Specs/READMEs, and detailed guidance in skills. Each owning app README explains its contracts, authoritative definitions, storage and drift checks, upgrade/recovery path, and diagnostic entry points as applicable. Update it with behavior changes and label planned capabilities explicitly. Merge duplicates; omit task history.

## Workflow

- Read implementation, contracts, and module docs first. Distinguish requirements from examples; challenge unsupported assumptions and explain tradeoffs.
- Features, significant designs, contract changes, and migrations need `docs/plans/<request-slug>/spec.md` and `plan.md`; update [the index](docs/plans/README.md). Implement after approval without asking again. Small fixes need no plan.
- Preserve user changes and task scope; avoid speculative features, unrelated refactoring, upgrades, or framework replacements.
- Exclude credentials, private project details, and external workspace paths; preserve licenses. Staging, commits, pushes, merges, deployment, and delegation require current authorization, except Computer Use delegation authorized below.
- Decisions need evidence, not preference. Before adopting a convention, structure, library rule or fix, find how widely used projects or official documentation do it (upstream repos, official docs, standards) and name the source in the plan, commit message or review reply. If evidence is missing or conflicting, say so and keep the smaller change.
- Assume large data volume, high concurrency, and hostile input. For any table, endpoint, job or cache, state the expected growth, the query and lock the hot path takes, what happens on retry or partial failure, and how it degrades; if a risk is real but out of scope, record it as a gap instead of ignoring it.

## Project conventions

- Brand `SecPlexus`, abbreviation `spx`, environment prefix `SPX_`. Apps: `src/apps`; real shared code: `src/packages`; module-owned HTTP models and APIs. No cross-module private access or manual edits to generated files.
- All Go apps follow the [backend structure and Gin routing guide](docs/development/backend-structure.md). Use a single Gin engine, business route groups and module-owned dependency assembly. Name storage by the object it persists, keep protocol options separate from business consumers, and use the shared Redis connection package with module-owned Redis key semantics. Go app directories have canonical locations: `cmd/`, `internal/`, `schema/` for owned versioned contracts, and `migrations/` for owned DDL. Under `internal/` use `bootstrap`, `config`, `router`, `handler`, `model`, `service`, `connection`, `enum`, `repository`, and `testutil` as responsibilities require. Module HTTP middleware belongs in `router/middleware/`. Document the owner, callers and reason for an additional first-level business package in the module README.
- APIs: `/api/v1/{module}/...` on one listener per service; application HTTP with external HTTPS terminated by a reverse proxy. Each route declares public, user-session, or service-credential authentication; service authorization also validates the original user session and permissions. Register routes in `internal/router`; synchronize module models and callers. Shared responses use `src/packages/go/result`, request binding uses `httpx`, and common middleware uses `httpx/middleware`; define HTTP behavior in native Go/Gin and module documentation, including streaming/empty responses. Default same-origin; preserve server authorization and credentialed CORS restrictions.
- Go HTTP uses native Gin routes/handlers and authored module DTOs; generated documentation never owns runtime binding. Use native groups, errors/recovery, trusted proxies and streaming; keep IAM session commit protection narrow. Credential use cases accept typed values; do not add HTTP replay or a second authentication/session stack.
- Web uses Axios, module API functions, Zod-inferred types, TanStack Query and RHF; keep password operations out of MutationCache. Identity changes cancel and clear scoped queries. Only shared result-code and permission constants are generated from their owning business catalogs; do not hand-edit those exports.
- Console owns security operations business and necessary operational query aggregation. It is not a mandatory gateway for other modules. IAM owns identity and authorization; route its APIs through the same-origin entry without duplicating handlers, DTOs or business rules in Console. See the Console README for ownership boundaries.
- The planned `llm-gateway` will own every outbound model call and all provider credentials. No other module holds a provider API key or calls a provider directly; Go callers will use the planned shared gateway client with platform role aliases, never provider model identifiers. Provider key encryption and its key material stay inside that module. See the service table in [technical architecture](docs/design/architecture/02-technical-architecture.md).
- Modules own config, startup, and tables. Root .env.example is the unified setup template; root startup loads private .env and passes scoped environment variables. Derive local and Compose service addresses by default. Separate listen addresses from client targets only where deployment requires an override. Derive the local browser origin from the Web port. Go uses structured `config.yaml` with declarative `${VAR-default}` expressions, expanded per parsed scalar by the mature POSIX parameter-expansion component before Viper/mapstructure decoding; variable mappings and defaults belong only to module YAML, without Go binding/default tables; Web uses native environment configuration. Validate configuration at loading, derive endpoints, and keep typed Redis key definitions with their owning business module. All modules use the deployment’s shared PostgreSQL and Redis settings. Modules using ClickHouse or Kafka use the shared connection settings and own their business resources and role credentials. See [configuration](docs/development/configuration.md).
- Keep supported deployment settings discoverable in the root template. Group settings by purpose within the owning component. Keep common assignments and optional examples for the same purpose together. Align the order of shared groups across modules and use matching section banners and group order in both environment files. Leave one blank line between groups. Put concise comments above the option or group and explain units, empty values and deployment scope where relevant. Check keys, defaults, and effective consumers across module config, Compose, and documentation. Leave settings with no real default blank.
- Read environment variables only during configuration loading. Assemble dependencies at startup and pass explicitly; context carries cancellation, deadlines, and request data, not dependencies. Extract shared code only for actual cross-app reuse.
- Servers are always UTC. Store and transmit time in `timestamptz`/UTC, call `.UTC()` before persisting, and never read `time.Local`. A deployment-level `TZ` environment variable must not change server behaviour: a local offset leaks into serialized timestamps and log lines while the database stays UTC, and it still cannot express two users reading the same record in different zones. Time zone is a display concern, resolved from the user's preference and then the browser; see [the time zone plan](docs/plans/timezone-and-user-preference/spec.md).
- Duration semantics (session idle, lockout window, retention) use intervals, not dates, and are independent of time zone. A scheduled business entity that means "09:00 local" must carry its own `timezone` column bound at creation, not read a global setting.

## Logging

Follow the structured logging conventions used by large Go services (Kubernetes, Prometheus) and the OWASP Logging Cheat Sheet. Logs are operational diagnostics; security audit facts still belong in `audit_events`.

- Emit structured `log/slog` records through `logging.From(ctx)`; never use `fmt.Print`, `log.Printf`, or Gin's default logger for business events. Add request fields with `logging.With` and pass context inward.
- Write log messages and event values in plain, simple English, never Chinese: short sentences, common words, one idea per message, first letter capitalized, no trailing period. A reader with basic English must understand it without a dictionary. Prefer `Could not save session` over `Session persistence operation aborted`, and avoid rare or literary words (`terminate`, `facilitate`, `aforementioned`, `utilize`). Technical terms (`PostgreSQL`, `CSRF`, `advisory lock`) and machine fields (`event`, `request_id`) keep their exact spelling.
- Log at ownership boundaries, once per outcome: HTTP middleware logs one completion record; services log domain outcomes; repository/query logging logs database failures; bootstrap logs readiness/startup. Do not log the same failure at every layer.
- Required security/operation events: authentication success and failure, reauthentication failure, authorization denial, session creation/revocation, management mutations, dependency readiness, migration/startup, external calls and background jobs.
- Reuse the owning module’s event names. Use dot-separated names with snake_case segments (for example `auth.login_failed`, `iam.management.completed`). Keep stable fields where applicable: `event`, `request_id`, `user_id`, `session_id`, `action`, `target_type`, `target_id`, `outcome`, `duration_ms`, `error`.
- Levels: `Error` for dependency/database/invariant failures; `Warn` for denied, rejected, throttled or retryable operations; `Info` for committed state changes and security successes; `Debug` for diagnostics. Validation and expected user errors are not `Error`.
- Never log passwords, password hashes, session tokens, cookies, CSRF values, Authorization headers, API keys, request bodies, SQL parameters or full PII. Use `logging.Error(err)` for controlled error fields; never log `err.Error()` blindly. PostgreSQL diagnostics may include `sqlstate`, `column`, `constraint` and `table`, but never `Detail` or row values.
- Wrap errors with `%w`; log once at the boundary that decides the outcome and preserve the error for callers. Do not add a log statement that only repeats an error already logged by the owning layer.
- Security audit and operational logs are different products: write durable security facts through `audit_events`; use logs for correlation, diagnosis and operational visibility.
- For a new route, job or dependency, identify the failure an operator needs to distinguish, the boundary that knows the outcome and the ID available there. Reuse an existing record when it already answers the question. Pass request context through synchronous calls. For batches, record actual batch or partition evidence. Report a commit, delivery or recovery only after confirmation.
- Keep recurring failures visible without logging every record or health probe. Report the first failure, material changes and recovery; use bounded summaries or existing metrics for volume. Build expensive Debug attributes only when enabled.
- Verify the event name, level, correlation fields, outcome and absence of secrets. Exercise the normal entry point for middleware, driver hooks and background workers; a direct callback test cannot verify startup wiring.
- When renaming a component or diagnostic event, check live callers, config, deployment, comments, package links, module READMEs and the operator guide together. Keep planned diagnostics clearly marked. See the [logging guide and worked example](docs/development/observability.md).

References: [Kubernetes structured logging](https://kubernetes.io/docs/concepts/cluster-administration/system-logs/#structured-logging), [OWASP Logging Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html), [Go slog](https://pkg.go.dev/log/slog).

## Style Guide

### Industry standards and domain semantics

- Apply this rule across business workflows, architecture, data models, protocols, interfaces, naming, and localization. Prefer the mature, broadly adopted standard that fits the domain and the systems that exchange or consume the data. For significant decisions, record the adopted version, the exact primary reference, and the reason it fits in the owning spec or README. Where a formal standard leaves a gap, verify established practice against official documentation or upstream code and identify platform-specific decisions explicitly.
- Preserve the adopted definitions, including identifiers, field meaning, types, units, cardinality, enum codes and their scope, and validation conditions. Specify local extensions and translation between contracts at their ownership boundaries. Published semantic changes need a compatibility decision and, where applicable, a migration that includes consumers.
- Maintain an authoritative, versioned definition under the owning module. Align application code, APIs, configuration, database definitions, messages, UI, documentation, queries and model integrations with it. Derive or verify their representations through contract tests and drift checks. A label change follows the terminology review; a change to what data means or how it is interpreted follows contract review.
- Give each concept one canonical term per supported language, using established professional usage and verifying it against the adopted definition. Keep display labels and search aliases separate from stable machine identifiers. Reuse labels and accessibility messages across screens. Trace terminology changes through the affected code, storage, configuration, tests and documentation. See the [security terminology examples](docs/development/backend-structure.md#安全领域术语与来源).

### Complexity and validation

- Keep things in one function unless composable or reusable
- Validate unknown values once at the boundary that owns them. Pass typed values inward instead of repeating `typeof value === "object"` and property-existence checks. Do not defensively revalidate values already guaranteed by a schema, constructor, or internal type.
- Do not extract single-use helpers preemptively. Inline the logic at the call site unless the helper is reused, hides a genuinely complex boundary, or has a clear independent name that improves the caller.
- Before adding complexity for a speculative or vanishingly unlikely race or security edge case, explain the concrete failure mode, likelihood, and complexity cost to the user and get their buy-in. Do not silently expand scope for theoretical robustness.
- Avoid `try`/`catch` where possible

Preserve required authorization, state checks, transactions, errors, and cleanup. Keep the happy path clear and helpers nearby; avoid forwarding-only layers. Comments explain reasons and constraints.

### TypeScript

- Avoid `any`; prefer inference, `const`, early returns, and readable array methods with type guards. Avoid unnecessary destructuring, trivial one-use variables, and complex expression chains.
- Use named imports; avoid aliases, star imports, and type-position `import("...")`. Allow type aliases only for unavoidable name collisions. Prefer named namespace exports; bind heavy optional imports inside the narrowest scope that needs them.

### Go and database

- Run `gofmt`/`goimports`. Leave blank lines between functions/methods (before their doc comments) and between logical steps. Use idiomatic names, explicit errors/context, and interfaces only for concrete boundaries; separate routing from handlers.
- Use Chinese Go comments: exported types/functions start with their names; key fields explain purpose, units, and constraints, aligned by `gofmt`. Explain non-obvious authentication, transaction, and concurrency constraints, not every statement.
- Data access follows [data access](docs/development/data-access.md): SQL lives in each module’s `internal/repository/queries/*.sql` and is compiled by sqlc (PostgreSQL); repositories return typed rows, never API JSON; Consumers depend on the operations they use. IAM coordinates cross-resource transactions with its module Store. Ingest commits management changes and their audit outbox record in the same repository transaction. Ingest owns the ClickHouse Event store and its versioned field catalog. Physical projections reference catalog paths, and ClickHouse changes require checked DDL. Use the documented structure check before running the independent event writer. See the [Event storage design](docs/plans/event-contract/storage.md).
- Database columns use `snake_case`. Table structure, types, closed value sets, comments, indexes and migration rules follow [database design](docs/development/database-design.md); module layout, layering, dependency direction and naming follow [backend structure](docs/development/backend-structure.md). Both apply to every future module, not only IAM.
- A closed set of stored values uses a `CHECK` constraint plus typed constants in the module's `internal/enum` package; Go comparisons and assignments use those constants, never string literals. HTTP `oneof` binding tags restate the values because tags are compile-time strings, so a test asserts the tag vocabulary equals the constant set.
- Every table and every business column carries a `COMMENT ON` statement explaining meaning, value range and constraint, added by a forward migration rather than by editing an applied one.
- Name files by business resource across router, handler, model, service, repository, SQL and tests. Split files by operation or responsibility within the package first. Each layer may introduce a resource subpackage independently when it has a coherent API and an acyclic dependency boundary. Keep business helpers with their owner, test fixtures with their tests, and repository-wide tools in `scripts/`. Use cases accept their own input types in the owning service files with already-parsed values; handlers bind the HTTP DTO and map it. `service` must not import `internal/model` or `*gin.Context`. Tables whose row count grows with time use keyset pagination; offset pagination is only for bounded administrative lists and needs a cap.

## Testing and delivery

- Behavior changes start with a focused failing test. Unit: rules/boundaries; integration: real component contracts; E2E: core flows/access boundaries. Avoid mocks, duplicated implementation logic, and permanent integration/E2E cases for temporary diagnostics.
- Every change must satisfy the required test layer in [the change-type table](docs/development/testing.md#改动类型与必需测试层). Reading that table is part of implementing a change, not a follow-up. A layer missing from a change is an unfinished change, not a smaller one.
- Never delete, skip, or weaken a failing test to make a run pass. Never assert implementation details or human-facing prose in place of observable behavior.
- Isolate test resources, await readiness, and clean up only owned resources. For local browser checks, use the running app. For full-stack tests, prefer explicitly configured test endpoints. Reserve `--docker` for CI or deliberate container-based reproduction. No sleeps/retries masking failure. Run relevant checks and report actual results/gaps; see [testing](docs/development/testing.md) for commands and standards.
- Branches: at most three hyphen-separated words, no slashes/type prefixes.
- Create one short-lived branch per change from the latest `main`; keep review fixes on the same PR branch and delete it after merge.
- Commits/PRs: `type(scope): summary`; optional scope; types `feat`, `fix`, `docs`, `chore`, `refactor`, `test`.

## Default Computer Use Delegation

- When a task requires computer use (interacting with a computer or browser interface to inspect, click, type, and so on), the primary agent delegates it to a dedicated subagent by default; use the gpt-6.1-terra (GPT-6.1 Terra) model with xhigh reasoning effort.
- Reuse the same Computer Use subagent as much as possible within a task to prevent multiple agents from competing for the same interface. The primary agent handles requirements, necessary context handoff, coordination, and acceptance of the result.
- When overriding the model with `collaboration.spawn_agent`, explicitly set `model=gpt-6.1-terra`, `reasoning_effort=xhigh`, and `fork_turns=none`, and provide sufficient page or application state, objectives, boundaries, and acceptance criteria in the task message.
- The primary agent applies this rule. A Computer Use subagent that has already been delegated the task performs interface operations directly and does not delegate again because of this rule.
- Applicable purpose-built tools, connectors, and APIs remain preferred under the existing rules; this preference applies only to work that requires interface operations.
- This is the user's ongoing authorization for the default delegation approach; delegation itself does not require repeated confirmation. Action permissions and high-risk approvals remain subject to the existing rules. If the user explicitly specifies a different arrangement for the current turn, follow that instruction.


## Web template and business references

- The visual source for every Web page is `next-shadcn-admin-dashboard`. Open the closest template page and its local components before editing. Reuse its layout, toolbar, tables, cards, forms and button variants in Next.js/shadcn. Keep SecPlexus routes, IAM permissions, next-intl, theme preferences and live data.
- Use the SOC business reference for capability boundaries, operator tasks, workflow order, validation and diagnostics. Compose these tasks with the Web template. Record the template block and any product-specific difference in the page's existing Spec or Web README.
- Use `PageHeader` for a route header and `PageTitle` for a standalone primary heading. The workbench is the typography reference for menu pages, settings and drill-downs. A page-level action belongs in the header; filtering, pagination and row actions stay with the list. Section and dialog titles retain their own hierarchy.
- The shell owns full-width/centered layout. Lists reuse `ListSurface`, `Toolbar` and `CollectionBoundary`. When a page adds local navigation next to a table, let its list container determine which columns fit. Verify the record name and actions remain reachable with both sidebars open and at narrow widths. Business drawers reuse `SheetPanel` or `FormDialog variant="sheet"`. Keep authorization, filtered/initial empty states, retry, keyboard focus and responsive form layout when adopting template markup.
- The root theme owns surface and interaction tokens. Authenticated routes inherit the shell's canvas and gutters. Use `Card` for grouped detail and editor content, `ListSurface` for collections, and shared overlay primitives for popover surfaces. Table sections inherit their list surface. Keep route-specific styles limited to layout and behavior.
- A sidebar group contains one link per independently authorized task. Use the same route catalog for visibility, deep-link access and current section. Keep sibling management lists out of in-page tabs.
- Lists use `SearchField`, `ListSelect`, `ListDateFilter` and `ListPagination`. Use the parsing-rule list footer as the shared pagination baseline. Show filter names beside the selected value. Searchable list filters use `ListSearchTrigger`, `ListSearchContent`, `ListSearchOption` and `useListSearchState` with the shadcn Combobox. They share the trigger styling of `ListSelect`, show the current selection on the trigger, and open with an empty, focused search field. The popup sizes to its options within the viewport. Options stay on one line and truncate while retaining their complete accessible names. Apply the same truncation to overflowing search text. Show selection counts only for non-empty selections. Form choices use the shadcn Select or searchable Combobox. Use shadcn Button and Table for actions and records. Keep the transport contract: cursor lists expose previous/next, known totals can also expose first/last. See the [list patterns](src/apps/web/README.md#list-controls-and-navigation).
- All business tables use shared `TableHead` and `TableCell`. Headers and data align left in every column, including numeric, selection and action columns. Align the inner row controls with that same edge. Use a compact action column at the end of the row and preserve access to actions on narrow screens. Browser checks verify rendered alignment across routes.
- Exercise an open popover or listbox with the keyboard and apply its selection against the real endpoint before accepting a filter change. A closed trigger screenshot cannot verify the menu.
- Web owns frontend test configuration. Read installed Next.js docs before framework changes. See the [template mapping](src/apps/web/README.md#selective-template-adoption).

## Web internationalization

- Use next-intl and the Web message catalogs (`en`, `zh-CN`) for UI text, metadata, accessibility labels and stable error/permission labels. Use typed message keys and ICU interpolation/plurals; do not branch on locale in components or concatenate translated sentence fragments.
- Format dates, numbers, currencies and lists through the locale provider. Keep business identifiers, user-defined names and currency values unchanged. Maintain catalog parity and professional security/operations terminology; copy new template features into this localization model.
- The root next-intl configuration supplies both server and client rendering. Keep missing-message diagnostics and prevent internal keys from reaching the UI. Map stable IAM permission keys to typed bilingual descriptions in the Web catalogs.

## UI copy

Prefer strong visual hierarchy and self-explanatory structure over text. Let layout, visual hierarchy, spacing and clear primary actions speak for themselves; avoid unnecessary secondary labels, explanatory text, supporting copy, descriptive text and redundant microcopy.

- Do not add slogan-style text, instructional paragraphs or per-block help notes by default. When supplementary information is genuinely required, use an info icon with a tooltip instead of persistently visible secondary text.
- Keep essential form labels and accessible names. Mark required fields through the shared Field label, expose their required state to assistive technology, and place validation feedback at the affected control.
- Show missing required fields when users submit or try to advance a step. Keep a blank field neutral on focus and blur alone. Revalidate fields with visible errors as users correct them.
- Clear consequence warnings are mandatory for dangerous or irreversible actions: deletion, payment, or submitting permanent changes.
- With explanatory text removed, first-time users must still understand where to click next and what will happen upon interaction.
- When refactoring an existing interface, remove redundant labels and descriptions first. Refine layout and button copy only if clarity still suffers.

## UI design review

Read [DESIGN.md](DESIGN.md) before changing any visual surface. It is the only source of truth for color, shape, typography and chart tokens; the sections named `SecPlexus Implementation Mapping` record how it maps onto `src/apps/web`. Two rules apply to every chart and are easy to violate:

- Series color comes from `--chart-*` only. Non-brand series use the neutral grey ramp in `DESIGN.md`, never near-black on a light canvas (`--chart-5` was once `#1c1e21`).
- A chart never paints a selection, hover or focus frame. Recharts' `recharts-tooltip-cursor` box and the focusable `.recharts-surface` both read as a "selected" border; `chart.tsx` keeps the cursor transparent and suppresses `outline` at every focus state.

Use global theme tokens for interactive colors and focus across routes and overlays. Apply template structure through shared components. For a visual change, compare the rendered result with the chosen template at desktop and narrow widths. Verify applicable themes, layout preference, keyboard and empty/error states. Run Web lint and the relevant browser flow. The lint rule rejects page-owned h1 elements; the cross-route browser check compares rendered headings to the workbench.

## References

[Code standard](.agents/skills/spx-mode/SKILL.md) · [Database design](docs/development/database-design.md) · [Backend structure](docs/development/backend-structure.md) · [Design system](DESIGN.md) · [shadcn](.agents/skills/shadcn/SKILL.md) · [Plans](docs/plans/README.md) · [Architecture](docs/design/architecture/README.md) · module READMEs.
