---
title: Go's HTTP transport silently replays requests that carry Idempotency-Key, hiding lost responses
date: 2026-10-12
category: test-failures
module: records service tests and HTTP clients (templates/go-records, cmd/loadgen)
problem_type: test_failure
component: testing_framework
symptoms:
  - "A lost-response test (server commits, proxy drops the 201 and resets the connection) can pass without the client ever seeing the loss, because the transport sends the POST again by itself"
  - "One logical client attempt can become two server requests, with the second answered as a replay, so the client sees a clean 201"
root_cause: wrong_api
resolution_type: test_fix
severity: high
framework_version: go 1.27.2
retire_when: "Go's net/http stops treating Idempotency-Key as replayable; check (*Request).isReplayable in $(go env GOROOT)/src/net/http/request.go"
tags: [go, net-http, transport, retry, idempotency-key, keep-alive, lost-response, drop-proxy, sli, load-client]
---

# Go's HTTP transport silently replays requests that carry Idempotency-Key, hiding lost responses

## Problem

U5's lost-response test drops the server's committed 201 and resets the connection, then checks that the client's own retry gets the stored receipt. Go's `http.Transport` retries some failed requests itself before the caller sees an error. It counts a request as safe to replay when it is a GET, HEAD, OPTIONS or TRACE, or when it carries an `Idempotency-Key` or `X-Idempotency-Key` header and its body can be rewound. That covers every POST the records API accepts. On a reused keep-alive connection, the transport answers the reset by sending the POST again, so the test never exercises the client-side loss it claims to.

## Symptoms

- The "first" request of a lost-response test returns a normal 201, carrying `Idempotent-Replay: true` from the server, instead of a connection error.
- The server logs two requests for one client call, and the drop proxy counts a dropped response that the client never saw.
- For a load client, a connection failure after commit would be logged as `ok`. The SLI would then count a failure as a success and one attempt as one request when the server saw two.

## What Didn't Work

- **Assuming `http.Client` never retries a POST.** It does, when the request is replayable by the rule above. `http.NewRequest` with a `bytes.Reader` or `strings.Reader` body sets `GetBody`, so the body can be rewound.
- **Relying on the first connection behaving.** The transport retries only on a reused connection (`pc.isReused()`), so a test can pass its first run and change behavior once a pooled connection is involved.

## Solution

The test client never reuses a connection (`templates/go-records/internal/store/store_integration_test.go`):

```go
var client = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
```

With no reused connection, `shouldRetryRequest` returns false and the reset reaches the test as `read: connection reset by peer`, which `docs/evidence/m1.md` records.

## Why This Works

In the Go source (`net/http/request.go`, `(*Request).isReplayable`; `net/http/transport.go`, `(*persistConn).shouldRetryRequest`, checked in the pinned Go 1.27.2):

- A request is replayable when its body is nil or rewindable (`GetBody != nil`) and either its method is GET, HEAD, OPTIONS or TRACE, or it has an `Idempotency-Key` or `X-Idempotency-Key` header.
- `shouldRetryRequest` refuses on a fresh connection. On a reused one it retries a replayable request after a read failure on the first response byte (`transportReadFromServerError`) or after the server closed an idle connection (`errServerClosedIdle`).

Disabling keep-alives removes the reused connection, which is the precondition for any retry. Clearing `GetBody` would stop replays of POSTs but not of GETs.

## Prevention

- Every client whose job is to observe failures uses its own `http.Transport` with `DisableKeepAlives: true`. This covers test clients, the load client (U10, plan KTD11: "no retries", every attempt one JSONL line) and the drill verifiers. Otherwise reads (always replayable) and keyed writes are retried invisibly, and the SLI under-counts `conn_error`. At 2 requests per second, a new TCP connection per attempt on the compose network is negligible. The latency it adds is part of what the SLI measures, so record the setting in the drill report.
- The load client can also count server-side requests per key against its own attempts in a test. A mismatch means a hidden replay.
- Clients that should recover quietly, such as the CLI polling the node or the node's readiness probes, may keep the default transport.

## Related Issues

- `docs/evidence/m1.md`, "Limits of this evidence" (the keep-alive note) and the lost-response row.
- Plan `docs/plans/2026-10-12-0436-feat-local-platform-lifecycle-plan.md`, KTD11 (load client) and U10.
- Go issue 19943 (why `Idempotency-Key` marks a request replayable), cited in the source comment.
