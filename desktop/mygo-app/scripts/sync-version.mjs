import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const appRoot = resolve(here, '..');
const repoRoot = resolve(appRoot, '..', '..');

export function readRepoVersion(root = repoRoot) {
  const raw = readFileSync(resolve(root, 'VERSION'), 'utf8').trim();
  const version = raw.replace(/^v/, '');
  if (!/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(version)) {
    throw new Error(`VERSION is not a semver value: ${JSON.stringify(raw)}`);
  }
  return version;
}

export function readMygoVersion(root = appRoot) {
  const config = JSON.parse(readFileSync(resolve(root, 'mygo.json'), 'utf8'));
  return String(config.version ?? '').trim();
}

export function writeMygoVersion(version, root = appRoot) {
  const path = resolve(root, 'mygo.json');
  const config = JSON.parse(readFileSync(path, 'utf8'));
  config.version = version;
  writeFileSync(path, `${JSON.stringify(config, null, 2)}\n`);
}

export { appRoot, repoRoot };

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const version = readRepoVersion();
  writeMygoVersion(version);
  console.log(`mygo.json version synced to ${version}`);
}
