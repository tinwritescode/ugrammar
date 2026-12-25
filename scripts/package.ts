// Builds build/ugrammar.app. Run directly it signs ad hoc, for this Mac only; scripts/release.ts signs it for users.
import { $ } from "bun";
import { chmodSync, copyFileSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { version } from "../package.json";

export { version };
export const buildDir = "build";
export const app = join(buildDir, "ugrammar.app");

const MACOS = "13.0"; // LSMinimumSystemVersion and helper/Package.swift say the same

export async function buildApp(): Promise<void> {
  const contents = join(app, "Contents");
  rmSync(app, { recursive: true, force: true });
  for (const d of ["MacOS", "Resources"]) mkdirSync(join(contents, d), { recursive: true });

  const go = async () => {
    await $`bun run scripts/build.ts`; // the pages are embedded in the program
    const env = { ...process.env, CGO_ENABLED: "1", GOOS: "darwin", GOARCH: "arm64", MACOSX_DEPLOYMENT_TARGET: MACOS, CGO_CFLAGS: `-O2 -mmacosx-version-min=${MACOS}`, CGO_LDFLAGS: `-mmacosx-version-min=${MACOS}` };
    await $`go build -trimpath -tags production -ldflags ${`-s -w -X main.version=${version}`} -o ${join(contents, "MacOS/ugrammar")} .`.env(env);
  };
  const helper = async () => {
    await $`swift build -c release --arch arm64 --package-path helper`.quiet();
    const built = (await $`swift build -c release --arch arm64 --package-path helper --show-bin-path`.text()).trim();
    copyFileSync(join(built, "grammar-helper"), join(contents, "MacOS/grammar-helper"));
    chmodSync(join(contents, "MacOS/grammar-helper"), 0o755);
  };
  await Promise.all([go(), helper()]);

  copyFileSync("packaging/icon.icns", join(contents, "Resources/icon.icns"));
  writeFileSync(join(contents, "Info.plist"), readFileSync("packaging/Info.plist", "utf8").replaceAll("VERSION", version));
  await $`plutil -lint -s ${join(contents, "Info.plist")}`;
}

if (import.meta.main) {
  await buildApp();
  await $`codesign --force --sign - ${join(app, "Contents/MacOS/grammar-helper")}`;
  await $`codesign --force --sign - ${app}`;
  await $`codesign --verify --deep --strict ${app}`;
  console.log(`${app} ${version}`);
}
