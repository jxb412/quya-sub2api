# Quya HTTP ingress with ctx_pool

An OpenAI account explicitly configured with the typed `ctx_pool` mode sends
HTTP generation requests through the existing upstream Responses WebSocket v2
pool. This covers Responses (including passthrough), Chat Completions converted
to Responses, and Anthropic Messages converted to Responses. The client's
streaming SSE or buffered JSON protocol is unchanged.

The policy applies to the account's
`openai_oauth_responses_websockets_v2_mode` or
`openai_apikey_responses_websockets_v2_mode`. Legacy enable flags, default modes,
and the other explicit modes do not opt HTTP clients into this policy.

### Transport precedence (updated 2026-12-06)

The original client request type is checked before transport conversion.
An account that disables synchronous requests cannot receive a synchronous
client request by converting it to WS or SSE later.

Since 2026-11-28, an OpenAI API Key account with
`accounts.extra.openai_sync_upstream_stream=true` uses upstream HTTP SSE for
eligible synchronous HTTP requests, even when its WS mode is `ctx_pool`.
The client still receives the aggregated JSON response. This separate switch
defaults to false and does not apply to OAuth/SetupToken accounts, streaming
clients, native WS ingress, compact requests or background generation.
See [the current customization record](QUYA-CUSTOMIZATIONS.md) for aggregation
and billing requirements. The precedence is implemented in
`backend/internal/service/openai_http_ws_policy.go` and
`backend/internal/service/openai_sync_upstream_stream.go`.

## Connection failure policy

1. Acquire or connect an upstream WS with a five-second deadline.
2. On connection failure, retry up to three times: four attempts including the
   initial connection, each bounded by five seconds.
3. If all connection attempts fail before sending a generation, use the
   existing HTTP transport and response processing for that request.
4. Once a `response.create` write is attempted, do not replay via HTTP, another
   WS connection, or another account. A write/read failure can have an unknown
   generation outcome and must not cause duplicate execution or charges.

The five-second deadline covers connection acquisition. Generation and response
streaming keep the configured read timeouts.
Explicit `/responses/compact` requests keep their existing HTTP protocol.
Background generation is unsupported by this WS adapter and is rejected before
sending. Payload validation errors do not trigger connection retries.

An OAuth/SetupToken WS handshake rejected with HTTP 429 is handled by the
account retry policy, not by the four connection-acquisition attempts above.
The handler owns the configured same-account retry and account-switch budgets;
the adapter must not multiply them or use HTTP to bypass that 429. Ordinary
429 does not create a new account cooldown. Explicit quota/reset signals retain
their quota handling. When the optional OAuth-to-API-Key fallback is active,
each selected API Key account has one handler dispatch and one WS acquisition
attempt; a rejected handshake goes back to the handler's two-account budget.
Only a connection failure before generation dispatch may use HTTP fallback.
These rules do not authorize replay after `response.create` was attempted.

The 429 policy superseded the 2026-11-30 immediate-switch behavior in commits
`46baff9b9`, `869d4f5cd` and `f2eac6211`. Current account defaults and retention
rules are recorded in [the customization register](quya/REGISTER.md).

## Configuration

Enable the global WS feature, WS v2, mode router v2, and the relevant OAuth/API
Key type switch. Set positive account concurrency. Account/global force-HTTP,
an incompatible upstream protocol, or an HTTP transport plugin bound to this
account is a configuration conflict and returns a clear 503 error; it does not
silently bypass the selected mode or plugin.

The existing pool isolates these HTTP connections from native WS ingress and
from other authenticated group/user/API Key/session scopes. Connections also
require matching URL, proxy, credentials and stable handshake headers.
Request tracing IDs may change between turns. Explicit `previous_response_id`
is preserved and uses its known connection when available. No prior response
or truncated input is added automatically.

Existing parsers and billing consume the upstream usage unchanged. Successful
WS forwarding records WS mode and the generation's response ID, not a reused
connection handshake ID. HTTP fallback records HTTP mode. Reused connections
do not replay stale handshake quota headers. Logs identify connection attempts,
actual WS dispatch and HTTP fallback without recording credentials or prompts.

## Validation and test image

`openai_http_ws_transport_test.go` covers pool reuse and identity isolation,
continuation, malformed/error/terminal frames, cancellation and broken-connection
cleanup. `openai_http_ws_policy_test.go` exercises the real HTTP forwarding
entrypoints, both streaming modes, the retry/fallback boundary and replay guard.
The existing native WS pool regression tests run alongside them.

`TestHTTPWSPolicyOAuthHandshake429UsesHandlerBudget` guards the handshake 429
boundary. Keep it together with
`TestHTTPWSPolicyConnectionRetriesThenHTTPFallback` and
`TestHTTPWSPolicyDoesNotReplayDispatchedGeneration` when merging official
transport changes.

The `Ctx pool test image` workflow builds the pushed feature commit for
`linux/amd64` as `ghcr.io/jxb412/sub2api:ctx-pool-<full-commit>`.
It does not publish a production release tag or replace `latest`.
This feature adds no database migration.

## GPT-6.2 instruction caching (#8930)

OpenAI documents top-level `instructions` as turn-scoped, uncached input on
GPT-6.2: https://developers.openai.com/api/docs/guides/keep-prefix-unchanged.
For `gpt-6.2-sol` and `gpt-6.2-astra` (including supported reasoning suffixes
and valid dated snapshots), the Codex transform keeps system guidance in its
original input position as developer messages. Gateway-synthesized default
instructions are placed in a leading developer message instead of the top-level
field. Existing explicit top-level instructions remain unchanged.

The Messages forced-instructions template uses the leading developer prefix;
it does not mirror later developer turns into top-level instructions or discard
the client's system prompt when the template omits `ExistingInstructions`.
Continuation requests do not receive another synthetic prefix. GPT-6.1, GPT-5
and other model families, as well as the existing compact path, retain their
prior behavior. This corrects eligibility for prompt caching; cache hits remain
an upstream decision and billing continues to use reported usage.
