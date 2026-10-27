{ pkgs, rustPlatform }:
rustPlatform.buildRustPackage {
  pname = "anydoc-wasip2";
  version = "0.2.4";
  src = ./anydoc;
  cargoHash = "sha256-9gAQfdqLdirqtEd6cSf1y4l3nQzKW2Lhf+n8NS53HOA=";
  # typed-path 0.12.3 (via zip) still uses std::os::wasi::ffi behind the
  # wasip2 feature gate. Enable only that pinned crate, not the whole build.
  env.RUSTC_BOOTSTRAP = "typed_path";
  nativeBuildInputs = [ pkgs.python3 ];
  preBuild = ''
    python ${./anydoc/patch-lopdf.py} "$NIX_BUILD_TOP"
  '';
  buildPhase = ''
    runHook preBuild
    cargo build --locked --offline --release --target wasm32-wasip2 -j "$NIX_BUILD_CORES"
    runHook postBuild
  '';
  doCheck = false;
  dontStrip = true;
  installPhase = ''
    mkdir -p $out/bin $out/share/man/man1 $out/share/licenses/anydoc
    cp target/wasm32-wasip2/release/anydoc.wasm $out/bin/
    cp anydoc.1 $out/share/man/man1/
    cp LICENSE $out/share/licenses/anydoc/
  '';
  meta = {
    description = "Convert office documents and PDFs to Markdown, with opt-in hosted OCR";
    license = pkgs.lib.licenses.mit;
    homepage = "https://github.com/firecrawl/anydoc";
  };
}
