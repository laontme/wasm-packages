//go:build wasip2

package syscall

//go:noescape
//go:wasmimport wasi:cli/exit@0.2.9 exit
func procExit(code uint32)

func ProcExit(code int32) {
	tag := uint32(0)
	if code != 0 {
		tag = 1
	}
	procExit(tag)
}
