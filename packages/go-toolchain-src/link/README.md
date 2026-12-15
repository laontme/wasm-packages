# Patched cmd/link sources (fixed-world P2 emission)

Forked from stock Go 1.27.4 (`pkgs.go_1_27`) `cmd/link` with a minimal
patch set that adds fixed-world WASI P2 component emission:

| file | stock path | change |
|---|---|---|
| `ld/main.go` | `src/cmd/link/internal/ld/main.go` | adds `-component` bool flag (`FlagComponent`) |
| `wasm/asm.go` | `src/cmd/link/internal/wasm/asm.go` | in `asmb2`: when `-component`, buffer the core module via a heap `OutBuf`, wrap it with `wrapComponentCore` afterwards |
| `wasm/component.go` | *(new)* `src/cmd/link/internal/wasm/component.go` | the embedder: fixed-world (wasi pinned + `emmux:proc`) component types/shim/fixup generation, adapted from `experiments/p2-emission/cmd/p2gen` |

Rebase on Go bump: diff these files against the new stock versions;
the patch is small (flag + asmb2 prologue/epilogue + new file).
`component.go` symbol prefix is `comp`/`wrapComponentCore` to avoid
collisions with the linker wasm package.

Recipe use (see `../go-toolchain.nix`):
1. Host: build patched linker binary with an overlay mapping the
   three stock paths above to these files (`go build cmd/link`).
2. Guests: build with `-toolexec` wrapper substituting the patched
   linker + `-ldflags=-component`. The `link` guest additionally
   needs these sources compiled in (merged overlay), so the shipped
   link component can itself emit components in-guest.
