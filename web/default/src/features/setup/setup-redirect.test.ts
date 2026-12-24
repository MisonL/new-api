import assert from 'node:assert/strict'
import test from 'node:test'
import { shouldRedirectToSetup } from './setup-redirect'

test('redirects to setup only when status reports an uninitialized instance outside /setup', () => {
  assert.equal(shouldRedirectToSetup({ setup: false }, '/'), true)
  assert.equal(shouldRedirectToSetup({ setup: false }, '/pricing'), true)
  assert.equal(shouldRedirectToSetup({ setup: false }, '/setup'), false)
  assert.equal(shouldRedirectToSetup({ setup: false }, '/setup/'), false)
  assert.equal(shouldRedirectToSetup({ setup: true }, '/'), false)
  assert.equal(shouldRedirectToSetup({}, '/'), false)
  assert.equal(shouldRedirectToSetup(null, '/'), false)
  assert.equal(shouldRedirectToSetup(undefined, '/'), false)
})
