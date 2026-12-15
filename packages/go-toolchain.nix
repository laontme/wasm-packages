{ pkgs }:
let
  go = pkgs.go_1_27;
  src = ./go-toolchain-src;
in
pkgs.stdenv.mkDerivation {
  pname = "go-toolchain";
  version = go.version;

  nativeBuildInputs = [ go pkgs.jq ];

  dontUnpack = true;

  buildPhase = ''
    export HOME="$TMPDIR" GOCACHE="$TMPDIR/go-cache"
    export GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 GOPROXY=off
    GOROOT=$(go env GOROOT)
    sed -e "s|GOROOT|$GOROOT|g" -e "s|OVERLAYDIR|${src}/overlay|g" ${src}/overlay.json.tmpl > overlay.json
    # Fixed-world P2 emission (see link/README.md): build a patched
    # host linker from the forked cmd/link sources (link/), then let
    # the linker itself emit P2 components (-ldflags=-component) --
    # no wasm-tools in the loop. The link guest additionally compiles
    # the patched sources in (merged overlay), so it can emit
    # components itself in-guest.
    jq -n --arg goroot "$GOROOT" --arg src "${src}" '{Replace: {($goroot + "/src/cmd/link/internal/ld/main.go"): ($src + "/link/ld/main.go"), ($goroot + "/src/cmd/link/internal/wasm/asm.go"): ($src + "/link/wasm/asm.go"), ($goroot + "/src/cmd/link/internal/wasm/component.go"): ($src + "/link/wasm/component.go")}}' > linkoverlay.json
    jq -s '{Replace: (.[0].Replace + .[1].Replace)}' overlay.json linkoverlay.json > merged-overlay.json
    mkdir -p $TMPDIR/patchedlink
    (unset GOOS GOARCH; go build -overlay=linkoverlay.json -o $TMPDIR/patchedlink/link cmd/link)
    printf '#!/bin/sh\ntool=$1; shift\ncase "$tool" in */link) exec %s/patchedlink/link "$@";; *) exec "$tool" "$@";; esac\n' "$TMPDIR" > $TMPDIR/toolexec-link
    chmod +x $TMPDIR/toolexec-link
    for tool in go compile vet asm gofmt; do
      go build -buildmode=c-shared -overlay=overlay.json -toolexec=$TMPDIR/toolexec-link -ldflags=-component -o $tool.component.wasm cmd/$tool
    done
    go build -buildmode=c-shared -overlay=merged-overlay.json -toolexec=$TMPDIR/toolexec-link -ldflags=-component -o link.component.wasm cmd/link
    # GOROOT pack: trimmed source tree the go driver reads at build time.
    # Tool binaries are placeholders: execution resolves through the host
    # proc registry by basename, and cmd/go falls back to -V probes.
    mkdir -p goroot-tree/pkg/tool/wasip1_wasm goroot-tree/pkg/include
    cp -a $GOROOT/src goroot-tree/src
    chmod -R u+w goroot-tree
    find goroot-tree/src -type d -name testdata -prune -exec rm -rf {} +
    cp -a $GOROOT/lib goroot-tree/lib
    cp $GOROOT/VERSION goroot-tree/VERSION
    cp -a $GOROOT/pkg/include/. goroot-tree/pkg/include/ 2>/dev/null || true
    for t in compile link vet asm gofmt cover fix preprofile; do
      : > goroot-tree/pkg/tool/wasip1_wasm/$t
      chmod +x goroot-tree/pkg/tool/wasip1_wasm/$t
    done
    # go fmt looks up $GOROOT/bin/gofmt first; placeholder (exec resolves
    # through the host proc registry by basename, like pkg/tool entries).
    mkdir -p goroot-tree/bin
    : > goroot-tree/bin/gofmt
    chmod +x goroot-tree/bin/gofmt
    # In-guest component production support (additive; stock tar unchanged):
    # stdlib overlay files + a guest-pathed overlay.json + world.wit, so a
    # guest build can do `go build -buildmode=c-shared -overlay=/goroot/overlay.json`.
    # Only program-facing stdlib files ship; cmd/*_main.go toolchain entries
    # and filelock_other.go (cmd/go internal) stay host-build-only.
    mkdir -p goroot-tree/overlay
    for f in alg.go exec_lp_wasm.go lookup_wasip1.go net_fake_wasip1.go \
        os_pipe_wasm.go os_stat_wasip1.go runtime_lock_wasip1.go \
        runtime_netpoll_wasip1.go runtime_os_wasip1.go syscall_fs_wasip1.go \
        syscall_net_wasip1.go syscall_os_wasip1.go syscall_wasip1.go \
        unix_at_wasip1.go unix_utimes_wasip1.go; do
      cp ${src}/overlay/$f goroot-tree/overlay/$f
    done
    sed -e 's|GOROOT|/goroot|g' -e 's|OVERLAYDIR|/goroot/overlay|g' \
      ${src}/overlay-guest.json.tmpl > goroot-tree/overlay.json
    cp ${src}/world.wit goroot-tree/world.wit
    tar --sort=name --owner=0 --group=0 --numeric-owner --mtime=@0 -czf goroot.tar.gz -C goroot-tree .
    # Prebuilt wasip1 stdlib build cache (host-produced with the exact
    # guest overlay/flags; Go cache action IDs are path-free and
    # toolID is the release version, so entries hit in-guest —
    # TestStdCacheTransplant: 0 compiles/16s vs 370 compiles/5m17s cold).
    GOCACHE="$TMPDIR/stdcache" GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 GOPROXY=off go build -overlay=overlay.json std
    tar --sort=name --owner=0 --group=0 --numeric-owner --mtime=@0 -czf stdcache.tar.gz -C $TMPDIR/stdcache .
    # Developer manifest (emmux.json): commands/mounts/limits. Layer
    # indices for mounts count tar asset layers only (0 = goroot, 1 = stdcache).
    mkdir -p manifest-src
    cat > manifest-src/emmux.json <<'JSON'
{"commands":{"go":0,"compile":1,"link":2,"vet":3,"asm":4,"gofmt":5},"mounts":[{"guestPath":"/goroot","layer":0,"mode":"ro"},{"guestPath":"/stdcache","layer":1,"mode":"ro"}],"limits":{"memoryBytes":3221225472,"timeoutSeconds":3600,"maxModuleBytes":67108864,"openHandles":4096,"vfsBytes":2147483648},"network":{"egress":["proxy.golang.org:443","sum.golang.org:443","storage.googleapis.com:443"]}}
JSON
  '';

  installPhase = ''
    mkdir -p $out/bin $out/share/licenses/go $out/share
    for tool in go compile link vet asm gofmt; do
      cp $tool.component.wasm $out/bin/$tool.wasm
    done
    cp goroot.tar.gz $out/share/goroot.tar.gz
    cp stdcache.tar.gz $out/share/stdcache.tar.gz
    cp manifest-src/emmux.json $out/share/emmux.json
    if [ -f "$(go env GOROOT)/LICENSE" ]; then
      cp "$(go env GOROOT)/LICENSE" $out/share/licenses/go/LICENSE
    fi
  '';

  meta = {
    description = "Go toolchain (go/compile/link/vet/asm/gofmt) as WASI P2 components with emmux:proc virtual exec";
    license = pkgs.lib.licenses.bsd3;
    mainProgram = "go";
  };
}
