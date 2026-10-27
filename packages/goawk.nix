{ pkgs, upstream }:
pkgs.stdenv.mkDerivation {
  pname = "goawk-wasi";
  inherit (upstream) version src meta;
  nativeBuildInputs = [ pkgs.go ];
  env.GOOS = "wasip1";
  env.GOARCH = "wasm";
  env.CGO_ENABLED = "0";
  env.GOPROXY = "off";
  buildPhase = ''
    export HOME="$TMPDIR" GOCACHE="$TMPDIR/go-cache"
    go build -trimpath -ldflags="-s -w" -o goawk.wasm .
  '';
  dontStrip = true;
  installPhase = ''
    mkdir -p $out/bin $out/share/licenses/goawk
    cp goawk.wasm $out/bin/goawk.wasm
    cp LICENSE.txt $out/share/licenses/goawk/
  '';
}
