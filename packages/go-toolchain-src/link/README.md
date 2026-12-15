# Linker component emission (history)

P3 (2026-12-15) first landed the embedder here as patched copies of
`cmd/link/internal/ld/main.go`, `cmd/link/internal/wasm/asm.go` and a
new `wasm/component.go`, applied via `-overlay` + `-toolexec`.

With the GOOS=wasip2 target registration those files moved into the
single canonical patch set at `../target/src/cmd/link/...` (mirrored
paths, applied by copying over the stock tree in the recipe).
This directory is kept only as a pointer; see `../target/README.md`.
