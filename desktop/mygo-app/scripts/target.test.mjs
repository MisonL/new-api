import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseTarget } from './lib/target.mjs';

test('parseTarget maps every supported target', () => {
  assert.deepEqual(parseTarget('darwin/arm64'), {
    target: 'darwin/arm64',
    goos: 'darwin',
    goarch: 'arm64',
    executable: false,
  });
  assert.equal(parseTarget('windows/arm64').executable, true);
  assert.equal(parseTarget('linux/amd64').goos, 'linux');
});

test('parseTarget rejects unknown and malformed targets', () => {
  assert.throws(() => parseTarget(''), /unsupported target/);
  assert.throws(() => parseTarget('darwin/386'), /unsupported target/);
  assert.throws(() => parseTarget('windows/amd64/extra'), /unsupported target/);
});
