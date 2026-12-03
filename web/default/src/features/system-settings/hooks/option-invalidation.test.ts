import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { invalidatedQueryKeys } from './option-invalidation'

function has(keys: string[][], target: [string]): boolean {
  return keys.some((k) => k.length === target.length && k[0] === target[0])
}

describe('invalidatedQueryKeys', () => {
  test('refreshes the notice query when the notice is saved', () => {
    // 公告横幅由独立的 /api/notice 提供，不在 /api/status 里：只失效 status
    // 时铃铛的水位最长 5 分钟不变。
    assert.ok(has(invalidatedQueryKeys('Notice'), ['notice']))
  })

  test('refreshes status for settings the UI reads from /api/status', () => {
    for (const key of [
      'Price',
      'checkin_setting.enabled',
      'passkey.enabled',
      'RegisterEnabled',
      'EmailVerificationEnabled',
      'TurnstileCheckEnabled',
      'SelfUseModeEnabled',
      'DemoSiteEnabled',
      'legal.user_agreement',
      'legal.privacy_policy',
      'perf_metrics_setting.enabled',
    ]) {
      assert.ok(
        has(invalidatedQueryKeys(key), ['status']),
        `${key} 必须失效 status`
      )
    }
  })

  test('refreshes pricing for ratio and billing keys', () => {
    assert.ok(has(invalidatedQueryKeys('ModelRatio'), ['pricing']))
    assert.ok(has(invalidatedQueryKeys('ImageRatio'), ['pricing']))
    assert.ok(
      has(invalidatedQueryKeys('billing_setting.currency'), ['pricing'])
    )
  })

  test('refreshes the key-form group lists for group keys', () => {
    const keys = invalidatedQueryKeys('GroupRatio')
    assert.ok(has(keys, ['user-groups']))
    assert.ok(has(keys, ['user-self-groups']))
  })

  test('returns nothing for an unrelated key', () => {
    assert.deepEqual(invalidatedQueryKeys('SomeUnrelatedOption'), [])
  })
})
