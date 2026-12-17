// Copyright 2026 The emmux project. All rights reserved.
// Use of this source code is governed by a BSD-style license.
//
// Fixed-world WASI P2 component emission for the wasm linker.
// Adapted from experiments/p2-emission/cmd/p2gen (agent 4 spike):
// wraps a linker-produced core module (canonical-ABI imports, the
// gop2 overlay shape) in a wasip2 component for the fixed emmux
// world (wasi:* pinned versions + emmux:proc). No generic WIT.

package wasm

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// wrapComponentCore converts a core wasm module into a P2 component.
func wrapComponentCore(core []byte) ([]byte, error) {
	m, err := compParseCore(core)
	if err != nil {
		return nil, fmt.Errorf("parse core module: %w", err)
	}
	res, err := compGenerate(m)
	if err != nil {
		return nil, err
	}
	return res.component, nil
}

// p2gen: fixed-world P2 component compEmitter (research spike, P1).
//
// Input: a Go wasip1 c-shared core module whose imports already use
// canonical-ABI flattened signatures under component-model import names
// (the gop2 overlay shape). Output: a wasip2 component wrapping it,
// byte-functionally equivalent to
//
//	wasm-tools component embed world.wit ... && wasm-tools component new
//
// but emitted directly: core module verbatim + templated component types
// for the fixed world + generated shim/fixup core modules + wiring.
// Lift/lower is declarative (canon lower/lift); the runtime interprets it.


// ---------- LEB128 / names ----------

func compUleb(v uint64) []byte {
	var b []byte
	for {
		c := byte(v & 0x7f)
		v >>= 7
		if v == 0 {
			return append(b, c)
		}
		b = append(b, c|0x80)
	}
}

func compSleb(v int64) []byte {
	var b []byte
	for {
		c := byte(v & 0x7f)
		v >>= 7 // arithmetic
		if (v == 0 && c&0x40 == 0) || (v == -1 && c&0x40 != 0) {
			return append(b, c)
		}
		b = append(b, c|0x80)
	}
}

// s33 encoding of a non-negative type index in a valtype position.
func compS33idx(i int) []byte { return compSleb(int64(i)) }

func compVec(items ...[]byte) []byte {
	out := compUleb(uint64(len(items)))
	for _, it := range items {
		out = append(out, it...)
	}
	return out
}

func compLabel(s string) []byte {
	out := compUleb(uint64(len(s)))
	return append(out, s...)
}

// compExternname: kind byte 0x00 + compLabel.
func compExternname(s string) []byte { return append([]byte{0x00}, compLabel(s)...) }

func compCat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// ---------- component compPrim valtypes ----------

const (
	compPBool   = 0x7f
	compPU8     = 0x7d
	compPU16    = 0x7b
	compPU32    = 0x79
	compPU64    = 0x77
	compPString = 0x73
)

func compPrim(b byte) []byte    { return []byte{b} }
func compTidx(i int) []byte     { return compS33idx(i) }
func compOptVal(v []byte) []byte {
	if v == nil {
		return []byte{0x00}
	}
	return append([]byte{0x01}, v...)
}
func compNv(vals ...[]byte) []byte { // compVec of valtypes (already encoded)
	return compVec(vals...)
}
func compLv(pairs ...[]byte) []byte { // compVec of compLabel+valtype pairs pre-encoded
	return compVec(pairs...)
}
func compLabVal(name string, val []byte) []byte { return compCat(compLabel(name), val) }

func compTRecord(fields [][2]string, vals [][]byte) []byte {
	items := make([][]byte, len(fields))
	for i := range fields {
		items[i] = compLabVal(fields[i][0], vals[i])
	}
	return compCat([]byte{0x72}, compVec(items...))
}
func compTVariant(names []string, vals [][]byte) []byte {
	items := make([][]byte, len(names))
	for i := range names {
		items[i] = compCat(compLabel(names[i]), compOptVal(vals[i]), []byte{0x00})
	}
	return compCat([]byte{0x71}, compVec(items...))
}
func compTList(e []byte) []byte   { return compCat([]byte{0x70}, e) }
func compTTuple(es [][]byte) []byte { return compCat([]byte{0x6f}, compVec(es...)) }
func compTEnum(names []string) []byte {
	items := make([][]byte, len(names))
	for i := range names {
		items[i] = compLabel(names[i])
	}
	return compCat([]byte{0x6d}, compVec(items...))
}
func compTOption(e []byte) []byte { return compCat([]byte{0x6b}, e) }
func compTFlags(names []string) []byte {
	items := make([][]byte, len(names))
	for i := range names {
		items[i] = compLabel(names[i])
	}
	return compCat([]byte{0x6e}, compVec(items...))
}
func compTResult(ok, err []byte) []byte {
	return compCat([]byte{0x6a}, compOptVal(ok), compOptVal(err))
}
func compTOwn(i int) []byte    { return compCat([]byte{0x69}, compUleb(uint64(i))) }
func compTBorrow(i int) []byte { return compCat([]byte{0x68}, compUleb(uint64(i))) }

// compCoreFuncType: params [(name,val)], result val or nil for void.
func compTFunctype(params [][2]string, vals [][]byte, result []byte) []byte {
	items := make([][]byte, len(params))
	for i := range params {
		items[i] = compLabVal(params[i][0], vals[i])
	}
	out := compCat([]byte{0x40}, compVec(items...))
	if result == nil {
		out = append(out, 0x01, 0x00) // named-results tag, empty compVec
	} else {
		out = append(out, 0x00)
		out = append(out, result...)
	}
	return out
}

// ---------- instance type builder ----------

// Local type-index discipline (matches wasm-tools / spec): type decls,
// alias decls, and type-export decls (sub or eq) each occupy one local
// type index; func exports occupy a separate func index space.
type compInstBuilder struct {
	decls    [][]byte
	nextType int
}

func (b *compInstBuilder) def(enc []byte) int {
	idx := b.nextType
	b.nextType++
	b.decls = append(b.decls, compCat([]byte{0x01}, enc))
	return idx
}

// exportResourceSub: (export "name" (type (sub resource))) — defines a resource.
func (b *compInstBuilder) exportResourceSub(name string) int {
	idx := b.nextType
	b.nextType++
	b.decls = append(b.decls, compCat([]byte{0x04}, compExternname(name), []byte{0x03, 0x01}))
	return idx
}

// exportTypeEq: (export "name" (type (eq idx))) — new local type index aliasing idx.
func (b *compInstBuilder) exportTypeEq(name string, idx int) int {
	r := b.nextType
	b.nextType++
	b.decls = append(b.decls, compCat([]byte{0x04}, compExternname(name), []byte{0x03, 0x00}, compUleb(uint64(idx))))
	return r
}

func (b *compInstBuilder) aliasOuter(globalIdx int) int {
	idx := b.nextType
	b.nextType++
	// tag 0x02, sort 0x03 (type), target 0x02 (outer), count 1, idx
	b.decls = append(b.decls, compCat([]byte{0x02, 0x03, 0x02}, compUleb(1), compUleb(uint64(globalIdx))))
	return idx
}

func (b *compInstBuilder) exportFunc(name string, funcTypeIdx int) {
	b.decls = append(b.decls, compCat([]byte{0x04}, compExternname(name), []byte{0x01}, compUleb(uint64(funcTypeIdx))))
}

// instTypeBytes: deftype for an instance type = 0x42 + compVec(instancedecl).
func (b *compInstBuilder) bytes() []byte {
	return compCat([]byte{0x42}, compVec(b.decls...))
}



// Minimal core-wasm parser: what the compEmitter needs from the guest module.
// func types, func imports (module/name/typeidx), exports.

type compCoreFuncType struct {
	params  []byte // core valtype bytes
	results []byte
}

func (t compCoreFuncType) compKey() string { return string(t.params) + "|" + string(t.results) }

type compCoreImport struct {
	module, name string
	typeIdx      int
}

type compCoreExport struct {
	name string
	kind byte
	idx  int
}

type compCoreModule struct {
	types   []compCoreFuncType
	imports []compCoreImport // func imports only, in order
	exports []compCoreExport
	raw     []byte
}

type compReader struct {
	b []byte
	i int
}

func (r *compReader) compUleb() (uint64, error) {
	var v uint64
	var s uint
	for {
		if r.i >= len(r.b) {
			return 0, fmt.Errorf("truncated LEB")
		}
		c := r.b[r.i]
		r.i++
		v |= uint64(c&0x7f) << s
		s += 7
		if c&0x80 == 0 {
			return v, nil
		}
	}
}

func (r *compReader) bytes(n int) ([]byte, error) {
	if n < 0 || r.i+n > len(r.b) {
		return nil, fmt.Errorf("truncated")
	}
	out := r.b[r.i : r.i+n]
	r.i += n
	return out, nil
}

func (r *compReader) name() (string, error) {
	n, err := r.compUleb()
	if err != nil {
		return "", err
	}
	bs, err := r.bytes(int(n))
	return string(bs), err
}

func (r *compReader) valtype() (byte, error) {
	if r.i >= len(r.b) {
		return 0, fmt.Errorf("truncated valtype")
	}
	c := r.b[r.i]
	r.i++
	switch c {
	case 0x7f, 0x7e, 0x7d, 0x7c, 0x7b, 0x70, 0x6f: // numeric, funcref, externref
		return c, nil
	}
	return 0, fmt.Errorf("unsupported core valtype %#x", c)
}

func compParseCore(raw []byte) (*compCoreModule, error) {
	if len(raw) < 8 || string(raw[:4]) != "\x00asm" {
		return nil, fmt.Errorf("not a core wasm module")
	}
	m := &compCoreModule{raw: raw}
	r := &compReader{b: raw, i: 8}
	for r.i < len(raw) {
		sec := raw[r.i]
		r.i++
		size, err := r.compUleb()
		if err != nil {
			return nil, err
		}
		end := r.i + int(size)
		if end > len(raw) {
			return nil, fmt.Errorf("section %d truncated", sec)
		}
		body := &compReader{b: raw[r.i:end]}
		switch sec {
		case 1: // type
			n, err := body.compUleb()
			if err != nil {
				return nil, err
			}
			for k := uint64(0); k < n; k++ {
				if body.b[body.i] != 0x60 {
					return nil, fmt.Errorf("type %d: not a func type", k)
				}
				body.i++
				np, err := body.compUleb()
				if err != nil {
					return nil, err
				}
				ft := compCoreFuncType{}
				for j := uint64(0); j < np; j++ {
					vt, err := body.valtype()
					if err != nil {
						return nil, err
					}
					ft.params = append(ft.params, vt)
				}
				nr, err := body.compUleb()
				if err != nil {
					return nil, err
				}
				for j := uint64(0); j < nr; j++ {
					vt, err := body.valtype()
					if err != nil {
						return nil, err
					}
					ft.results = append(ft.results, vt)
				}
				m.types = append(m.types, ft)
			}
		case 2: // import
			n, err := body.compUleb()
			if err != nil {
				return nil, err
			}
			for k := uint64(0); k < n; k++ {
				mod, err := body.name()
				if err != nil {
					return nil, err
				}
				nm, err := body.name()
				if err != nil {
					return nil, err
				}
				kind := body.b[body.i]
				body.i++
				switch kind {
				case 0x00:
					ti, err := body.compUleb()
					if err != nil {
						return nil, err
					}
					m.imports = append(m.imports, compCoreImport{mod, nm, int(ti)})
				case 0x01: // table
					body.i++
					if err := compSkipLimits(body); err != nil {
						return nil, err
					}
				case 0x02: // memory
					if err := compSkipLimits(body); err != nil {
						return nil, err
					}
				case 0x03: // global
					if _, err := body.valtype(); err != nil {
						return nil, err
					}
					body.i++
				default:
					return nil, fmt.Errorf("import %q.%q: unsupported kind %d", mod, nm, kind)
				}
			}
		case 7: // export
			n, err := body.compUleb()
			if err != nil {
				return nil, err
			}
			for k := uint64(0); k < n; k++ {
				nm, err := body.name()
				if err != nil {
					return nil, err
				}
				kind := body.b[body.i]
				body.i++
				idx, err := body.compUleb()
				if err != nil {
					return nil, err
				}
				m.exports = append(m.exports, compCoreExport{nm, kind, int(idx)})
			}
		}
		r.i = end
	}
	return m, nil
}

func compSkipLimits(r *compReader) error {
	flag := r.b[r.i]
	r.i++
	if _, err := r.compUleb(); err != nil {
		return err
	}
	if flag&1 != 0 {
		if _, err := r.compUleb(); err != nil {
			return err
		}
	}
	return nil
}

func (m *compCoreModule) hasExport(name string, kind byte) bool {
	for _, e := range m.exports {
		if e.name == name && e.kind == kind {
			return true
		}
	}
	return false
}

// sigOf returns the core func type for a func import.
func (m *compCoreModule) sigOf(imp compCoreImport) compCoreFuncType { return m.types[imp.typeIdx] }



// compRenameDupImports rewrites duplicate (module,name) import entries in a core
// module to "name [v2]", "name [v3]", ... (wasm-tools' component-new rule:
// duplicate import names are not allowed in components). All sections other
// than the import section are copied byte-for-byte.
func compRenameDupImports(raw []byte, _ map[string]int) ([]byte, error) {
	r := &compReader{b: raw, i: 8}
	out := append([]byte{}, raw[:8]...)
	counts := map[string]int{}
	for r.i < len(raw) {
		secStart := r.i
		sec := raw[r.i]
		r.i++
		size, err := r.compUleb()
		if err != nil {
			return nil, err
		}
		end := r.i + int(size)
		if sec != 2 {
			out = append(out, raw[secStart:end]...)
			r.i = end
			continue
		}
		// rebuild import section
		body := &compReader{b: raw[r.i:end]}
		n, err := body.compUleb()
		if err != nil {
			return nil, err
		}
		var entries [][]byte
		for k := uint64(0); k < n; k++ {
			mod, err := body.name()
			if err != nil {
				return nil, err
			}
			nm, err := body.name()
			if err != nil {
				return nil, err
			}
			kind := body.b[body.i]
			body.i++
			if kind != 0x00 {
				return nil, fmt.Errorf("compRenameDupImports: non-func import %q.%q kind %d unsupported", mod, nm, kind)
			}
			ti, err := body.compUleb()
			if err != nil {
				return nil, err
			}
			kk := compKey(mod, nm)
			counts[kk]++
			if counts[kk] >= 2 {
				nm = fmt.Sprintf("%s [v%d]", nm, counts[kk])
			}
			entries = append(entries, compCat(compLabel(mod), compLabel(nm), []byte{0x00}, compUleb(ti)))
		}
		payload := compVec(entries...)
		out = append(out, compCoreSection(2, payload)...)
		r.i = end
	}
	return out, nil
}



// Fixed-world signature table for the gop2 world (hello-guest subset in P1;
// unimplemented imports fail loud so P2 extends builders explicitly).
//
// Classification, derived from the WIT shape:
//   compClassDirect: canon lower needs no memory (scalars/handles only).
//   compClassMem:    composite result -> retptr; canon lower (memory), no realloc.
//   compClassRealloc: list/string result (or list param) -> (memory)(realloc)[utf8].
// This mirrors wasm-tools' choices on the oracle hello component.

type compClass int

const (
	compClassDirect compClass = iota
	compClassMem
	compClassRealloc
)

type compFuncInfo struct {
	compClass compClass
	utf8  bool // string-encoding=utf8 canon opt
}

var compFuncTable = map[string]compFuncInfo{
	// module \x00 name -> info
	"wasi:io/poll@0.2.9\x00poll":                                       {compClassRealloc, false},
	"wasi:clocks/monotonic-clock@0.2.9\x00now":                         {compClassDirect, false},
	"wasi:clocks/monotonic-clock@0.2.9\x00subscribe-duration":          {compClassDirect, false},
	"wasi:clocks/monotonic-clock@0.2.9\x00subscribe-instant":           {compClassDirect, false},
	"wasi:clocks/wall-clock@0.2.9\x00now":                              {compClassMem, false},
	"wasi:io/streams@0.2.9\x00[method]input-stream.subscribe":          {compClassDirect, false},
	"wasi:io/streams@0.2.9\x00[method]input-stream.read":               {compClassRealloc, false},
	"wasi:io/streams@0.2.9\x00[method]output-stream.subscribe":         {compClassDirect, false},
	"wasi:io/streams@0.2.9\x00[method]output-stream.check-write":       {compClassMem, false},
	"wasi:io/streams@0.2.9\x00[method]output-stream.write":             {compClassMem, false},
	"wasi:io/streams@0.2.9\x00[method]output-stream.blocking-flush":    {compClassMem, false},
	"wasi:cli/stdout@0.2.9\x00get-stdout":                              {compClassDirect, false},
	"wasi:cli/stderr@0.2.9\x00get-stderr":                              {compClassDirect, false},
	"wasi:cli/environment@0.2.9\x00get-arguments":                      {compClassRealloc, true},
	"wasi:cli/environment@0.2.9\x00get-environment":                    {compClassRealloc, true},
	"wasi:cli/exit@0.2.9\x00exit":                                      {compClassDirect, false},
	"wasi:random/random@0.2.9\x00get-random-bytes":                     {compClassRealloc, false},
	"wasi:filesystem/preopens@0.2.9\x00get-directories":                {compClassRealloc, true},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.get-type":       {compClassMem, false},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.write":          {compClassMem, false},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.stat":           {compClassMem, false},
	"wasi:sockets/tcp@0.2.0\x00[method]tcp-socket.subscribe":           {compClassDirect, false},
	"wasi:cli/stdin@0.2.9\x00get-stdin":                                {compClassDirect, false},
	"wasi:sockets/instance-network@0.2.0\x00instance-network":          {compClassDirect, false},
	"wasi:sockets/tcp-create-socket@0.2.0\x00create-tcp-socket":        {compClassMem, false},
	"wasi:sockets/ip-name-lookup@0.2.0\x00resolve-addresses":           {compClassMem, true},
	"wasi:sockets/ip-name-lookup@0.2.0\x00[method]resolve-address-stream.resolve-next-address": {compClassMem, false},
	"wasi:sockets/tcp@0.2.0\x00[method]tcp-socket.start-connect":        {compClassMem, false},
	"wasi:sockets/tcp@0.2.0\x00[method]tcp-socket.finish-connect":       {compClassMem, false},
	"wasi:sockets/tcp@0.2.0\x00[method]tcp-socket.start-bind":           {compClassMem, false},
	"wasi:sockets/tcp@0.2.0\x00[method]tcp-socket.finish-bind":          {compClassMem, false},
	"wasi:sockets/tcp@0.2.0\x00[method]tcp-socket.start-listen":         {compClassMem, false},
	"wasi:sockets/tcp@0.2.0\x00[method]tcp-socket.finish-listen":        {compClassMem, false},
	"wasi:sockets/tcp@0.2.0\x00[method]tcp-socket.accept":               {compClassMem, false},
	"wasi:sockets/tcp@0.2.0\x00[method]tcp-socket.shutdown":             {compClassMem, false},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.open-at":         {compClassMem, true},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.read":            {compClassRealloc, false},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.read-directory":  {compClassMem, false},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.readlink-at":     {compClassRealloc, true},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.remove-directory-at": {compClassMem, true},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.stat-at":         {compClassMem, true},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.unlink-file-at":  {compClassMem, true},
	"wasi:filesystem/types@0.2.9\x00[method]directory-entry-stream.read-directory-entry": {compClassRealloc, true},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.sync-data":       {compClassMem, false},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.sync":            {compClassMem, false},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.set-size":        {compClassMem, false},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.create-directory-at": {compClassMem, true},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.rename-at":       {compClassMem, true},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.symlink-at":      {compClassMem, true},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.link-at":         {compClassMem, true},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.set-times":       {compClassMem, false},
	"wasi:filesystem/types@0.2.9\x00[method]descriptor.set-times-at":    {compClassMem, true},
	"emmux:proc/process@0.1.0\x00spawn":                                 {compClassRealloc, true},
	"emmux:ssh/agent@0.1.0\x00sign":                                     {compClassRealloc, true},
	"emmux:ssh/agent@0.1.0\x00public-key":                              {compClassRealloc, true},
	"emmux:ssh/agent@0.1.0\x00verify-host":                              {compClassRealloc, true},
}

// compInterfaceOrder: order imports are declared (topological for outer aliases).
var compInterfaceOrder = []string{
	"wasi:io/poll@0.2.9",
	"wasi:clocks/monotonic-clock@0.2.9",
	"wasi:clocks/wall-clock@0.2.9",
	"wasi:io/error@0.2.9",
	"wasi:io/streams@0.2.9",
	"wasi:cli/stdout@0.2.9",
	"wasi:cli/stderr@0.2.9",
	"wasi:cli/stdin@0.2.9",
	"wasi:cli/environment@0.2.9",
	"wasi:cli/exit@0.2.9",
	"wasi:random/random@0.2.9",
	"wasi:filesystem/types@0.2.9",
	"wasi:filesystem/preopens@0.2.9",
	"wasi:sockets/network@0.2.0",
	"wasi:sockets/instance-network@0.2.0",
	"wasi:sockets/tcp@0.2.0",
	"wasi:sockets/tcp-create-socket@0.2.0",
	"wasi:sockets/ip-name-lookup@0.2.0",
	"emmux:proc/process@0.1.0",
	"emmux:ssh/agent@0.1.0",
}

// compCoreInstanceOrder: order per-interface core instances are built (oracle order).
var compCoreInstanceOrder = []string{
	"wasi:io/streams@0.2.9",
	"wasi:sockets/tcp@0.2.0",
	"wasi:io/poll@0.2.9",
	"wasi:clocks/monotonic-clock@0.2.9",
	"wasi:clocks/wall-clock@0.2.9",
	"wasi:random/random@0.2.9",
	"wasi:cli/environment@0.2.9",
	"wasi:cli/stdout@0.2.9",
	"wasi:cli/stderr@0.2.9",
	"wasi:cli/exit@0.2.9",
	"wasi:filesystem/preopens@0.2.9",
	"wasi:filesystem/types@0.2.9",
	"wasi:cli/stdin@0.2.9",
	"wasi:sockets/network@0.2.0",
	"wasi:sockets/instance-network@0.2.0",
	"wasi:sockets/tcp-create-socket@0.2.0",
	"wasi:sockets/ip-name-lookup@0.2.0",
	"emmux:proc/process@0.1.0",
	"emmux:ssh/agent@0.1.0",
}

// compAliasesAfter: resource/type names aliased (top-level) right after importing
// this interface, for outer-reference by later instance types.
var compAliasesAfter = map[string][]string{
	"wasi:io/poll@0.2.9":         {"pollable"},
	"wasi:clocks/wall-clock@0.2.9": {"datetime"},
	"wasi:io/error@0.2.9":        {"error"},
	"wasi:io/streams@0.2.9":      {"output-stream", "input-stream"},
	"wasi:filesystem/types@0.2.9": {"descriptor"},
	"wasi:sockets/network@0.2.0":   {"network"},
	"wasi:sockets/tcp@0.2.0":       {"tcp-socket", "error-code"},
}

func compKey(module, name string) string { return module + "\x00" + name }

// compBuildInstanceType constructs the instance type (deftype bytes) for one
// interface, given the set of func names the core module actually imports
// and the global type indices of aliased outer types ("pollable", ...).
// Decl order mirrors wasm-tools' output for the oracle component.
func compBuildInstanceType(module string, used map[string]bool, outer map[string]int) ([]byte, error) {
	b := &compInstBuilder{}
	out := func(globalName string) int {
		v, ok := outer[globalName]
		if !ok {
			panic("missing outer alias " + globalName + " for " + module)
		}
		return v
	}
	switch module {
	case "wasi:io/poll@0.2.9":
		r := b.exportResourceSub("pollable")
		if used["poll"] {
			bo := b.def(compTBorrow(r))
			l1 := b.def(compTList(compTidx(bo)))
			l2 := b.def(compTList(compPrim(compPU32)))
			f := b.def(compTFunctype([][2]string{{"in", ""}}, [][]byte{compTidx(l1)}, compTidx(l2)))
			b.exportFunc("poll", f)
		}
	case "wasi:clocks/monotonic-clock@0.2.9":
		durT := b.def(compPrim(compPU64))
		durE := b.exportTypeEq("duration", durT)
		polA := b.aliasOuter(out("pollable"))
		polE := b.exportTypeEq("pollable", polA)
		instT := b.def(compPrim(compPU64))
		instE := b.exportTypeEq("instant", instT)
		if used["now"] {
			f := b.def(compTFunctype(nil, nil, compTidx(instE)))
			b.exportFunc("now", f)
		}
		if used["subscribe-duration"] {
			o := b.def(compTOwn(polE))
			f := b.def(compTFunctype([][2]string{{"when", ""}}, [][]byte{compTidx(durE)}, compTidx(o)))
			b.exportFunc("subscribe-duration", f)
		}
		if used["subscribe-instant"] {
			o := b.def(compTOwn(polE))
			f := b.def(compTFunctype([][2]string{{"when", ""}}, [][]byte{compTidx(instE)}, compTidx(o)))
			b.exportFunc("subscribe-instant", f)
		}
	case "wasi:clocks/wall-clock@0.2.9":
		rec := b.def(compTRecord([][2]string{{"seconds", ""}, {"nanoseconds", ""}}, [][]byte{compPrim(compPU64), compPrim(compPU32)}))
		dt := b.exportTypeEq("datetime", rec)
		if used["now"] {
			f := b.def(compTFunctype(nil, nil, compTidx(dt)))
			b.exportFunc("now", f)
		}
	case "wasi:io/error@0.2.9":
		b.exportResourceSub("error")
	case "wasi:io/streams@0.2.9":
		inR := b.exportResourceSub("input-stream")
		polA := b.aliasOuter(out("pollable"))
		polE := b.exportTypeEq("pollable", polA)
		outR := b.exportResourceSub("output-stream")
		errA := b.aliasOuter(out("error"))
		errE := b.exportTypeEq("error", errA)
		ownErr := b.def(compTOwn(errE))
		seV := b.def(compTVariant([]string{"last-operation-failed", "closed"}, [][]byte{compTidx(ownErr), nil}))
		seE := b.exportTypeEq("stream-error", seV)
		var borrowIn, borrowOut int
		borrowInDone, borrowOutDone := false, false
		getBorrowIn := func() int {
			if !borrowInDone {
				borrowIn = b.def(compTBorrow(inR))
				borrowInDone = true
			}
			return borrowIn
		}
		getBorrowOut := func() int {
			if !borrowOutDone {
				borrowOut = b.def(compTBorrow(outR))
				borrowOutDone = true
			}
			return borrowOut
		}
		if used["[method]input-stream.read"] {
			l := b.def(compTList(compPrim(compPU8)))
			r := b.def(compTResult(compTidx(l), compTidx(seE)))
			f := b.def(compTFunctype([][2]string{{"self", ""}, {"len", ""}}, [][]byte{compTidx(getBorrowIn()), compPrim(compPU64)}, compTidx(r)))
			b.exportFunc("[method]input-stream.read", f)
		}
		if used["[method]input-stream.subscribe"] {
			o := b.def(compTOwn(polE))
			f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(getBorrowIn())}, compTidx(o)))
			b.exportFunc("[method]input-stream.subscribe", f)
		}
		// output-stream methods; oracle order: check-write, write, blocking-flush, subscribe.
		var resErrOnly int = -1
		if used["[method]output-stream.check-write"] {
			r := b.def(compTResult(compPrim(compPU64), compTidx(seE)))
			f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(getBorrowOut())}, compTidx(r)))
			b.exportFunc("[method]output-stream.check-write", f)
		}
		if used["[method]output-stream.write"] {
			l := b.def(compTList(compPrim(compPU8)))
			resErrOnly = b.def(compTResult(nil, compTidx(seE)))
			f := b.def(compTFunctype([][2]string{{"self", ""}, {"contents", ""}}, [][]byte{compTidx(getBorrowOut()), compTidx(l)}, compTidx(resErrOnly)))
			b.exportFunc("[method]output-stream.write", f)
		}
		if used["[method]output-stream.blocking-flush"] {
			if resErrOnly < 0 {
				resErrOnly = b.def(compTResult(nil, compTidx(seE)))
			}
			f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(getBorrowOut())}, compTidx(resErrOnly)))
			b.exportFunc("[method]output-stream.blocking-flush", f)
		}
		if used["[method]output-stream.subscribe"] {
			o := b.def(compTOwn(polE))
			f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(getBorrowOut())}, compTidx(o)))
			b.exportFunc("[method]output-stream.subscribe", f)
		}
	case "wasi:cli/stdin@0.2.9":
		a := b.aliasOuter(out("input-stream"))
		e := b.exportTypeEq("input-stream", a)
		o := b.def(compTOwn(e))
		f := b.def(compTFunctype(nil, nil, compTidx(o)))
		b.exportFunc("get-stdin", f)
	case "wasi:cli/stdout@0.2.9", "wasi:cli/stderr@0.2.9":
		name := "get-stdout"
		if module == "wasi:cli/stderr@0.2.9" {
			name = "get-stderr"
		}
		a := b.aliasOuter(out("output-stream"))
		e := b.exportTypeEq("output-stream", a)
		o := b.def(compTOwn(e))
		f := b.def(compTFunctype(nil, nil, compTidx(o)))
		b.exportFunc(name, f)
	case "wasi:cli/environment@0.2.9":
		if used["get-environment"] {
			t := b.def(compTTuple([][]byte{compPrim(compPString), compPrim(compPString)}))
			l := b.def(compTList(compTidx(t)))
			f := b.def(compTFunctype(nil, nil, compTidx(l)))
			b.exportFunc("get-environment", f)
		}
		if used["get-arguments"] {
			l := b.def(compTList(compPrim(compPString)))
			f := b.def(compTFunctype(nil, nil, compTidx(l)))
			b.exportFunc("get-arguments", f)
		}
	case "wasi:cli/exit@0.2.9":
		r := b.def(compTResult(nil, nil))
		f := b.def(compTFunctype([][2]string{{"status", ""}}, [][]byte{compTidx(r)}, nil))
		b.exportFunc("exit", f)
	case "wasi:random/random@0.2.9":
		l := b.def(compTList(compPrim(compPU8)))
		f := b.def(compTFunctype([][2]string{{"len", ""}}, [][]byte{compPrim(compPU64)}, compTidx(l)))
		b.exportFunc("get-random-bytes", f)
	case "wasi:filesystem/types@0.2.9":
		descR := b.exportResourceSub("descriptor")
		needFlags := used["[method]descriptor.open-at"] || used["[method]descriptor.stat-at"] || used["[method]descriptor.set-times-at"] || used["[method]descriptor.link-at"]
		var pathFlagsE, openFlagsE, descFlagsE int
		if needFlags {
			pathFlagsE = b.exportTypeEq("path-flags", b.def(compTFlags([]string{"symlink-follow"})))
			openFlagsE = b.exportTypeEq("open-flags", b.def(compTFlags([]string{"create", "directory", "exclusive", "truncate"})))
			descFlagsE = b.exportTypeEq("descriptor-flags", b.def(compTFlags([]string{"read", "write", "file-integrity-sync", "data-integrity-sync", "requested-write-sync", "mutate-directory"})))
		}
		fsT := b.def(compPrim(compPU64))
		fsE := b.exportTypeEq("filesize", fsT)
		ecE := b.exportTypeEq("error-code", b.def(compTEnum(compErrorCodeCases)))
		dtE := b.exportTypeEq("descriptor-type", b.def(compTEnum(compDescriptorTypeCases)))
		lcT := b.def(compPrim(compPU64))
		lcE := b.exportTypeEq("link-count", lcT)
		needStat := used["[method]descriptor.stat"] || used["[method]descriptor.stat-at"]
		needTimes := used["[method]descriptor.set-times"] || used["[method]descriptor.set-times-at"]
		var statE, newTsE, dtExportIdx int
		if needStat || needTimes {
			a := b.aliasOuter(out("datetime"))
			dtExportIdx = b.exportTypeEq("datetime", a)
		}
		if needStat {
			od := b.def(compTOption(compTidx(dtExportIdx)))
			rec := b.def(compTRecord(
				[][2]string{{"type", ""}, {"link-count", ""}, {"size", ""}, {"data-access-timestamp", ""}, {"data-modification-timestamp", ""}},
				[][]byte{compTidx(dtE), compTidx(lcE), compTidx(fsE), compTidx(od), compTidx(od)}))
			statE = b.exportTypeEq("descriptor-stat", rec)
		}
		if needTimes {
			v := b.def(compTVariant([]string{"no-change", "now", "timestamp"}, [][]byte{nil, nil, compTidx(dtExportIdx)}))
			newTsE = b.exportTypeEq("new-timestamp", v)
		}
		dirStreamR := b.exportResourceSub("directory-entry-stream")
		var dirEntryE int
		if used["[method]directory-entry-stream.read-directory-entry"] {
			rec := b.def(compTRecord([][2]string{{"type", ""}, {"name", ""}}, [][]byte{compTidx(dtE), compPrim(compPString)}))
			dirEntryE = b.exportTypeEq("directory-entry", rec)
		}
		anyMethod := needStat || needTimes || used["[method]descriptor.get-type"] || used["[method]descriptor.read"] ||
			used["[method]descriptor.sync-data"] || used["[method]descriptor.sync"] || used["[method]descriptor.set-size"] ||
			used["[method]descriptor.create-directory-at"] || used["[method]descriptor.rename-at"] ||
			used["[method]descriptor.symlink-at"] || used["[method]descriptor.link-at"] ||
			used["[method]descriptor.write"] || used["[method]descriptor.read-directory"] ||
			used["[method]descriptor.open-at"] || used["[method]descriptor.readlink-at"] ||
			used["[method]descriptor.remove-directory-at"] || used["[method]descriptor.unlink-file-at"] ||
			used["[method]directory-entry-stream.read-directory-entry"]
		if anyMethod {
			bo := b.def(compTBorrow(descR))
			listU8 := -1
			getListU8 := func() int {
				if listU8 < 0 {
					listU8 = b.def(compTList(compPrim(compPU8)))
				}
				return listU8
			}
			errRes := func(ok []byte) int { return b.def(compTResult(ok, compTidx(ecE))) }
			if used["[method]descriptor.get-type"] {
				r := errRes(compTidx(dtE))
				f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(bo)}, compTidx(r)))
				b.exportFunc("[method]descriptor.get-type", f)
			}
			if used["[method]descriptor.read"] {
				tup := b.def(compTTuple([][]byte{compTidx(getListU8()), compPrim(compPBool)}))
				r := errRes(compTidx(tup))
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"length", ""}, {"offset", ""}}, [][]byte{compTidx(bo), compTidx(fsE), compTidx(fsE)}, compTidx(r)))
				b.exportFunc("[method]descriptor.read", f)
			}
			if used["[method]descriptor.write"] {
				r := errRes(compTidx(fsE))
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"buffer", ""}, {"offset", ""}}, [][]byte{compTidx(bo), compTidx(getListU8()), compTidx(fsE)}, compTidx(r)))
				b.exportFunc("[method]descriptor.write", f)
			}
			if used["[method]descriptor.read-directory"] {
				o := b.def(compTOwn(dirStreamR))
				r := errRes(compTidx(o))
				f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(bo)}, compTidx(r)))
				b.exportFunc("[method]descriptor.read-directory", f)
			}
			statRes := -1
			getStatRes := func() int {
				if statRes < 0 {
					statRes = errRes(compTidx(statE))
				}
				return statRes
			}
			if used["[method]descriptor.stat"] {
				f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(bo)}, compTidx(getStatRes())))
				b.exportFunc("[method]descriptor.stat", f)
			}
			if used["[method]descriptor.stat-at"] {
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"path-flags", ""}, {"path", ""}}, [][]byte{compTidx(bo), compTidx(pathFlagsE), compPrim(compPString)}, compTidx(getStatRes())))
				b.exportFunc("[method]descriptor.stat-at", f)
			}
			if used["[method]descriptor.open-at"] {
				o := b.def(compTOwn(descR))
				r := errRes(compTidx(o))
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"path-flags", ""}, {"path", ""}, {"open-flags", ""}, {"flags", ""}}, [][]byte{compTidx(bo), compTidx(pathFlagsE), compPrim(compPString), compTidx(openFlagsE), compTidx(descFlagsE)}, compTidx(r)))
				b.exportFunc("[method]descriptor.open-at", f)
			}
			if used["[method]descriptor.readlink-at"] {
				r := errRes(compPrim(compPString))
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"path", ""}}, [][]byte{compTidx(bo), compPrim(compPString)}, compTidx(r)))
				b.exportFunc("[method]descriptor.readlink-at", f)
			}
			rmType := -1
			for _, m := range []string{"[method]descriptor.create-directory-at", "[method]descriptor.remove-directory-at", "[method]descriptor.unlink-file-at"} {
				if used[m] {
					if rmType < 0 {
						r := errRes(nil)
						rmType = b.def(compTFunctype([][2]string{{"self", ""}, {"path", ""}}, [][]byte{compTidx(bo), compPrim(compPString)}, compTidx(r)))
					}
					b.exportFunc(m, rmType)
				}
			}
			if used["[method]directory-entry-stream.read-directory-entry"] {
				bs := b.def(compTBorrow(dirStreamR))
				o := b.def(compTOption(compTidx(dirEntryE)))
				r := errRes(compTidx(o))
				f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(bs)}, compTidx(r)))
				b.exportFunc("[method]directory-entry-stream.read-directory-entry", f)
			}
			syncType := -1
			for _, m := range []string{"[method]descriptor.sync-data", "[method]descriptor.sync"} {
				if used[m] {
					if syncType < 0 {
						r := errRes(nil)
						syncType = b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(bo)}, compTidx(r)))
					}
					b.exportFunc(m, syncType)
				}
			}
			if used["[method]descriptor.set-size"] {
				r := errRes(nil)
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"size", ""}}, [][]byte{compTidx(bo), compTidx(fsE)}, compTidx(r)))
				b.exportFunc("[method]descriptor.set-size", f)
			}
			if used["[method]descriptor.rename-at"] {
				r := errRes(nil)
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"old-path", ""}, {"new-descriptor", ""}, {"new-path", ""}}, [][]byte{compTidx(bo), compPrim(compPString), compTidx(bo), compPrim(compPString)}, compTidx(r)))
				b.exportFunc("[method]descriptor.rename-at", f)
			}
			if used["[method]descriptor.symlink-at"] {
				r := errRes(nil)
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"old-path", ""}, {"new-path", ""}}, [][]byte{compTidx(bo), compPrim(compPString), compPrim(compPString)}, compTidx(r)))
				b.exportFunc("[method]descriptor.symlink-at", f)
			}
			if used["[method]descriptor.link-at"] {
				r := errRes(nil)
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"old-path-flags", ""}, {"old-path", ""}, {"new-descriptor", ""}, {"new-path", ""}}, [][]byte{compTidx(bo), compTidx(pathFlagsE), compPrim(compPString), compTidx(bo), compPrim(compPString)}, compTidx(r)))
				b.exportFunc("[method]descriptor.link-at", f)
			}
			if used["[method]descriptor.set-times"] {
				r := errRes(nil)
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"data-access-timestamp", ""}, {"data-modification-timestamp", ""}}, [][]byte{compTidx(bo), compTidx(newTsE), compTidx(newTsE)}, compTidx(r)))
				b.exportFunc("[method]descriptor.set-times", f)
			}
			if used["[method]descriptor.set-times-at"] {
				r := errRes(nil)
				f := b.def(compTFunctype([][2]string{{"self", ""}, {"path-flags", ""}, {"path", ""}, {"data-access-timestamp", ""}, {"data-modification-timestamp", ""}}, [][]byte{compTidx(bo), compTidx(pathFlagsE), compPrim(compPString), compTidx(newTsE), compTidx(newTsE)}, compTidx(r)))
				b.exportFunc("[method]descriptor.set-times-at", f)
			}
		}
	case "wasi:filesystem/preopens@0.2.9":
		a := b.aliasOuter(out("descriptor"))
		e := b.exportTypeEq("descriptor", a)
		o := b.def(compTOwn(e))
		t := b.def(compTTuple([][]byte{compTidx(o), compPrim(compPString)}))
		l := b.def(compTList(compTidx(t)))
		f := b.def(compTFunctype(nil, nil, compTidx(l)))
		b.exportFunc("get-directories", f)
	case "wasi:sockets/tcp@0.2.0":
		sockR := b.exportResourceSub("tcp-socket")
		needSub := used["[method]tcp-socket.subscribe"]
		needConn := used["[method]tcp-socket.start-connect"] || used["[method]tcp-socket.start-bind"]
		needStreams := used["[method]tcp-socket.finish-connect"] || used["[method]tcp-socket.accept"]
		needErr := needConn || needStreams || used["[method]tcp-socket.finish-bind"] ||
			used["[method]tcp-socket.start-listen"] || used["[method]tcp-socket.finish-listen"] ||
			used["[method]tcp-socket.shutdown"]
		var polE, netE, addrE, errE, inE, outE, shutE int
		if needSub {
			a := b.aliasOuter(out("pollable"))
			polE = b.exportTypeEq("pollable", a)
		}
		if needConn {
			a := b.aliasOuter(out("network"))
			netE = b.exportTypeEq("network", a)
			t4 := b.def(compTTuple([][]byte{compPrim(compPU8), compPrim(compPU8), compPrim(compPU8), compPrim(compPU8)}))
			r4 := b.def(compTRecord([][2]string{{"port", ""}, {"address", ""}}, [][]byte{compPrim(compPU16), compTidx(t4)}))
			a4E := b.exportTypeEq("ipv4-socket-address", r4)
			elems8 := make([][]byte, 8)
			for i := range elems8 {
				elems8[i] = compPrim(compPU16)
			}
			t8 := b.def(compTTuple(elems8))
			r6 := b.def(compTRecord([][2]string{{"port", ""}, {"flow-info", ""}, {"address", ""}, {"scope-id", ""}}, [][]byte{compPrim(compPU16), compPrim(compPU32), compTidx(t8), compPrim(compPU32)}))
			a6E := b.exportTypeEq("ipv6-socket-address", r6)
			v := b.def(compTVariant([]string{"ipv4", "ipv6"}, [][]byte{compTidx(a4E), compTidx(a6E)}))
			addrE = b.exportTypeEq("ip-socket-address", v)
		}
		if needErr {
			errE = b.exportTypeEq("error-code", b.def(compTEnum(compTcpErrorCases)))
		}
		if needStreams {
			ia := b.aliasOuter(out("input-stream"))
			inE = b.exportTypeEq("input-stream", ia)
			oa := b.aliasOuter(out("output-stream"))
			outE = b.exportTypeEq("output-stream", oa)
		}
		if used["[method]tcp-socket.shutdown"] {
			shutE = b.exportTypeEq("shutdown-type", b.def(compTEnum([]string{"receive", "send", "both"})))
		}
		bo := -1
		getBorrowSock := func() int {
			if bo < 0 {
				bo = b.def(compTBorrow(sockR))
			}
			return bo
		}
		resErr := -1
		getResErr := func() int {
			if resErr < 0 {
				resErr = b.def(compTResult(nil, compTidx(errE)))
			}
			return resErr
		}
		borrowNet := -1
		getBorrowNet := func() int {
			if borrowNet < 0 {
				borrowNet = b.def(compTBorrow(netE))
			}
			return borrowNet
		}
		var ownIn, ownOut int = -1, -1
		getOwnIn := func() int {
			if ownIn < 0 {
				ownIn = b.def(compTOwn(inE))
			}
			return ownIn
		}
		getOwnOut := func() int {
			if ownOut < 0 {
				ownOut = b.def(compTOwn(outE))
			}
			return ownOut
		}
		if used["[method]tcp-socket.start-connect"] {
			f := b.def(compTFunctype([][2]string{{"self", ""}, {"network", ""}, {"remote-address", ""}}, [][]byte{compTidx(getBorrowSock()), compTidx(getBorrowNet()), compTidx(addrE)}, compTidx(getResErr())))
			b.exportFunc("[method]tcp-socket.start-connect", f)
		}
		if used["[method]tcp-socket.finish-connect"] {
			tup := b.def(compTTuple([][]byte{compTidx(getOwnIn()), compTidx(getOwnOut())}))
			r := b.def(compTResult(compTidx(tup), compTidx(errE)))
			f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(getBorrowSock())}, compTidx(r)))
			b.exportFunc("[method]tcp-socket.finish-connect", f)
		}
		if used["[method]tcp-socket.start-bind"] {
			f := b.def(compTFunctype([][2]string{{"self", ""}, {"network", ""}, {"local-address", ""}}, [][]byte{compTidx(getBorrowSock()), compTidx(getBorrowNet()), compTidx(addrE)}, compTidx(getResErr())))
			b.exportFunc("[method]tcp-socket.start-bind", f)
		}
		finishBindType := -1
		if used["[method]tcp-socket.finish-bind"] || used["[method]tcp-socket.finish-listen"] {
			finishBindType = b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(getBorrowSock())}, compTidx(getResErr())))
			if used["[method]tcp-socket.finish-bind"] {
				b.exportFunc("[method]tcp-socket.finish-bind", finishBindType)
			}
		}
		if used["[method]tcp-socket.start-listen"] {
			f := b.def(compTFunctype([][2]string{{"self", ""}, {"backlog", ""}}, [][]byte{compTidx(getBorrowSock()), compPrim(compPU64)}, compTidx(getResErr())))
			b.exportFunc("[method]tcp-socket.start-listen", f)
		}
		if used["[method]tcp-socket.finish-listen"] {
			b.exportFunc("[method]tcp-socket.finish-listen", finishBindType)
		}
		if used["[method]tcp-socket.accept"] {
			o := b.def(compTOwn(sockR))
			tup := b.def(compTTuple([][]byte{compTidx(o), compTidx(getOwnIn()), compTidx(getOwnOut())}))
			r := b.def(compTResult(compTidx(tup), compTidx(errE)))
			f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(getBorrowSock())}, compTidx(r)))
			b.exportFunc("[method]tcp-socket.accept", f)
		}
		if used["[method]tcp-socket.shutdown"] {
			f := b.def(compTFunctype([][2]string{{"self", ""}, {"how", ""}}, [][]byte{compTidx(getBorrowSock()), compTidx(shutE)}, compTidx(getResErr())))
			b.exportFunc("[method]tcp-socket.shutdown", f)
		}
		if needSub {
			o := b.def(compTOwn(polE))
			f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(getBorrowSock())}, compTidx(o)))
			b.exportFunc("[method]tcp-socket.subscribe", f)
		}
	case "wasi:sockets/network@0.2.0":
		b.exportResourceSub("network")
	case "wasi:sockets/instance-network@0.2.0":
		a := b.aliasOuter(out("network"))
		e := b.exportTypeEq("network", a)
		o := b.def(compTOwn(e))
		f := b.def(compTFunctype(nil, nil, compTidx(o)))
		b.exportFunc("instance-network", f)
	case "wasi:sockets/tcp-create-socket@0.2.0":
		famE := b.exportTypeEq("address-family", b.def(compTEnum([]string{"ipv4", "ipv6"})))
		sa := b.aliasOuter(out("tcp-socket"))
		sockE := b.exportTypeEq("tcp-socket", sa)
		ea := b.aliasOuter(out("error-code"))
		errE := b.exportTypeEq("error-code", ea)
		o := b.def(compTOwn(sockE))
		r := b.def(compTResult(compTidx(o), compTidx(errE)))
		f := b.def(compTFunctype([][2]string{{"address-family", ""}}, [][]byte{compTidx(famE)}, compTidx(r)))
		b.exportFunc("create-tcp-socket", f)
	case "wasi:sockets/ip-name-lookup@0.2.0":
		na := b.aliasOuter(out("network"))
		netE := b.exportTypeEq("network", na)
		streamR := b.exportResourceSub("resolve-address-stream")
		ea := b.aliasOuter(out("error-code"))
		errE := b.exportTypeEq("error-code", ea)
		t4 := b.def(compTTuple([][]byte{compPrim(compPU8), compPrim(compPU8), compPrim(compPU8), compPrim(compPU8)}))
		v4E := b.exportTypeEq("ipv4-address", t4)
		elems8 := make([][]byte, 8)
		for i := range elems8 {
			elems8[i] = compPrim(compPU16)
		}
		t8 := b.def(compTTuple(elems8))
		v6E := b.exportTypeEq("ipv6-address", t8)
		v := b.def(compTVariant([]string{"ipv4", "ipv6"}, [][]byte{compTidx(v4E), compTidx(v6E)}))
		ipE := b.exportTypeEq("ip-address", v)
		if used["[method]resolve-address-stream.resolve-next-address"] {
			bs := b.def(compTBorrow(streamR))
			o := b.def(compTOption(compTidx(ipE)))
			r := b.def(compTResult(compTidx(o), compTidx(errE)))
			f := b.def(compTFunctype([][2]string{{"self", ""}}, [][]byte{compTidx(bs)}, compTidx(r)))
			b.exportFunc("[method]resolve-address-stream.resolve-next-address", f)
		}
		if used["resolve-addresses"] {
			bn := b.def(compTBorrow(netE))
			o := b.def(compTOwn(streamR))
			r := b.def(compTResult(compTidx(o), compTidx(errE)))
			f := b.def(compTFunctype([][2]string{{"network", ""}, {"name", ""}}, [][]byte{compTidx(bn), compPrim(compPString)}, compTidx(r)))
			b.exportFunc("resolve-addresses", f)
		}
	case "emmux:proc/process@0.1.0":
		lu := b.def(compTList(compPrim(compPU8)))
		rec := b.def(compTRecord([][2]string{{"exit-code", ""}, {"stdout", ""}, {"stderr", ""}}, [][]byte{compPrim(compPU32), compTidx(lu), compTidx(lu)}))
		srE := b.exportTypeEq("spawn-result", rec)
		ls := b.def(compTList(compPrim(compPString)))
		tup := b.def(compTTuple([][]byte{compPrim(compPString), compPrim(compPString)}))
		lt := b.def(compTList(compTidx(tup)))
		r := b.def(compTResult(compTidx(srE), compPrim(compPString)))
		f := b.def(compTFunctype([][2]string{{"argv", ""}, {"env", ""}, {"cwd", ""}, {"stdin", ""}}, [][]byte{compTidx(ls), compTidx(lt), compPrim(compPString), compTidx(lu)}, compTidx(r)))
		b.exportFunc("spawn", f)
	case "emmux:ssh/agent@0.1.0":
		lu := b.def(compTList(compPrim(compPU8)))
		if used["sign"] {
			r := b.def(compTResult(compTidx(lu), compPrim(compPString)))
			f := b.def(compTFunctype([][2]string{{"key-id", ""}, {"hash", ""}, {"data", ""}}, [][]byte{compPrim(compPString), compPrim(compPString), compTidx(lu)}, compTidx(r)))
			b.exportFunc("sign", f)
		}
		if used["public-key"] {
			r := b.def(compTResult(compPrim(compPString), compPrim(compPString)))
			f := b.def(compTFunctype([][2]string{{"key-id", ""}}, [][]byte{compPrim(compPString)}, compTidx(r)))
			b.exportFunc("public-key", f)
		}
		if used["verify-host"] {
			r := b.def(compTResult(compPrim(compPString), compPrim(compPString)))
			f := b.def(compTFunctype([][2]string{{"host-port", ""}, {"key", ""}}, [][]byte{compPrim(compPString), compPrim(compPString)}, compTidx(r)))
			b.exportFunc("verify-host", f)
		}
	default:
		return nil, fmt.Errorf("no instance-type builder for %s (P2 extends world.go)", module)
	}
	return b.bytes(), nil
}

var compErrorCodeCases = []string{
	"access", "would-block", "already", "bad-descriptor", "busy", "deadlock",
	"quota", "exist", "file-too-large", "illegal-byte-sequence", "in-progress",
	"interrupted", "invalid", "io", "is-directory", "loop", "too-many-links",
	"message-size", "name-too-long", "no-device", "no-entry", "no-lock",
	"insufficient-memory", "insufficient-space", "not-directory", "not-empty",
	"not-recoverable", "unsupported", "no-tty", "no-such-device", "overflow",
	"not-permitted", "pipe", "read-only", "invalid-seek", "text-file-busy",
	"cross-device",
}

var compTcpErrorCases = []string{
	"unknown", "access-denied", "not-supported", "invalid-argument", "out-of-memory",
	"timeout", "concurrency-conflict", "not-in-progress", "would-block", "invalid-state",
	"new-socket-limit", "address-not-bindable", "address-in-use", "remote-unreachable",
	"connection-refused", "connection-reset", "connection-aborted", "datagram-too-large",
	"name-unresolvable", "temporary-resolver-failure", "permanent-resolver-failure",
}

var compDescriptorTypeCases = []string{
	"unknown", "block-device", "character-device", "directory",
	"fifo", "symbolic-link", "regular-file", "socket",
}



// ---------- core wasm section helpers (for generated shim/fixup modules) ----------

func compCoreSection(id byte, payload []byte) []byte {
	return compCat([]byte{id}, compUleb(uint64(len(payload))), payload)
}

func compCorePreamble() []byte { return []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00} }

func compCoreFuncTypeSection(types []compCoreFuncType) []byte {
	items := make([][]byte, len(types))
	for i, t := range types {
		items[i] = compCat([]byte{0x60}, compUleb(uint64(len(t.params))), t.params, compUleb(uint64(len(t.results))), t.results)
	}
	return compCoreSection(1, compVec(items...))
}

func compLimits(min, max int) []byte {
	return compCat([]byte{0x01}, compUleb(uint64(min)), compUleb(uint64(max)))
}

// compBuildShimModule: table of N funcref + N thunks forwarding params via
// call_indirect. sigs[i] is the core sig of shim entry i.
func compBuildShimModule(sigs []compCoreFuncType) []byte {
	// dedup types in first-use order
	var types []compCoreFuncType
	typeIdxOf := map[string]int{}
	entryType := make([]int, len(sigs))
	for i, s := range sigs {
		if j, ok := typeIdxOf[s.compKey()]; ok {
			entryType[i] = j
		} else {
			typeIdxOf[s.compKey()] = len(types)
			entryType[i] = len(types)
			types = append(types, s)
		}
	}
	out := compCorePreamble()
	out = append(out, compCoreFuncTypeSection(types)...)
	// func section: one defined func (thunk) per shim entry
	var ft [][]byte
	for _, ti := range entryType {
		ft = append(ft, compUleb(uint64(ti)))
	}
	out = append(out, compCoreSection(3, compVec(ft...))...)
	// table section: 1 funcref table, min=max=N
	tableEntry := compCat([]byte{0x70}, compLimits(len(sigs), len(sigs)))
	out = append(out, compCoreSection(4, compVec(tableEntry))...)
	// export section: "0".."N-1" funcs, "$imports" table
	var exps [][]byte
	for i := range sigs {
		exps = append(exps, compCat(compLabel(strconv.Itoa(i)), []byte{0x00}, compUleb(uint64(i))))
	}
	exps = append(exps, compCat(compLabel("$imports"), []byte{0x01}, compUleb(0)))
	out = append(out, compCoreSection(7, compVec(exps...))...)
	// code section: thunks
	var bodies [][]byte
	for i, s := range sigs {
		body := []byte{0x00} // no locals
		for p := range s.params {
			body = append(body, 0x20)
			body = append(body, compUleb(uint64(p))...)
		}
		body = append(body, 0x41)
		body = append(body, compSleb(int64(i))...)
		body = append(body, 0x11)
		body = append(body, compUleb(uint64(entryType[i]))...)
		body = append(body, 0x00) // table 0
		body = append(body, 0x0b)
		bodies = append(bodies, compCat(compUleb(uint64(len(body))), body))
	}
	out = append(out, compCoreSection(10, compVec(bodies...))...)
	return out
}

// compBuildFixupModule: imports actual lowered funcs + main._initialize + shim
// table; start = _initialize; elem segment fills the shim table.
func compBuildFixupModule(sigs []compCoreFuncType) []byte {
	var types []compCoreFuncType
	typeIdxOf := map[string]int{}
	entryType := make([]int, len(sigs))
	for i, s := range sigs {
		if j, ok := typeIdxOf[s.compKey()]; ok {
			entryType[i] = j
		} else {
			typeIdxOf[s.compKey()] = len(types)
			entryType[i] = len(types)
			types = append(types, s)
		}
	}
	voidIdx := len(types)
	types = append(types, compCoreFuncType{})
	n := len(sigs)

	out := compCorePreamble()
	out = append(out, compCoreFuncTypeSection(types)...)
	// import section
	var imps [][]byte
	for i := range sigs {
		imps = append(imps, compCat(compLabel("actual"), compLabel(strconv.Itoa(i)), []byte{0x00}, compUleb(uint64(entryType[i]))))
	}
	imps = append(imps, compCat(compLabel("main"), compLabel("_initialize"), []byte{0x00}, compUleb(uint64(voidIdx))))
	imps = append(imps, compCat(compLabel("shim"), compLabel("$imports"), []byte{0x01, 0x70}, compLimits(n, n)))
	out = append(out, compCoreSection(2, compVec(imps...))...)
	// elem section: active, offset 0, funcs 0..n-1
	var fidx [][]byte
	for i := range sigs {
		fidx = append(fidx, compUleb(uint64(i)))
	}
	// start section: _initialize import index = n (section 8 precedes elem 9)
	out = append(out, compCoreSection(8, compUleb(uint64(n)))...)
	elem := compCat([]byte{0x00, 0x41, 0x00, 0x0b}, compVec(fidx...))
	out = append(out, compCoreSection(9, compVec(elem))...)
	return out
}

// ---------- component assembly ----------

type compEmitter struct {
	out             bytes.Buffer
	typeSpace       int
	compFuncSpace   int
	compInstSpace   int
	coreFuncSpace   int
	coreInstSpace   int
	coreModuleSpace int
}

func (e *compEmitter) section(id byte, payload []byte) {
	e.out.WriteByte(id)
	e.out.Write(compUleb(uint64(len(payload))))
	e.out.Write(payload)
}

// single-entry section wrapping for the many compVec-of-1 sections wasm-tools emits.
func (e *compEmitter) sec1(id byte, entry []byte) { e.section(id, compVec(entry)) }

func compPreamble2() []byte {
	return []byte{0x00, 0x61, 0x73, 0x6d, 0x0d, 0x00, 0x01, 0x00}
}

func compSortidx(sort byte, idx int) []byte {
	return compCat([]byte{sort}, compUleb(uint64(idx)))
}

// alias encodings
func compAliasCompFunc(instIdx int, name string) []byte {
	// sort 0x01, target 0x00 (export), instanceidx, compLabel
	return compCat([]byte{0x01, 0x00}, compUleb(uint64(instIdx)), compLabel(name))
}
func compAliasCompType(instIdx int, name string) []byte {
	return compCat([]byte{0x03, 0x00}, compUleb(uint64(instIdx)), compLabel(name))
}
func compAliasCoreFunc(instIdx int, name string) []byte {
	// sort 0x00, core-sort 0x00 (func), target 0x01 (core export)
	return compCat([]byte{0x00, 0x00, 0x01}, compUleb(uint64(instIdx)), compLabel(name))
}
func compAliasCoreMemory(instIdx int, name string) []byte {
	// sort 0x00, core-sort 0x02 (memory), target 0x01 (core export)
	return compCat([]byte{0x00, 0x02, 0x01}, compUleb(uint64(instIdx)), compLabel(name))
}

type compGenResult struct {
	component    []byte
	shimOrder    []compCoreImport // indirect funcs in shim order
	coreInstByMod map[string]int
}

func compGenerate(m *compCoreModule) (*compGenResult, error) {
	// required exports
	for _, req := range []struct {
		name string
		kind byte
	}{
		{"memory", 0x02}, {"canonical_abi_realloc", 0x00},
		{"_initialize", 0x00}, {"wasi:cli/run@0.2.0#run", 0x00},
	} {
		if !m.hasExport(req.name, req.kind) {
			return nil, fmt.Errorf("core module missing export %q kind %d", req.name, req.kind)
		}
	}
	// dedup imports by (module,name), first occurrence wins; classify.
	type uimp struct {
		imp     compCoreImport
		info    compFuncInfo
		drop    bool
		res     string
		expName string // export name in core instance (renamed [vN] for dup imports)
	}
	var uniq []uimp
	var occs []uimp // every import occurrence, expName renamed for duplicates
	seen := map[string]bool{}
	countByKey := map[string]int{}
	usedModes := map[string]bool{}   // module -> any import
	usedFuncs := map[string]map[string]bool{} // module -> func names (non-drop)
	var shimOrder []compCoreImport
	shimIdxOf := map[string]int{}
	for _, imp := range m.imports {
		k := compKey(imp.module, imp.name)
		countByKey[k]++
		expName := imp.name
		if countByKey[k] >= 2 {
			expName = fmt.Sprintf("%s [v%d]", imp.name, countByKey[k])
		}
		if seen[k] {
			// duplicate occurrence: still emit a core-instance export for it
			o := uimp{imp: imp, expName: expName}
			if strings.HasPrefix(imp.name, "[resource-drop]") {
				o.drop = true
				o.res = strings.TrimPrefix(imp.name, "[resource-drop]")
			} else {
				o.info = compFuncTable[k]
			}
			occs = append(occs, o)
			continue
		}
		seen[k] = true
		usedModes[imp.module] = true
		u := uimp{imp: imp, expName: expName}
		if strings.HasPrefix(imp.name, "[resource-drop]") {
			u.drop = true
			u.res = strings.TrimPrefix(imp.name, "[resource-drop]")
		} else {
			info, ok := compFuncTable[k]
			if !ok {
				return nil, fmt.Errorf("no signature-table entry for %s %s (extend world.go)", imp.module, imp.name)
			}
			u.info = info
			if usedFuncs[imp.module] == nil {
				usedFuncs[imp.module] = map[string]bool{}
			}
			usedFuncs[imp.module][imp.name] = true
			if info.compClass != compClassDirect {
				shimIdxOf[k] = len(shimOrder)
				shimOrder = append(shimOrder, imp)
			}
		}
		uniq = append(uniq, u)
		occs = append(occs, u)
	}
	// wasi:io/error is never imported directly by the core module, but
	// streams' instance type outer-references its error resource.
	if usedModes["wasi:io/streams@0.2.9"] {
		usedModes["wasi:io/error@0.2.9"] = true
	}
	if usedModes["wasi:sockets/instance-network@0.2.0"] || usedModes["wasi:sockets/tcp@0.2.0"] || usedModes["wasi:sockets/ip-name-lookup@0.2.0"] {
		usedModes["wasi:sockets/network@0.2.0"] = true
	}
	byModule := map[string][]uimp{}
	for _, u := range occs {
		byModule[u.imp.module] = append(byModule[u.imp.module], u)
	}

	e := &compEmitter{}
	e.out.Write(compPreamble2())
	outer := map[string]int{}          // global type idx by aliased name
	importInstIdx := map[string]int{}  // module -> component instance idx
	coreInstByMod := map[string]int{}  // module -> core instance idx

	// Phase A: types + imports + aliases per interface.
	for _, module := range compInterfaceOrder {
		if !usedModes[module] {
			continue
		}
		instType, err := compBuildInstanceType(module, usedFuncs[module], outer)
		if err != nil {
			return nil, err
		}
		tIdx := e.typeSpace
		e.sec1(7, instType)
		e.typeSpace++
		instIdx := e.compInstSpace
		e.sec1(10, compCat(compExternname(module), []byte{0x05}, compUleb(uint64(tIdx))))
		e.compInstSpace++
		importInstIdx[module] = instIdx
		aliasNames := compAliasesAfter[module]
		if module == "wasi:sockets/tcp@0.2.0" {
			// tcp instance type only exports tcp-socket/error-code when the
			// create/lookup interfaces (their consumers) are present.
			aliasNames = nil
			if usedModes["wasi:sockets/tcp-create-socket@0.2.0"] {
				aliasNames = append(aliasNames, "tcp-socket", "error-code")
			}
			if usedModes["wasi:sockets/ip-name-lookup@0.2.0"] {
				aliasNames = append(aliasNames, "error-code")
			}
		}
		for _, an := range aliasNames {
			e.sec1(6, compAliasCompType(instIdx, an))
			outer[an] = e.typeSpace
			e.typeSpace++
		}
	}
	// modules present in core but not in compInterfaceOrder?
	for mod := range usedModes {
		if _, ok := importInstIdx[mod]; !ok {
			return nil, fmt.Errorf("core imports module %s with no interface builder", mod)
		}
	}

	// Phase B: main + shim core modules; shim core instance (idx 0).
	shimSigs := make([]compCoreFuncType, len(shimOrder))
	for i, imp := range shimOrder {
		shimSigs[i] = m.sigOf(imp)
	}
	mainRaw, err := compRenameDupImports(m.raw, countByKey)
	if err != nil {
		return nil, err
	}
	e.section(1, mainRaw)
	e.coreModuleSpace++ // main = 0
	e.section(1, compBuildShimModule(shimSigs))
	e.coreModuleSpace++ // shim = 1
	shimCoreInst := e.coreInstSpace
	e.sec1(2, []byte{0x00, 0x01, 0x00}) // instantiate module 1, 0 args
	e.coreInstSpace++

	// Phase D: per-interface core instances.
	lowerCoreIdx := map[string]int{} // filled in phase I for indirect
	for _, module := range compCoreInstanceOrder {
		us := byModule[module]
		if len(us) == 0 {
			continue
		}
		var exports [][]byte
		for _, u := range us {
			if u.drop {
				continue
			}
			if u.info.compClass == compClassDirect {
				e.sec1(6, compAliasCompFunc(importInstIdx[module], u.imp.name))
				cf := e.compFuncSpace
				e.compFuncSpace++
				e.sec1(8, compCat([]byte{0x01, 0x00}, compUleb(uint64(cf)), compUleb(0)))
				coreIdx := e.coreFuncSpace
				e.coreFuncSpace++
				exports = append(exports, compCat(compLabel(u.expName), []byte{0x00}, compUleb(uint64(coreIdx))))
			} else {
				si := shimIdxOf[compKey(u.imp.module, u.imp.name)]
				e.sec1(6, compAliasCoreFunc(shimCoreInst, strconv.Itoa(si)))
				coreIdx := e.coreFuncSpace
				e.coreFuncSpace++
				exports = append(exports, compCat(compLabel(u.expName), []byte{0x00}, compUleb(uint64(coreIdx))))
			}
		}
		for _, u := range us {
			if !u.drop {
				continue
			}
			e.sec1(6, compAliasCompType(importInstIdx[module], u.res))
			g := e.typeSpace
			e.typeSpace++
			e.sec1(8, compCat([]byte{0x03}, compUleb(uint64(g))))
			coreIdx := e.coreFuncSpace
			e.coreFuncSpace++
			exports = append(exports, compCat(compLabel(u.expName), []byte{0x00}, compUleb(uint64(coreIdx))))
		}
		if len(exports) > 0 {
			e.sec1(2, compCat([]byte{0x01}, compVec(exports...)))
			coreInstByMod[module] = e.coreInstSpace
			e.coreInstSpace++
		}
	}

	// Phase E: instantiate main with interface instances (core-import order).
	var modOrder []string
	seenMod := map[string]bool{}
	for _, u := range uniq {
		if !seenMod[u.imp.module] {
			seenMod[u.imp.module] = true
			modOrder = append(modOrder, u.imp.module)
		}
	}
	var mainArgs [][]byte
	for _, mod := range modOrder {
		ci, ok := coreInstByMod[mod]
		if !ok {
			return nil, fmt.Errorf("no core instance for imported module %s", mod)
		}
		mainArgs = append(mainArgs, compCat(compLabel(mod), []byte{0x12}, compUleb(uint64(ci))))
	}
	e.sec1(2, compCat([]byte{0x00, 0x00}, compVec(mainArgs...)))
	mainCoreInst := e.coreInstSpace
	e.coreInstSpace++

	// Phase F: alias main memory (core memory space idx 0).
	e.sec1(6, compAliasCoreMemory(mainCoreInst, "memory"))
	memIdx := 0

	// Phase G: fixup core module.
	e.section(1, compBuildFixupModule(shimSigs))
	e.coreModuleSpace++ // fixup = 2

	// Phase H: alias canonical_abi_realloc.
	e.sec1(6, compAliasCoreFunc(mainCoreInst, "canonical_abi_realloc"))
	reallocIdx := e.coreFuncSpace
	e.coreFuncSpace++

	// Phase I: canon-lower the indirect funcs (shim order), memory[/realloc][utf8].
	for _, imp := range shimOrder {
		info := compFuncTable[compKey(imp.module, imp.name)]
		e.sec1(6, compAliasCompFunc(importInstIdx[imp.module], imp.name))
		cf := e.compFuncSpace
		e.compFuncSpace++
		var opts [][]byte
		opts = append(opts, compCat([]byte{0x03}, compUleb(uint64(memIdx))))
		if info.compClass == compClassRealloc {
			opts = append(opts, compCat([]byte{0x04}, compUleb(uint64(reallocIdx))))
		}
		if info.utf8 {
			opts = append(opts, []byte{0x00})
		}
		e.sec1(8, compCat([]byte{0x01, 0x00}, compUleb(uint64(cf)), compVec(opts...)))
		lowerCoreIdx[compKey(imp.module, imp.name)] = e.coreFuncSpace
		e.coreFuncSpace++
	}

	// Phase J: $actual core instance ("0".."N-1" -> lowered funcs).
	var actualExps [][]byte
	for i, imp := range shimOrder {
		actualExps = append(actualExps, compCat(compLabel(strconv.Itoa(i)), []byte{0x00}, compUleb(uint64(lowerCoreIdx[compKey(imp.module, imp.name)]))))
	}
	e.sec1(2, compCat([]byte{0x01}, compVec(actualExps...)))
	actualCoreInst := e.coreInstSpace
	e.coreInstSpace++

	// Phase K: instantiate fixup.
	fixupArgs := compVec(
		compCat(compLabel("actual"), []byte{0x12}, compUleb(uint64(actualCoreInst))),
		compCat(compLabel("main"), []byte{0x12}, compUleb(uint64(mainCoreInst))),
		compCat(compLabel("shim"), []byte{0x12}, compUleb(uint64(shimCoreInst))),
	)
	e.sec1(2, compCat([]byte{0x00, 0x02}, fixupArgs))
	e.coreInstSpace++

	// Phase L: result + func types for run.
	rIdx := e.typeSpace
	fIdx := rIdx + 1
	e.section(7, compVec(compTResult(nil, nil), compTFunctype(nil, nil, compTidx(rIdx))))
	e.typeSpace += 2

	// Phase M: alias core run func.
	e.sec1(6, compAliasCoreFunc(mainCoreInst, "wasi:cli/run@0.2.0#run"))
	runCore := e.coreFuncSpace
	e.coreFuncSpace++

	// Phase N: canon lift run (kind 0x00, prefix 0x00, corefuncidx, opts, typeidx).
	e.sec1(8, compCat([]byte{0x00, 0x00}, compUleb(uint64(runCore)), compUleb(0), compUleb(uint64(fIdx))))
	liftComp := e.compFuncSpace
	e.compFuncSpace++

	// Phase O: nested shim component wrapping run.
	var nb bytes.Buffer
	nb.Write(compPreamble2())
	nestedTypes := compVec(compTResult(nil, nil), compTFunctype(nil, nil, compTidx(0)), compTResult(nil, nil), compTFunctype(nil, nil, compTidx(2)))
	nb.WriteByte(7)
	nb.Write(compUleb(uint64(len(nestedTypes))))
	nb.Write(nestedTypes)
	nb.WriteByte(10)
	impPayload := compVec(compCat(compExternname("import-func-run"), []byte{0x01}, compUleb(1)))
	nb.Write(compUleb(uint64(len(impPayload))))
	nb.Write(impPayload)
	nb.WriteByte(11)
	expPayload := compVec(compCat(compExternname("run"), compSortidx(0x01, 0), []byte{0x01, 0x01}, compUleb(3)))
	nb.Write(compUleb(uint64(len(expPayload))))
	nb.Write(expPayload)
	e.section(4, nb.Bytes())

	// Phase P: instantiate nested component with lifted run.
	instArgs := compVec(compCat(compLabel("import-func-run"), compSortidx(0x01, liftComp)))
	e.sec1(5, compCat([]byte{0x00, 0x00}, instArgs))
	nestedInst := e.compInstSpace
	e.compInstSpace++

	// Phase Q: export wasi:cli/run@0.2.0 instance.
	e.section(11, compVec(compCat(compExternname("wasi:cli/run@0.2.0"), compSortidx(0x05, nestedInst), []byte{0x00})))

	return &compGenResult{component: e.out.Bytes(), shimOrder: shimOrder, coreInstByMod: coreInstByMod}, nil
}
