{ pkgs }:
let
  go = pkgs.go_1_27;
  src = ./go-toolchain-src;
in
pkgs.stdenv.mkDerivation {
  pname = "go-toolchain";
  version = go.version;

  nativeBuildInputs = [ go pkgs.wasm-tools ];

  dontUnpack = true;

  buildPhase = ''
    export HOME="$TMPDIR" GOCACHE="$TMPDIR/go-cache"
    export GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 GOPROXY=off
    GOROOT=$(go env GOROOT)
    sed -e "s|GOROOT|$GOROOT|g" -e "s|OVERLAYDIR|${src}/overlay|g" ${src}/overlay.json.tmpl > overlay.json
    for tool in go compile link vet asm; do
      go build -buildmode=c-shared -overlay=overlay.json -o $tool.core.wasm cmd/$tool
      wasm-tools component embed ${src}/world.wit -w root:component/root $tool.core.wasm -o embedded.wasm
      wasm-tools component new embedded.wasm -o $tool.component.wasm
    done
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
    for t in compile link vet asm cover fix preprofile; do
      : > goroot-tree/pkg/tool/wasip1_wasm/$t
      chmod +x goroot-tree/pkg/tool/wasip1_wasm/$t
    done
    tar --sort=name --owner=0 --group=0 --numeric-owner --mtime=@0 -czf goroot.tar.gz -C goroot-tree .
    # Developer manifest (emmux.json): commands/mounts/limits. Layer
    # indices for mounts count tar asset layers only (0 = goroot).
    mkdir -p manifest-src
    cat > manifest-src/emmux.json <<'JSON'
{"commands":{"go":0,"compile":1,"link":2,"vet":3,"asm":4},"mounts":[{"guestPath":"/goroot","layer":0,"mode":"ro"}],"limits":{"memoryBytes":2147483648,"timeoutSeconds":1800,"maxModuleBytes":67108864}}
JSON
    tar --sort=name --owner=0 --group=0 --numeric-owner --mtime=@0 -czf emmux-manifest.tar.gz -C manifest-src emmux.json
  '';

  installPhase = ''
    mkdir -p $out/bin $out/share/licenses/go $out/share
    for tool in go compile link vet asm; do
      cp $tool.component.wasm $out/bin/$tool.wasm
    done
    cp goroot.tar.gz $out/share/goroot.tar.gz
    cp emmux-manifest.tar.gz $out/share/emmux-manifest.tar.gz
    if [ -f "$(go env GOROOT)/LICENSE" ]; then
      cp "$(go env GOROOT)/LICENSE" $out/share/licenses/go/LICENSE
    fi
  '';

  meta = {
    description = "Go toolchain (go/compile/link/vet/asm) as WASI P2 components with emmux:proc virtual exec";
    license = pkgs.lib.licenses.bsd3;
    mainProgram = "go";
  };
}
