# wasip2 target patch set

Base: stock Go 1.27.1 (`pkgs.go_1_27` in the flake pin; developed
against 1.27.4 sources, verified against 1.27.1).

`src/` mirrors GOROOT `src/` paths. The recipe copies the stock
tree, then copies everything under `src/` over it. Contents:

- New `*_wasip2.go` stdlib files: the former gop2 overlay
  implementations retagged `wasip1` -> `wasip2` (overlay mechanism
  retired 2026-12-16; originals in git history), plus stock-derived
  copies where the wasip1 file is GOOS-generic (mem/tables/rt0/
  zoneinfo/fd/etc). `runtime/os_wasip2.go`
  additionally exports `wasi:cli/run@0.2.0#run` calling `main_main`,
  so plain `main()` programs are components with no wrapper file.
- Registration: `internal/syslist` KnownOS, `internal/platform`
  zosarch + supported (c-shared), `cmd/dist` okgoos/cgoEnabled,
  `cmd/internal/objabi` HeadType Hwasip2, `internal/goos/zgoos_wasip2.go`,
  linker TLS offset case, wasmobj rt0 names.
- Build-tag updates: stock files whose constraints name wasip1 gain
  wasip2 (positive) or lose it (negative `!wasip1` lists), plus the
  handful of GOOS-string switches (`"wasip1"` -> also `"wasip2"`).
- `runtime/alg.go`: overlay version (#83042 fix) replaces stock for
  all targets.
- `cmd/go/internal/work/init.go`: default buildmode for wasip2 is
  c-shared (reactor entry `_initialize` + `wasi:cli/run`).
- `cmd/link/...`: `-component` flag; `asmb2` buffers the core module
  and wraps it via `wrapComponentCore` (`wasm/component.go`, the
  fixed-world embedder originally prototyped as p2gen);
  component emission is default for GOOS=wasip2. `writeExportSec`
  exports `_rt0_wasm_wasip2_lib` as `_initialize` for wasip2.
- `cmd/go/internal/lockedfile/.../filelock_other.go`: no-op lock
  (single-threaded guest; was the overlay version).
- `FINDINGS.md`: archived agent-4 spike record (shape catalogue,
  embedder anatomy, trap resolution, wasip2 registration notes).

Rebase per Go release: regenerate from the new stock tree (the
transformations above are mechanical: retag overlay copies, add
KnownOS/platform/head entries, bulk build-tag update, alg.go
re-sync), rebuild tools, rerun acceptance (plain
`GOOS=wasip2 go build` hello + guestlisten + in-guest build).
