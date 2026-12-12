---
id: admin-monitoring
group: Privacy and security
title: Monitoring
---

Watch the server with Prometheus, Grafana or anything that reads Prometheus metrics: **Admin → Monitoring**. The **Dashboard**'s **Server** checks cover the essentials inside the Lounge; Monitoring is for your own tools and alerts.

## Setting up a scraper

1. Open **Admin → Monitoring** and press **Make a token**.
2. Give it a name ("prometheus").
3. Copy the token and the ready-made `prometheus.yml` snippet: **the token is shown once**.
4. Add the snippet to Prometheus and reload it.

**Delete** stops a token at once.

## What's measured

Requests and errors, how long they took, model calls (time, tokens, failures), sign-ins and refusals, live connections, memory use and the version. **Never who did what, or anything anyone wrote.**

## Health checks

`/healthz` needs no token, for load balancers and uptime checks: it answers `ok`, or `unavailable` when the database doesn't answer.

## Suggested alerts

- `/healthz` not `ok` for a few minutes.
- A rise in sign-in refusals (password guessing).
- Model call failures (a provider down).
- The last backup older than a day (Dashboard → Server).
- Free disk space low.

## Privacy and security

- Use the server's **https://** address for scraping, so the token can't be read on the network.
- Wrong tokens are counted, and an address that keeps guessing is shut out for a while.
- One token per scraper, so you can revoke one without touching the others.
