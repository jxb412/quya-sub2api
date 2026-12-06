# Encrypted-content recovery, 2026-12-06

## Cause and evidence

An upstream may accept HTTP and subsequently reject a Responses request with
`invalid_encrypted_content` in an SSE `error` or `response.failed` event. The
previous HTTP-400 recovery did not cover that path. Treating this request error
as an account failure can also encourage unnecessary account switching.

The investigated successful and failed requests contained the same 28 opaque
values. The newly appended tool result was plaintext; some image references
also changed. Both requests used the same local backend and API channel.
Supplier-internal routing, decoding keys and the rejected fragment are unknown.
These facts do not establish a cryptographic root cause or a faulty client tool.

This implementation combines ideas reviewed in upstream PRs
[#9220](https://github.com/Wei-Shaw/sub2api/pull/9220)
(`c6060c33102ef0d083d9097c99bc36f31183578d`) and
[#9192](https://github.com/Wei-Shaw/sub2api/pull/9192)
(`95f637efec91a7f3d3296a5f9925e3861226d282`), with content preservation,
account-classification and duplicate-generation safeguards. Neither PR was
merged when checked on 2026-12-06. The cancelled 2026-12-04 candidate was not
deployed; this is a separate candidate, not a record of a production rollout.

## Relationship to the official implementation

The production base already contains the official HTTP/WS reasoning retry
(`2666422b9`), compaction handling (`fe2172586`), session lineage
(`0e08c3999`), signature-error recognition (`a4ea8059b`), encrypted function-call
field preservation (`4584dcb39`) and passthrough error-code preservation
(`2b7437832`). This incident is not evidence that those merges were lost.

Keep the official same-account once-only retry and existing reasoning sanitizer.
Extend the response-event entry point following #9220 and content-part handling
following #9192. Do not copy unconditional Agent removal during account changes:
this candidate changes history only after an actual encrypted-content rejection.
Only the official pure-reasoning recovery may drop `previous_response_id` when
there is no tool output. Mixed Agent/tool recovery preserves that anchor and
call relationships; it cannot repair opaque history stored behind a supplier's
response ID.

## Recovery contract

1. Leave the first attempt unchanged by this feature. Recovery requires a
   confirmed encrypted-content rejection, not an arbitrary timeout or HTTP error.
2. Use at most one recovery attempt on the same account. HTTP errors, SSE and
   synchronous aggregation share this budget; a repeated failure never loops.
   In addition to HTTP 400, recognize HTTP 502 carrying the explicit structured
   `invalid_encrypted_content` code: another Sub2API may wrap a synchronous
   failure this way. Do not treat arbitrary 502 messages or authentication/rate
   limit failures as recoverable encrypted history.
3. Restore recognized text envelopes before cleaning unusable encrypted history.
   A recognized `c2a-msg-v1:` envelope contains canonical Base64 UTF-8 text and
   must satisfy strict structure, size and text checks. This is decoding a known
   text wrapper, not decrypting arbitrary ciphertext. Preserve the original
   role, Agent identity, call ID, order, plaintext and ordinary tool results.
4. In the same recovery attempt, apply the existing official reasoning/compaction
   sanitizer and remove unsupported opaque Agent content parts. An Agent item
   that becomes empty may be omitted. Assistant and tool-result content can lose
   encrypted parts only if usable original text, image or file content remains.
5. Refuse an unsafe plan: all-encrypted tool results, unsupported encrypted
   user/system/developer content, ambiguous JSON and malformed structures must
   not become fabricated successful results or lose their call relationships.
6. No replay after client output, semantic output in a failed terminal snapshot,
   positive reported usage, cancellation, or dispatch through the Quya WS
   context pool. Transport resets/timeouts are not clean EOF. A bare error may
   be followed by a success or a terminal failure with usage; preserve that
   information before deciding whether recovery is safe.

Recovery uses structural rules, not customer IDs, tool names or a fixed number
of ciphertext fragments. Removing unusable encrypted history can lose old
context. It does not reconstruct information that cannot be decoded. The
administrator can distinguish text restoration from degraded-history recovery.

## Transport, scheduling and billing

- Native Responses HTTP/SSE and synchronous JSON/SSE aggregation use the same
  planner. Native WS forwarding uses it within its existing retry boundary.
- API Key synchronous recovery does not require a locally hosted OAuth account.
  It resubmits the recovered request to the same configured API channel and
  still returns one JSON response to the synchronous caller. No alternate
  provider is selected by this recovery. If that provider still rejects it,
  the request fails; local code cannot repair the provider's private keys/state.
- Passthrough keeps its request-body contract: classify encrypted request errors
  and retain failure usage, but do not rewrite or replay the request.
- Client-native WS ingress does not gain a new arbitrary context reconstruction
  feature. Its existing dispatch/reconnect ownership constraints still apply.
- Native WS can inspect an error and terminal concatenated in an already-read
  message. It retains the existing immediate handling of a standalone error;
  this patch does not add a wait for possible later independent WS messages.
- Confirmed encrypted-content failures are request-scoped, not evidence of an
  unhealthy account. They do not create an account cooldown or account failover.
  Other errors, including 401 and 429, retain their existing handling.
- Only purely reasoning/compaction requests may mark reasoning lineage invalid.
  Mixed Agent/tool failures must not poison unrelated reasoning for future turns.
- Preserve upstream-reported failure usage through the existing accounting
  result path. Do not fabricate completed text, completed tool execution or zero
  usage simply because the response failed. These changes add no billing model.

## Diagnostics and privacy

Confirmed rejections record bounded shape summaries before account conversion
and at the upstream attempt. These stages do not cover earlier handler changes.
Summaries contain digests, structural paths, fixed type labels and hashed call
identities. They do not contain prompts, raw ciphertext, keys or raw tool IDs.
Recovery diagnostics contain only a fixed strategy and transformation counts.

Summary limits are 64 entries, depth 12 and 4096 visited nodes. Incomplete
summaries do not carry a complete fingerprint. The planner has independent size,
depth and node limits. Matching digests demonstrate matching data, not matching
supplier routing, decoding state or cryptographic acceptance.

## Verification and maintenance

Synthetic regressions cover multiple opaque fragment counts, known envelopes,
tool-output integrity, duplicate keys, retry bounds, mixed transports, failures
before/after output, reported usage, cancellation, WS dispatch and request-error
classification. Private customer fixtures remain outside Git and run against a
mock upstream only:

```
QUYA_ENCRYPTED_REQUEST_FIXTURE=<private local request JSON>
go test ./internal/service -run '^TestQuyaEncryptedExternalFixtureOffline$' -count=1 -v
```

Fixture assertions must not print customer content. Mock acceptance proves local
transformation and routing, not provider acceptance of the complete history.
Do not report cryptographic root cause or real-provider recovery without that
evidence. No database migration or production configuration change is required.

Future upstream merges must preserve the shared retry budget, reported-usage and
dispatch guards, tool-result integrity, private diagnostics and request-scoped
account handling. Do not replace these boundaries with unconditional deletion
of every encrypted field.

## Comprehensive review follow-up

The follow-up review adds a regression with two local Sub2API-equivalent hops:
the first emits its actual synchronous 502 error envelope and the second applies
the shared once-only recovery. Bare JSON error envelopes, nested output snapshots
and earlier snapshots before a terminal error require the same output/usage
guards as ordinary SSE; a payload location must not decide whether generation is
replayed or whether already-produced content survives.

Failure results containing completed images retain image count, billing model,
size and input-size metadata across native HTTP, passthrough and native WS.
Handler paths that bill a partial image result still skip account-health changes
for a typed encrypted-history error. Usage submission remains separate and runs
once. Whole-Agent removal refuses unknown data nested inside an author object;
only the known identity shell may be discarded with an empty encrypted item.

Synchronous native WS also retains bounded output events until the response is
complete. If an encrypted error follows real text or completed image/tool output,
return usable output as failed/incomplete JSON with reported usage, without
replaying generation. Merge snapshots by identity in linear time; an unfinished
or shorter failed snapshot must not overwrite a completed item. This buffer uses
the existing response-size limit. After that limit, only the already-buffered
parts and any usable terminal snapshot can be preserved; truncation is logged.

Reasoning-only attribution uses full bounded carrier inspection independently
of diagnostic sampling. Having more than 64 ciphertexts or 4096 logged nodes
must not disable official pure-reasoning recovery or change its continuation
anchor handling. Mixed Agent/tool ciphertext still prevents reasoning lineage
attribution even when it appears beyond the diagnostic sample.
