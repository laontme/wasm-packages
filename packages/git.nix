{ pkgs, toolchainSrc }:
pkgs.stdenv.mkDerivation {
  pname = "git-wasi";
  version = "5.16.0";
  src = ./git;
  nativeBuildInputs = [ pkgs.go_1_27 ];
  strictDeps = true;

  # Pure-Go git (go-git, vendored incl. wasip2 vendor patches — see
  # VENDOR_PATCHES.md). Built with the patched wasip2 GOROOT from
  # go-toolchain-src, same recipe as go-toolchain.nix/curl.nix.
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
    GOROOT=$gorootTree GOOS=wasip2 GOARCH=wasm CGO_ENABLED=0 $gorootTree/pkg/tool/$hostarch/go build -mod=vendor -trimpath -ldflags="-s -w" -o git.wasm .
  '';

  dontStrip = true;

  installPhase = ''
    runHook preInstall
    mkdir -p $out/bin $out/share/licenses/git $out/share
    cp git.wasm $out/bin/git.wasm
    cp vendor/github.com/go-git/go-git/v5/LICENSE $out/share/licenses/git/LICENSE
    cat > $out/share/emmux.json <<'JSON'
{"limits":{"memoryBytes":1073741824,"timeoutSeconds":600,"maxModuleBytes":67108864,"openHandles":4096,"vfsBytes":2147483648}}
JSON
    runHook postInstall
  '';

  meta = {
    description = "git client (pure-Go go-git) as a WASI P2 component; HTTPS transport via host broker grants. Hooks/pager/LFS unsupported (see go-git COMPATIBILITY).";
    license = pkgs.lib.licenses.gpl3Only;
    mainProgram = "git";
  };
}
