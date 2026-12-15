import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  frontendHasUncommittedChanges,
  frontendWasBuiltDirty,
  markFrontendDirtyState,
  shouldBuildEmbeddedWebDist,
  targetFromArgs,
} from './prepare-sidecar.mjs';

test('targetFromArgs rejects missing or empty --target values', () => {
  assert.throws(() => targetFromArgs(['--target']), /--target requires a value/);
  assert.throws(() => targetFromArgs(['--target=']), /--target requires a value/);
  assert.throws(() => targetFromArgs(['--target', '--other']), /--target requires a value/);
});

test('targetFromArgs parses explicit targets', () => {
  assert.equal(targetFromArgs(['--target=linux/amd64']).target, 'linux/amd64');
  assert.equal(targetFromArgs(['--target', 'windows/arm64']).target, 'windows/arm64');
});

test('shouldBuildEmbeddedWebDist rebuilds dirty or mismatched frontends', () => {
  const dir = mkdtempSync(join(tmpdir(), 'new-api-web-dist-'));
  try {
    const distDir = join(dir, 'dist');
    mkdirSync(distDir);
    writeFileSync(join(distDir, 'index.html'), '<html></html>\n');
    writeFileSync(
      join(distDir, 'new-api-release.json'),
      JSON.stringify({ app: 'new-api', frontend: 'default', version: '1.2.1', build_commit: 'abc' }),
    );
    assert.equal(shouldBuildEmbeddedWebDist('default', distDir, '1.2.1', 'abc', false), false);
    assert.equal(shouldBuildEmbeddedWebDist('default', distDir, '1.2.1', 'abc', true), true);
    assert.equal(shouldBuildEmbeddedWebDist('default', distDir, '1.2.2', 'abc', false), true);
    assert.equal(shouldBuildEmbeddedWebDist('default', distDir, '1.2.1', 'def', false), true);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('frontendHasUncommittedChanges detects tracked edits and untracked files', () => {
  const repo = mkdtempSync(join(tmpdir(), 'new-api-front-cache-'));
  try {
    execFileSync('git', ['init', '-q', repo]);
    const front = join(repo, 'web', 'default');
    mkdirSync(front, { recursive: true });
    writeFileSync(join(front, 'a.txt'), 'one\n');
    execFileSync('git', ['-C', repo, 'add', '.']);
    execFileSync(
      'git',
      ['-C', repo, '-c', 'user.email=test@example.com', '-c', 'user.name=Test', 'commit', '-q', '-m', 'init'],
    );

    assert.equal(frontendHasUncommittedChanges(front, repo), false);
    writeFileSync(join(front, 'new.txt'), 'untracked\n');
    assert.equal(frontendHasUncommittedChanges(front, repo), true);
    rmSync(join(front, 'new.txt'));
    writeFileSync(join(front, 'a.txt'), 'changed\n');
    assert.equal(frontendHasUncommittedChanges(front, repo), true);
  } finally {
    rmSync(repo, { recursive: true, force: true });
  }
});

test('dirty frontend marker forces one more rebuild after source is cleaned', () => {
  const root = mkdtempSync(join(tmpdir(), 'new-api-dirty-marker-'));
  try {
    markFrontendDirtyState('default', true, root);
    assert.equal(frontendWasBuiltDirty('default', root), true);
    assert.equal(frontendWasBuiltDirty('classic', root), false);
    markFrontendDirtyState('default', false, root);
    assert.equal(frontendWasBuiltDirty('default', root), false);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
