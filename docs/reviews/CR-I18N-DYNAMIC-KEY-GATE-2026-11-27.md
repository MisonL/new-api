# CR-I18N-DYNAMIC-KEY-GATE-2026-11-27

采样时间：2026-11-27（+08），工作区 `dev`。范围：优化清单 P2-9
（web/default i18n 动态键漏检门禁）。含一次对既有认知的纠正（门禁主体
其实已存在）、14 个真实缺失键的补齐，以及一个 P2-8 classic 提交引入的
`test:node` 回归修复。

## 1. 现状核实（对 2026-11-14 审查结论的更正）

- 前提更正：`edd40d378`（2026-11-07）已引入 `web/scripts/i18nDefaultCoverageGate.mjs`
  并接入 CI（`.github/workflows/repo-gates.yml` 的 `i18n-gate` 作业，
  "web/default i18n coverage gate"）。它扫描 `src` 下 `t('...')` /
  `i18next.t('...')` 字面量键 × 6 语言，并校验 `static-keys.ts` 登记落在
  `en.json`。实测当前 `bun run i18n:coverage` exit 0（3806 字面量键、
  552 静态键）。"动态键完全无人检查"的说法已过时。
- 真缺口是绕过 `t(` 正则的间接形态：常量表 `labelKey: '...'` 与
  `*MESSAGES` 表值经运行时 `t(config.labelKey)` / `t(SUCCESS_MESSAGES.X)`
  渲染，静态扫描看不见。实测（`python`/`node` 脚本对 `src` 全量扫，
  排除 `*.test.*`）：
  - `labelKey` 65 个字面量值，其中 **9 个在全部 6 个语言文件都不存在**：
    `Greater than or equal` / `Less than` / `Overnight range` /
    `Greater than` / `Less than or equal`（`features/pricing/lib/billing-expr.ts`）、
    `Year`（`features/rankings/components/rankings-hero.tsx`，经 `t(p.labelKey)`
    渲染已读码确认）、`Auto Detect` / `Params (in body)` /
    `Header (Basic Auth)`（`features/system-settings/auth/custom-oauth/types.ts`）。
  - `*MESSAGES` 表：门禁口径（`[A-Z][A-Z0-9_]*MESSAGES[A-Z0-9_]*` 常量对象）
    扫出 80 个值，**5 个不在 en.json**，全部来自
    `features/users/lib/user-actions.ts` 的 `ACTION_MESSAGES`
    （`Record<ManageUserAction, string>`，带类型注解的写法在早期盘点里被
    漏计，是门禁新正则补上的）：`User enabled/disabled/deleted successfully`、
    `User promoted to admin successfully`、`User demoted to regular user successfully`。
    消费点 `t(getUserActionMessage(action))`（`data-table-row-actions.tsx`、
    `users-delete-dialog.tsx`）。
  - 合计 14 个真实缺失键，本轮全部补齐 6 语言。
- `t()` 模板串：非插值反引号 `t(\`a.b\`)` 全 `src` 实测 0 处；含 `${}`的
  40 处全是 API URL 模板（非 i18n）。扫描器仍支持无插值反引号（成本一行），
  含插值豁免。
- t 遮蔽陷阱：门禁对"局部函数实现的 t"无防护，若按"文件内出现 t 定义就
  整文件豁免"会误伤——`server-log-management.tsx:36` 的 `const t = props.t`
  是真实 i18n函数（生产实例，协调者复核指出）。改为按初始化器判定：只有
  箭头函数 / function 表达式 / `function t(...)` 才算遮蔽。
- classic 侧无同类缺口：无 `t()` 模板串；`labelKey` 23 个值全在 en.json；
  `t()` 字面量由 `i18nCoverageGate.mjs`（`i18next-cli status`）覆盖。本轮
  不动 classic i18n。

## 2. 落点

- `web/scripts/i18nDynamicKeys.mjs`（新）：纯函数、无 IO 的使用点扫描器。
  `collectUsages(files)` 返回 `{ literalT, labelKeys, messageValues }`
  三类 Map（键 -> 使用点）。规则：
  - 单/双引号允许转义（与既有 `KEY_CALL_PATTERN` 同源），另支持无插值反引号；
    含 `${}` 的反引号模板跳过，含 `${}` 的单/双引号串保留（i18next 占位符，
    如 `t('Remove ${{amount}}')`，实测 1 处）。
  - 遮蔽判定 `hasLocalTShadow`：箭头函数 / function 表达式 / `function t(`
    算遮蔽并跳过裸 `t(`；`props.t` / `useTranslation` 解构 / `i18n.t.bind` /
    `tiers[0]` 等别名不算遮蔽。`i18next.t(` 限定形式任何文件都计。
  - 注释行（`//`、`*`、`/*` 起始）不计，与既有门禁一致。
  - `labelKey` 用仓库专用字段名（AGENTS.md 3.1），词边界匹配；`MESSAGES`
    表名限定含大写 `MESSAGES`，排除 `*_VALUES` / `*_DEFAULT_VALUES` 等非
    翻译表；行式收集支持值另起一行（`MULTILINE:\n  '...'`）。
- `web/scripts/i18nDefaultCoverageGate.mjs`（改）：删除内联的 t() 收集循环，
  改调 `collectUsages`（单一事实源，t() 口径不再有两份）；新增第三段断言：
  `labelKeys` 与 `messageValues` 的每个键必须存在于 `en.json`。断言方向
  单向（键在 en 存在），不做未用键检测（那是完成度门禁职责）。
- `web/tests/defaultI18nDynamicKeys.test.mjs`（新）：`node --test` 夹具，
  9 用例覆盖识别规则；经 `web/classic` 的 `bun run test:node`
  （`node --test ../tests/*.test.mjs`）执行，CI `frontend-checks` 作业已
  接线该命令（`repo-gates.yml:148-150`），不新增 workflow 步骤。
- 6 个 locale 文件：14 键 × 6 语言补齐。locale JSON 用 raw-line 插入
  （不调 `JSON.stringify`整文件——会破坏 `footer.newapi.*` canary
  转义键；插入脚本对 canary 行做前后断言），值风格对齐相邻既有键。

## 3. 门禁执行位置与回归修复

- 断言主体在 `i18nDefaultCoverageGate.mjs`：CI `i18n-gate` 作业已跑
  （`repo-gates.yml:220-222`）；本地 `cd web/default && bun run i18n:coverage`。
- 夹具在 `web/tests/`：CI 经 `frontend-checks` 的 `bun run test:node` 跑；
  本地同命令。**未覆盖路径**：只跑 `bun run lint/build` 而不跑 `test:node`
  时，识别规则的夹具不在门槛里（但仓库真实缺失键仍会被 i18n:coverage 抓到）。
- P2-8 回归修复（`0aee702c9`）：P2-8 的 classic 提交给 `authRedirect.js`
  加了 `import './playgroundStorage'`，而 `authRedirect.js` 被
  `authRedirect.test.mjs` 用 node 直接加载、Node ESM 不补扩展名，
  `bun run test:node` 崩 `ERR_MODULE_NOT_FOUND`（176 中 1 fail）。P2-8 当时
  只跑了 `bun test` + `bun run build`，未跑 `test:node`，漏检。修法是给
  node 可达链（authRedirect -> playgroundStorage -> constants）补 `.js`
  后缀；不被 node 直接加载的 api/useHeaderBar/PersonalSetting 保持 bundler
  风格。

## 4. 验证记录（本机，2026-11-27）

| 命令 | 结果 |
| --- | --- |
| `node --test ../tests/defaultI18nDynamicKeys.test.mjs`（夹具） |9 pass / 0 fail；RED 先于实现成立（模块缺失 ERR_MODULE_NOT_FOUND） |
| 反向A：停用 labelKey 收集 | "t()+labelKey+MESSAGES"、"反引号模板"两条用例红 |
| 反向B：删 en.json 的 `Overnight range` | 门禁红，指向 `billing-expr.ts` |
| 反向C：停用 MESSAGES 收集 | "t()+labelKey+MESSAGES"用例红 |
| 反向D：遮蔽规则改恒 false / 恒 true | 恒 false→两条遮蔽用例红；恒 true→三条别名/字面量用例红（隔离副本 /tmp，未改交付代码） |
| `cd web/default && bun run i18n:coverage` | exit 0，3806 字面量键 × 6 语言、65 labelKey、80 MESSAGES 值均在 en.json、552 静态键登记 |
| `cd web/classic && bun run test:node` | 176 pass / 0 fail（含新增 9 夹具；P2-8 修复前为 175 pass / 1 fail） |
| locale JSON 合法性 × 6 + canary 键 | `node -e require(en.json)` 全通过；每文件 canary 转义键保留 1 行，脚本前后断言 |
| `cd web/default && bun test`（全量，改 locale 后） | 350 pass / 1 fail；纯超时（`usage-logs-routing.test.ts` 的 `localizes every Responses routing diagnostic...` 达 5000ms 上限），系统负载 load avg ~168。该文件单独重跑 20 pass / 0 fail（1.64s）；它断言的是固定的 routing 诊断键集合，与本轮补的 14 个 labelKey/MESSAGES 键无交集，判为高负载偶发 |
| `cd web/classic && bun run build:fast` | exit 0，built in 6m39s（扩展名改动打包链验证） |

## 5. 边界与未覆盖

- `label:` 字段名形态不纳入：414 个字面量、131 个不在 en.json，抽样多为
  非 i18n数据（语言名 `中文`/`Français`、协议形态 `OpenAI (/v1/chat/completions)`、
  演示值），逐点判定 `t` 消费关系误伤面不可控。按协调者决定只报数不修。
- 含 `${}` 插值的模板串键静态不可判定，豁免，已在门禁输出显式声明。
- 间接键只断言 en.json 存在（fallbackLng）；非 en 语言缺这些键属"未翻译"，
  归 `i18nTranslationCompletenessGate.mjs`，本轮 14 键已同步补 6 语言。
- 未在真实浏览器验证补入键的界面渲染；未跑 default 的 `bun run build`
  （改动为 `web/scripts` 与 locale JSON，不涉 default `src` 的 TS/TSX，
  t() 键集合语义由 i18n:coverage 覆盖）。
- 生产未部署；新键的实际译文由母语者复核前视为初稿（值风格已对齐相邻键）。
