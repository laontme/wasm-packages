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
  '';

  installPhase = ''
    mkdir -p $out/bin $out/share/licenses/go
    for tool in go compile link vet asm; do
      cp $tool.component.wasm $out/bin/$tool.wasm
    done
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
