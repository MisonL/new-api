import { QueryClient } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import test from 'node:test'
import {
  markSetupCompletedInStatusCache,
  shouldRedirectToSetup,
} from './setup-redirect'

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

test('markSetupCompletedInStatusCache 把缓存的 setup 置为 true 并保留其它字段', () => {
  const queryClient = new QueryClient()
  queryClient.setQueryData(['status'], {
    setup: false,
    system_name: 'New API',
  })

  markSetupCompletedInStatusCache(queryClient)

  assert.deepEqual(queryClient.getQueryData(['status']), {
    setup: true,
    system_name: 'New API',
  })
  assert.equal(
    shouldRedirectToSetup(
      queryClient.getQueryData(['status']) as { setup?: boolean },
      '/'
    ),
    false
  )
})

test('markSetupCompletedInStatusCache 在缓存为空时不凭空写数据', () => {
  const queryClient = new QueryClient()

  markSetupCompletedInStatusCache(queryClient)

  assert.equal(queryClient.getQueryData(['status']), undefined)
})
