{ lib, stdenv, buildPackages, flex, lzip, ed, upstream }:
stdenv.mkDerivation {
  pname = "bc-wasi";
  inherit (upstream) version src meta;
  strictDeps = true;
  nativeBuildInputs = [ flex lzip ed ];
  depsBuildBuild = [ buildPackages.stdenv.cc ];
  env.CFLAGS = "-O2 -D_WASI_EMULATED_SIGNAL";
  env.LDFLAGS = "-lwasi-emulated-signal";
  configureFlags = [ "--without-readline" ];
  buildPhase = ''
    runHook preBuild
    make -C lib
    make -C bc bc
    runHook postBuild
  '';
  dontStrip = true;
  installPhase = ''
    mkdir -p $out/bin $out/share/licenses/bc
    cp bc/bc $out/bin/bc.wasm
    cp COPYING $out/share/licenses/bc/
  '';
}
