{ pkgs, package, name, entrypoint ? null, entrypoints ? null, wasi ? "wasip1", commands ? [ name ], commandsFile ? null, limits ? null, assetLayers ? [] }:
let
  # Single-module packages keep the historical shape exactly (one layer,
  # multicall commands annotation). Multi-module packages (entrypoints)
  # emit one layer per entrypoint in order; layer i serves commands[i],
  # and the config carries a `components` list aligned with the layers.
  layers = if entrypoints != null then entrypoints else [ entrypoint ];
  multi = entrypoints != null;
  annotations = {
    "org.opencontainers.image.description" = package.meta.description;
    "org.opencontainers.image.title" = name;
    "org.opencontainers.image.version" = package.version;
    "org.opencontainers.image.source" = "https://github.com/laontme/wasm-packages";
    "org.opencontainers.image.licenses" = pkgs.lib.concatMapStringsSep " AND "
      (license: license.spdxId) (pkgs.lib.toList package.meta.license);
    "org.opencontainers.image.created" = "1970-01-01T00:00:00Z";
  } // pkgs.lib.optionalAttrs (commandsFile == null) {
    "me.laont.wasm.commands" = pkgs.lib.concatStringsSep "," commands;
  };
  annotationFlags = pkgs.lib.concatStringsSep " " (pkgs.lib.mapAttrsToList
    (key: value: "--annotation ${pkgs.lib.escapeShellArg "${key}=${value}"}") annotations);
  layerCopies = pkgs.lib.concatStringsSep "\n" (pkgs.lib.imap0 (i: ep:
    "cp ${package}${ep} layer${toString i}.wasm") layers);
  layerArgs = pkgs.lib.concatStringsSep " " (pkgs.lib.imap0 (i: _: "layer${toString i}.wasm:application/wasm") layers);
  assetCopies = pkgs.lib.concatStringsSep "\n" (pkgs.lib.imap0 (j: a:
    "cp ${package}${a.path} asset${toString j}.bin") assetLayers);
  assetArgs = pkgs.lib.concatStringsSep " " (pkgs.lib.imap0 (j: a:
    "asset${toString j}.bin:${a.mediaType}") assetLayers);
  slurpFlags = pkgs.lib.concatStringsSep " " (pkgs.lib.imap0 (i: _:
    "--slurpfile imports${toString i} imports${toString i}.json --slurpfile exports${toString i} exports${toString i}.json") layers);
  witExtraction = pkgs.lib.optionalString (wasi == "wasip2") (
    pkgs.lib.concatStringsSep "\n" (pkgs.lib.imap0 (i: _:
      if multi then ''
        wasm-tools component wit layer${toString i}.wasm > component${toString i}.wit
        sed -n 's/^  import \(.*\);$/\1/p' component${toString i}.wit | jq -Rn '[inputs]' > imports${toString i}.json
        sed -n 's/^  export \(.*\);$/\1/p' component${toString i}.wit | jq -Rn '[inputs]' > exports${toString i}.json
      '' else ''
        wasm-tools component wit layer0.wasm > component.wit
        sed -n 's/^  import \(.*\);$/\1/p' component.wit | jq -Rn '[inputs]' > imports.json
        sed -n 's/^  export \(.*\);$/\1/p' component.wit | jq -Rn '[inputs]' > exports.json
      '') layers)
  );
  componentsList = pkgs.lib.concatStringsSep ", " (pkgs.lib.imap0 (i: _:
    "{imports: $imports${toString i}[0], exports: $exports${toString i}[0]}") layers);
  limitsFlag = if limits == null then "" else
    let
      parts = pkgs.lib.filterAttrs (k: v: v != null) limits;
      kv = n: v: ''"${n}": ${toString v}'';
    in
    ", emmuxLimits: {${pkgs.lib.concatStringsSep ", " (pkgs.lib.mapAttrsToList kv parts)}}";
  configCmd = if multi then ''
    jq -cnS ${pkgs.lib.optionalString (wasi == "wasip2") slurpFlags} --argjson digests "$digests" --arg os ${pkgs.lib.escapeShellArg wasi} \
      '{architecture: "wasm", os: $os, layerDigests: $digests${limitsFlag}}${pkgs.lib.optionalString (wasi == "wasip2") " + {component: {imports: $imports0[0], exports: $exports0[0]}, components: [${componentsList}]}"}' > config.json
  '' else ''
    jq -cnS ${pkgs.lib.optionalString (wasi == "wasip2") "--slurpfile imports imports.json --slurpfile exports exports.json"} --arg digest "$(echo "$digests" | jq -r '.[0]')" --arg os ${pkgs.lib.escapeShellArg wasi} \
      '{architecture: "wasm", os: $os, layerDigests: [$digest]}${pkgs.lib.optionalString (wasi == "wasip2") " + {component: {imports: $imports[0], exports: $exports[0]}}"}' > config.json
  '';
in
assert entrypoint != null || entrypoints != null;
assert (entrypoint == null) != (entrypoints == null);
assert pkgs.lib.all (ep: pkgs.lib.hasPrefix "/" ep) layers;
assert commands != [ ];
assert pkgs.lib.length (pkgs.lib.unique commands) == pkgs.lib.length commands;
assert pkgs.lib.all (command: builtins.match "[^,[:space:]]+" command != null) commands;
assert !multi || (commandsFile == null && pkgs.lib.length commands == pkgs.lib.length layers);
pkgs.runCommand "${name}-${package.version}-oci" {
  nativeBuildInputs = [ pkgs.oras pkgs.jq pkgs.coreutils ] ++ pkgs.lib.optional (wasi == "wasip2") pkgs.wasm-tools;
} ''
  ${layerCopies}
  ${assetCopies}
  digests=$(cat <(for f in layer*.wasm; do sha256sum "$f" | cut -d ' ' -f 1; done) <(for f in asset*.bin; do sha256sum "$f" | cut -d ' ' -f 1; done) | jq -Rn '[inputs | "sha256:" + .]')
  ${witExtraction}
  ${configCmd}
  oras push --no-tty --oci-layout "$out:${package.version}" --image-spec v1.0 \
    --config config.json:application/vnd.wasm.config.v0+json \
    ${annotationFlags} ${pkgs.lib.optionalString (commandsFile != null) ''--annotation "me.laont.wasm.commands=$(paste -sd, ${commandsFile})"''} ${layerArgs} ${assetArgs}
''
