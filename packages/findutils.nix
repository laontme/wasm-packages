{ pkgs, cross, rustPlatform }:
import ../lib/uutils-wasi.nix {
  inherit pkgs cross rustPlatform;
  name = "findutils";
  version = "0.11.0-pre.82cfc21f";
  rev = "82cfc21f0d45fc654588f0f4243e9c6e5f57fc97";
  sourceHash = "sha256-KKCu8lBb7+p4lMlriF/EFfjKvvjluzUU7Ec/XW/1tP4=";
  cargoHash = "sha256-+0haTOFy/QUI4jCedqyX7rCrpjSWutTSdLHKN1aLYdk=";
  description = "Rust implementation of GNU findutils";
  multicall = ./findutils-main.rs;
}
