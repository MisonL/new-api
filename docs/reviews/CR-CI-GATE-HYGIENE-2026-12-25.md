# CI 门禁与依赖卫生复核（2026-12-25）

对象：`MisonL/new-api` 远端仓库状态（`gh` 只读查询）+ 本地 `dev`（`49011eeb3`）。
本轮只改本地分支 `MisonL/ci-gate-hygiene`，未 push、未改仓库设置、未动生产。

## 1 发现（均为本轮实测）

### 1.1 PR Check 门禁自 2026-12-14 起全部 startup_failure

`gh run list --workflow .github/workflows/pr-check.yml -L 60`：52 条运行中 41 条
`startup_failure`、11 条 success。最后一次成功是 **2026-07-09**，2026-12-14 起每一次
都失败，`gh run view <id> --log` 报 `log not found`（job 根本没起来，没有日志）。
期间 `0cc506b53`、`1d746e3fa`（2026-12-16，anti-slop 升到 v0.4.0）两次尝试未修复。

已排除的猜测：
- 动作仓库/固定 SHA 存在：`git ls-remote --tags https://github.com/peakoss/anti-slop`
  有 `v0.4.0 = 5de8894f2b5a196bd261fd7a4cdd275218c0284e`，与 workflow 钉的一致。
- 动作运行时不旧：其 `action.yaml` 声明 `using: node24`、`close-pr` 输入存在。
- 不是仓库动作白名单：`gh api repos/MisonL/new-api/actions/permissions` 为
  `allowed_actions: all`。
- workflow 文件本身无 TAB、可被 YAML 解析（`ruby -ryaml` 校验通过）。
- 不是分支保护要求的 check 名（main/dev 都没有 branch protection，见 §3）。

根因仍未定位（需要 Actions 页面上的 run 级错误文案，API 拿不到）。因此本轮不再让它
决定 PR 能否合。

**2026-12-25 追加：根因查实，是 `pull_request_target` 这个触发方式，与 anti-slop 无关。**
在 PR #44 上做对照实验，同一提交 `009e50fc4`、同一时刻：

| run | workflow | 触发 | jobs 数 | 结论 |
| --- | --- | --- | --- | --- |
| 51767805113 | Repo Gates | `pull_request` | 8 | 正常执行（仅 frontend-checks 因依赖告警红） |
| 51767805091 | PR Check（已含新 `baseline` job） | `pull_request_target` | 0 | startup_failure，无日志 |

新加的 `baseline` 是纯 bash + `gh api`，不调任何第三方动作，照样起不了 job——排除掉
了「anti-slop 动作本身坏了」这条。把触发换成 `pull_request`（`4512b167e`）后，
run 51774082647 两个 job 都起来了：`anti-slop` **success**、`baseline` 按预期执行。
也就是说 anti-slop 一直是好的，12-14 起死掉的是整条 `pull_request_target` 通道；
本仓 PR 全部来自同仓分支（`MisonL/*`、`dependabot/*`），不需要 `pull_request_target`
才有的「受信任上下文访问 fork 代码」能力，改用 `pull_request` 既不执行不受信任代码，
也让门禁真正生效。

`baseline` 第一次跑就逮到 PR #44 自己改了 130 个文件（超限 60）——追下去发现这是**门禁
自身的缺陷**，不是我的 PR 真超限：`pulls API` 的 `changed_files` 依赖 GitHub 在建 PR 时
冻结的 `base.sha`（PR #44 停在 `cf7f75b37`），base 分支前移后它不重算，于是把 base 落后
的 49 个提交全算进 diff；本地 `git diff --name-only origin/dev...HEAD` 是 13 个文件，
`gh api compare/dev...<head>` 也返回 13。修法是不信 `changed_files`，改按当前 base 分支
自己比（`compare/${BASE_REF}...${HEAD_SHA}` 的 `.files | length`），并在拿不到清单时
降级为 warning 而不是判红。关闭再重开 PR 不会刷新这个缓存值，别把它当补救手段。

### 1.2 前端 Dependabot 生态配错，静默失效

`.github/dependabot.yml:34`、`:50` 给 `/web/default`、`/web/classic` 配的是
`package-ecosystem: npm`，但仓里只有文本锁 `web/classic/bun.lock`、
`web/default/bun.lock`（`git ls-files` 确认无 package-lock.json / yarn.lock /
pnpm-lock.yaml）。2026-12-20 两条 `npm_and_yarn in /web/classic|/web/default - Update
#…` 都是 `failure`，日志原文：`misconfigured_tooling` / `tool-name: Bun` /
`This project has a bun.lock file but no package-lock.json, yarn.lock or pnpm-lock.yaml`。

当前 `dependabot/alerts?state=open` 为 0，所以没暴露；一旦前端有 CVE，这个仓既升不
上、也开不出 PR。GitHub 官方文档（supported-ecosystems-and-repositories）要求这类
仓库用 `package-ecosystem: bun`，条件为 Bun >= 1.1.39 且使用文本 `bun.lock`（不支持
`bun.lockb`）；本仓 `.bun-version` 为 1.4.5，满足。

### 1.3 CodeQL 6 条未关闭告警，5 条 high，但落点都是噪声

`gh api repos/MisonL/new-api/code-scanning/alerts?state=open`（共 60 条历史，全部
2026-12-18 13:55 创建）：

| # | 级别 | 规则 | 落点 |
| --- | --- | --- | --- |
| 59 | high | js/xss-through-dom | service/search/testdata/fetch/fixtures/baidu-serp-live.html:11133 |
| 58 | high | js/xss-through-dom | 同上 |
| 57 | high | js/xss-through-dom | 同上 |
| 56 | high | js/xss-through-dom | 同文件:6841 |
| 55 | medium | js/prototype-pollution-utility | 同文件:11133 |
| 60 | high | go/allocation-size-overflow | setting/operation_setting/tools.go:117 |

- #55–#59：抓下来的百度 SERP 夹具（`testdata` 数据文件）被当源码分析，不是产品代码。
- #60：`make(map[string]float64, len(a)+len(b)+len(c))`。三个 `len` 相加在 32 位平台
  可溢出为负、`make` 负数会 panic；但两个输入是内置常量表，现实不可达。按「先夹紧
  再交给 make」修掉，不依赖关闭告警（见 §2.2）。

另：仓库里没有任何 CodeQL workflow，`code-scanning/codeql/default-setup` 返回 404，
这 6 条告警的来源（何时启用的默认设置、谁触发的分析）未能从 API 确认。默认设置的
自定义配置文件**不会**自动读 `.github/codeql/codeql-config.yml`，要经仓库属性
`github-codeql-config-file` 指向，所以「加个 paths-ignore 文件」这条路在本仓不成立。

### 1.4 其它状态

- `dev` 领先 `origin/dev` 49 个提交（`origin/dev` 头为 `cf7f75b37`，2026-12-21
  18:33），即 12-19..12-24 的活从未经远端 CI；最近一次 Repo Gates 是 2026-12-21
  10:33 对已推送的 dev，14/14 success。
- 6 个 Dependabot PR 自 12-20 挂着（#35–#40，基线是 12-21 的 `origin/dev`）。
- 生产容器：`ghcr.io/misonl/new-api:v1.3.0@sha256:8f7468b1…`，`--build-info` 为
  `commit=26a29f381`（2026-12-18 构建，12-20 启动，restarts=0）。
- `main` 与 `dev` 已分叉（`main...dev` 117/235，`origin/main...dev` 124/85，
  `git cherry dev origin/main` 有 110 条非 merge 提交在 dev 找不到 patch-id 等价物），
  但内容上 main 没有 dev 缺的东西：`git diff --diff-filter=A --name-only dev
  origin/main` 为 0 个文件，抽样的 main-only 符号
  （`hasResponsesRoutingPreflightSkip`、`terminalRelayErrorAfterChannelExhaustion`、
  `promptTokenLimitExhaustedError`、`AllowMissingCodexDynamicRequestHeaders`）在 dev
  全部存在。判定为 main 落后，不是丢失修复。
- `.gitignore:29` 裸 `plans` 规则把 `docs/superpowers/plans/` 下 6 份实施计划吞掉
  （`git ls-files docs/superpowers/plans` 计数 0），而 `docs/superpowers/specs/` 是
  入库的。

### 1.5 audit 修好后解封的下一层：web/default 单测跨文件 mock 泄漏（2026-12-27）

- dev 在 `49011eeb3` 的 Repo Gates（run 51775779698）只红在
  `web/default audit (production)`，其后步骤全部 skipped，`web/default unit tests`
  在 CI 上从没跑到过。PR #45 合入后（run 51961381204、52044366448）audit 通过、
  单测转红：
  `SyntaxError: Export named 'keyFromSelector' not found in module .../node_modules/i18next/dist/esm/i18next.js`。
- 机制：6 个测试文件（`api-get-dedup`、`api-session-expired`、
  `api-session-expired-redirect`、`error-toast-dedup`、`handle-server-error`、
  `readonly-guard`）用 `mock.module('i18next', () => ({ default: { t } }))` 只给
  default。bun 的 `mock.module` 对整个测试进程生效，而
  `react-i18next/dist/es/useTranslation.js:3` 有
  `import { keyFromSelector } from 'i18next'`（真实
  `i18next/dist/esm/i18next.js:2310` 才导出它）。于是 mock 生效之后第一次解析
  react-i18next 的测试文件在链接期就炸：CI 里炸的是
  `tests/channel-header-profile-strategy.test.ts` 的加载，报错挂在
  `tests/error-toast-dedup.test.ts` 组后面。
- 本地没红的解释：bun 分配测试文件顺序在 CI 与本地不同。修复前用
  `bun test --randomize --seed=N` 跑 5 个种子，seed 1、4 复现该错误，2、3、5
  全绿；修复后同样 5 个种子 0 复现。本地全局 bun 是 1.4.4，仓库 `.bun-version`
  钉 1.4.5，复现与验证都用 1.4.5 的临时二进制（未改全局）。

## 2 本轮改动

### 2.1 Dependabot 生态（`6814bc1e6`）

`/web/default`、`/web/classic` 两处 `npm` → `bun`，并写明依据（`bun.lock` 文本锁、
`.bun-version` 1.4.5）。YAML 经 `ruby -ryaml` 解析，6 条 updates 生态为
gomod×2 / bun×2 / github-actions / docker。

### 2.2 价格索引容量夹紧（`7d2c487e9`）

`buildToolPriceIndex` 的容量参数改为 `toolPriceIndexCapacity(len…, len…, len…)`：
逐个累加、负数按 0、超上限 `1<<16` 夹到上限。测试：
- `TestToolPriceIndexCapacityBounded`：现实规模精确、`math.MaxInt` 溢出形状夹到上限、
  负数按 0。
- `TestBuildToolPriceIndexWiringUsesBoundedCapacity`：源码文本守卫，钉住调用点走
  夹紧函数、且 `make(map[string]float64, len(...)+len(` 形态不再出现。反向注入（调用
  点改回裸加法）→ 该用例 exit 1 变红；还原后逐字节一致，包内测试全绿。

### 2.3 PR Check 拆成基线 + 观察位（`6e2f50d4b`）

- 新增 `baseline` job：只读 PR 元数据（不检出 PR 代码），校验 Conventional Commits
  标题、描述 ≥ 80 字节、改动文件数 ≤ 60。失败即红、日志可读、不依赖第三方动作。
- `anti-slop` 改 `continue-on-error: true`、`close-pr: false`，`permissions` 收成
  只读（原配置给了 `issues: write` + `pull-requests: write` 且 `close-pr: true`，
  等于第三方动作有权直接关本仓 PR）。根因查清后再决定是否恢复门禁语义。
- 标题正则本地自测：`fix(ci): …`、`chore(deps): bump x`、`feat(claude)!: …` 通过；
  `更新依赖`、`feat:` 拒绝。

### 2.4 `.gitignore` 与实施计划（`469ce53bb`）

裸 `plans` → `/plans/`；6 份计划从主检出按 sha256 校验一致后复制入库
（8039f04886ec / c7e4d6e412f7 / 85552007e159 / eb2d264a1700 / b458af9210c3 /
c3f9539e3f0c）。合并后主检出里同名未跟踪文件会挡住 checkout，按 sha256 确认一致后
删本地副本即可。

### 2.5 统一 i18next 测试 mock（`fix/default-i18next-mock-named-exports`）

新增 `web/default/tests/i18next-mock.ts`：`i18nextMock(t)` 返回
`() => ({ ...真实 i18next 命名空间, default: { t } })`，§1.5 那 6 个文件改用它，
不再各写一份只给 default 的部分 mock。新增 `web/default/tests/i18next-mock.test.ts`
钉住「真实模块的每个具名导出都必须出现在 mock 结果里」；变异注入：把 helper 退回
`{ default: { t } }` → 该用例转红（0 pass），还原后转绿。

## 3 需要人来做（本轮未做，也不该由代码提交代劳）

1. **仓库设置**：`main`、`dev` 都没有 branch protection——「主分支只接受 PR 合并」
   目前只是约定。是否加保护、要哪些 required checks 需用户拍板（`baseline` 上线并
   在 PR 上跑绿之后再配）。
2. **CodeQL 告警**：关闭 #55–#59（理由 `not_in_code` / used in tests：testdata 夹具）
   与 #60（已由 §2.2 修掉，等下一次分析自动关或手动标 fixed）。这两步需要
   `security-events: write`，本轮未用 API 改安全告警状态。
3. **CodeQL 来源**：默认设置 API 404 且无 workflow——要确认是不是被谁在 UI 上开了
   默认设置后没留下痕迹，还是旧的一次性分析。
4. **~~PR Check 根因~~** 已查实并修掉（触发方式 `pull_request_target` → `pull_request`，
   见 §1.1 追加）。剩下的观察项是：anti-slop 在 `pull_request` 下是否仍需要写权限才能
   做「打标签 / 评论 / 关 PR」——本轮把 `permissions` 收成只读且 `close-pr: false`，
   若要让这些动作真正生效需单独评审后再放开写权限。
5. **推送与发布**：本地 dev 49 个提交未 push；生产仍 v1.3.0（`26a29f381`）；6 个
   Dependabot PR 待处理。推送 dev、发 v1.3.1、合 relaykit 的排期见
   `CR-RELAYKIT-MERGE-READINESS-2026-12-23.md`。
6. **生产凭据**：见 `CR-PROD-ANOMALY-RECHECK-2026-12-23.md` 的轮换建议，未动。

## 4 验证

```
go test -count=1 ./setting/operation_setting/                   exit 0
gofmt -l setting/operation_setting/                             无输出
ruby -ryaml 解析 .github/dependabot.yml / pr-check.yml           均通过
标题正则 6 例自测                                                 4 通过 2 拒绝（符合预期）
反向注入：tools.go 调用点改回裸加法                                exit 1（wiring 用例红）
还原后 diff -q 与备份一致 + 包内测试                               exit 0

# 2026-12-27，bun 1.4.5 临时二进制，web/default
修复前 bun test --randomize --seed=1..5                            seed 1、4 报 keyFromSelector，2/3/5 绿
修复后 bun test --randomize --seed=1..5                            5 个种子全绿（370 pass / 0 fail）
bun run format:check                                               exit 0
bun run lint                                                       exit 0
bun run typecheck                                                  exit 0
bun run test                                                       exit 0（370 pass / 0 fail / 1142 expect）
helper 退回部分 mock 的变异                                         i18next-mock.test.ts 转红（0 pass），还原转绿
```
