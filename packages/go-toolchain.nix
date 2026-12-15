{ pkgs }:
let
  go = pkgs.go_1_27;
  src = ./go-toolchain-src;
in
pkgs.stdenv.mkDerivation {
  pname = "go-toolchain";
  version = go.version;

  nativeBuildInputs = [ go ];

  dontUnpack = true;

  buildPhase = ''
    export HOME="$TMPDIR" GOCACHE="$TMPDIR/go-cache"
    export GOPROXY=off
    stockGOROOT=$(go env GOROOT)
    # Patched GOROOT tree (GOOS=wasip2 target, see target/README.md):
    # stock tree + target/src copies (registration, wasip2 stdlib
    # files, linker component emission in cmd/link).
    mkdir -p goroot-tree/pkg/tool/wasip1_wasm goroot-tree/pkg/include
    cp -a $stockGOROOT/src goroot-tree/src
    chmod -R u+w goroot-tree/src
    cp -a ${src}/target/src/. goroot-tree/src/
    chmod -R u+w goroot-tree/src
    find goroot-tree/src -type d -name testdata -prune -exec rm -rf {} +
    cp -a $stockGOROOT/lib goroot-tree/lib
    cp $stockGOROOT/VERSION goroot-tree/VERSION
    cp -a $stockGOROOT/pkg/include/. goroot-tree/pkg/include/ 2>/dev/null || true
    # Host tool symlinks in the staging tree; patched tools replace them.
    hostarch=$(basename $(go env GOTOOLDIR))
    mkdir -p goroot-tree/pkg/tool/$hostarch
    for f in $stockGOROOT/pkg/tool/$hostarch/*; do ln -s $f goroot-tree/pkg/tool/$hostarch/; done
    gorootTree=$PWD/goroot-tree
    for tool in link compile asm go; do
      GOROOT=$gorootTree go build -o $TMPDIR/patched-$tool cmd/$tool
      mv $TMPDIR/patched-$tool goroot-tree/pkg/tool/$hostarch/$tool
    done
    # Tool guests as wasip2 components, emitted by the patched linker
    # (GOOS=wasip2 defaults: c-shared entry + component emission).
    for tool in go compile link vet asm gofmt; do
      GOROOT=$gorootTree GOOS=wasip2 GOARCH=wasm CGO_ENABLED=0 $gorootTree/pkg/tool/$hostarch/go build -o $tool.component.wasm cmd/$tool
    done
    # Prebuilt wasip2 stdlib build cache (host-produced from the patched
    # tree with the patched tools; hits in-guest for GOOS=wasip2 builds).
    GOCACHE="$TMPDIR/stdcache" GOROOT=$gorootTree GOOS=wasip2 GOARCH=wasm CGO_ENABLED=0 $gorootTree/pkg/tool/$hostarch/go build std
    tar --sort=name --owner=0 --group=0 --numeric-owner --mtime=@0 -czf stdcache.tar.gz -C $TMPDIR/stdcache .
    # Tool placeholders: execution resolves through the host proc
    # registry by basename (wasip1_wasm for legacy flows, wasip2_wasm
    # for the wasip2-built tools whose installed GOOS is wasip2).
    mkdir -p goroot-tree/pkg/tool/wasip2_wasm
    for t in compile link vet asm gofmt cover fix preprofile; do
      : > goroot-tree/pkg/tool/wasip1_wasm/$t
      chmod +x goroot-tree/pkg/tool/wasip1_wasm/$t
      : > goroot-tree/pkg/tool/wasip2_wasm/$t
      chmod +x goroot-tree/pkg/tool/wasip2_wasm/$t
    done
    rm -rf goroot-tree/pkg/tool/$hostarch
    # go fmt looks up $GOROOT/bin/gofmt first; placeholder (exec resolves
    # through the host proc registry by basename, like pkg/tool entries).
    mkdir -p goroot-tree/bin
    : > goroot-tree/bin/gofmt
    chmod +x goroot-tree/bin/gofmt
    # Legacy wasip1 overlay path (still used by host-built wasip1 flows
    # and comparison builds during transition): stdlib overlay files +
    # guest-pathed overlay.json + world.wit.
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
