import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { writeFrontendReleaseMetadata } from './lib/metadata.mjs';

test('writeFrontendReleaseMetadata writes schema 1 metadata atomically', () => {
  const dir = mkdtempSync(join(tmpdir(), 'new-api-metadata-'));
  try {
    const path = writeFrontendReleaseMetadata({
      frontend: 'classic',
      distDir: dir,
      version: '1.2.1',
      buildCommit: 'abc123',
      buildDate: '2026-12-15T00:00:00Z',
    });
    assert.equal(path, join(dir, 'new-api-release.json'));
    assert.deepEqual(JSON.parse(readFileSync(path, 'utf8')), {
      schema: 1,
      app: 'new-api',
      frontend: 'classic',
      version: '1.2.1',
      build_commit: 'abc123',
      build_date: '2026-12-15T00:00:00Z',
    });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('writeFrontendReleaseMetadata rejects invalid fields and missing dist', () => {
  const dir = mkdtempSync(join(tmpdir(), 'new-api-metadata-'));
  try {
    assert.throws(
      () => writeFrontendReleaseMetadata({ frontend: 'other', distDir: dir, version: '1.2.1' }),
      /invalid frontend/,
    );
    assert.throws(
      () =>
        writeFrontendReleaseMetadata({
          frontend: 'classic',
          distDir: join(dir, 'missing'),
          version: '1.2.1',
        }),
      /missing dist directory/,
    );
    assert.throws(
      () =>
        writeFrontendReleaseMetadata({
          frontend: 'default',
          distDir: dir,
          version: '1.2.1 bad',
        }),
      /invalid version/,
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
