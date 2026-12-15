{ pkgs }:
let version = "1.264.0";
in pkgs.stdenv.mkDerivation {
  pname = "wasm-tools";
  inherit version;

  # Official wasip1 build of the wasm-tools CLI (file-transform subcommands
  # like `component embed/new` need only preview1 fs/stdio — proven under
  # wasmtime; packaged as a wasip1 emmux package for in-guest component
  # production. See emmux wiki/wasm-in-guest-component-production-plan.md.
  src = pkgs.fetchurl {
    url = "https://github.com/bytecodealliance/wasm-tools/releases/download/v${version}/wasm-tools-${version}-wasm32-wasip1.tar.gz";
    hash = "sha256-BjDKHoSeWe9bsdl36D51Ap+cwHSNVIUh9maL59uRhGI=";
  };

  dontUnpack = true;

  installPhase = ''
    mkdir -p $out/bin $out/share/licenses/wasm-tools
    tar -xzf $src -C $TMPDIR
    cp $TMPDIR/wasm-tools-${version}-wasm32-wasip1/wasm-tools.wasm $out/bin/wasm-tools.wasm
    cp $TMPDIR/wasm-tools-${version}-wasm32-wasip1/LICENSE-MIT $out/share/licenses/wasm-tools/
    cp $TMPDIR/wasm-tools-${version}-wasm32-wasip1/LICENSE-APACHE $out/share/licenses/wasm-tools/
    mkdir -p $out/share
    cat > $out/share/emmux.json <<'JSON'
{"limits":{"memoryBytes":3221225472,"timeoutSeconds":3600,"maxModuleBytes":67108864,"openHandles":4096}}
JSON
  '';

  meta = {
    description = "wasm-tools CLI (component embed/new/print) as a WASI P1 module for in-guest component production";
    license = pkgs.lib.licenses.mit;
    mainProgram = "wasm-tools";
  };
}
