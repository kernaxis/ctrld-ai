# Open questions

[Back to the API notes](README.md)

Remaining upstream behavior to establish:

- **Rate limits:** thresholds, `429` responses and `Retry-After` behavior.
  Record naturally occurring responses; do not deliberately exhaust quotas.
- **Organization accounts:** confirm `body.org.stats_endpoint`, regional
  Analytics hosts, `X-Force-Org-Id` coverage and `/v2/admin-action` with an
  Organization account.
- **Analytics retention:** determine what protocol, statusCode, rrType and ASN
  groupings cover outside the 33-day raw-query window.
- **Policy matching:** test disabled folders, competing infix wildcards and
  `*.X` rules, geo rules and multiple enforced profiles on sandbox resources.

Established contracts and observations are recorded in [Management](management.md)
and [Analytics](analytics.md).
