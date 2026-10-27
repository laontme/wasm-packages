import pathlib
import subprocess
import sys
import tempfile

kind, wasm = sys.argv[1:]
assert pathlib.Path(wasm).stat().st_size <= 16 * 1024 * 1024
with tempfile.TemporaryDirectory() as work:
    root = pathlib.Path(work)
    def run(*args, data=None, status=0):
        r = subprocess.run(['wasmtime', '--dir', f'{work}::/', wasm, *args], input=data, capture_output=True, text=True)
        assert r.returncode == status, (args, r.returncode, r.stdout, r.stderr)
        return r.stdout
    if kind == 'goawk':
        assert run('{sum += $2} END {print sum}', data='a 3\nb 5\n') == '8\n'
        assert run('-F', ',', '/yes/ {print $2}', data='no,1\nyes,2\n') == '2\n'
        assert run('{n[$1]++} END {print n["a"], n["b"]}', data='a\nb\na\n') == '2 1\n'
        assert run('function double(x) {return x*2} BEGIN {print double(21)}') == '42\n'
        assert run('BEGIN {exit 7} END {print "end"}', status=7) == 'end\n'
        (root / 'input').write_text('one\ntwo\n')
        (root / 'script').write_text('{print NR, toupper($0)}\n')
        assert run('-f', '/script', '/input') == '1 ONE\n2 TWO\n'
        run('BEGIN {print "saved" > "/out"; close("/out")}')
        assert (root / 'out').read_text() == 'saved\n'
        assert run('BEGIN {while ((getline s < "/input") > 0) print s; close("/input")}') == 'one\ntwo\n'
        run('BEGIN {', status=1)
        # Go's WASI os/exec must report unsupported, rather than a wasm trap.
        r = subprocess.run(['wasmtime', wasm, 'BEGIN {system("echo hello")}'], capture_output=True, text=True)
        assert 'not supported' in r.stderr.lower() or 'not implemented' in r.stderr.lower(), r
        assert 'wasm trap' not in r.stderr
    else:
        assert run('-q', data='2+3\n') == '5\n'
        assert run('-q', data='2^100\n') == '1267650600228229401496703205376\n'
        assert run('-q', data='scale=20; 1/7\n') == '.14285714285714285714\n'
        assert run('-q', data='define f(x) { if(x<=1) return(1); return(x*f(x-1)); }\nf(10)\n') == '3628800\n'
        assert run('-q', data='for(i=0;i<4;i++) a[i]=i*i\na[3]\n') == '9\n'
        assert run('-ql', data='scale=10; s(0); sqrt(2)\n') == '0\n1.4142135623\n'
        (root / 'script').write_text('6*7\n')
        assert run('-q', '/script', data='') == '42\n'
        assert run('-q', data='obase=16;255\n') == 'FF\n'
print(f'verified {kind} file, stdin and language behavior')
