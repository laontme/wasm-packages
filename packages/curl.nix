{ pkgs, toolchainSrc, cacert }:
pkgs.stdenv.mkDerivation {
  pname = "curl-wasi";
  version = "1.0.0";
  src = ./curl;
  nativeBuildInputs = [ pkgs.go_1_27 ];
  strictDeps = true;

  # Guest networking needs the wasip2 target, which only the patched
  # GOROOT from go-toolchain-src provides. Rebuild the patched host
  # tools the same way go-toolchain.nix does, then build the guest.
  buildPhase = ''
    export HOME="$TMPDIR" GOCACHE="$TMPDIR/go-cache" GOPROXY=off GOWORK=off GOTOOLCHAIN=local
    stockGOROOT=$(go env GOROOT)
    mkdir -p goroot-tree/pkg/tool/wasip1_wasm goroot-tree/pkg/include
    cp -a $stockGOROOT/src goroot-tree/src
    chmod -R u+w goroot-tree/src
    cp -a ${toolchainSrc}/target/src/. goroot-tree/src/
    chmod -R u+w goroot-tree/src
    cp -a $stockGOROOT/lib goroot-tree/lib
    cp $stockGOROOT/VERSION goroot-tree/VERSION
    cp -a $stockGOROOT/pkg/include/. goroot-tree/pkg/include/ 2>/dev/null || true
    hostarch=$(basename $(go env GOTOOLDIR))
    mkdir -p goroot-tree/pkg/tool/$hostarch
    for f in $stockGOROOT/pkg/tool/$hostarch/*; do ln -s $f goroot-tree/pkg/tool/$hostarch/; done
    gorootTree=$PWD/goroot-tree
    for tool in compile asm link go; do
      GOROOT=$gorootTree go build -o $TMPDIR/patched-$tool cmd/$tool
      mv $TMPDIR/patched-$tool goroot-tree/pkg/tool/$hostarch/$tool
    done
    cp ${cacert}/etc/ssl/certs/ca-bundle.crt ca-certificates.pem
    GOROOT=$gorootTree GOOS=wasip2 GOARCH=wasm CGO_ENABLED=0 $gorootTree/pkg/tool/$hostarch/go build -trimpath -ldflags="-s -w" -o curl.wasm .
  '';

  dontStrip = true;

  installPhase = ''
    runHook preInstall
    mkdir -p $out/bin $out/share/licenses/curl $out/share
    cp curl.wasm $out/bin/curl.wasm
    cat > $out/share/emmux.json <<'JSON'
{"limits":{"memoryBytes":268435456,"timeoutSeconds":300,"maxModuleBytes":67108864,"openHandles":4096,"vfsBytes":268435456}}
JSON
    runHook postInstall
  '';

  meta = {
    description = "curl/wget HTTP(S) client as a WASI P2 component (guest networking via host broker grants)";
    license = pkgs.lib.licenses.bsd3;
    mainProgram = "curl";
  };
}
