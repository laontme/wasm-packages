# Archived spike findings (agent 4, 2026-12-15)

Moved from experiments/p2-emission/FINDINGS.md during overlay
retirement phase 5 (2026-12-16). The spike (p2gen standalone
generator, wago equiv tests, oracle artifacts) is superseded by
the committed implementation in this tree (target/src, esp.
cmd/link/internal/wasm/component.go) and acceptance coverage in
emmux (dogfood/component-production/full-loop tests) plus the
flake go-toolchain check. Historical record below is unedited
apart from this header.

---

# P0 findings: anatomy of wasm-tools embed+new for the gop2 hello guest

Status: P0 done (2026-12-15). Contained spike in `experiments/p2-emission/`;
zero edits in `emmux/`, `wago/`, `wago-wasi/` (all read-only use).
Repro: `./dump.sh` (tested end-to-end). Oracle: wasm-tools 1.263.0 via nix.
Artifacts: `artifacts/hello.{core,embedded,component}.wasm` (each ~2.5 MB,
dominated by the unchanged Go core module), `imports-core.txt` (31 import
lines), `shim.txt` (305 lines: shim+fixup modules and all canon lowers).

## Headline: the doc's premise about where the glue lives is wrong

`component embed` does almost nothing to this pipeline, and `component new`
does almost no *code generation* either:

1. **The core module already speaks canonical ABI.** The gop2 overlay
   hand-writes `//go:wasmimport wasi:io/streams@0.2.9 [method]output-stream.write`
   with hand-flattened signatures `(handle i32, ptr, len, retptr)`. Those are
   exactly the canonical-ABI flattened forms of the WIT signatures. So the
   "adapter" wasm-tools would generate for a wasip1-shaped guest does not
   exist here — the guest author (overlay) already did the flattening.
2. **`embed` = core module + one custom section.** Diff of `hello.core.wat`
   vs `hello.embedded.wat`: identical except one appended
   `@custom "component-type" (after data)` section (~1.7 KB) containing the
   wit-component encoding (types, import/export names, world string) plus a
   `producers` section. Same imports, exports, funcs (1676), types (17).
3. **`component new` glue is declarative, not generated wasm logic.** The
   generated component consists of:
   - a type section: one instance type per imported interface (only
     interfaces/functions actually linked from the core module appear —
     hello uses 13 of the world's 26 imports), with resource types aliased
     across interfaces (`(alias export ... "pollable" (type ...))` etc.);
   - `(core func ... (canon lower ...))` / `(canon resource.drop ...)` /
     `(func ... (canon lift ...))` declarations — the actual lift/lower is
     done by the *runtime* (wago interprets it host-side), not by wasm code;
   - per-interface core instances exporting either the direct canon-lowered
     funcs, or the shim-table thunks, plus `[resource-drop]T` exports;
   - the main core module, instantiated with those instances;
   - two tiny *generated core modules* (see below);
   - the `wasi:cli/run` export: `(canon lift)` of the core export
     `wasi:cli/run@0.2.0#run`, wrapped in a 1-func shim component instance.

   There is **no generated copy-loops/realloc-shim wasm code** for
   strings/lists/records. Canon lower with `(memory $m) (realloc $r)` options
   tells the runtime to allocate+copy. Template generation therefore does
   NOT need to synthesize lift/lower logic at all — it needs to emit correct
   component *types* and wiring. This is much smaller than the doc feared.

### The two generated core modules (the only real codegen)

- **`$wit-component-shim-module`**: a funcref table (`$imports`, N entries)
  plus N thunk funcs, each: push all params, `i32.const <idx>`,
  `call_indirect (type <same sig>)`. Exports thunks as `"0".."N-1"` and the
  table as `$imports`. For hello: N=12 thunks, types redeclared (6 types).
- **`$wit-component-fixup`**: imports the N canon-lowered "actual" funcs,
  main's `_initialize`, and the shim table; has a `(start)` function that is
  `_initialize` itself, and an elem segment placing the actual funcs into
  the table. Instantiated after main, so main's imports (the thunks) exist
  before the real funcs (which need main's memory/realloc) can be built —
  this resolves the instantiation cycle. Note the start func runs guest
  initialization *at fixup instantiation*, after main is instantiated but
  before any import is called through the table.

Why indirect at all: a core func from `canon lower` with `(memory)` needs
the main instance's memory (and often realloc). Main can't be instantiated
until its imports are satisfied; its imports are the shim thunks. Funcs
whose canon lower needs **no memory** (scalar/handle in, scalar/handle out,
see S0 below) skip the table and are exported directly.

## Shape catalogue

Hello guest core module: 31 import entries, 26 unique (module,name)
(duplicates: stdout/stderr get + streams write/check-write/blocking-flush
appear in two overlay files). 22 `canon lower`s total: 10 direct (S0) +
12 indirect (S1/S2). 6 carry `(realloc ...)`.

### S0 — direct canon lower, no memory, no shim (template: trivial)
Core sig == flattened component sig exactly; result is a plain core value.
- `() -> own<R>` / `(borrow<R>) -> own<R>`: get-stdout, get-stderr, get-stdin,
  instance-network, `[method]T.subscribe` (input/output/tcp), subscribe-duration
  is `(i64) -> i32`.
- `() -> u64`: monotonic-clock.now `(result i64)`.
- `(borrow<R>) -> ()`: all `[resource-drop]R` — via `(canon resource.drop R)`,
  not a lowered func at all.
- `exit: func(status: result)`: core `(i32)` (discriminant), direct lower.
Rule: if the WIT func has no string/list/record/variant/option/tuple/result
anywhere except possibly a bare `own<R>` return, and params are only
scalars/borrows, it's S0.

### S1 — canon lower with memory, no realloc, indirect via shim table
Result is composite → retptr; params are scalars/handles/ptr+len pairs
already flattened guest-side. No list/string *results*.
Hello instances: wall-clock.now `() -> datetime` (record retptr);
output-stream.check-write `-> result<u64, stream-error>`,
blocking-flush `-> result<_, stream-error>` (variant retptr);
descriptor.stat `-> result<descriptor-stat, error-code>`
(record with `option<datetime>` fields → retptr layout is the tricky part,
but the *runtime* computes it from our declared component types);
descriptor.get-type `-> result<descriptor-type, error-code>` (enum in result).

**Anomaly:** `descriptor.write(buffer: list<u8>, offset) -> result<u64,_>`
is S1 with `(memory)` but **no realloc**, despite the list param needing
guest-memory allocation when lowered. Same for output-stream.write
(`contents: list<u8>`) — check `shim.txt`: its canon lower also lacks
realloc. Yet poll/get-random-bytes (list *results*) carry realloc.
Hypothesis to test in P1: wasm-tools treats ptr+len list *params* as
"caller-provided buffer" (no allocation) — i.e. canon lower without realloc
permits passing host bytes via a pointer into a runtime-owned staging area,
or wago's interpreted lower (`internal/abi/flat.go: allocStoreAnyList`)
would error and this path is actually broken-but-unused? No — this is the
shipped toolchain path; descriptor.write is exercised constantly in dogfood.
Check wago's lower-without-realloc handling before copying this choice.

### S2 — canon lower with memory + realloc, indirect via shim table
List/string results (runtime allocates via guest `canonical_abi_realloc`):
poll `list<borrow<pollable>> -> list<u32>`, get-random-bytes `-> list<u8>`,
get-arguments `-> list<string>` (+ `string-encoding=utf8` option),
get-environment `-> list<tuple<string,string>>`,
preopens.get-directories `-> list<tuple<own<descriptor>, string>>`.
Note poll's param is also a list (of borrows) and it *does* get realloc —
so the S1-anomaly above is specifically about plain `list<u8>`/string params
passed as ptr+len into an existing guest buffer... unresolved; see P1 notes.

### Shapes in the full world/overlay not exercised by hello (from overlay sigs)
Full overlay has 67 `go:wasmimport` lines (~60 unique) vs world's ~45 funcs.
Unhello'd shapes, all guest-flattened already — generator must classify:
- **string/list params + result<> retptr** (fs path ops): create-directory-at,
  unlink-file-at, remove-directory-at, readlink-at `-> result<string,_>`,
  rename-at/link-at/symlink-at (2 strings, 2 descriptors), open-at
  (flags enums as u32 scalars + `-> result<own<descriptor>,_>` retptr).
- **tuple results**: descriptor.read `-> result<tuple<list<u8>,bool>,_>`,
  finish-connect `-> result<tuple<own<input>,own<output>>, _>`,
  tcp.accept `-> result<tuple<own<tcp-socket>,own<input>,own<output>>, _>`,
  resolve-next-address `-> result<option<ip-address>,_>` (variant in option).
- **variant params flattened to many scalars**: tcp start-connect/start-bind
  take `ip-socket-address` variant → guest sig has tag + 13 u32 payload slots
  (ipv6 form) + retptr. The component type we declare decides flattening;
  it must match the guest's assumed flattening exactly. This is the most
  error-prone template (variant payload layout, alignment).
- **record results with options**: descriptor.stat/stat-at (in hello),
  metadata-hash-value (tuple of u64s, not in overlay — world-only).
- **emmux:proc spawn**: 4 list params (argv, env, cwd string, stdin list<u8>)
  + `result<spawn-result(record), string>` retptr — the widest func in the
  world. Guest sig (syscall_fs_wasip1.go:948): 8 params + retptr.
- **new-timestamp variant params**: set-times/set-times-at flatten
  `variant {no-change, now, timestamp(datetime)}` to tag+sec+nsec per arg.
- World-only (not in overlay, generator can ignore unless guest imports
  them): terminal-*, insecure-seed, subscribe-instant, descriptor.advise/
  get-flags/is-same-object/metadata-hash*/read-via-stream/write-via-stream/
  append-via-stream/sync, filesystem-error-code, tcp.finish-*/accept in
  overlay but unused by hello. They only appear in the component if the
  core module imports them — dead-strip is automatic from the import list.

## Emitter candidates — doc's pointer is wrong

- `wago/src/core/encoder/{amd64,arm64,riscv64}` is a **native machine-code**
  instruction encoder for wago's JIT backends. It knows nothing about wasm
  binary encoding. Not usable.
- `wago-component-model/internal/binary` is a *decoder* (+ type space) for
  components; no encoder. Its `decoder.go`/`types.go` are still the ground
  truth for section/type encodings our generator must emit, and
  `internal/abi` is the runtime flattening our declared types must match.
- `wago/src/core/compiler/wasm` is the wasm decoder/validator side.
- Conclusion for P1: hand-roll a small wasm+component binary encoder
  (LEB128 sections). The core module passes through **verbatim** (bytes
  copied into a core-module section) — no re-encoding of guest code.
  Generated code is only shim+fixup (two tiny core modules, fully templated:
  types are copies of import types, thunks are param-forwarding). The
  component container (preamble, section headers, type/instance sections)
  is mechanical LEB128. This is very doable in a few hundred lines of Go.

## P1 reassessment (revised scope)

Generator input: core module bytes + its import list (module,name,core type
idx) + a fixed signature table for our world (component types per import —
the only hand-written part, ~60 entries, each classified S0/S1/S2 simply by
whether its declared type needs memory/realloc; the *classification follows
from the type*, wasm-tools' rule appears to be: direct lower iff canon lower
needs no memory option).
Generator output: component = type section (per-interface instance types,
cross-interface resource aliases) + imports + core modules (main verbatim,
shim, fixup) + core instances + main instantiation + actual/fixup wiring +
canon lift export of run. Order matters; copy wasm-tools' ordering from
`shim.txt` / full component print rather than inventing our own.

Risks that remain real:
1. Component **type section encoding** fidelity: resource subtype/eq
   aliases across interfaces, variant/record/option encodings, tuple types.
   wago's decoder must accept it and its ABI flattener must lay out
   retptrs identically to the guest overlay's expectations (the overlay
   was written against wasm-tools' types; wago already interprets those
   correctly, so byte-compat of *types* is the correctness bar, not of
   the whole file).
2. The S1 no-realloc-for-list-params anomaly (above).
3. Duplicate imports (same module+name imported twice with different core
   func indices, e.g. get-stdout): wasm-tools dedups to one component func
   exported as `get-stdout` and `get-stdout [v2]`. Generator must dedup by
   (module,name) and map both core imports to the one shim entry.
4. `canon lift` of run + the 1-func shim component wrapper around it:
   understand why the wrapper exists (probably result<> type identity) or
   try exporting lift directly and test.

## Sandbox-boundary notes learned so far (Q3, partial)

- The embed custom section is a *capability manifest in disguise*: it lists
  every interface in the world even if unlinked. In the final component,
  only linked imports remain — attenuation by dead-strip already happens
  at `component new`. A fixed-world generator that only emits types for
  imports present in the core module gets this for free; emitting the full
  world type section would *widen* the import surface vs today.
- Resource drops are runtime operations (`canon resource.drop`), not guest
  calls — handle-table accounting lives entirely host-side; a guest cannot
  forge a drop for a handle it doesn't hold (rep is runtime-managed i32).
- Determinism note: nothing in the generated component records host inputs;
  replay would need wago-side recording of every canon-lowered call's
  results (lists via realloc are the bulk). No evidence either way yet.

## P1 result: generator works for the hello guest (2026-12-15)

`cmd/p2gen` (standalone Go module in this dir) emits the component directly:
core module verbatim (with duplicate-import renaming, below) + hand-encoded
component types for the fixed world + generated shim/fixup core modules +
canon wiring. No wasm-tools at emit time; no re-encoding of guest code.

Verification (all three, `verify.sh`):
1. `wasm-tools validate artifacts/hello.gen.wasm` — PASS.
2. Structural counts vs oracle identical: 22 canon lowers, 1 lift, 13
   imports, 51 aliases, 3 core modules, 15 top-level types. Size 2,612,952
   vs oracle 2,617,838 (-4,886: no component-name/producers custom sections,
   and we reuse one pollable alias where wasm-tools emits two).
3. **Runs under wago p2 host with identical output** (`equiv/` test): both
   oracle and generated components produce byte-identical stdout/stderr
   (`hello from gc wasip2 guest / args: [c1guest alpha] / env FOO: bar /
   now: 2023-11-14`, stderr `stderr works too`) with fixed wall clock.

### Things the oracle does that we had to replicate (learned by failing)
- **Duplicate core imports** (`get-stdout` imported twice by the Go guest):
  components forbid duplicate import names in a core module. wasm-tools
  renames 2nd+ occurrences to `name [v2]` *inside the main module* (the core
  module bytes are NOT passed through untouched in that case — import
  section is rebuilt) and exports matching `[v2]` names from the core
  instance, each with its own canon lower (S0) or shim alias (S1/S2).
- **Core-sort aliases use target kind 0x01** (core export), not 0x00.
- **Fixup section order**: start (8) before elem (9); shim needs a real
  func section (3) before its table.
- `wasi:io/error` is imported by the component even though the core module
  never imports from it — streams' instance type outer-references it.

### Runtime coverage caveat
Hello exercises at runtime: streams write/check-write/flush/subscribe,
args/env lists (realloc+utf8 path), wall-clock record retptr, random,
monotonic, exit. It does NOT call descriptor.stat/get-type/write at
runtime (validated structurally only). The S1 no-realloc-for-list-params
choice is replicated from the oracle; wago accepted the generated
component, but a file-writing guest (guestlisten) is the real test of
that path — see below.

### Guestlisten probe (P2 worklist, measured)
Built `guestlisten.core.wasm` (9.3 MB, 49 unique imports). Generator stops
at the first unimplemented import. Missing vs current table (~21 funcs):
- new interfaces: `wasi:cli/stdin` (get-stdin), `wasi:sockets/instance-network`,
  `wasi:sockets/tcp-create-socket`, `wasi:sockets/ip-name-lookup` (2 funcs);
- fs methods: open-at, read, read-directory, readlink-at, remove-directory-at,
  stat-at, unlink-file-at, directory-entry-stream.read-directory-entry;
- tcp methods: start-connect/bind/listen, finish-connect/bind/listen,
  accept (tuple of 3 ow ns), shutdown. The start-connect/bind variant
  flattening (tag + 13 payload scalars) is the known-tricky template.
Imports list preserved in `guestlisten-imports.txt`.

## P1.5 result: guestlisten equivalence (2026-12-15)

Generator extended to guestlisten (49 unique imports, 55 import entries,
32 shim entries): new interfaces stdin/network/instance-network/
tcp-create-socket/ip-name-lookup, full tcp method set, fs open-at/read/
read-directory/stat-at/readlink-at/remove-directory-at/unlink-file-at/
read-directory-entry, streams input.read.

Verification (`verify.sh`, all PASS):
1. `wasm-tools validate` on generated guestlisten component.
2. Structural counts identical to oracle: 44 canon lowers, 1 lift,
   18 imports, 3 core modules. Size 9,747,739 vs 9,758,268 (-10,529).
3. **Live equivalence under wago p2**: both oracle and generated
   components run as lived instances, resolve `localhost`, bind via
   ListenGrant, accept, and serve `hello-ingress` over real HTTP
   (`equiv/guestlisten_test.go`). This execution-proves: tcp
   create/bind/listen/accept/finish-*, resolve-addresses/next,
   start-connect variant flattening is at least structurally valid
   (not dialed in this test), streams read/write, fs descriptor ops
   performed at Go runtime startup.

### Classification rule, refined from oracle data (44 lowers)
- direct: no memory option (scalars/handles only).
- indirect, `(memory)` only: composite retptr results, no list/string
  anywhere in the *result*.
- indirect, `(memory)(realloc)`: result contains a list or string
  (possibly nested in tuple/option/record — descriptor.read tuple,
  read-directory-entry option<record{string}>).
- `string-encoding=utf8` canon opt iff `string` appears anywhere in
  params or result (open-at/stat-at/resolve-addresses: mem+utf8, no
  realloc — string params are staged by the runtime, not guest-allocated).
This rule is now encoded per-func in `world.go`'s funcTable rather than
derived, but it is mechanical enough to derive from WIT types in P2.

### Still unimplemented (toolchain guests need these; P2)
From the full overlay import list, not yet in funcTable/builders:
descriptor.create-directory-at, link-at, rename-at, symlink-at,
set-times, set-times-at (new-timestamp variant params), sync-data,
and `emmux:proc/process spawn` (4 list params + result<record,string>).
World-only funcs absent from the overlay (advise, get-flags,
is-same-object, metadata-hash*, *-via-stream, sync, terminal-*,
insecure-seed, subscribe-instant is built but untested) remain out of
scope until a guest imports them.

## Main-agent note (2026-12-15): in-guest compile trap on wasmimport files

From the in-guest component production work (emmux
`TestComponentProductionInSandbox`, `TestDiagOverlaySmallBuild`).
Handed to agent 4 for investigation; main agent stopped digging per
user decision. wasm-tools packaging path abandoned in favor of
fixed-world p2gen → grow cmd/link (see research brief P2/P3).

**Symptom:** in-guest `go build -overlay=/goroot/overlay.json` (guest
overlay shipped in GOROOT tar) traps inside the compile component when
compiling package `syscall`:

```
syscall: /goroot/pkg/tool/wasip1_wasm/compile: fork/exec ...:
component/instance: export "wasi:cli/run@0.2.0#run": call core func
"wasi:cli/run@0.2.0#run": wasm trap: unreachable instruction executed
    at func[2009] (func[2009], wasm pc 0x7)
```

**Bisect (single-file overlays, building tiny `internal/config` in-guest):**
- TRAP: syscall_fs_wasip1.go, syscall_net_wasip1.go, syscall_wasip1.go,
  runtime_os_wasip1.go, runtime_netpoll_wasip1.go
- OK: alg.go, runtime_lock_wasip1.go, syscall_os_wasip1.go

Common trait of trapping files: `//go:wasmimport` declarations with P2
interface names (`wasi:filesystem/types@0.2.9 [method]descriptor...` —
spaces, brackets, `@`). Host *native* compile of the same files works
(server component built host-side with identical overlay). Stock
in-guest builds (no overlay) work. Suspicions: wago JIT bug in compile
component triggered by wasmimport name/type handling, or a Go runtime
issue in wasm-built compile (e.g. maphash class, cf. #83042 trap in
AWS dogfood, fixed via alg.go overlay — compile component already
carries that fix).

**Unfinished identification:** func[2009] in compile component not yet
named. Unstripped host-built compile core at
`/tmp/compileprobe/compile.core.wasm` (51 MB, name section intact);
`wasm-tools print` on it aborted twice (disk/timeout). Cheaper route:
extract Go pcln names via `go tool nm`-equivalent on the core module,
or slice print by func index with awk instead of full dump.

**Why agent 4 may care:** if wago-side, it's runtime territory adjacent
to the equiv tests; if Go-side, it blocks in-guest overlay builds
regardless of embedder choice (p2gen or linker-grown). Either way it
is upstream of both P2 (table completion) and P3 (linker growth) for
the toolchain guests.

## Trap follow-up (agent 4, 2026-12-15): func[2009] identification + replay

**The probe-core identification does not transfer.** `/tmp/compileprobe/
compile.core.wasm` (used above for the name lookup) is a *different build*
from the packaged compile component that actually traps in emmux:

| | probe core | packaged compile (OCI blob c65f26c0) |
|---|---|---|
| Go version | 1.27.4 | 1.27.1 (self-reported) |
| core size | 53,662,051 | 52,593,664 |
| buildid | gZO-H5nHncu8Sxz8adTl/... | BCmJldHbs1Hu7mvVouQl/... |
| name section | present | **absent** (only go:buildid + producers) |

func[2009] in the *probe* is `runtime.abort` (an UNDEF stub in
asm_wasm.s — any fatalthrow lands there; callers in probe: fatalpanic,
fatalthrow.func1, morestack, systemstack, switchToCrashStack). But
func[2009] in the *packaged* build is unidentified and almost certainly
a different function. Identifying it needs pclntab extraction from the
packaged core's data segments (name section is stripped), or rebuilding
the packaged compile unstripped from its exact inputs (go1.27.1).

**Direct replay does not reproduce.** Using the probe compile component
under wago p2 (`equiv/wiprobe_test.go`, `equiv/wiprobe2_test.go`):
- tiny file with a `//go:wasmimport wasi:io/streams@0.2.9 [...]` decl
  compiles fine in-guest;
- the exact host-captured `compile -p syscall` invocation (full overlay,
  all trapping files) replays successfully in ~5 s — `_pkg_.a` produced,
  exit 0. Captured via `go build -work -x -overlay=... syscall` on host;
  log kept at /tmp/wk/build.log (test skips if absent).

So `//go:wasmimport` decls alone don't trap the compile guest under
wago. Remaining variables vs the emmux in-guest scenario: (1) packaged
compile build (1.27.1, stripped, older overlay revision?); (2) nested
spawn go->compile via emmux:proc (stdio buffering, inherited mounts,
aggregate memory budget); (3) packFS serving of /goroot files vs host
FS; (4) in-guest invocation shape (trimpath/importcfg paths under
/goroot, GOCACHE state). Replay with the packaged component is blocked
by version-locked deps (host importcfg .a files are go1.27.4;
packaged compile rejects them).

**Cheapest next evidence:** the harness already redirects guest compile
stderr to build.err in the pack — a fatalthrow prints its message via
fd_write before aborting, so build.err from a trapping run should name
the fatal condition (stack overflow? out of memory? map hash?). That
textarea is in the persistent pack; main agent can read it directly
without new runs. If build.err is empty, the abort is from a NOSPLIT
path that skips printing (e.g. morestack failure) — pointing at (2)/(4).

## Trap resolution (main agent, 2026-12-15)

Trap identified via preserved child stderr (wago-wasi proc spawn now
returns captured stderr in the spawn error instead of discarding it
on trap):

```
fatal error: concurrent map read and map write
  syscall.path_open .../overlay/syscall_fs_wasip1.go:1184
```

Root cause: overlay `p2fds` map had **no locking at all**; the compiler
frontend opens files from parallel goroutines. Host native compile
didn't fatalthrow (timing), wasm guest did (agent 4's direct replay
with the probe component didn't reproduce because replay invoked one
compile action directly, not the full parallel build).

Fix: `p2fdMu` + `p2Ent`/`p2SetEnt`/`p2DelEnt` helpers funneling every
`p2fds` access in syscall_fs_wasip1.go and syscall_net_wasip1.go
(both overlay copies). Plus two wago-wasi fixes found en route:
spawn error preserves child stderr; `InitialCWD` normalized via
`path.Clean` (c-shared link Dir has trailing slash) and relative spawn
cwd joined to parent cwd.

Result: `TestComponentProductionInSandbox` PASS — overlay core build,
embed, install, ingress serve, all in-guest. Agent 4's remaining
variables (packaged build / packFS) were not the cause; the packaged
1.27.1 compile component rebuilt with the locked overlay works.

## P2 result: full toolchain world covered (2026-12-15)

p2gen table completed: fs sync-data/sync/set-size/create-directory-at/
rename-at/symlink-at/link-at/set-times/set-times-at (new-timestamp
variant) and `emmux:proc/process spawn` (mem+realloc+utf8). Oracle for
classifications/types: host-built `go` guest core (30 MB) embedded with
wasm-tools; canon lowers extracted mechanically.

All six toolchain guests now generate + `wasm-tools validate` via p2gen
(cores built host-side `GOOS=wasip1 -buildmode=c-shared` with the gop2
overlay from /tmp/compileprobe/overlay.json, i.e. wasm-packages mirror):

| guest | imports | shim | canon lowers (gen vs oracle) |
|---|---|---|---|
| go | 63 | 39 | 52 = 52 |
| compile | 47 | 26 | (syscall replay PASS, below) |
| link | 47 | 26 | validate PASS |
| vet | 44 | 23 | validate PASS |
| asm | 38 | 18 | validate PASS |
| gofmt | 41 | 21 | validate PASS |

Runtime equivalence (`equiv/`):
- `go version` guest: oracle vs generated byte-identical stdout
  (`go version go1.27.4 wasip1/wasm`), both exit 0.
- compile guest (generated): host-captured `compile -p syscall`
  invocation (full overlay) replays successfully, `_pkg_.a` produced.
- hello + guestlisten suites still PASS (fs builder changes regressed
  nothing).

Remaining unimplemented: nothing the overlay imports. World-only funcs
absent from the overlay (advise/get-flags/is-same-object/metadata-hash*/
*-via-stream/sync-is-done/terminal-*/insecure-seed/filesystem-error-code)
stay out until a guest imports them — generator fails loud per-import.

Next: P3 linker integration (see research brief handoff state).

## P3 result: embedder integrated into cmd/link (2026-12-15)

Design (minimal, fixed-world):
- New linker flag `-component` (`ld.FlagComponent`, ld/main.go).
- In `wasm/asmb2`: when set, swap `ctxt.Out` for a heap-only
  `ld.OutBuf`, run the stock core-module writer unchanged, then wrap
  the buffered core bytes with the embedder (`wrapComponentCore`,
  wasm/component.go — the p2gen table/code, `comp`-prefixed to avoid
  symbol collisions) and write the component to the real output.
  No object-format change; the fixed table lives in the linker.
- Patched sources live in `wasm-packages/packages/go-toolchain-src/
  link/` (ld/main.go, wasm/asm.go, wasm/component.go + README with
  rebase notes). Base: stock Go 1.27.4 (recipe pins pkgs.go_1_27).
  Note: the shipped package builds with go1.27.1 from nixpkgs at
  time of writing — the patch files were taken from 1.27.4 sources
  and applied via overlay to the recipe's toolchain; it builds
  because the touched files are unchanged between the two versions
  (verify on next bump; README explains rebase).

Recipe (`packages/go-toolchain.nix`): wasm-tools removed. Host
patched linker built via overlay (`go build cmd/link`); guests built
with a `-toolexec` wrapper substituting that binary +
`-ldflags=-component`. The `link` guest is built with a *merged*
overlay (guest overlay + linkpatch) so its own compiled-in linker
carries `-component` — without that, the guest link prints usage
(learned the hard way). Flake gotcha: new files must be `git add`ed
or the flake source copy excludes them.

Proofs (all in `equiv/`, host-side):
- hello built with patched linker: component magic, wt-valid,
  stdout/stderr identical to oracle.
- All six toolchain guests built by patched linker: wt-valid.
- `go version` from patch-built go guest: identical.
- compile guest (patch-built): host-captured syscall compile replay PASS.
- **Self-hosting**: patch-built *link guest component* replays a
  captured hello link invocation with `-component` and emits a
  runnable component (behavior = oracle). This is the in-guest
  production shape minus emmux spawn/packFS.
- `nix build .#go-toolchain` PASS (all six .wasm are components);
  `nix build .#checks.aarch64-darwin.go-toolchain` PASS.

Remaining for main agent: emmux dogfood with the new pack —
in-guest `go build -ldflags=-component` (link guest now emits
components natively) replacing the wasm-tools guest step in
TestComponentProductionInSandbox, then word-learning serve.
Our wago-level proofs cover everything except emmux spawn/packFS
mechanics, which the existing harness already exercises for the
wasm-tools path.

## GOOS=wasip2 target registration (2026-12-15)

Prototype built in /tmp/wasip2stage (stock 1.27.1 tree + patches),
then shipped as `wasm-packages/packages/go-toolchain-src/target/src/`
(126 files: registration edits, wasip2 stdlib files, linker default).
Generation: `target_gen.py` (overlay retags + stock copies) plus
bulk build-tag transform (every stock `wasip1` constraint gains
wasip2 positive / loses it negative), hand patches for GOOS-string
switches. Recipe copies stock tree, overlays target/src, builds
patched tools (go/compile/link/asm) into the staging pkg/tool,
builds the six guests as wasip2 components (plain
`GOOS=wasip2 go build cmd/<tool>`, no overlay/ldflags/toolexec),
wasip2 stdcache seed, placeholders in BOTH wasip1_wasm and
wasip2_wasm (go tool looks in its own GOOS's tool dir).

Key design points beyond registration mechanics:
- Linker defaults: GOOS=wasip2 -> c-shared entry
  (`_rt0_wasm_wasip2_lib` as `_initialize`) + unconditional
  component emission. cmd/go default buildmode for wasip2 = c-shared
  (work/init.go), platform/supported.go allows c-shared on wasip2/wasm.
- runtime/os_wasip2.go exports `wasi:cli/run@0.2.0#run` calling
  `main_main()` — plain main() programs are components; old zz
  wrapper files must be dropped for wasip2 (duplicate export).
- rt0 renamed to _rt0_wasm_wasip2[_lib] (lib.go entry naming is
  `_rt0_<arch>_<os>[_lib]`); wasmobj notUsePC_B + assemble switch
  gained the new names (asm tool rebuild matters!).
- filelock_other.go: stock returns ErrUnsupported; overlay no-op
  committed in-tree (in-guest go.mod locking).
- alg.go overlay replaces stock for BOTH targets (#83042 fix).

Proofs:
- Plain `GOOS=wasip2 go build` (no overlay/ldflags/wrapper) emits a
  component that runs correctly under wago (small + guestlisten
  live HTTP variants in equiv/).
- wasip1 regression: plain GOOS=wasip1 build on patched tree still
  produces a valid core module.
- In-guest: wasip2 go guest + wasip2 compile/link/asm guests build
  the small program inside wago (362 s cold stdlib; telemetry
  os.Executable warning is stock wasm behavior, benign).
- `nix build .#go-toolchain` PASS; flake check
  `.check.go-toolchain` PASS (OCI ok). Tar verified: wasip2 sources,
  wasip2_wasm placeholders, syslist registration present.

Remaining (main agent): emmux dogfood acceptance with the new pack
(in-guest GOOS=wasip2 build + serve; TestStdCacheSeededOnFirstUse
adapted to wasip2). Flake gotcha paid: new files must be git-added
or the flake source copy drops them.

## modernc sqlite on wasip2: already works, no port needed (2026-12-15)

The consolidated fork (`modernc-wasip1/`, the published one) already
carries `(wasip1 || wasip2) && wasm` build tags throughout (generated
files regenerated, glue files `libc_wasip1_glue.go` etc. explicitly
dual-tagged). The glue implements libc syscalls on portable Go
`syscall` APIs only — no `wasi_snapshot_preview1` imports — so the
wasip2 syscall layer satisfies it unchanged.

Verified: `GOOS=wasip2 go build` of wasitest (modernc.org/sqlite)
with the patched toolchain → component runs under wago:
in-memory CRUD PASS, WAL file mode PASS, WAL2 two-connection
single-process -shm PASS (`equiv/sqlitetest_test.go`).

Caveats: the older workspace copy `modernc-libc-wasip1/` still has
wasip1-only tags (stale; canonical source is the consolidated fork
via proxy pseudo-version replaces). walcrash cross-restart recovery
untested on wasip2 (same single-process emulation as wasip1).
Non-WAL mmap remains ENODEV stub, same as wasip1.
