# Quya maintenance instructions

Before changing Quya behavior or merging official Sub2API updates, read
`docs/quya/README.md`, `docs/quya/REGISTER.md` and `docs/quya/MERGE-GUIDE.md`.

- Preserve the behavioral contracts in the register, including defaults,
  account/group scope, retry budgets, billing, scheduling snapshots and replay
  boundaries. A clean textual merge is not evidence of behavioral compatibility.
- Official model/pricing and tool-call fixes take precedence where they fully
  cover the same behavior. Verify equivalence and retain Quya-specific policy
  integration. Do not restore superseded or reverted patches from history.
- Record each new custom change or upstream replacement with date, reason,
  paths, tests, database impact and commit reference under `docs/quya/`.
  Update the register and history; distinguish local verification from release
  and deployment. Do not claim a live deployment from a Git commit alone.
- Keep credentials, server connection details, customer payloads and operational
  exports out of these documents and Git. Use synthetic test fixtures.
- Keep unrelated PHP websites, proxy services and sibling video projects out of
  a backend merge. This maintenance workflow does not authorize deployment or
  create a new approval requirement; follow the user's current task scope.
