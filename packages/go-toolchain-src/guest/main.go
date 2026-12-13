package main

import (
	"fmt"
	"os"
	"time"
)

func main() {}

//go:wasmexport wasi:cli/run@0.2.0#run
func wasmexportRun() uint32 {
	fmt.Println("hello from gc wasip2 guest")
	fmt.Fprintln(os.Stderr, "stderr works too")
	fmt.Println("args:", os.Args)
	fmt.Println("env FOO:", os.Getenv("FOO"))
	fmt.Println("now:", time.Now().UTC().Format("2006-01-02"))
	return 0
}
