# Open questions

[Back to the study](README.md)

Each question names how it will be settled and what it blocks. Remove an entry
once settled and move the answer into the relevant page.

| # | Question | Settled by | Blocks |
|---|---|---|---|
| Q3 | Does a WRITE token read Management and Analytics? (Documented "full access"; ctrld-ai never relies on it.) | Live GET with WRITE during the sandbox step | Documentation only |
| Q4 | What does the API return for a write attempted with a READ token (status, code)? | Live write on the sandbox profile with READ | P3 error mapping |
| Q8 | Rate limits: thresholds, `429` body, `Retry-After` presence | Not probed deliberately; record any `429` seen | P3 limiter defaults |
| Q10 | Organization accounts: `body.org.stats_endpoint`, `X-Force-Org-Id` coverage, org Analytics hosts, `/v2/admin-action` | Needs an Organization account; not available | Documented as untested |
| Q12 | Custom rule wildcard specificity beyond the documented examples | DoH verdict tests on the sandbox profile | P5 configuration-walk accuracy |
| Q13 | What do statistics grouped by `protocol`, `statusCode`, `rrType` or ASN cover when the window extends beyond 33 days (the specification says unsupported; the API answers)? | Compare windows straddling the cutoff | P5 tool descriptions |
| Q14 | Activity-log ingestion delay | Timestamp of a known query versus its availability | P5 "recent activity" wording |
| Q15 | Is `no_log=1` on the DoH verdict fully honored? Likely, not proven (egress address uncertainty). | Probe from a known source address, or a dedicated endpoint with no other traffic | P5 flag documentation |

## Settled on 2026-12-04

| # | Question | Answer |
|---|---|---|
| Q1 | READ token on Analytics | Accepted for every Analytics read tested. |
| Q2 | Short versus explicit Analytics host | Identical response; the documented short form is used. |
| Q5 | `/profiles/{id}`, `/rules/all`, `/services/categories/all` | The first does not exist as a read (`404`); the other two work. |
| Q6 | DoH verdict | Works; matched logged decisions in every sample. `no_log` moved to Q15. |
| Q7 | Activity-log page size cap | 500 (`400` above). |
| Q9 | Window outside retention | `200` with empty results. |
| Q11 | `/v2/admin-action` envelope | `403` on personal accounts; envelope unverified (Q10). |
