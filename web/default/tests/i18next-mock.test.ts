import { expect, test } from 'bun:test'
import * as i18nextActual from 'i18next'

import { i18nextMock } from './i18next-mock'

// react-i18next 从 'i18next' 取具名导出（useTranslation.js 用 keyFromSelector），
// 所以测试里的 i18next mock 必须保留真实命名导出，否则后加载的文件会在链接期报错。
// 本用例钉住这一点：真实模块的每个具名导出都必须在 mock 结果里存在。
test('i18nextMock 保留真实命名导出，只替换 default.t', () => {
  const mocked = i18nextMock((key: string) => `translated:${key}`)()
  const realNames = Object.keys(i18nextActual).filter((name) => name !== 'default')
  expect(realNames.length > 0).toBe(true)
  for (const name of realNames) {
    expect(name in mocked).toBe(true)
  }
  expect(mocked.default.t('session_expired')).toBe('translated:session_expired')
})
