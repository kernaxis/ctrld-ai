# Open questions

[Back to the study](README.md)

Each question names how it will be settled and what it blocks. Remove an entry
once settled and move the answer into the relevant page.

| # | Question | Settled by | Blocks |
|---|---|---|---|
| Q4 | What does the API return for a write attempted with a READ token (status, code)? | Live write on the empty sandbox profile with READ | P3 error mapping |
| Q8 | Rate limits: thresholds, `429` body, `Retry-After` presence | Not probed deliberately; record any `429` seen | P3 limiter defaults |
| Q10 | Organization accounts: `body.org.stats_endpoint`, `X-Force-Org-Id` coverage, org Analytics hosts, `/v2/admin-action` | Needs an Organization account; not available | Documented as untested |
| Q13 | What do statistics grouped by `protocol`, `statusCode`, `rrType` or ASN cover when the window extends beyond 33 days (the specification says unsupported; the API answers)? | Compare windows straddling the cutoff | P5 tool descriptions |
| Q16 | Does the observed custom-rule model hold for infix wildcards competing with `*.X` rules, geo rules and multiple enforced profiles? | Further sandbox tests if P5 needs them | P5 configuration-walk accuracy |

## Settled on 2026-12-04

| # | Question | Answer |
|---|---|---|
| Q1 | READ token on Analytics | Accepted for every Analytics read tested. |
| Q2 | Short versus explicit Analytics host | Identical response; the documented short form is used. |
| Q3 | WRITE token reads | Yes (Management). |
| Q5 | `/profiles/{id}`, `/rules/all`, `/services/categories/all` | The first does not exist as a read (`404`); the other two work. |
| Q6 | DoH verdict | Works; matched logged decisions in every sample. |
| Q7 | Activity-log page size cap | 500 (`400` above). |
| Q9 | Window outside retention | `200` with empty results. |
| Q11 | `/v2/admin-action` envelope | `403` on personal accounts; envelope unverified (Q10). |
| Q12 | Wildcard specificity | Closest pattern wins; contradicts the documented "plain before wildcard". See management. |
| Q14 | Activity-log ingestion delay | About one second. |
| Q15 | `no_log=1` honored | Yes, proven on an isolated endpoint. |
