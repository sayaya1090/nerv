// CI generates an ephemeral test signature. For a publisher-signed distribution,
// verify against a separate trusted Ed25519 PEM file and the expected version.
const fs = require("node:fs");
const crypto = require("node:crypto");
const assert = require("node:assert/strict");
const [mode, dir, version, pem] = process.argv.slice(2);
assert.ok(mode === "check" || mode === "test");
const raw = fs.readFileSync(dir + "/manifest.json");
const manifest = JSON.parse(raw);
assert.equal(manifest.id, "ext-org-coupling");
assert.equal(manifest.version, version);
assert.equal(manifest.contract_version, 1);
const hash = crypto.createHash("sha256").update(fs.readFileSync(dir + "/artifact.bin")).digest("hex");
assert.equal(hash, manifest.artifact_sha256);
const keys = mode === "test" ? crypto.generateKeyPairSync("ed25519")
  : {publicKey: crypto.createPublicKey(fs.readFileSync(pem))};
assert.equal(keys.publicKey.asymmetricKeyType, "ed25519");
const signature = mode === "test" ? crypto.sign(null, raw, keys.privateKey)
  : fs.readFileSync(dir + "/manifest.sig");
assert.ok(crypto.verify(null, raw, keys.publicKey, signature), "invalid manifest signature");
assert.ok(!crypto.verify(null, Buffer.concat([raw, Buffer.from(" ")]), keys.publicKey, signature));
console.log("PASS Ed25519", mode, version, hash);
