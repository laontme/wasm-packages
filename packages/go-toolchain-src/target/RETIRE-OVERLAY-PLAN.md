# Plan: retire the overlay mechanism (wasip2 native is the only path)

Status: **executed 2026-12-16** (phases 1–5). Archived from
`experiments/p2-emission/RETIRE-OVERLAY-PLAN.md` verbatim during
phase 5. Goal was: delete the `-overlay` build mechanism everywhere
now that GOOS=wasip2 exists natively in the patched toolchain.
**Keep the wasip1 target itself** — P1 test-binary spawn and modernc
pure wasip1 builds use stock wasip1 stdlib from the tar (untouched by
this plan except alg.go fix, already in tree).

## Current state (what exists where) — as written pre-retirement

### wasm-packages (recipe already wasip2-native)
- `packages/go-toolchain-src/overlay/` — 22 files:
  - 16 stdlib implementations (syscall×4, runtime×3, os/stat,
    os/pipe, os/exec/lp→exec_lp, net/lookup, net/net_fake,
    unix/at+utimes, alg) — superseded by `target/src/**_wasip2.go`
    retagged copies (+ alg in-place).
  - 6 tool-entry wrappers (`cmd/*_main.go`) — obsolete: wasip2
    runtime provides `wasi:cli/run`; stock mains work.
  - `filelock_other.go` — already committed into tree via target/.
- `overlay.json.tmpl` (host), `overlay-guest.json.tmpl` — only
  used to ship legacy overlay payload in tar.
- Tar still ships `overlay/` (15 files) + `overlay.json` +
  `world.wit` for legacy wasip1 guest builds (recipe block
  "Legacy wasip1 overlay path").
- `go-toolchain-src/guest/main.go` — hello guest copy, unreferenced
  by recipe/flake/tests. Dead.
- `world.wit` — only needed by wasm-tools embed path.

### emmux
- `pkg/wasmexec/testdata/gop2/overlay/` — mirror of the above
  (22 files, byte-identical modulo path comments).
- `pkg/wasmexec/testdata/gop2/overlay.json.tmpl`,
  `build-component.sh` (host builds of toolchain guests +
  hello via overlay+wasm-tools), `world.wit`.
- Test guests with wasmexport wrappers:
  `gop2/guest/main.go` (hello), `gop2/guestlisten/main.go`,
  `gop2/guestnet/main.go` (egress probe).
- `internal/agent/component_production_test.go` — in-guest build
  was: `GOOS=wasip1`-implicit + `-overlay=/goroot/overlay.json`
  + `-ldflags=-component` + harness-written
  `zz_wasip1_export.go` wrapper; stdcache-seed tests built std with
  overlay+wasip1.
- `internal/agent/diagoverlay_test.go` — single-file overlay
  bisect harness (trap resolved; purpose gone).
- `internal/agent/wordserver_ingress_test.go` — host-built
  overlay component fixture path (env-gated).
- `network_ingress_test.go` / `network_egress_test.go` —
  env-gated on externally built guestlisten/guestnet components
  (built then via gop2 overlay + wasm-tools).
- `PROGRESS.md` — chronology (historical; keep or archive pointer).

### experiments/p2-emission (spike, outside repos)
- `dump.sh` + equiv oracles built from overlay guests
  (hello/guestlisten); p2gen standalone (reference impl; canonical
  copy is now `target/src/cmd/link/internal/wasm/component.go`).

## Retirement phases

### Phase 1 — emmux harness goes wasip2-native (main agent) — DONE
1. `component_production_test.go`: guest build becomes
   `GOOS=wasip2 GOARCH=wasm go build -o server.component.wasm ./cmd/web`
   — drop `-overlay`, `-ldflags`, and the `zz_wasip1_export.go`
   wrapper write. (Proven shape: equiv in-guest test + guestlisten2.)
2. Stdcache seed tests: `go build std` with `GOOS=wasip2` (no
   overlay); keep 0-compiles criterion against the new recipe's
   wasip2 stdcache layer.
3. Delete `diagoverlay_test.go` (bisect harness; trap root cause
   was overlay p2fds concurrency, fixed in-tree since).
4. Acceptance: TestComponentProductionInSandbox PASS on wasip2
   path; dogfood pure wasip1 steps still PASS (stock flows intact).

### Phase 2 — test guests native (agent 4 prep, main agent lands) — DONE
1. `gop2/guestlisten`, `gop2/guestnet`, `gop2/guest`: drop
   `//go:wasmexport` wrappers; `main()` calls the probe and exits
   with its code (pattern proven in guestlisten2).
2. `build-component.sh`: replace with wasip2-native builds using a
   patched toolchain (env `PATCHED_GOROOT` or the nix-built pack's
   host tools): `GOOS=wasip2 go build` per guest, no wasm-tools.
   Toolchain guests themselves now come from the pack — script
   shrinks to just the three probe guests (or is deleted if tests
   build them in-guest instead; decided: shrink).
3. Rebuild env-gated fixtures (guestlisten/guestnet components);
   rerun network_ingress/network_egress tests. PASS.

### Phase 3 — wasm-packages cleanup (agent 4) — DONE
1. Recipe: delete legacy overlay shipping block (goroot-tree/
   overlay/, overlay.json, world.wit copy). Tar keeps: patched
   src (wasip1+wasip2), both placeholder dirs, stdcache.
2. Delete `go-toolchain-src/overlay/` (22 files),
   `overlay.json.tmpl`, `overlay-guest.json.tmpl`, `world.wit`,
   `guest/` (dead hello copy).
3. `nix build .#go-toolchain` + flake check go-toolchain PASS;
   verify tar listing (no overlay/, no overlay.json).
4. `link/README.md` pointer already updated; target/README.md is
   the canonical rebase doc (unchanged).

### Phase 4 — emmux gop2 cleanup (main agent / agent 4) — DONE
1. Delete `gop2/overlay/`, `gop2/overlay.json.tmpl`,
   `gop2/world.wit`; rewrite/delete `build-component.sh` per
   Phase 2; `PROGRESS.md` → either delete with a pointer comment
   in status wiki, or move to `wiki/` archive. (Recommend: leave
   PROGRESS.md — it's the chronology referenced by status docs;
   delete only the build machinery.) — kept, retirement note appended.
2. `wordserver_ingress_test.go`: if its host-built fixture path is
   superseded by component_production, delete it; else rebuild
   fixture wasip2-native in Phase 2 style. — kept (still the
   host-fixture ingress proof), comment updated.
3. Docs: status wiki proven-table (component production via
   GOOS=wasip2), production plan status, research brief P3 done.

### Phase 5 — spike archive (agent 4, after Phase 1 acceptance) — DONE
1. `experiments/p2-emission`: p2gen standalone and overlay-based
   dump/equiv oracles are superseded by linker-embedded
   component.go + wasip2-native equiv tests. Archive: keep
   FINDINGS.md (move/copy to emmux wiki or wasm-packages target/
   README appendix), delete the rest, or delete the whole dir
   once main agent confirms no lost know-how. (FINDINGS contents
   are already summarized in target/README + research brief.)
   — FINDINGS.md + this plan moved to wasm-packages
   `packages/go-toolchain-src/target/`; spike tree deleted (442M).

## Explicitly NOT retired
- wasip1 target + stock wasip1 stdlib in tar (P1 test binaries,
  modernc pure builds, `go test` in-guest flow).
- wasip1_wasm placeholders in tar (legacy tool resolution).
- wasm-tools package in wasm-packages (general tool; just out of
  the go-toolchain recipe).
- `world.wit` copies still referenced by historical fixtures
  (wago-wasi go_smoke) — leave binaries alone.

## Risks / watch items
- wasip2 stdcache action IDs differ from overlay-wasip1 ones —
  expected; seed test criteria must use wasip2 (Phase 1.2).
- Programs with old zz wasmexport wrappers will fail to link for
  wasip2 (duplicate `wasi:cli/run` export) — intended migration;
  document in status wiki.
- alg.go in-tree now applies to wasip1 too — cache keys shift
  once, correctness improves (#83042). No action needed.
- Order matters: Phase 1 (harness) before Phase 3/4 (deletions),
  or the tree is red in between. Recipe deletions (Phase 3) must
  land with or after the harness switch, not before.
