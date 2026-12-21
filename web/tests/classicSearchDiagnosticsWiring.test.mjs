import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const readSource = (path) => readFileSync(new URL(path, import.meta.url), 'utf8')

// 禁用勾选的事件解析曾内联在组件里（readCheckboxChecked + 展开选择表）。
// 逻辑抽到 applyDisableSelection 后，若组件改回绕过 helper，helper 单测仍绿
// 而接线悄悄丢失。classic 测试栈没有 jsdom/@testing-library，用源码契约钉住
// 调用点（先例：defaultLayoutContracts.test.mjs）。
test('classic engine diagnostics wires the checkbox to applyDisableSelection', () => {
  const source = readSource(
    '../classic/src/pages/Setting/Operation/SearchEngineDiagnostics.jsx'
  )

  assert.match(
    source,
    /import\s*\{[^}]*applyDisableSelection[^}]*\}\s*from\s*'\.\.\/\.\.\/\.\.\/helpers\/searchSettings\.js'/,
    'the page must import applyDisableSelection from the settings helper'
  )
  assert.match(
    source,
    /onChange=\{\(eventOrValue\) =>\s*setDisableSelection\(\(previous\) =>\s*applyDisableSelection\(previous, entry\.engine, eventOrValue\),?\s*\)\s*\}/,
    'onChange must delegate to applyDisableSelection(previous, entry.engine, eventOrValue)'
  )
  assert.doesNotMatch(
    source,
    /readCheckboxChecked/,
    'the page must not parse the checkbox event inline again'
  )
})
