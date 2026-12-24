# NNN — Title

- Status: `draft`
- Depends on: `000`
<!-- Add `- Kind: documentation` ONLY on final documentation specs; omit on code/test specs -->

## Goal

One sentence: the observable capability that exists when this spec is done (what a human can run or see).

## Invariants

Rules inherited from [000-constitution.md](000-constitution.md) that this spec must keep true. Add only the constraints specific here (Go packages, exported types, import boundaries, limits, error wrapping, concurrency rules, privacy guarantees).

## Behavior

The rules a caller can observe: Go packages, exported structs, interfaces, function signatures, file formats, SQL DDL, JSON Schemas, HTTP endpoints, CLI flags, exit codes, return values, side effects, and exact error strings. Numbers, formulas, and semantics live in this file. This text does not point at another implementation.

## Acceptance

The tests and human checkpoints that lock the rules above. Name the exact `*_test.go` files, table-driven `Test*` functions, CLI commands, and expected outputs that verify each rule. When this spec exposes a usable surface, include at least one human-runnable checkpoint (`./target/debug/zarah ...` or `make ...`) — not "docs files exist". If the checkpoint is only a named test (no CLI yet), say so explicitly. Weak "files exist / non-empty" acceptance is allowed only on documentation specs.

## Out of scope

What stays in a later spec. Name the target spec id in backticks (for example: `- Central sync daemon (\`012\`).`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [ ] NNN.1 Short name — what becomes true, and which test or command locks it.
