# CR: relaykit 迁移阶段 1（引入 relaykit module、types 拆分、本地补丁登记）

采样时间：2026-12-17
执行位置：独立 worktree `/Volumes/GLOWAY/code/new-api/relaykit-migration`，分支 `feat/relaykit-migration`
起点提交：`2eedb39c3`
依据：`docs/superpowers/specs/2026-09-30-relaykit-migration-design.md` 阶段 1（实施口径以 §7.1 为准）

## 结论

阶段 1 的三类动作全部完成，判据逐项满足：

1. relaykit 源码按钉点 `789c97019` 取得，作为独立 module 接入（根 `go.mod` 加 require + replace），两个 module 分别在 `GOWORK=off` 下构建与测试通过。
2. `types` 拆分：6 个文件迁入 `relaykit/types`，宿主保留 4 个；4 个本地专有 `ErrorCode` 与 2 个判定函数按 12.2 迁入 `relaykit/types`，不做宿主副本；宿主 269 个文件按符号逐个改写 import，`constant` 两文件按上游手法做别名转发。
3. `relaykit/VERSION` 已锚定钉点；`relaykit/LOCAL_PATCHES.md` 已建立，登记改动清单全部行（15 行 + A1–A6 + DeepSeek 例外），并逐条记录已落地项的真实落点与改动内容。

`relaykit/` 相对钉点的机械差异（`diff -rq` 口径）为 1 个新增文件、1 个改动文件、4 个新增测试文件，即 `VERSION`、`relaykit/relayconvert/kitutil/{mask,json}.go`、`relaykit/types/error.go` 与 3 个迁入测试。其余 relaykit 文件与钉点逐字节一致。

## 命令与结果

### 1. 引入 module

```
git archive 789c97019 relaykit | tar -x          # 提取 157 个文件、96 个非测试 .go
```

`relaykit/` 与钉点逐文件比对一致（`diff -rq` 仅下节列出的本地改动项不同）。根 `go.mod` 追加：

```
require (
    github.com/QuantumNous/new-api/relaykit v0.0.0
)

replace github.com/QuantumNous/new-api/relaykit => ./relaykit
```

### 2. kitutil 补齐

`relaykit/relayconvert/kitutil/mask.go` 整文件替换为宿主 `common/str.go` 的加强版实现
（11 个正则、`protectedResponsesEventNames`、`isAuthSchemeProseWord`、`net.ParseIP` 判定的
IPv6 打码、URL query 键排序），宿主侧 `common.MaskSensitiveInfo` 改为一行转发到 kitutil。
`relaykit/relayconvert/kitutil/json.go` 新增 `UnmarshalWithNumber`（`Decoder.UseNumber()`，
绕开无 UseNumber 能力的 `Codec` 接口）。

### 3. relaykit/types 合并

`relaykit/types/error.go` 以本地 755 行加固版为基线，逐项替换 `common.*` 为 `kitutil.*`
（MaskSensitiveInfo 10 处、UnmarshalWithNumber 1 处、Marshal 1 处、GetPointer 1 处、
DebugEnabled 1 处）。与钉点的差异是本地声明集合是上游的超集：机械比对 99 与 77 个顶层声明，
上游独有 0 个、本地独有 21 个。宿主 3 个错误相关测试迁入 `relaykit/types/`，
仅把 `common.RawMessage`/`common.Marshal` 改为 `json.RawMessage`/`kitutil.Marshal`。

### 4. 宿主侧改动

- 删除迁出的 9 个文件（`types/` 下 6 个非测试 + 3 个测试），宿主 `types/` 剩 4 个非测试文件。
- 269 个宿主文件改写 import：259 个只引用迁出符号（改指 `relaykit/types`），
  10 个同时引用保留符号（拆成 `hosttypes "…/new-api/types"` 与 `…/relaykit/types` 两个 import），
  其中 `relay/relay_task.go` 经编译核对其保留符号引用仅在注释里，回退为单 import，
  已计入「只引用迁出符号」一档。
- 逐文件核对：259 个纯迁出文件的 `git diff --unified=0` 中除 import 行外无任何改动行。
- `constant/endpoint_type.go`、`constant/finish_reason.go` 照抄上游别名转发（前者类型别名 +
  常量别名并新增 `EndpointTypeOpenAIAlphaSearch`，后者变量别名）。
- `common/json.go` 新增 `hostJSONCodec` 并在 `init()` 中 `kitutil.SetCodec(hostJSONCodec{})`，
  转发到宿主 `common.{Marshal,Unmarshal,DecodeJson,ValidJson}`（即 `encoding/json/v2` 加
  v1 兼容选项），上游同名接线用的是标准库，本地这是语义差异，已记入 LOCAL_PATCHES。
- `main.go` 接线 `kitutil.SetLogging` / `SetSystemErrorLogging` / `kitutil.Debug.Store(common.DebugEnabled)`。

### 5. 验证（本轮实跑）

宿主 module：

```
GOWORK=off go build ./...            # 退出码 0
GOWORK=off go test -count=1 ./...    # 退出码 0，70 个 ok、20 个 [no test files]、0 个 FAIL
```

relaykit module：

```
GOWORK=off go build ./...            # 退出码 0
GOWORK=off go vet ./...              # 退出码 0
GOWORK=off go test -count=1 ./...    # 退出码 0，10 个 ok、0 个 FAIL
GOWORK=off go test -count=1 -v ./types/   # 13 个顶层用例、58 个 RUN 计数全 PASS
```

其中 `relaykit/types` 13 个用例来自迁入的 3 个测试文件，覆盖标准错误词汇表、`type`/`code`
分离、上游大整数元数据保留、脱敏不泄漏与 cause 保留。

硬门禁反向验证：

```
# 注入探针：relaykit/types 下新增带构建约束的 zz_boundary_probe.go，import 宿主 common
GOWORK=off go test -count=1 ./relayconvert/ -run TestRelaykitBoundary   # 退出码 1
```

输出为断言失败并点名违规文件与 import（`types/zz_boundary_probe.go imports "…/common" —
forbidden inside future relaykit package types`），不是编译期报错。删除探针后同命令退出码 0。
第一次反向验证注入的是可编译路径上的非法 import，被 `go test` 以「no required module provides
package」拦下，属错误原因的失败，该次结果不计入门禁有效性证据。

文档门禁（设计稿引用检查）：

```
python3 scripts/relaykit-citation-check.py --ref 789c970199ea527e6a26e071915f4a4cd2c64178
```

退出码 0：`citations=87 ok=87 failed=0`，baseline `dbfbc096f` 152 全 ok，sha 47 全 ok，
裸引用 ok 67、unresolved 3（与设计稿第 43/47/52 轮记录一致）。不带 `--ref` 直接跑默认
`upstream/main` 会报 9 处失败——上游已漂移，属已知行为，不视为本轮回归。

## 边界与未覆盖

- 本机未跑 `-shuffle` 与 `-race`：CI 有独立 `shuffle-tests` 与 `race-tests` job，需推送分支后确认。
- 47 个三库语义用例因未配置 `NEW_API_TEST_MYSQL_DSN` / `NEW_API_TEST_POSTGRES_DSN` 而跳过，本轮未覆盖真实数据库差异。
- `relaykit/types` 的 3 个迁入测试只覆盖错误词汇表与脱敏语义；`dto`、媒体分派、schema 等能力仍在宿主，未到切换阶段（阶段 2/4），其行为未在本轮比对。
- relaykit 的协议转换逻辑本轮未接入任何宿主生产路径（阶段 4 才切换），因此无端到端行为对比可做。
- 未推送、未创建 PR；宿主 `types` 保留的 4 个文件与 relaykit 无符号重叠（9 个导出符号，与迁出文件零重名）。
