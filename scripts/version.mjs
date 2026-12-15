#!/usr/bin/env node
// 版本号单一源工具。
//
// VERSION 是唯一的事实来源；所有随包清单（前端 package.json、桌面壳配置）
// 必须与它一致。本工具只做三件事：检查、同步、生成下一个版本号。
//
// 用法:
//   node scripts/version.mjs show
//   node scripts/version.mjs check
//   node scripts/version.mjs sync
//   node scripts/version.mjs set v1.2.0
//   node scripts/version.mjs bump patch|minor|major

import { readFileSync, writeFileSync, existsSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
export const repoRoot = resolve(here, '..');

const VERSION_FILE = 'VERSION';

// 必选清单：缺一个就视为仓库不完整。
export const REQUIRED_TARGETS = [
  { path: 'web/default/package.json', kind: 'json' },
  { path: 'web/classic/package.json', kind: 'json' },
  { path: 'desktop/tauri-app/package.json', kind: 'json' },
  { path: 'desktop/tauri-app/src-tauri/tauri.conf.json', kind: 'json' },
  { path: 'desktop/tauri-app/src-tauri/Cargo.toml', kind: 'cargo' },
  // Cargo.lock 记录本包自身版本；不同步会让 --locked 构建直接失败。
  {
    path: 'desktop/tauri-app/src-tauri/Cargo.lock',
    kind: 'cargo-lock',
    package: 'new-api-tauri-desktop',
  },
];

// 可选清单：文件存在才校验，给后续桌面壳（MyGo）预留。
export const OPTIONAL_TARGETS = [
  { path: 'desktop/mygo-app/mygo.json', kind: 'json' },
  { path: 'desktop/mygo-app/package.json', kind: 'json' },
];

const SEMVER =
  /^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*))*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$/;

export function parseVersion(raw, source = VERSION_FILE) {
  const text = String(raw ?? '').trim();
  const match = SEMVER.exec(text);
  if (!match) {
    throw new Error(`${source}: not a semver version: ${JSON.stringify(text)}`);
  }
  const [, major, minor, patch, pre, build] = match;
  return {
    raw: text,
    hasVPrefix: text.startsWith('v'),
    major: Number(major),
    minor: Number(minor),
    patch: Number(patch),
    pre: pre ?? '',
    build: build ?? '',
    semver: `${major}.${minor}.${patch}${pre ? `-${pre}` : ''}${build ? `+${build}` : ''}`,
  };
}

export function nextVersion(current, level) {
  const parsed = typeof current === 'string' ? parseVersion(current) : current;
  if (parsed.pre || parsed.build) {
    throw new Error(
      `refusing to bump a prerelease or build version automatically: ${parsed.raw}`,
    );
  }
  let { major, minor, patch } = parsed;
  switch (level) {
    case 'major':
      major += 1;
      minor = 0;
      patch = 0;
      break;
    case 'minor':
      minor += 1;
      patch = 0;
      break;
    case 'patch':
      patch += 1;
      break;
    default:
      throw new Error(`unknown version level: ${level} (expected patch, minor or major)`);
  }
  const core = `${major}.${minor}.${patch}`;
  return parsed.hasVPrefix ? `v${core}` : core;
}

export function readVersion(root = repoRoot) {
  const path = resolve(root, VERSION_FILE);
  if (!existsSync(path)) {
    throw new Error(`missing ${VERSION_FILE} at ${path}`);
  }
  return parseVersion(readFileSync(path, 'utf8'), VERSION_FILE);
}

export function writeVersion(version, root = repoRoot) {
  const parsed = parseVersion(version, 'argument');
  writeFileSync(resolve(root, VERSION_FILE), `${parsed.raw}\n`, 'utf8');
  return parsed;
}

export function activeTargets(root = repoRoot) {
  return [
    ...REQUIRED_TARGETS,
    ...OPTIONAL_TARGETS.filter((target) => existsSync(resolve(root, target.path))),
  ];
}

function readJsonVersion(path, displayPath) {
  let payload;
  try {
    payload = JSON.parse(readFileSync(path, 'utf8'));
  } catch (error) {
    throw new Error(`${displayPath}: cannot parse JSON: ${error.message}`);
  }
  if (typeof payload.version !== 'string' || payload.version.trim() === '') {
    throw new Error(`${displayPath}: missing string "version" field`);
  }
  return payload.version.trim();
}

function writeJsonVersion(path, version) {
  const payload = JSON.parse(readFileSync(path, 'utf8'));
  payload.version = version;
  writeFileSync(path, `${JSON.stringify(payload, null, 2)}\n`, 'utf8');
}

function readCargoPackageVersion(path, displayPath) {
  const source = readFileSync(path, 'utf8');
  const match = /(^\[package\][\s\S]*?^version = )"([^"]+)"/m.exec(source);
  if (!match) {
    throw new Error(`${displayPath}: cannot find [package] version`);
  }
  return match[2];
}

function writeCargoPackageVersion(path, version) {
  const source = readFileSync(path, 'utf8');
  const next = source.replace(
    /(^\[package\][\s\S]*?^version = )"[^"]+"/m,
    `$1"${version}"`,
  );
  if (next === source) {
    throw new Error(`${path}: cannot rewrite [package] version`);
  }
  writeFileSync(path, next, 'utf8');
}

function escapeRegExp(value) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

// Cargo.lock 的条目固定是 [[package]]、name、version 三行连续出现。
function cargoLockPattern(packageName) {
  return new RegExp(
    `(\\[\\[package\\]\\]\\r?\\nname = "${escapeRegExp(packageName)}"\\r?\\nversion = )"([^"]+)"`,
  );
}

function readCargoLockVersion(path, displayPath, packageName) {
  const source = readFileSync(path, 'utf8');
  const match = cargoLockPattern(packageName).exec(source);
  if (!match) {
    throw new Error(`${displayPath}: cannot find package "${packageName}" in lockfile`);
  }
  return match[2];
}

function writeCargoLockVersion(path, version, packageName) {
  const source = readFileSync(path, 'utf8');
  const next = source.replace(cargoLockPattern(packageName), `$1"${version}"`);
  if (next === source) {
    throw new Error(`${path}: cannot rewrite package "${packageName}" version`);
  }
  writeFileSync(path, next, 'utf8');
}

export function readTargetVersion(root, target) {
  const path = resolve(root, target.path);
  if (!existsSync(path)) {
    throw new Error(`${target.path}: file does not exist`);
  }
  if (target.kind === 'json') {
    return readJsonVersion(path, target.path);
  }
  if (target.kind === 'cargo') {
    return readCargoPackageVersion(path, target.path);
  }
  if (target.kind === 'cargo-lock') {
    return readCargoLockVersion(path, target.path, target.package);
  }
  throw new Error(`${target.path}: unknown target kind ${target.kind}`);
}

export function writeTargetVersion(root, target, version) {
  const path = resolve(root, target.path);
  if (target.kind === 'json') {
    writeJsonVersion(path, version);
    return;
  }
  if (target.kind === 'cargo') {
    writeCargoPackageVersion(path, version);
    return;
  }
  if (target.kind === 'cargo-lock') {
    writeCargoLockVersion(path, version, target.package);
    return;
  }
  throw new Error(`${target.path}: unknown target kind ${target.kind}`);
}

export function checkVersions(root = repoRoot) {
  const current = readVersion(root);
  const expected = current.semver;
  const targets = activeTargets(root);
  const mismatches = [];
  for (const target of targets) {
    const actual = readTargetVersion(root, target);
    if (actual !== expected) {
      mismatches.push({ path: target.path, expected, actual });
    }
  }
  return { current, expected, mismatches, targets };
}

export function syncVersions(version, root = repoRoot) {
  const parsed = typeof version === 'string' ? parseVersion(version) : version;
  const targets = activeTargets(root);
  const changed = [];
  for (const target of targets) {
    const actual = readTargetVersion(root, target);
    if (actual === parsed.semver) {
      continue;
    }
    writeTargetVersion(root, target, parsed.semver);
    changed.push({ path: target.path, from: actual, to: parsed.semver });
  }
  return { parsed, changed, targets };
}

function printUsage() {
  console.error(`usage:
  node scripts/version.mjs show [--root <dir>]
  node scripts/version.mjs check [--root <dir>]
  node scripts/version.mjs sync [--root <dir>]
  node scripts/version.mjs set <version> [--root <dir>]
  node scripts/version.mjs bump <patch|minor|major> [--root <dir>]`);
}

// --root 让脚本可以在临时夹具上做端到端测试，不改变默认的仓库根行为。
function extractRoot(argv) {
  const index = argv.indexOf('--root');
  if (index === -1) {
    return { root: repoRoot, argv };
  }
  const value = argv[index + 1];
  if (!value) {
    throw new Error('--root requires a directory argument');
  }
  return {
    root: resolve(value),
    argv: [...argv.slice(0, index), ...argv.slice(index + 2)],
  };
}

function main(rawArgv) {
  const { root, argv } = extractRoot(rawArgv);
  const [command, argument] = argv;
  switch (command) {
    case 'show': {
      const current = readVersion(root);
      console.log(current.raw);
      return 0;
    }
    case 'check': {
      const { current, expected, mismatches } = checkVersions(root);
      console.log(`VERSION: ${current.raw} (${expected})`);
      if (mismatches.length === 0) {
        console.log('all version manifests match VERSION');
        return 0;
      }
      for (const item of mismatches) {
        console.error(`${item.path}: expected ${item.expected}, got ${item.actual}`);
      }
      return 1;
    }
    case 'sync': {
      const current = readVersion(root);
      const { changed } = syncVersions(current, root);
      if (changed.length === 0) {
        console.log('all version manifests already match VERSION');
        return 0;
      }
      for (const item of changed) {
        console.log(`${item.path}: ${item.from} -> ${item.to}`);
      }
      return 0;
    }
    case 'set': {
      if (!argument) {
        printUsage();
        return 2;
      }
      const parsed = parseVersion(argument, 'argument');
      writeVersion(parsed.raw, root);
      syncVersions(parsed, root);
      console.log(`VERSION set to ${parsed.raw}; manifests synced to ${parsed.semver}`);
      return 0;
    }
    case 'bump': {
      if (!argument) {
        printUsage();
        return 2;
      }
      const current = readVersion(root);
      const next = nextVersion(current, argument);
      writeVersion(next, root);
      syncVersions(next, root);
      console.log(`VERSION bumped ${current.raw} -> ${next}`);
      console.log('next steps:');
      console.log(`  node scripts/changelog.mjs release ${parseVersion(next).semver} $(date -u +%F)`);
      console.log('  git add VERSION CHANGELOG.md web desktop');
      console.log(`  git commit -m "chore(release): ${next}"`);
      console.log(`  git tag -a ${next} -m ${next}`);
      return 0;
    }
    case undefined:
    case '-h':
    case '--help':
      printUsage();
      return command === undefined ? 2 : 0;
    default:
      printUsage();
      return 2;
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    process.exitCode = main(process.argv.slice(2));
  } catch (error) {
    console.error(`version: ${error.message}`);
    process.exitCode = 1;
  }
}