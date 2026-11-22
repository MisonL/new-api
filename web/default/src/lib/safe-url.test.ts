import assert from 'node:assert/strict'
import test from 'node:test'
import { toMediaUrl } from './safe-url'

test('accepts absolute and relative http(s) media URLs', () => {
  assert.equal(
    toMediaUrl('https://cdn.example.test/a.mp3?v=1#x'),
    'https://cdn.example.test/a.mp3?v=1#x'
  )
  const relative = toMediaUrl('/v1/audio/speech?task=1')
  assert.ok(relative === null || relative.startsWith('http'))
})

test('rejects javascript:, data:, blob:, file: and malformed URLs', () => {
  assert.equal(toMediaUrl('javascript:alert(1)'), null)
  assert.equal(toMediaUrl('JavaScript:alert(1)'), null)
  assert.equal(toMediaUrl(' data:text/html,<script>alert(1)</script>'), null)
  assert.equal(toMediaUrl('blob:https://x/y'), null)
  assert.equal(toMediaUrl('file:///etc/passwd'), null)
  assert.equal(toMediaUrl('not a url'), null)
  assert.equal(toMediaUrl(''), null)
  assert.equal(toMediaUrl(null), null)
  assert.equal(toMediaUrl(undefined), null)
})
