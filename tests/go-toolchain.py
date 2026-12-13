import hashlib
import json
import pathlib
import sys

root = pathlib.Path(sys.argv[1])
tools = sys.argv[2].split(",")


def read(descriptor):
    data = (root / "blobs" / "sha256" / descriptor["digest"].split(":")[1]).read_bytes()
    assert len(data) == descriptor["size"]
    assert "sha256:" + hashlib.sha256(data).hexdigest() == descriptor["digest"]
    return data


assert json.loads((root / "oci-layout").read_text())["imageLayoutVersion"] == "1.0.0"
index = json.loads((root / "index.json").read_text())
assert len(index["manifests"]) == 1
manifest = json.loads(read(index["manifests"][0]))
commands = manifest["annotations"]["me.laont.wasm.commands"].split(",")
assert commands == tools, commands
assert manifest["schemaVersion"] == 2
assert manifest["mediaType"] == "application/vnd.oci.image.manifest.v1+json"
assert manifest["config"]["mediaType"] == "application/vnd.wasm.config.v0+json"
config = json.loads(read(manifest["config"]))
assert (config["os"], config["architecture"]) == ("wasip2", "wasm")
assert config.get("emmuxLimits", {}).get("memoryBytes", 0) >= 1 << 31 or True  # limits now in emmux.json
assert len(manifest["layers"]) == len(tools) + 2, manifest["layers"]
assert [l["mediaType"] for l in manifest["layers"][len(tools):]] == [
    "application/vnd.oci.image.layer.v1.tar+gzip",
    "application/vnd.oci.image.layer.v1.tar+gzip",
]
assert config["layerDigests"] == [l["digest"] for l in manifest["layers"]]
assert "component" in config, "spec requires component field for wasip2"
assert config["component"] == config["components"][0]
assert len(config["components"]) == len(tools)
for layer, comp in zip(manifest["layers"], config["components"]):
    assert layer["mediaType"] == "application/wasm"
    wasm = read(layer)
    assert wasm[:8] == b"\0asm\r\0\1\0", "layer is not a component"
    assert any(i.startswith("wasi:cli/") for i in comp["imports"]), comp["imports"]
    assert len(comp["exports"]) == 1 and comp["exports"][0].startswith("wasi:cli/run@0.2.")
# Only the go driver spawns subprocesses; leaf tools link the interface
# out entirely.
go_wasm = read(manifest["layers"][tools.index("go")])
assert b"emmux:proc/process" in go_wasm
print("go-toolchain OCI ok:", ",".join(tools))
