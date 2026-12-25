// Builds a release the updater can install: the .app signed with the stable self-signed cert,
// its updater archive and signature, latest.json, and the zips the landing page links to.
import { $ } from "bun";
import { copyFileSync, existsSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { app, buildApp, buildDir, version } from "./package";

const REPO = "tinwritescode/ugrammar";
const keys = process.env.UGRAMMAR_SIGNING_DIR ?? join(homedir(), ".ugrammar-signing");
const rcodesign = Bun.which("rcodesign") ?? join(homedir(), ".cargo/bin/rcodesign");
for (const f of ["key.pem", "cert.pem", "updater.key"]) {
  if (!existsSync(join(keys, f))) throw new Error(`missing ${join(keys, f)}`);
}
if (!existsSync(rcodesign)) throw new Error("rcodesign not found: cargo install apple-codesign");

await buildApp();
// Accessibility grants follow the designated requirement; a stable cert keeps it the same across updates.
await $`${rcodesign} sign --pem-source ${join(keys, "key.pem")} --pem-source ${join(keys, "cert.pem")} ${app}`;
await $`codesign --verify --deep --strict ${app}`;
console.log((await $`codesign -d -r- ${app} 2>&1`.text()).trim().split("\n").at(-1));

rmSync("release", { recursive: true, force: true });
mkdirSync("release");
const archive = "release/ugrammar.app.tar.gz";
await $`tar -czf ${archive} -C ${buildDir} ugrammar.app`.env({ ...process.env, COPYFILE_DISABLE: "1" });
// Fails unless the key is the one installed copies trust.
const signature = (await $`go run ./cmd/sign-update ${join(keys, "updater.key")} ${archive}`.text()).trim();

const latest = {
  version,
  pub_date: new Date().toISOString(),
  platforms: {
    "darwin-aarch64": {
      signature,
      url: `https://github.com/${REPO}/releases/download/v${version}/ugrammar.app.tar.gz`,
    },
  },
};
writeFileSync("release/latest.json", JSON.stringify(latest, null, 2) + "\n");

await $`ditto -c -k --keepParent ${app} release/ugrammar-macos-arm64.zip`;
copyFileSync("release/ugrammar-macos-arm64.zip", `release/ugrammar-${version}-arm64.zip`);
console.log(`release/ ready for v${version}`);
