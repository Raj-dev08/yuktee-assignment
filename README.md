# Yuktee.ai Technical Assignment

## Overview

This repository contains my implementation for the Yuktee.ai Software Developer technical assignment.

The implementation covers:

* **Part 1:** Go lead claim service using Redis and PostgreSQL
* **Part 2:** Flaky vendor notification integration with retries, backoff and idempotency
* **Part 3:** Agent Council design for the Python scoring layer
* **Part 4:** Short engineering and project questions

The existing backend remains in Go. The Agent Council is designed as a separate Python layer as requested.

---

## Part 1: Lead Claim Service

The claim service uses **Redis as a lease-based lock** and PostgreSQL as the persistent source of lead state.

### Claim flow

When a worker calls:

`POST /leads/{id}/claim`

the service:

1. Checks that the lead exists and is available.
2. Generates a unique ownership token for the worker.
3. Attempts to acquire a Redis lock for the lead with a TTL.
4. If the Redis lock is unavailable, the worker cannot act on the lead.
5. If Redis is acquired, PostgreSQL is updated atomically from `available` to `processing`.
6. The ownership token is stored with the processing state.
7. The worker can then act on the lead.

The database update also checks that the lead is still `available`, so acquiring Redis alone is not enough to claim a lead.

### Lease and crashed workers

The Redis lock has a TTL so a crashed or permanently hung worker cannot hold a lead forever.

The lock value is a unique ownership token rather than simply the worker ID. Releasing the lock is performed atomically with a Redis Lua script that deletes the key only when the stored token matches the caller's token.

This prevents an old worker from releasing a lock that has already expired and been acquired by another worker.

The tradeoff is that a lease can expire while a healthy worker is paused. That worker must therefore not assume that it still owns the lead after the lease expires. The TTL bounds how long a crashed worker can block progress, at the cost of requiring the worker to respect lease ownership rather than treating the claim as permanent.

### Release

`POST /leads/{id}/release`

requires the ownership token.

The service verifies that the token belongs to the current processing owner before changing the lead state. A worker that never held the lead, or an old worker whose lease has expired, cannot release another worker's claim.

### PostgreSQL schema

```sql
CREATE TABLE IF NOT EXISTS leads (
    id TEXT PRIMARY KEY,
    status TEXT NOT NULL DEFAULT 'available',
    acted_by TEXT,
    details TEXT,
    attempts INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT leads_status_check
        CHECK (status IN ('available', 'processing', 'completed', 'failed'))
);
```

The `attempts` value is incremented when a lead is successfully claimed. After the configured maximum number of attempts, the lead is marked failed rather than being retried indefinitely.

### What I would test

I would assert:

* Two concurrent workers cannot successfully claim the same lead.
* A worker that loses the Redis lease cannot release the new owner's lock.
* A crashed worker eventually stops preventing another worker from claiming the lead.
* Releasing with an invalid token fails and does not modify ownership.
* Releasing a lead owned by another worker fails.
* A successful claim changes the lead from `available` to `processing`.
* The attempt count is only incremented for a successful database claim.
* A lead exceeding the retry limit is marked `failed`.
* Redis and PostgreSQL state remain consistent when the database update fails after acquiring Redis.
* Repeated concurrent claim requests result in exactly one successful claimant.

---

## Part 2: Flaky Vendor Integration

The notification endpoint is:

`POST /leads/{id}/notify`

The service calls the provided vendor stub and handles:

* `200` success
* `429` rate limiting
* `503` vendor outage
* request timeouts/hanging requests
* duplicate vendor acceptance

### Retries and backoff

Transient failures are retried with bounded backoff.

`429` uses the vendor's `Retry-After` value when available.

`503` responses use backoff, with consecutive failures increasing the delay up to a maximum. A sustained outage therefore does not result in an aggressive tight retry loop.

Vendor requests also have a timeout so a hanging vendor cannot block the service indefinitely.

### Idempotency

A notification is associated with an idempotency key and persisted in PostgreSQL.

The `lead_notifications` table records the successful vendor message ID:

```sql
CREATE TABLE IF NOT EXISTS lead_notifications (
    lead_id TEXT PRIMARY KEY REFERENCES leads(id),
    idempotency_key TEXT NOT NULL UNIQUE,
    vendor_message_id TEXT
);
```

Before sending, the service checks whether the same notification has already been recorded. After a successful vendor response, it persists the vendor message ID.

The same logical notification can therefore be retried without intentionally sending the lead multiple messages.

### Sustained vendor outage

A short outage and a sustained outage are treated differently.

Short failures can be retried with backoff. During a sustained outage, retries are increasingly delayed and bounded rather than continuing indefinitely at a high frequency.

The important property is that a vendor being down for minutes does not turn into an uncontrolled retry storm.

### Logging

The notification flow records useful events such as:

* vendor request failure
* retry attempt
* rate limiting
* consecutive vendor failures
* vendor outage
* successful notification
* duplicate/idempotent notification

The logs include the lead ID, relevant attempt/status information and timestamps so an operator can reconstruct what happened during an incident.

---

## Part 3: Agent Council Design

The Agent Council consists of four independent scoring agents for **budget, timeline, fit and authority**.

Each agent receives only the lead information relevant to its dimension and has its own token budget, latency budget and retry limit. The council also has global token and latency limits. Agents run concurrently where possible, so total latency is closer to the slowest required agent rather than the sum of all four.

Agent responses are treated as untrusted input. The system first attempts to parse and validate the expected result. If the model returns an unusable format, a separate extraction step can recover the required fields from the response. This recovery is also bounded to one or two attempts. If it still fails, the system falls back to available deterministic/RAG information, a conservative default, or manual review. One failed agent therefore does not fail the entire council.

The agents do not need to agree because they measure different dimensions. Their validated scores are combined using a deterministic business-weighted formula to produce the Composite Intent Score. Confidence and evidence sufficiency are kept separate from the score and can be used to decide whether further reasoning is worthwhile.

The orchestrator can stop an agent early when additional reasoning is unlikely to materially change the result. For example, if budget, timeline and fit are already sufficiently determined while the lower-weight authority agent has consumed a significant part of its resource budget, the authority agent can be finalized or cancelled rather than consuming its entire allocation. Unused resources can also be reassigned within the global limits when another dimension needs more analysis.

Every agent has hard limits on time, tokens and attempts, and the council has a hard overall deadline. A hanging or failing agent can therefore not create an infinite loop or violate the end-to-end 60-second requirement. If there is enough council time remaining, a failed agent can start a bounded new session; otherwise its fallback path is used.

The provider-specific part is isolated behind an agent/model interface. Validation, orchestration, scoring, retry policy, resource limits and fallback behavior remain provider-agnostic. Provider-specific features such as structured-output APIs can remain inside the provider adapter rather than introducing unnecessary abstractions.

Each agent/configuration version would be recorded so that a score can be reproduced later.

The feedback system is separate from live scoring. After a lead has an actual outcome, an independent feedback pipeline can analyze conversion results, incorrect scores, agent failures, latency and cost. It can evaluate changes to prompts, weights, models and resource allocation against historical data before promoting a new version. It does not modify the scoring system in the middle of processing a live lead.

---

## Part 4: Short Questions

### Something I'm proudest of

Partner AI is probably the project on my CV I'm proudest of. It is a multi-agent AI assistant where I worked on agents that can proactively react to messages and continue interaction through message loops rather than only responding to a single request. What I like about it is that it pushed me beyond simply integrating an LLM and made me think about agent state, orchestration, tool usage, and how multiple components interact over time. It is also the project that made me more interested in building AI systems as actual software systems rather than treating an LLM as just another API.

### Something I would describe differently now

Project Helper was one of my earlier projects, and at the time I would have described it mainly as a full-stack application with CRUD, Redis and real-time messaging. Looking back, its stronger part was actually the engineering around it. I used Docker, CI/CD, testing, monitoring with Grafana, and integration between the different parts of the system. With what I know now, I'd describe it less as a showcase of full-stack features and more as a project where I learned how to build, test, deploy and monitor a complete application reliably.

### First week taking over a 70%-complete codebase

I would not try to understand the entire codebase before touching anything. I would first map the main services, dependencies, data flow and boundaries, then pick one relatively isolated feature and trace it from its entry point through the relevant backend, database and external dependencies until I understand the complete path. From there I would make small, low-risk improvements or fixes, test them, and use what I learn to expand into connected features. I would deliberately avoid arbitrary refactors or changing shared infrastructure until I understand what depends on it. In a roughly 70%-complete codebase, unknown dependencies are often more dangerous than imperfect code, so I would prioritize isolation, observability and incremental changes over trying to clean up everything at once.

---

## Go Experience

Go was not the language I had the most experience with before this assignment. The main learning curve was getting comfortable with Go's project structure, error handling and the interaction between HTTP handlers, PostgreSQL and Redis.

The locking problem itself was more important than the language, so I focused first on making the ownership and lease behavior correct and then on making the implementation idiomatic where I could.

## AI Tools

I used AI tools during the assignment for reasoning about unfamiliar Go concepts, reviewing concurrency/locking edge cases, and discussing the Agent Council design. I made the implementation and design decisions myself and verified the behavior locally against the provided services.

## Assumptions / Scope

The implementation prioritizes the core requirements in the order requested by the assignment:

1. Correct lead claiming and lease ownership
2. Agent Council design
3. Vendor retry/idempotency behavior
4. Short engineering questions

The Agent Council is intentionally a design rather than a production implementation because Part 3 explicitly requests a written design only.
