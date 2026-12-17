import pathlib
import sys

wasm = pathlib.Path(sys.argv[1]).read_bytes()
assert len(wasm) <= 64 * 1024 * 1024
assert wasm[:8] == b"\0asm\r\0\1\0", "not a component-model binary"
assert b"wasi:sockets/tcp-create-socket" in wasm, "git.wasm lacks wasi:sockets imports"
print("verified git component shape and network imports")
