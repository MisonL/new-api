# CR-PROTOCOL-PATH-EVALUATION-2026-11-27

采样时间：2026-11-27（+08），工作区 `dev`（HEAD `c691c652f`），生产容器
`new-api`（commit `4527d7666-litefix2`，构建日期 2026-09-08）。范围：优化清单
P3-10「逐模型协议路径评估」。性质：纯评估，**未修改任何代码或部署文件**。
方法：静态读码（file:line）+ 生产库与容器日志只读查询。

## 1. 结论摘要

1. 入站协议由 URL 唯一决定（`/v1/messages` / `/v1/chat/completions` /
   `/v1/responses` / `/v1beta/models/*path` / `/v1/rerank` 等），模型名不参与
   决定入站协议。
2. 上游协议由被选中渠道的 `type` 唯一决定（渠道类型 -> APIType -> adaptor）。
   模型名只决定「候选渠道集合」：选渠只看分组 + 模型能力，
   按 priority 降序分层、层内按权重随机；重试逐层下降优先级
   （`model/channel_cache.go:583-618`）。
3. 选渠阶段**没有按端点能力过滤渠道**。唯一的候选预检
   （`controller/relay.go:1280-1330` -> `shouldSkipChannelForResponsesToChatCompatibility`
   `controller/relay.go:1440`）只在「配置了 responses<->chat 转换规则」时生效；
   生产该策略关闭（见 §4），因此预检实际不触发。
4. 结果：同一模型若同时由 OpenAI 协议渠道与 Anthropic 协议渠道承载，
   请求会按优先级进入其中一类渠道，与客户端使用的端点无关；当渠道协议
   不支持该端点时，请求在转换阶段失败且带 SkipRetry（不回退到
   「协议兼容但优先级更低」的渠道）。
5. 生产实况（只读实测）：7 天内 2032 次 `/v1/responses` 请求在
   Anthropic 协议渠道上失败（该组合 100% 失败），未产生计费；
   存在可复现的同类静态缺口（embeddings/rerank/图像/音频/Gemini 原生入口）
   与一处 rerank 空 body 缺陷。是否立项修复由协调者决定（§8）。

## 2. 协议路径矩阵（入站 x 渠道类型）

入站路由固定：`router/relay-router.go:96-158`（messages 96-103、
chat 104-110、responses 111-117、compact 118-121、images 122-130、
embeddings 131-135、audio 136-146、rerank 147-151、Gemini 152-159）；
`RelayMode` 同样由路径推导（`relay/constant/relay_mode.go:59`）。

| 入站端点 | OpenAI 协议渠道（type 1/Azure/兼容类） | Anthropic 协议渠道（type 14） |
| --- | --- | --- |
| `/v1/messages` | 转 OpenAI chat，上游固定 `/v1/chat/completions`（`relay/channel/openai/adaptor.go:54,507-511`） | 直通，上游 `<base>/v1/messages`（`relay/channel/claude/adaptor.go:28,46-60`） |
| `/v1/chat/completions`、`/v1/completions`、`/v1/moderations` | 直通/参数整形，上游同路径（`relay/channel/openai/adaptor.go:643,512`） | 转 Claude Messages（`relay/channel/claude/adaptor.go:98-103`） |
| `/v1/responses`、`/v1/responses/compact` | 上游 `/v1/responses`（Azure 特判 `adaptor.go:460-480`） | **不支持**：`ConvertOpenAIResponsesRequest` 返回 `ErrProtocolConversionUnsupported`（`relay/channel/claude/adaptor.go:114-116`） |
| `/v1/embeddings` | 直通（`relay/channel/openai/adaptor.go:773`） | **不支持**：`errors.New("not implemented")`（`claude/adaptor.go:109-112`） |
| `/v1/rerank` | 直通请求体（`openai/adaptor.go:769-771`） | **返回 nil, nil**（`claude/adaptor.go:105-107`），下游 `common.Marshal(nil)` 得 `null` 作为请求体（`relay/rerank_handler.go:54-62`），POST 到 `<base>/v1/messages` |
| `/v1/images/*`、`/v1/audio/*` | 支持（openai adaptor） | **不支持**：`claude/adaptor.go:33-41` |
| `/v1beta/models/*path`（Gemini 原生） | 转 Gemini->OpenAI chat（`openai/adaptor.go:45-51`） | **不支持**：`claude/adaptor.go:23-26` |
| `/v1/realtime`（WS） | 支持 | 不适用（生产未出现） |

另有两条「配置驱动」的跨协议桥，默认关闭、生产未启用：

- chat -> responses：`relay/compatible_handler.go:107-129`，
  Claude 入站版本 `relay/claude_handler.go:135-150`；
  规则匹配 `service/openaicompat/policy.go:112-152`。
- responses -> chat：`relay/responses_handler.go:275-299`；
  在 opaque 加密内容、压缩、透传等情况下显式拒绝转换
  （`service/openai_chat_responses_compat.go:79-137`）。
- 默认值关闭：`setting/model_setting/global.go:144-158`
  （`ChatCompletionsToResponsesPolicy{Enabled:false}`）。

## 3. 分派层与可能的「非预期路径」

A. 入站 -> RelayFormat/RelayMode：路径固定（§2）。
B. 模型提取：Gemini 从 URL 段提取（`middleware/distributor.go:696-703,1281`），
   realtime 从 query（`:711-714`），其余从 body；缺省值如
   `dall-e`/`whisper-1`/`text-moderation-stable`（`:715-757`）。
C. 选渠：`middleware/distributor.go:162-361` 只按分组+模型能力；
   `model/channel_cache.go:566-618` 按 ability priority 降序、层内加权随机，
   retry 索引逐层下降（`:593-596`）。渠道健康/亲和性/请求体上限是额外排除项，
   都不看端点。
D. 渠道类型 -> APIType：`common/api_type.go:5-85`；未知类型**静默回退**
   `APITypeOpenAI`（`:81-84`，调用方忽略 bool：`relay/common/relay_info.go:461`）。
E. adaptor 内按模型名切换子协议（仅对特定渠道类型生效，生产无这些类型）：
   Vertex `claude*` -> Anthropic rawPredict、`llama`/`-maas` -> 开源 chat、
   其余 -> Gemini（`relay/channel/vertex/adaptor.go:114-124,168-209`）；
   Gemini 渠道 `imagen*` -> predict、`*embedding*` -> embedContent
   （`relay/channel/gemini/adaptor.go:151-158`）；百度 `Embedding`/`bge`/`tao`
   （`relay/channel/baidu/adaptor.go:48-56`）；火山 `bot` 前缀
   （`relay/channel/volcengine/adaptor.go:258-268`）；OpenAI 渠道
   `agnes-image-` 前缀改走图像端点（`relay/channel/openai/adaptor.go:315,500-503`）。
   模型映射（`Channel.ModelMapping`）可改写上游模型名，从而间接触发上述前缀分派。
F. 错误重试语义：所有 handler 的「转换失败」都以
   `ErrOptionWithSkipRetry` 结束（`relay/compatible_handler.go:158-161`、
   `relay/claude_handler.go:164-167`、`relay/gemini_handler.go:171-174`、
   `relay/embedding_handler.go:44-47`、`relay/rerank_handler.go:54-57`、
   `relay/responses_handler.go:1690-1710`）；`shouldRetry` 对 SkipRetry
   直接返回 false（`controller/relay.go:2309-2311`）。
G. 端点能力定义已存在但只用于观测：`defaultSupportsResponsesCapability`
   （`dto/channel_settings.go:631-638`，仅 OpenAI/Azure/Codex 为 true）
   只进入能力快照与日志（`service/log_info_generate.go:288`），未参与选渠。

## 4. 生产只读盘点（2026-11-27 采样）

命令与结果（`docker exec -i postgres sh -c 'psql ...'`，全部只读 SELECT）：

- 协议转换策略：`options` 中只有
  `global.chat_completions_to_responses_policy = {"all_channels":false,"enabled":false}`；
  无 `global.pass_through_request_enabled` 行（默认 false）。即 §2 的跨协议桥
  在生产未启用，全部协议变化都来自 adaptor 转换。
- 启用渠道（`channels.status=1`）：10 个 type 1（OpenAI 协议）+ 4 个
  type 14（Anthropic 协议），无其他类型。
- 启用模型（`abilities.enabled` 且渠道启用）：233 个不同模型。
  - 仅 type 1：53 个；仅 type 14：162 个；两类同时承载：18 个。
  - 18 个跨类模型中，12 个的 Anthropic 渠道优先级严格更高（首跳即
    Anthropic 协议）：`deepseek-v4.1-flash-1017`、`gemini-3.1-flash-lite`、
    `gemini-3.5-flash-lite`、`gemini-3.7-flash`、`gemini-3.8-flash`、
    `gemini-4-hydrogen`、`glm-5.3`、`glm-5.3-flash`、`kimi-k3.1-pro`、
    `minimax-m3.1-flash`、`qwen3.8-27b`、`step-5-preview`。
  - 仅由 Anthropic 渠道承载的 162 个模型中包含 embeddings/rerank/TTS/ASR
    家族（如 `embed-*`、`rerank-*`、`qwen3-embedding-8b`、`gemini-embedding-*`、
    `stepaudio-*`、`*-tts`），这些模型的原生端点（`/v1/embeddings`、
    `/v1/rerank`、`/v1/audio`）在该渠道上无法转换。
- 渠道类型可变：日志行记录请求当时的 `channel_type`。渠道 222
  （straitapi.com）当前为 type 1，但 11-25 的失败日志记录的 `channel_type`
  为 14；渠道 208 在 11-21 有一条 `/v1/responses` 成功消费记录，11-23 起的
  失败日志记录 `channel_type=14`（推断期间发生过类型调整，未核实变更时间）。
- 7 天请求路径分布（`logs.other->request_path`）：
  `/v1/messages` 309188、`/v1/chat/completions` 64853、`/v1/responses` 32076、
  `/v1beta/...:streamGenerateContent` 1。无 embeddings/rerank 流量。

## 5. 发现

### F1（缺陷候选，已在生产实测）：`/v1/responses` 落到 Anthropic 协议渠道必失败，且不换渠

- 证据（7 天窗口，`content = 'status_code=500, not implemented'`，全部
  `request_path=/v1/responses`、`channel_type=14`）：共 2032 行。
  - 模型：grok-4.6 1874、deepseek-v4.1-flash 118、gpt-6.1-sol 29、
    gpt-6-luna 10、c4ai-aya-vision-32b 1。
  - 渠道：226（1881）、222（68，当时为 type 14）、168（44）、208（38）、221（1）。
  - `sum(quota)=0`：失败尝试均未计费。
- 失败点：`claude.Adaptor.ConvertOpenAIResponsesRequest`
  （`relay/channel/claude/adaptor.go:114-116`）。生产二进制
  （`4527d7666`）该函数返回裸 `errors.New("not implemented")`（`git show 4527d7666:relay/channel/claude/adaptor.go:110-112`），
  `types.NewError` 默认 500；工作区已改为明确的 400 +
  `ErrProtocolConversionUnsupported` 文案，但仍带 SkipRetry。
- 两种触发形态：
  1. 纯故障转移型：例如 grok-4.6，`admin_info.use_channel=["223","226"]`，
     1874 次首跳在 223（type 1）全部得到上游 403（渠道侧额度不足），
     重试降层到 226（type 14）后转换失败；另 1874 次首跳 223 的错误同为该
     403。即每次请求固定消耗一次注定失败的重试。
  2. 首跳即失败型：§4 中 12 个「Anthropic 优先级更高」的模型，`/v1/responses`
     的首跳就落在 Anthropic 渠道；当前 7 天窗口内无这些模型的
     `/v1/responses` 流量，属静态可达（由选渠代码与优先级数据确定）。
- 影响面：模型被列在渠道 `models` 中，`/v1/models` 也照常展示；
  客户端无法从网关侧得知该模型不支持 `/v1/responses`。

### F2（静态，同类根因）：Anthropic 渠道不支持的其它原生端点

- `/v1/embeddings`、`/v1/rerank`、`/v1/audio/*`、`/v1/images/*`、
  `/v1beta/models/*path` 在 type 14 渠道上均无转换实现（§2 表），
  错误同样 SkipRetry。
- 影响面：162 个「仅 Anthropic 承载」的模型中含 embeddings/rerank/TTS 家族，
  其原生端点结构性不可用。7 天日志中这些端点无流量，因此是未观测缺口。

### F3（静态，未观测流量）：rerank 在 claude/xai/mistral 渠道构造 `null` 请求体

- `claude.Adaptor.ConvertRerankRequest` 返回 `(nil, nil)`
  （`relay/channel/claude/adaptor.go:105-107`；同类 `xai/adaptor.go:92-94`、
  `mistral/adaptor.go:59-61`）。`relay/rerank_handler.go:54-62` 直接
  `common.Marshal(convertedRequest)`，"null" 成为请求体，而 claude
  `GetRequestURL` 不看 RelayMode，固定 POST 到 `<base>/v1/messages`。
  没有本地报错，失败只会在上游以难以解释的错误出现。

### F4（静态）：未知渠道类型静默回退 OpenAI 协议

- `common/api_type.go:81-84` 对未登记类型返回 `APITypeOpenAI,false`，
  调用方忽略 bool（`relay/common/relay_info.go:461`）。新增渠道类型若漏配
  adaptor，该渠道会以 OpenAI 协议路径请求上游。当前生产未出现其他类型。

### F5（配置相关）：模型映射可改变上游子协议

- Vertex 渠道按上游模型名前缀选择 Claude/Gemini/开源协议
  （`relay/channel/vertex/adaptor.go:114-124`）。`Channel.ModelMapping`
  把模型映射成 `claude*` 即切换协议。生产无 Vertex 渠道，未触发。

## 6. 代价评估

- 计费：F1 的 2032 次失败 `quota` 全为 0（预扣费在错误 defer 中退返），
  无直接资金损失；F3 若被触发会在上游产生一次无效计费调用（未观测）。
- 可用性：F1 对「`/v1/responses` + Anthropic 渠道」组合是 100% 失败；
  对跨类模型是概率/确定性失败，与客户端意图无关。
- 重试预算：故障转移型每次固定多一次注定失败的上游尝试预算与一条错误日志
  （grok-4.6 7 天 1874 次）。
- 可诊断性：终态错误按 tier 选择（`controller/relay.go:849-870,894-940`），
  可分类的上游 4xx 优先展示；但若首跳错误是 5xx/传输类（tier=last），
  客户端看到的将是转换失败 500「not implemented」，与真实原因无关。
- 日志噪声：2032 行无法通过重试解决的失败日志。

## 7. 未覆盖边界

- 生产二进制（`4527d7666`，2026-09-08 构建）与工作区 `c691c652f` 不一致：
  生产是 500「not implemented」，工作区是 400 明确文案；两者的重试语义相同。
- 未在隔离环境做端到端复现（未建桩渠道/未改库）；结论来自代码路径
  + 生产只读日志，生产日志为该路径的真实运行证据。
- 日志窗口为采样时刻前 7 天；渠道类型可在窗口内调整（§4），
  「当前清单」只是快照。
- 未评估 `/v1beta` 原生入口的失败率（7 天仅 1 条流量）。
- 未评估 responses<->chat 桥启用后的转换有损性（生产关闭，代码侧已有
  opaque/压缩/透传的显式拒绝作为护栏）。

## 8. 待决定事项（未实施任何修改）

F1/F2 的根因是「选渠不看端点能力」。可选方向（供协调者决定是否立项）：

1. 选渠预检：对已知端点能力（`defaultSupportsResponsesCapability` 等）
   做候选过滤，或在 `before-relay` 阶段把「协议不支持」错误改为可跨渠道重试。
2. 错误语义：把协议转换不支持从 SkipRetry 改为可重试，或单独错误码，
   让组合同一模型的兼容渠道有机会接管。
3. 运维侧：对 Anthropic 协议渠道不配置 embeddings/rerank/图像模型，
   或对跨类模型统一渠道类型。这不能替代代码侧防护。
4. F3 的最小修复是让 claude/xai/mistral 的 `ConvertRerankRequest` 返回
   明确错误，而不是 `nil, nil`。

以上均未改动代码与部署文件，等待立项决定。
