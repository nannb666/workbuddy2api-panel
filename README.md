<p align="center">
  <img src="https://raw.githubusercontent.com/DGZSbot/ai-icon/refs/heads/main/WorkBuddy.png" alt="WorkBuddy2API" width="120">
</p>

<h1 align="center">WorkBuddy2API Panel</h1>

<p align="center">
  <b>把腾讯 CodeBuddy 账号变成 OpenAI 兼容 API 的多账号网关 · 附 Web 管理面板</b><br>
  Web 面板 · OAuth 浏览器登录 · 账号池轮转 · 熔断与冷却 · 会话粘性 · 定时签到 / 保活 · <b>成长任务一键完成（17/18）</b> · 流式 / 非流式
</p>

<p align="center">
  <img alt="Go" src="https://img.shields.io/badge/Go-1.22.5-00ADD8?logo=go&logoColor=white&style=flat-square">
  <img alt="API" src="https://img.shields.io/badge/API-OpenAI_Compatible-412991?style=flat-square">
  <img alt="Deploy" src="https://img.shields.io/badge/Deploy-Docker-2496ED?style=flat-square&logo=docker&logoColor=white">
  <img alt="Transport" src="https://img.shields.io/badge/Transport-SSE%20%2F%20Streaming-0DBD8B?style=flat-square">
</p>

---

## 部署（仅支持 Docker）

> **本仓库仅支持 Docker 部署**，不提供单文件二进制或 GitHub Release 下载。
>
> 镜像：`ghcr.io/nannb666/wb2api-panel:latest`（linux/amd64）

### 1. 准备配置

```bash
mkdir -p auths data
cp config.example.json config.json
```

`config.json` 必须是预先创建好的文件；不要依赖 Docker 自动创建，否则挂载点会变成目录导致启动失败。

### 2. Docker Compose（推荐）

仓库根目录的 [`docker-compose.yml`](docker-compose.yml) 已是完整模板：

```bash
docker compose up -d
```

最小示例模板：

```yaml
services:
  wb2api:
    image: ghcr.io/nannb666/wb2api-panel:latest
    container_name: workbuddy2api
    restart: unless-stopped
    user: "${PUID:-10001}:${PGID:-10001}"
    environment:
      - TZ=Asia/Shanghai
    ports:
      - "7863:7863"
    volumes:
      - ./auths:/app/auths
      - ./data:/app/data
      - ./config.json:/app/config.json
```

若宿主机目录属主不是 10001，可用 `PUID=$(id -u) PGID=$(id -g) docker compose up -d`，或执行 `sudo chown -R 10001:10001 auths data`。

### 3. docker run 示例

```bash
docker run -d \
  --name workbuddy2api \
  --restart unless-stopped \
  --user "$(id -u):$(id -g)" \
  -e TZ=Asia/Shanghai \
  -p 7863:7863 \
  -v "$(pwd)/auths:/app/auths" \
  -v "$(pwd)/data:/app/data" \
  -v "$(pwd)/config.json:/app/config.json" \
  ghcr.io/nannb666/wb2api-panel:latest
```

启动后打开 `http://127.0.0.1:7863/panel/`。

---

> ### 本仓库是 本项目：`nannb666/workbuddy2api-panel`
>
> 相对上游 [linguo2625469/workbuddy2api-panel](https://github.com/linguo2625469/workbuddy2api-panel)
> （作者已于 2026-10-21 停止维护）的差异，全部已在本仓库 CI 构建并验证：
>
> | 改动 | 说明 |
> |---|---|
> | **面板账号表修复** | `internal/panel/app.js` 的 `rateLimitMeta()` 在严格模式下对未声明的 `detail` 赋值，账号一旦带 `rate_limited_models`（例如上游 429 `code=6004`）就抛 `ReferenceError`，`renderAccounts` 整段中断——表现为「账号池」表格空白而顶部统计正常。已补声明。 |
> | **裸模型 ID 开关** | 新增 `models.bare_ids`（默认 `false`）。开启后 `GET /v1/models` 只返回裸模型名，两域同名去重（首选域在前，另一域独占的追加在后）；同时**带 `cn:` / `global:` 前缀的请求按「模型不存在」拒绝**（400 `model_unavailable`），对外命名空间只有裸名一套。 |
> | **裸名首选域** | 新增 `pool.preferred_realm`（`cn` 默认 / `global`）。只影响不带 `cn:` / `global:` 前缀的请求先试哪个域，显式前缀永不被改写。 |
> | **跨域回退默认开启** | `pool.cross_domain_fallback` 默认值由 `false` 改为 `true`：首选域选不到可用账号时自动换另一域再选一次。需要严格锁域时显式设为 `false`。 |
> | **同系列模型自动回退** | 新增 `pool.model_family_fallback`（默认关闭）：同系列候选按**账号优先级**排序（能服务该候选的最高账号优先级先看；同优先级时原模型优先、生效倍率从低到高），例如高优先级国际版号 `-flash` 被 6004 限额而 `-sg` 可用时直接用 `-sg`，不会退到低优先级国内号。同族识别来自官方 `/v3/config` 的 `ModelRateLimitCap` freeId→paidId 关系（如 hy4.1-flash → hy4.1-flash-paid、deepseek-v4.1-flash → deepseek-v4.1-flash-sg）+ 模型 ID 去掉 `-paid` / `-free` / `-sg` / `-highspeed` 后缀；仍按账号优先级与跨域规则选号。面板「模型 ID 与跨域路由」可开关，热生效。 |
> | **实时估算积分** | `accounts[].credits_estimated` / `credits_available_estimated` 透出 `credits - creditsFrac` 的两位小数实时估算值；账号池积分、剩余%、排序和首页总积分同步使用估算值。每笔 `usage.credit` 立即累计，30 分钟权威余额刷新 / 手动刷新 / 签到 / 探活等所有刷新入口以真实整数余额覆盖并清掉零头。 |
> | **提示词配置热生效** | `prompt.mode` / `prompt.file` / `prompt.text` 已并入 livecfg 快照，面板保存后立即生效（仅 `state_file` 仍需重启）。 |
> | **思考档位按实测收敛** | 上游只校验枚举值、不按模型限制档位（两域 336 次直连实测，见下文）。`normalizeReasoningEffort` 改为仅枚举校验（非法值→`high`），`max` 不再被削成 `xhigh`/`high`；`/v1/models` 的 `reasoning_supported_efforts` 统一输出实测全集。 |
> | **单档模型自动补默认档** | 实测 `glm-5.1` 不带 `reasoning_effort` 会被上游 400 `11133`，带 `medium` 即 200。现对「合法档位恰好一个」的模型自动补档；多档模型不干预，显式关闭思考时不注入。 |
> | **模型可用性 / 视觉 / 工具全量实测** | 两域 56 个模型逐一真请求验证（含红图颜色 + 两位数图片双重视觉验证、`get_weather` 工具调用）。结论沉淀在「思考档位」章节与 `capability_cn.csv` / `capability_gl.csv`。 |
> | **限速与燃烧监控移除** | 删除按账号/类别的令牌桶限速与 `credit_burn` 监控（包、配置、状态字段、测试、文档一并移除）。请求不再被网关主动限速；账号健康仍由软冷却、熔断、连败降权控制。 |
> | **并发改为每账号并发** | 删除 `pool.max_in_flight` / `max_in_flight_global`；国内默认并发 3、国际默认 2，`0` = 按域默认；账号表「并发」列可点击单独设置（1–64），写入 `state.json` 并实时生效；并发满自动换号。 |
> | **并发等待队列** | 全部账号并发满时等待 `pool.concurrency_wait_timeout`（默认 30s），排队上限 `pool.concurrency_wait_queue`（默认 100）；排队满回 429 `gateway_queue_full`，等待超时回 429 `gateway_concurrency_limit`，完全没号回 503。 |
> | **账号池筛选与静默刷新** | 顶部状态卡（账号总数 / 可用 / 冷却中 / 已禁用 / 已暂停选号）可点击筛选账号表，默认只显示「可用」；轮询刷新改为内容不变不动 DOM，表格内编辑/下拉操作期间不重建，消除闪烁与输入打断。 |
> | **账号固定代理常显** | 账号「出口」下拉直接列出全部代理（随机 / 直连 / 固定代理），不再等 focus 才填充；每个账号可单独绑定固定代理。 |
> | **代理最近使用** | 代理表在「最近检测」旁新增「最近使用」：记录真实请求最近一次选路时刻（固定/随机选中都记，运行态，重启清零）；健康探测与真实选路分列展示。 |
> | **账号优先级** | 账号表新增「优先级」列，可点击设置 `0–9999`（默认 `0`，数字越大越优先），写入 `state.json` 并实时生效。优先级是选号最高排序键：先收敛到最高优先级组，同组内才走快过期 / 模型成本分层 / 加权随机 / 轮询 / 顺序耗尽；高优先级号冷却、并发满、模型不可用或积分保底时立即降级；裸模型名跨域时两域一起比较，`preferred_realm` 仅在同优先级内决定先后，显式 `cn:` / `global:` 仍锁域；已有粘性绑定不被高优先级抢占，新会话按最高优先级分配。粘性号并发满时先等待（默认 30s / 3 个排队），等不到再借用其他号且不改绑；失败重绑按 `session_sticky.rebind_on`（`any/quota/never`，默认 `any`）分类。 |
> | **账号 JSON 导入扩展** | 「导入 JSON」自动识别三种形态：插件 OAuth 单对象（`auth` + `account` 嵌套，可直接导入桌面端凭证文件）、这类对象的数组、cockpit tools 数组；支持一次多选文件，改为后端异步任务 + `202`/进度轮询，实时显示 `8/99`（已处理/总数），刷新页面后进度仍显示直到完成，一批未完成前拒绝新导入（409）；按 UID 去重（批内重复或号池已存在直接跳过，不覆盖凭证/不重跑签到）。导入后动作与 cockpit 一致：CN/global 每日签到、global 注册激活 + trial、查余额并自动解禁。 |
> | **账号池排序与缓存修复** | 表头点击按账号名/积分/成功数/优先级/最近成功时间排序，再点反向，状态缓存在浏览器 localStorage，刷新恢复。面板页面与静态资源加 `Cache-Control: no-store`，避免镜像升级后浏览器继续用旧 index.html/app.js 导致「点了没反应」；排序改用事件委托并在重绘前主动 blur 表格焦点，避免焦点保护挡住重绘。 |
> | **并发 / RPM / TPM 统计** | 顶部统计新增「并发占用 `4 / 99`」：分子为可用账号当前并发之和，分母为各自生效并发上限之和（默认国内 3 / 国际 2，含已占满账号）；与「可用」卡同口径，冷却、熔断、降权、禁用、暂停的号不计入。旁边新增 RPM / TPM，口径对齐 sub2api 主仪表盘：最近 5 分钟总量 ÷ 5 得到平均每分钟；RPM 计请求尝试数（含失败），TPM 计 prompt + completion（不含 cache 命中）。300 个秒级环形桶内存计算，不落盘、重启清零。 |
> | **零积分号跳过付费模型** | 已确认归零（`credits=0` 且曾真实观测过余额）的账号不再打付费/倍率未知模型，避免上游 402 → 硬冷却到次日 04:00（用户看到的「降级/暂停」）；仅明确免费的模型（本地实测免费或目录倍率 0）照常放行。普通选号、粘性命中、全冷却兜底、跨域 servable 共用判据；优先级、粘性都越不过。余额未观测的新号（`credits=0` 只是缺省）不拦，签到/查余额回血后自动恢复；`credits_observed` 持久化避免重启误伤。`credit_floor` 原有语义保持不变。 |
> | **随机出口避开账号绑定代理** | 账号池选「随机」且未绑定固定代理时，优先从「健康且没有被任何账号 `fixed` 绑定」的代理里等概率随机，避免撞到别的号专属出口；`Bind`/`Unbind` 实时生效。代理池「健康检查」新增设置：默认 `fallback`（无空闲代理时回退全池健康代理随机），可选 `strict`（绝不占用已绑定代理，改走总代理/直连兜底）。仅统计账号级绑定，realm 默认 fixed 仍可被随机命中；设置写入 `proxy-pool.json`。 |
> | **模型级阻塞状态码对齐** | 全池某模型 6004 限流 → 429 `model_rate_limited`（可退避重试）；全池 11102 / 11158 模型不可用 → 404 `model_not_found`（换模型才有用，原 400 `model_unavailable` 会让客户端误判为请求参数错误）；无可用账号 → 503 `no_healthy_account`。 |
> | **粘性会话（对齐 sub2api / CLIProxyAPI）** | 显式 Header/body 会话键 + LCP Merkle 前缀兜底；父子会话 alias / fork / guardian 继承；同族模型回退按候选族校验绑定，主模型 6004 但同族可用时不再误删粘性；结果侧条件解绑（CompareAndDelete）；TTL 默认 1h；65536 条 LRU；仅进程内存，重启清空。DSH pi-ai 的 openai-completions 当前默认不发 session 头与 `prompt_cache_key`，由 LCP 前缀匹配适配；如 DSH provider 配置开启 `sendSessionAffinityHeaders` / `promptCacheKeyMode`，本网关也支持对应显式会话键。 |
> | **配置全量热生效** | 除 `state_file` 外，提示词、超时、UA、上游 base、`max_payload_bytes`、`restriction_hold_seconds`、`restriction_continue`、`listen`、`read_timeout`、`auth_dir`、`upstash`、`session_sticky.*`、日志归档、模型开关、并发等待等保存后立即生效；`listen`/`read_timeout` 进程内重建监听。 |
> | **11140 停手保护开关** | 新增 `upstream.restriction_continue`（默认 `false` = 保护开启），面板「配置 → 上游与高级」可勾选，热生效。默认：命中 403/11140 立即禁用该号并停止本次请求轮换，短窗内 ≥2 个号命中还会全池暂停（`restriction_hold_seconds`）防设备/出口级连坐；勾选后「11140 继续」：命中号仍禁用，但本次请求继续轮换试下一个号，连坐暂停门整体停用（不记窗口、不触发、已有暂停也不拦截）。 |
> | **模型锁池卡片位置** | 新增 `panel.model_locks_position`（默认 `bottom` = 原位置/账号池表格下方），面板「配置 → 服务」下拉可选 `after_expiry` = 整个「模型锁池」卡片移动到「积分到期提醒」卡片正下方。全局生效（所有浏览器一致），保存后立即移动 DOM，无需重启；老配置缺字段零回归。 |
> | **请求管线增强** | 出站模型剥 realm 前缀；目录 `max_output_tokens` 补缺省额度；字符串 `stop` 归一化为数组；`prompt.keep_recent_rounds` 历史裁剪；思考档位输出预算下限；工具描述脱敏；`prompt_cache_key` 改为 UUID v4 形态；补会话轮级字段；chat body gzip 与 RPC gzip/deflate/br 解码。 |
> | **新增协议端点** | 新增 `/v1/fetch`、`/v1/search`；`/v1/responses` 与 `/v1/messages` 按需求不实现。 |
> | **taskjobs 持久化** | 账号后台任务写入 `task-jobs.json`，重启恢复 interrupted 作业；任务中心新增作业列表与启动接口，支持 202 + 轮询。 |
> | **代理链式拨号修复** | 修复 HTTP(S) 池代理承载明文 HTTP 目标时 `DialContext` 绕过总代理链式拨号的问题。 |
> | **编译恢复** | 补齐 `internal/server/continue.go`、`internal/upstream/output_budget.go` 等缺失依赖，修复半合并导致的编译失败。 |
> | **账号池排序三态 + 落库** | 表头点击改为三态循环：降序 → 升序 → 取消（取消回后端默认顺序）。可排序列扩到 9 个：账号、积分、剩余%、成功数、优先级、当前并发、请求次数、总 Token、最近成功；其中「剩余%」为新增列（企业版不限量按 100%），「用量」拆成「请求次数（含延迟）」与「Token（含速率）」两列。排序状态存 `panel.account_sort`（写 config.json，所有浏览器共享，防抖 1 秒落盘），overview 每轮下发、多设备自动跟随；localStorage 只做首屏缓存与旧值一次性迁移。移动端（≤760px）表头会被卡片模式隐藏，因此账号池右上角「默认排序」按钮改为「排序·积分▼」式的排序面板：点开列出 9 个字段，点一项循环三态，底部「清除排序」，与表头点击共享同一份状态。 |
> | **任务目录单一来源 + 能力标注** | 任务清单从前端 `AUTO_TASKS` 硬编码改为后端 `GET /panel/api/tasks/actions` 下发（code/名称/说明/能力），前端只按 `auto` / `desktop` / `manual` 渲染「一键完成」按钮或「需桌面端」「人工任务」标签；上游下发但目录里没有的任务码标「官方新任务」，不再静默只给「接受」。 |
> | **补齐 7 个新任务** | 新增 `skill_share`（真实 asset-share 渠道 + `skill_share_channel_action` 上报）、`expert_use_maidehao` / `expert_use_douyinyin` / `expert_use_shangjia_xuanchuan` / `expert_use_bowangwang` / `WorkBuddy_Valorant`（指定专家 ID 的召唤+使用链），并把 `wb_finder_follow` / `Expert_Philanthropy` 登记为人工任务；专家类任务上游活动下线会失效，失败只影响单项。 |
> | **5.13.2 登录协议对齐** | 登录改走官方桌面端 `platform=workbuddy`/`workbuddy-ai` + 真机头（不再 `platform=CLI`）；401 先 refresh 求证再禁用（接线 `VerifySessionByRefresh`）；默认版本 5.13.2 / CLI 2.185.0 与桌面指纹更新。 |
> | **5.13.2 请求头与 SDK 取票补齐** | chat 请求头对齐 5.13.2 桌面端：补 `X-Auth-Method`、`X-Userinfo`、`X-Agent-Core`、`X-Feature-Module`、`X-Private-Data`、`baggage`、`traceparent`、`b3`、`X-B3-ParentSpanId`，移除浏览器语义头与 `X-Stainless-Timeout`，`X-Product` 恒为 `SaaS`；移除本地登录会话心跳。SDK 取票补 Windows/macOS 消息泵、`includesOutdatedMessage` 与国内版区域校验，并新增默认关闭的 `upstream.device_token_sdk_enabled` 开关（仅配置目录不会自动取票）。 |
> | **任务执行统一到队列** | 后台作业（自动/定时）不再自己起 goroutine，改为入队由同一套每账号队列执行（账号内串行、账号间并发），作业记录只负责落盘状态；队列单项失败自动重试 1 次（间隔 5 秒）。 |
> | **账号任务队列化** | 每个账号一条 FIFO 任务队列：账号内串行、账号间默认 3 并发（1-4 可调）。账号弹窗的「一键做全部（排队）」和单项「一键完成」都只入队并立即返回，不再用同步请求阻塞弹窗；同一动作重复点击去重；弹窗内 2.5 秒轮询队列进度，任务中心新增「账号任务队列」汇总表，「执行全部待办」改为给每个账号队列各入队一个全部。队列只在内存，重启清空；新增「清空排队」。 |
> | **选号优先取代快过期开关** | 设置页「快过期积分优先」开关（`pool.prefer_expiring`）重构为「选号优先」单字段下拉 + 方向下拉：快过期积分 / 剩余比例 / 剩余积分 / 久未使用，默认快过期降序。语义由「权重 ×3」改为「档位优先」：先按选中字段把所有候选分档、只保留最优档，同档内再走成本分层 + 加权随机；方向可选升序/降序。旧配置 `prefer_expiring` 仍可读（true→快过期降序，false→关闭），新配置只写 `pool.prefer`。 |
> | **主页默认积分降序** | 账号池表头排序的默认状态（新装 / 清除排序 / 三态取消）统一改为「积分降序」，不再回落后端顺序；排序状态仍落库 `panel.account_sort`。 |
> | **出口下拉显示代理占用数** | 账号池「出口」下拉的固定代理选项补上已用账号数：`固定：德国 http(1)`，口径与代理池 `bound_count` 一致（只算账号级 fixed 绑定，realm 默认出口不计，0 也显示）；改完绑定立即本地重算，不用等下一轮轮询。realm 默认出口下拉不显示计数。 |
> | **余额耗尽改模型级跳过** | 上游 402/14018「额度已用尽」不再整号硬冷却到次日 04:00：本地积分置 0 并由零积分模型过滤接管（只放行目录当前生效倍率 0x 的促销免费模型，如 hy4flash-free），收费模型自动跳过；签到/余额回满后自动恢复。免费判据从「本地使用台账优先」改为「上游目录生效倍率优先」，避免把 usage.credit=0 的 flash 误判为免费；面板对零积分号标「零积分 · 仅免费模型」，历史「余额不足」冷却在余额刷新时自动清理。 |
> | **账号探活 + 401 自动禁用** | 上游返回 401（含 APISIX/nginx HTML 授权页，无 12153 业务码）即禁用该号，reason 标 401，必须人工重登；账号行新增「探活」、号池新增「全部探活」（按当前表格顺序后台串行、带进度），探活用 billing 余额接口（不耗对话额度）：200 → 清冷却/熔断，自动禁用的解禁；401 → 禁用；登录/导入成功后自动探活，重登即恢复不再需要手点。 |
> | **提示词兜底开关** | 新增 `prompt.fallback`（默认 false）：首条消息不是 system 时，false 补一句中性英文，true 补网关 `defaultprompt.md` 全文（与其它 workbuddy2api 分支一致）。仅 passthrough/append 生效，面板保存后热生效。 |
> | **模型锁手动解除** | 模型锁池每行新增「解除」按钮：清掉该模型在所有账号上的模型级冷却（6004/11102/11158），下一次请求立即重试；具体封禁时长语义不变。 |
> | **模型目录对齐官方 5.12.3** | `/v3/config` 改走官方桌面端 UA+身份头（不再用 IDE UA），模型清单取 `agents.cli.models`（20 个、官方顺序），不再混入 auto/wb-lite/hy4-preview-f；全量解析官方字段（descriptionEn/summary/labels/relatedModels/iconUrl/采样参数/上下文窗口/disabledMultimodal 等）；思考档位改用远端 `supportedEfforts`（官方中文名 低/中/高/超高/极致，空=仅思考开关），不再用静态兜底表扩成 6 档；`modelPromotions` 完整解析（badge 颜色/短标签/display、discount factor/displayMode、hover 文本/action、schedule 时区）并按官方优先级规则选主促销；面板「模型与档位」重构为 11 列全字段表。 |
> | **5.12.3 指纹升级** | 客户端版本 5.5.4 → 5.12.3、内置 CLI 2.137.1 → 2.181.0、国际版 UA 品牌段 `WorkBuddy AI` → `workbuddy-ai`；桌面上报 releaseDate/commit/ideVersion/extVersion 按域对齐 5.12.3；新增 `X-Client-Version/Platform/Product`、`X-Agent-Intent/Type/Runtime`、`X-Stainless-*`（SDK 7.39.0）；chat 出站补 `cache_retention`、`extra_vars.harnessMetadata`、`extra_vars.initiator`。依据 `WorkBuddy-5.12.3-RE/REPORT.md`。 |
> | **内容拦截抢救阶梯** | 删除进程级 `degradeGate`（一触发就锁到次日 0 点、全进程 passthrough 被换中性提示词）；改为按请求的抢救阶梯：拆 system 句 → system 原文搬进首条 user → 中性提示词 → 摘 `tools[].function.description`，成功步骤按 prompt 形状记忆 30 分钟并回放；抢救预算独立于 MaxRotate；可选 `upstream.blocked_dump_dir` 落盘最终 400 的出站 body。 |
> | **官方 5.12.3 提示词** | 从 5.12.3 客户端 `product.json` 抽出 `cli-agent-prompt`（21611 字，含模板变量）存为 `internal/prompt/official-5.12.3.md`，默认不启用；需要 `prompt.mode=custom` + `prompt.file` 指向它时才生效，`defaultprompt.md` 保持不变。 |
> | **模型目录预校验** | 请求的模型不在 `/v1/models` 名单里时直接返回 404 `model_not_found`（`invalid_request_error`、`param=model`），不再逐号去试上游 11102，也不把拼错的模型名写进账号级模型负缓存、显示在「模型锁池」里。 |
> | **运维能力最终移除** | 本轮曾接线 budget / metrics / admin tasks / admin audit / alerting / watchdog，随后按要求整体删除前后端；余额趋势侧边栏、「版本与更新」卡片与 updater 一并移除。 |
>
> 镜像：`ghcr.io/nannb666/wb2api-panel:latest`（GitHub Actions 自动构建，linux/amd64，公开可拉）；本仓库仅支持 Docker 部署。
> `docker-compose.yml` 已直接引用该镜像——`git clone` 后 `docker compose up -d` 即可，本地不再构建。
> 面板「配置 → 模型 ID 与跨域路由」可直接改上面两项，保存即生效，无需重启。
>
> 上游原 README 的停维护/合规声明仍然适用，使用前请自行评估风险。

---

## 思考档位（reasoning_effort）两域实测

> 测试方法：绕过网关，用真实账号直连 `copilot.tencent.com`（国内）与 `www.workbuddy.ai`（国际）
> 的 `/v2/chat/completions`，逐模型 × 逐档位发一次最小请求（`max_tokens=8`），
> 记录 HTTP 状态与业务码。国内 21 个模型 × 6 档 = 126 次，国际 35 个模型 × 6 档 = 210 次。
> 原始数据：[`effort_cn.csv`](effort_cn.csv) / [`effort_gl.csv`](effort_gl.csv)。

**结论一：上游不按模型限制档位，只校验枚举值。**

- 非法值（如 `bogus123`）→ 400：国内 `11133`「request parameters were rejected by the model」，
  国际 `11-128`「request illegal」。
- 合法值 `minimal / low / medium / high / xhigh / max` → **只要该模型本身能调通，6 档全部 200**。
- 国内 21 个模型：**每一档都 200，零 400**（含目录里只声明 `['high']` 的 `hy4-preview`、
  只声明 `['medium']` 的 `glm-5.1`，传 `max` 照样 200）。
- 国际 35 个模型：同一模型的 6 档结果**完全一致**——要么全 200，要么全失败（`11158` 账号未开通该模型 /
  `11102` 模型不存在 / `11-128` 触发风控），不存在「只有某档被拒」的情况。

**结论二：`supported_efforts` 只是「官方客户端该显示哪些档」的建议，不是硬限制。**

网关原先按目录做「取 ≤ 请求档位的最高支持档」，于是 `max` 被静默改成 `xhigh`（如 `glm-5.2`、
`deepseek-v4-pro`）或 `high`（如国际版 `deepseek-v4.1-flash`），日志只有一行
`reasoning_effort downgraded`，客户端无感。实测表明这类降级**没有必要**。

**结论三：国际版同样能传 `max`。** `deepseek-v4.1-flash` 在国际版目录里只声明 `['high']`，但实测
`max` 返回 200，且同提示词下 thinking tokens 明显高于 `high`（单样本 311 vs 200，仅供参考；
样本噪声大，要定论需多次采样取中位数）。

> **本 本项目 已按上述结论改完并上线**（提交 `ebf167e`）：
> `normalizeReasoningEffort` 只做枚举合法性校验（非法值 → `high`），不再按模型目录降级，
> `max` 原样出站；`/v1/models` 的 `reasoning_supported_efforts` 统一输出实测全集
> `minimal/low/medium/high/xhigh/max`（`off` 两域实测均 400，不列入）。
> 验证方式：`glm-5.2` 传 `max` 返回 200，日志不再出现 `reasoning_effort downgraded`。
>
> 追加（提交 `6ab851f`）：实测发现 `glm-5.1` 这类「只思考」模型**不带** `reasoning_effort`
> 会被上游 400 `11133`（request parameters were rejected by the model provider），带
> `medium` 即 200。已对「合法档位恰好一个」的模型自动补默认档；多档模型不干预。
