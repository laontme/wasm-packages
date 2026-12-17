import pathlib
import sys

wasm = pathlib.Path(sys.argv[1]).read_bytes()
assert len(wasm) <= 32 * 1024 * 1024
assert wasm[:8] == b"\0asm\r\0\1\0", "not a component-model binary"
# Guest networking uses standard wasi:sockets imports (brokered
# egress); a curl build without it could never reach the network.
assert b"wasi:sockets/tcp-create-socket" in wasm, "curl.wasm lacks wasi:sockets guest-network imports"
print("verified curl component shape and network imports")
