---
paths:
  - "system/monitoring/**"
---

# Alerts: only when absolutely necessary

Too many alerts get ignored, so the bar is high. A notification must mean "someone has to act within hours".

- **Default is no alert.** Prefer a dashboard panel or a saved Loki/Prometheus query. Every new alert must name the action it triggers; if there is none, it is not an alert.
- **Replace, don't add.** A new alert should retire an older one or say why the count may grow. Do not add "nice to know" alerts (flapping, info, re-applies that are by design, single failed logins with no pattern).
- **Dry-run first.** Before committing a threshold, count how often it would have fired in the last 21-30 days (`scripts/loki-logs.sh raw` for logs, Prometheus for metrics). Target: at most about one firing a month, all of them real. A rule that would have fired often gets a looser threshold or longer `for:`, not a mute.
- **Thresholds sit outside the benign range**: above the worst harmless burst you observed, with margin, never at the first reading.
- **Severity:** `critical` only for an outage that is already costing something (broker down, backups failing); everything else `warning`.
- When you add or change an alert, update its wiki page and the baseline numbers in the rule comment.
