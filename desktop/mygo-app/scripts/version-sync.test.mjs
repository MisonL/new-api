import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { readMygoVersion, readRawRepoVersion, readRepoVersion, writeMygoVersion } from './sync-version.mjs';

function fixture(version, mygoVersion) {
  const root = mkdtempSync(join(tmpdir(), 'new-api-version-sync-'));
  mkdirSync(join(root, 'desktop', 'mygo-app'), { recursive: true });
  writeFileSync(join(root, 'VERSION'), `${version}\n`, 'utf8');
  writeFileSync(
    join(root, 'desktop', 'mygo-app', 'mygo.json'),
    `${JSON.stringify({ name: 'New API Desktop', version: mygoVersion }, null, 2)}\n`,
    'utf8',
  );
  return root;
}

test('readRepoVersion strips a leading v and validates semver', () => {
  const root = fixture('v1.2.1', '1.2.0');
  try {
    assert.equal(readRepoVersion(root), '1.2.1');
    assert.equal(readRawRepoVersion(root), 'v1.2.1');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }

  const invalid = fixture('not-a-version', '1.2.0');
  try {
    assert.throws(() => readRepoVersion(invalid), /not a semver/);
  } finally {
    rmSync(invalid, { recursive: true, force: true });
  }
});

test('writeMygoVersion updates only the version field', () => {
  const root = fixture('1.2.1', '1.2.0');
  try {
    assert.equal(readMygoVersion(join(root, 'desktop', 'mygo-app')), '1.2.0');
    writeMygoVersion('1.2.1', join(root, 'desktop', 'mygo-app'));
    assert.equal(readMygoVersion(join(root, 'desktop', 'mygo-app')), '1.2.1');
    const payload = JSON.parse(readFileSync(join(root, 'desktop', 'mygo-app', 'mygo.json'), 'utf8'));
    assert.equal(payload.name, 'New API Desktop');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
