# Open questions

[Back to the study](README.md)

Each question names how it will be settled and what it blocks. Remove an entry
once settled and move the answer into the relevant page.

| # | Question | Settled by | Blocks |
|---|---|---|---|
| Q1 | Does a READ token work on the Analytics API? | Live GET `/v2/data-availability` with READ | P3 Analytics client auth |
| Q2 | Is `{stats_endpoint}.analytics.controld.com` (short region) equivalent to the explicit regional host listed in the spec? | Live GET on both hosts, compare | P3 discovery and host override |
| Q3 | Does a WRITE token read Management and Analytics? (Documented "full access"; ctrld-ai never relies on it.) | Live GET with WRITE during the sandbox step | Documentation only |
| Q4 | What does the API return for a write attempted with a READ token (status, code)? | Live write on the sandbox profile with READ | P3 error mapping |
| Q5 | Are `GET /profiles/{id}`, `/profiles/{id}/rules/all` and `/services/categories/all` live and stable? | Live GET | P4 tool design (avoids N+1 per folder) |
| Q6 | Does the DoH verdict extension behave as reported, and is `no_log=1` honored? | Live query against a sandbox endpoint, then activity-log check | P5 `explain_domain` accuracy |
| Q7 | Actual `pageSize` cap on `/v2/activity-log`, and behavior beyond it | Live GET with a large `pageSize` | P3 Analytics paging |
| Q8 | Rate limits: thresholds, `429` body, `Retry-After` presence | Not probed deliberately; record any `429` seen | P3 limiter defaults |
| Q9 | Behavior outside retention (start time older than 33 days) | Live GET | P5 parameter validation |
| Q10 | Organization accounts: `body.org.stats_endpoint`, `X-Force-Org-Id` coverage, org Analytics hosts | Needs an Organization account; not available | P8 or later; documented as untested |
| Q11 | `GET /v2/admin-action` envelope (spec shows no `success/body` wrapper) | Live GET | P5 |
| Q12 | Custom rule wildcard specificity rules beyond the documented examples | Docs + DoH verdict tests on the sandbox | P5 config-walk accuracy |
