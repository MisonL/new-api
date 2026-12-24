import assert from 'node:assert/strict'
import test from 'node:test'
import {
  createLocaleLoader,
  extractTranslationBundle,
  type TranslationBundle,
} from './locale-loaders'

test('extractTranslationBundle 取出嵌套 translation、default 包装与扁平结构', () => {
  const nested = { translation: { Hello: '你好' } }
  assert.deepEqual(extractTranslationBundle(nested), { Hello: '你好' })
  assert.deepEqual(extractTranslationBundle({ default: nested }), {
    Hello: '你好',
  })
  assert.deepEqual(extractTranslationBundle({ Hello: 'hi' }), {
    Hello: 'hi',
  })
  assert.deepEqual(extractTranslationBundle(null), {})
})

test('ensure 按语言代码加载语言包并只加载一次', () => {
  const calls: string[] = []
  const added: Array<[string, TranslationBundle]> = []
  const loader = createLocaleLoader({
    loaders: {
      zh: () => {
        calls.push('zh')
        return Promise.resolve({ translation: { 首页: 'Home' } })
      },
      fr: () => {
        calls.push('fr')
        return Promise.resolve({ translation: { Home: 'Accueil' } })
      },
    },
    addResources: (code, bundle) => {
      added.push([code, bundle])
    },
  })

  return loader.ensure('zh-CN').then(() => {
    assert.deepEqual(calls, ['zh'])
    assert.deepEqual(added, [['zh', { 首页: 'Home' }]])
    assert.equal(loader.isLoaded('zh'), true)

    return loader.ensure('zh').then(() => {
      assert.deepEqual(calls, ['zh'], '已加载的语言不应重复请求')
      assert.equal(added.length, 1)

      // 并发请求同一语言也只应发一次动态 import
      return Promise.all([loader.ensure('fr'), loader.ensure('fr-CN')]).then(
        () => {
          assert.deepEqual(calls, ['zh', 'fr'])
        }
      )
    })
  })
})

test('自定义 resolveCode 决定要加载的语言包（如带地区后缀的语言）', async () => {
  const calls: string[] = []
  const loader = createLocaleLoader({
    loaders: {
      'zh-TW': () => {
        calls.push('zh-TW')
        return Promise.resolve({ translation: { 首頁: 'Home' } })
      },
    },
    addResources: () => {},
    resolveCode: (lng) => (lng === 'zh-TW' ? 'zh-TW' : undefined),
  })

  await loader.ensure('zh-CN')
  assert.deepEqual(calls, [], '解析不出的语言不加载')

  await loader.ensure('zh-TW')
  assert.deepEqual(calls, ['zh-TW'])
})

test('ensure 对未知语言不加载；加载失败上报且不记为已加载', async () => {
  let zhAttempts = 0
  const errors: Array<[string, unknown]> = []
  const loader = createLocaleLoader({
    loaders: {
      zh: () => {
        zhAttempts += 1
        if (zhAttempts === 1) return Promise.reject(new Error('404'))
        return Promise.resolve({ translation: { 首页: 'Home' } })
      },
    },
    addResources: () => {},
    onError: (code, error) => {
      errors.push([code, error])
    },
  })

  await loader.ensure('en')
  assert.equal(loader.isLoaded('en'), false)

  await loader.ensure('zh')
  assert.equal(errors.length, 1, '加载失败必须留下记录')
  assert.equal(loader.isLoaded('zh'), false, '失败的语言包不能记为已加载')

  await loader.ensure('zh')
  assert.equal(zhAttempts, 2, '下次切换应能重试')
  assert.equal(loader.isLoaded('zh'), true)
})
