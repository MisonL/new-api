// 版本号单一源工具的回归测试。
// 夹具覆盖通过、清单漂移、可选清单、Cargo 重写范围和 CLI 退出码；
// 6 组夹具都带完整必选清单，缺文件时应当报错而不是静默跳过。

import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import {
  checkVersions,
  nextVersion,
  parseVersion,
  readVersion,
  syncVersions,
  writeVersion,
} from "./version.mjs";

const script = resolve(dirname(fileURLToPath(import.meta.url)), "version.mjs");

const MANIFEST_PATHS = [
  "web/default/package.json",
  "web/classic/package.json",
  "desktop/tauri-app/package.json",
  "desktop/tauri-app/src-tauri/tauri.conf.json",
];

function cargoToml(version) {
  return `[package]
name = "new-api-tauri-desktop"
version = "${version}"
edition = "2021"

[dependencies]
serde = { version = "1.0.219", features = ["derive"] }

[dependencies.tauri]
version = "2.5.1"
`;
}

function cargoLock(version) {
  return `version = 4

[[package]]
name = "new-api-tauri-desktop"
version = "${version}"
dependencies = [
 "serde",
]

[[package]]
name = "serde"
version = "1.0.219"
source = "registry+https://github.com/rust-lang/crates.io-index"
`;
}

function makeFixture({ version = "v1.2.3", versions = {}, omit = [] } = {}) {
  const root = mkdtempSync(join(tmpdir(), "new-api-version-"));
  writeFileSync(join(root, "VERSION"), `${version}\n`);
  for (const path of MANIFEST_PATHS) {
    if (omit.includes(path)) {
      continue;
    }
    mkdirSync(join(root, dirname(path)), { recursive: true });
    const value = versions[path] ?? version.replace(/^v/, "");
    const payload = {
      name: path.split("/").pop().replace(/\.json$/, ""),
      version: value,
      private: true,
    };
    writeFileSync(join(root, path), `${JSON.stringify(payload, null, 2)}\n`);
  }
  mkdirSync(join(root, "desktop/tauri-app/src-tauri"), { recursive: true });
  writeFileSync(
    join(root, "desktop/tauri-app/src-tauri/Cargo.toml"),
    cargoToml(versions["desktop/tauri-app/src-tauri/Cargo.toml"] ?? version.replace(/^v/, "")),
  );
  writeFileSync(
    join(root, "desktop/tauri-app/src-tauri/Cargo.lock"),
    cargoLock(versions["desktop/tauri-app/src-tauri/Cargo.lock"] ?? version.replace(/^v/, "")),
  );
  return root;
}

function runCli(root, ...args) {
  return spawnSync(process.execPath, [script, ...args, "--root", root], {
    encoding: "utf8",
  });
}

test("parseVersion normalizes the v prefix and keeps prerelease and build metadata", () => {
  const plain = parseVersion("1.2.3");
  assert.deepEqual(
    { major: plain.major, minor: plain.minor, patch: plain.patch, pre: plain.pre },
    { major: 1, minor: 2, patch: 3, pre: "" },
  );
  assert.equal(plain.hasVPrefix, false);
  assert.equal(plain.semver, "1.2.3");

  const tagged = parseVersion("v1.2.3-beta.1+build.5", "fixture");
  assert.equal(tagged.hasVPrefix, true);
  assert.equal(tagged.pre, "beta.1");
  assert.equal(tagged.build, "build.5");
  assert.equal(tagged.semver, "1.2.3-beta.1+build.5");
});

test("parseVersion rejects malformed semver instead of guessing", () => {
  for (const bad of ["1.2", "v1", "1.2.3.4", "01.2.3", "1.2.3-01", "", "release-1"]) {
    assert.throws(() => parseVersion(bad, "fixture"), /not a semver version/, bad);
  }
});

test("nextVersion bumps the requested level and preserves the v prefix", () => {
  assert.equal(nextVersion("v1.2.3", "patch"), "v1.2.4");
  assert.equal(nextVersion("v1.2.3", "minor"), "v1.3.0");
  assert.equal(nextVersion("v1.2.3", "major"), "v2.0.0");
  assert.equal(nextVersion("1.2.3", "minor"), "1.3.0");
  assert.equal(nextVersion("v1.2.9", "patch"), "v1.2.10");
});

test("nextVersion refuses prereleases and unknown levels", () => {
  assert.throws(() => nextVersion("v1.2.3-beta.1", "patch"), /prerelease or build/);
  assert.throws(() => nextVersion("v1.2.3+build.5", "minor"), /prerelease or build/);
  assert.throws(() => nextVersion("v1.2.3", "huge"), /unknown version level/);
});

test("checkVersions passes when every manifest matches VERSION", () => {
  const root = makeFixture();
  try {
    const { mismatches, targets } = checkVersions(root);
    assert.equal(mismatches.length, 0);
    assert.equal(targets.length, 6);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("Cargo.lock only rewrites the workspace package, not dependencies", () => {
  const lockPath = (root) => join(root, "desktop/tauri-app/src-tauri/Cargo.lock");
  const root = makeFixture({
    versions: { "desktop/tauri-app/src-tauri/Cargo.lock": "1.2.2" },
  });
  try {
    const { mismatches } = checkVersions(root);
    assert.deepEqual(
      mismatches.map((item) => item.path),
      ["desktop/tauri-app/src-tauri/Cargo.lock"],
    );

    syncVersions("v1.2.3", root);
    const lock = readFileSync(lockPath(root), "utf8");
    assert.match(lock, /name = "new-api-tauri-desktop"\r?\nversion = "1\.2\.3"/);
    assert.match(lock, /name = "serde"\r?\nversion = "1\.0\.219"/);
    assert.equal(checkVersions(root).mismatches.length, 0);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("checkVersions reports each drifted manifest with expected and actual", () => {
  const root = makeFixture({
    versions: {
      "web/default/package.json": "1.0.0",
      "desktop/tauri-app/src-tauri/Cargo.toml": "1.2.2",
    },
  });
  try {
    const { mismatches } = checkVersions(root);
    assert.deepEqual(
      mismatches.map((item) => `${item.path}:${item.actual}`).sort(),
      ["desktop/tauri-app/src-tauri/Cargo.toml:1.2.2", "web/default/package.json:1.0.0"],
    );
    assert.ok(mismatches.every((item) => item.expected === "1.2.3"));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("optional manifests join the check only when present", () => {
  const root = makeFixture();
  try {
    mkdirSync(join(root, "desktop/mygo-app"), { recursive: true });
    writeFileSync(
      join(root, "desktop/mygo-app/mygo.json"),
      `${JSON.stringify({ name: "desktop", version: "1.0.0" }, null, 2)}\n`,
    );
    const { mismatches, targets } = checkVersions(root);
    assert.equal(targets.length, 7);
    assert.deepEqual(
      mismatches.map((item) => item.path),
      ["desktop/mygo-app/mygo.json"],
    );
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("a missing required manifest fails the check instead of being skipped", () => {
  const root = makeFixture({ omit: ["web/classic/package.json"] });
  try {
    assert.throws(() => checkVersions(root), /web\/classic\/package\.json: file does not exist/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("syncVersions rewrites JSON and Cargo versions and preserves other fields", () => {
  const root = makeFixture({
    versions: {
      "web/default/package.json": "1.0.0",
      "desktop/tauri-app/src-tauri/Cargo.toml": "1.2.2",
    },
  });
  try {
    const { changed } = syncVersions("v1.2.3", root);
    assert.deepEqual(
      changed.map((item) => `${item.path}:${item.from}->${item.to}`).sort(),
      [
        "desktop/tauri-app/src-tauri/Cargo.toml:1.2.2->1.2.3",
        "web/default/package.json:1.0.0->1.2.3",
      ],
    );

    const web = JSON.parse(readFileSync(join(root, "web/default/package.json"), "utf8"));
    assert.equal(web.version, "1.2.3");
    assert.equal(web.name, "package");
    assert.equal(web.private, true);

    const cargo = readFileSync(
      join(root, "desktop/tauri-app/src-tauri/Cargo.toml"),
      "utf8",
    );
    assert.match(cargo, /^version = "1\.2\.3"$/m);
    assert.match(cargo, /^serde = \{ version = "1\.0\.219"/m);
    assert.match(cargo, /^version = "2\.5\.1"$/m);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("syncVersions is idempotent once manifests match", () => {
  const root = makeFixture();
  try {
    const before = readFileSync(join(root, "web/default/package.json"), "utf8");
    const { changed } = syncVersions("v1.2.3", root);
    assert.equal(changed.length, 0);
    assert.equal(readFileSync(join(root, "web/default/package.json"), "utf8"), before);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("VERSION file round-trips without the v prefix leaking into manifests", () => {
  const root = makeFixture();
  try {
    const parsed = writeVersion("v2.0.0", root);
    assert.equal(parsed.semver, "2.0.0");
    assert.equal(readFileSync(join(root, "VERSION"), "utf8"), "v2.0.0\n");
    assert.equal(readVersion(root).raw, "v2.0.0");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("CLI exits 1 on drift and 0 once synced", () => {
  const root = makeFixture({ versions: { "web/classic/package.json": "0.9.0" } });
  try {
    const failed = runCli(root, "check");
    assert.equal(failed.status, 1);
    assert.match(failed.stderr, /web\/classic\/package\.json: expected 1\.2\.3, got 0\.9\.0/);

    const synced = runCli(root, "sync");
    assert.equal(synced.status, 0);
    assert.match(synced.stdout, /web\/classic\/package\.json: 0\.9\.0 -> 1\.2\.3/);

    const passed = runCli(root, "check");
    assert.equal(passed.status, 0);
    assert.match(passed.stdout, /all version manifests match/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("CLI bump advances VERSION and every manifest together", () => {
  const root = makeFixture();
  try {
    const result = runCli(root, "bump", "minor");
    assert.equal(result.status, 0);
    assert.equal(readFileSync(join(root, "VERSION"), "utf8"), "v1.3.0\n");
    assert.match(result.stdout, /VERSION bumped v1\.2\.3 -> v1\.3\.0/);
    assert.match(result.stdout, /changelog\.mjs release 1\.3\.0/);
    const { mismatches } = checkVersions(root);
    assert.equal(mismatches.length, 0);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("CLI rejects a bump on a prerelease VERSION and leaves files untouched", () => {
  const root = makeFixture({ version: "v1.2.3-beta.1" });
  try {
    const result = runCli(root, "bump", "patch");
    assert.equal(result.status, 1);
    assert.match(result.stderr, /prerelease or build/);
    assert.equal(readFileSync(join(root, "VERSION"), "utf8"), "v1.2.3-beta.1\n");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("CLI usage errors exit 2", () => {
  const root = makeFixture();
  try {
    const result = runCli(root, "bump");
    assert.equal(result.status, 2);
    assert.match(result.stderr, /usage:/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});