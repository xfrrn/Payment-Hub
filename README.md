# Payment Hub

供自有应用使用的 Go 统一支付服务 MVP：商家独立收款，平台按协议收取技术服务费，覆盖 **支付 → 分账 → 解冻 → 消费者退款 → 服务费回退 → 对账**。

已提供独立 API / Worker、PostgreSQL 迁移、微信普通服务商 Adapter、持久化 Mock 渠道、中文 React 管理台、Go / TypeScript 服务端 SDK、OpenAPI 和 Docker Compose。管理台参考用户指定目录中的 `Dashboard-finance-tracker`，[模板适配记录](docs/frontend-template.md)列出来源与对应组件。

**当前已通过 Mock 与真实 PostgreSQL 的资金闭环测试。真实微信商户交易尚未联调，不应直接把本项目验收结果当作真实资金上线验收。**

## 总部账号一键登录

生产管理台使用独立的支付会话。已登录总部的管理员可从总部顶栏打开「支付中心」，也可从支付站点选择总部一键登录、手机号密码或短信验证码。仅在总部页面输入账号凭据。商家继续在各自的业务后台办理进件和签约。登录和支付渠道可分别启用。

1. `NOTIFY_BASE_URL` 填支付中心 HTTPS 源，`ADMIN_SSO_ISSUER` 填总部 HTTPS 源，两个站点使用同一主域下的不同主机。总部的 `PAYMENT_HUB_ADMIN_ORIGIN`、`WEB_ORIGIN` 分别与这两个源匹配。
2. 两端分别用 `ADMIN_SSO_SECRET` 和 `PAYMENT_HUB_SSO_SECRET` 配置同一个随机密钥，至少 32 字节，不得复用应用、管理或渠道密钥。
3. `ADMIN_SSO_GRANTS` 格式为 `总部账号UUID:角色`，多人使用英文逗号分隔。只授权明确指定的账号，留空拒绝所有登录。更改后重启 API。配置总部登录后管理 API 拒绝静态管理令牌。

| 支付角色 | 管理范围 |
| --- | --- |
| `super_admin` | 全部支付管理操作，仍受渠道开关和二次验证限制 |
| `finance` | 交易、退款、分账操作、对账及所需的商家与协议查询 |
| `operations` | 商户进件及签约进度、商家接入检查与渠道核验 |
| `viewer` | 只读查询 |

支付会话最多 8 小时，空闲 30 分钟失效。工作台的「退出」仅注销支付会话。当前为单实例部署，任一 API 重启后需重新一键登录。多实例部署前需引入可原子消费的共享会话存储。具体授权链路见[管理 API](docs/integration.md#管理-api)。

## 启动

需要 Docker Desktop，或 Go 1.25+、Node.js 24、PostgreSQL 18。CI 与镜像使用 Go 1.27；依赖已经锁定。

```powershell
# Windows，生成独立的随机密钥；不会覆盖已有 .env。
.\scripts\init-dev.ps1
docker compose up --build -d

# 可选，仅允许在空的开发 Mock 数据库中创建演示数据。
docker compose --profile tools run --rm seed
```

打开 [本地管理台](http://127.0.0.1:18080)。仅在未配置总部登录的本地开发环境使用 `.env` 的 `ADMIN_TOKEN` 进入；敏感操作使用独立的 `ADMIN_CONFIRMATION_TOKEN`。应用接入密钥由管理台创建时展示一次。演示应用凭证写入 `.cache/demo-credentials.json`，不要发送给浏览器或提交版本库。

默认使用本机 18080 端口。需要其他端口时修改 `.env` 的 `HTTP_ADDR`、`HTTP_PORT` 和 `NOTIFY_BASE_URL`；Docker 内部仍使用 8080。

已有 PostgreSQL 时，在 `.env` 填写连接地址，然后分别运行：

```powershell
npm --prefix web/admin ci
npm --prefix web/admin run build
go run ./cmd/migrate
go run ./cmd/seed  # 可选，只接受空的开发 Mock 数据库
go run ./cmd/api

# 另开终端，进入同一项目目录。
go run ./cmd/worker
```

管理台和 API 同源。Vite 开发服务器 `npm --prefix web/admin run dev` 会代理 API 到 18080，需要使用其他端口时修改 Vite 配置。

## 使用流程

1. 创建应用，保存一次性应用凭证和独立 Webhook 密钥。
2. 录入商家，选择服务商接入身份、特约商户号和商家小程序 AppID，保存真实开通与授权凭据。
3. 关联应用和商家，单独授予退款权限。
4. 新增生效协议：`REQUIRED_SPLIT` / `NO_COMMISSION` / `OFFLINE_BILLING`。首期按整笔订单金额计费，整数基点，四舍五入到分；退款累计重算。
5. 必分账商家执行渠道核验：查询最大比例，为当前特约商户添加公司商户接收方关系。商户平台对回退的同意仍需实际开通并留证。
6. 业务后端创建支付意图和尝试，只把 `launch` 参数转发给对应的小程序，或将 Native `code_url` 转为二维码。
7. 以 Hub 的签名事件或主动查单确认履约。需要履约后分账时，调用履约确认接口。
8. 发起退款后分别查看消费者退款、平台回退与剩余资金解冻的最终结果。次日核对原渠道账单。

Mock 管理台里的“模拟渠道付款”只修改独立 Mock 渠道，再由 Hub 查单确认，不提供直接改本地支付成功的接口。生产配置禁止启用 Mock。

## 首次部署且暂不开通支付

新实例可设置 `HUB_ENV=production`、`PAYMENT_PROVIDER=disabled` 和 HTTPS 的 `NOTIFY_BASE_URL`，保留独立数据库、主密钥及两种管理令牌，留空两个微信连接文件变量。API 提供登录、退出、管理端只读查询和健康检查，管理写请求、业务接口和支付回调返回 503，Worker 不调度任务。此模式不加载模拟渠道，已存在应用、商户或交易时会拒绝启动。

首次开通前备份并验证数据库与配置，向业务账号授予实际操作所需权限，配置真实服务商连接，按下节切换 API 与 Worker 到微信模式。再设置应用、商户进件规则和商城连接，逐店验收后开启新交易。已有交易的实例暂停新销售时须保持渠道可用以处理历史订单。

## 真实微信配置

将 `secrets/wechat-connections.example.json` 复制为不入库的凭证文件，填入服务商身份、商户证书序列号、商户私钥路径、微信支付公钥 ID / 公钥路径和 APIv3 密钥。

```dotenv
HUB_ENV=production
PAYMENT_PROVIDER=wechat
WECHAT_CONNECTIONS_FILE=/run/secrets/wechat-connections.json
NOTIFY_BASE_URL=https://pay.example.com
```

同一实例可以保留多个服务商连接，用不同 `id` 标识；旧订单始终使用原 `connection_id`、商户号、AppID、接收账户和规则快照。轮换密钥时保留连接身份；更换商户身份须新增连接，不能拿新账户替代历史退款账户。Docker 部署自行以只读 volume / Secret 挂载 `/run/secrets`；容器内路径必须与凭证文件一致。

真实渠道已实现 JSAPI / Native 下单、查单和关单、退款及查询、添加公司商户接收方、比例与剩余待分金额检查、分账、接收方结果确认、退佣、解冻、通知验签解密、账单下载及摘要校验。使用官方 Go SDK 负责签名和响应验签；资金规则与 SDK 结构体隔离。

接口依据：[微信普通服务商 JSAPI](https://pay.wechatpay.cn/doc/v3/partner/4012759974)、[分账](https://pay.wechatpay.cn/doc/v3/partner/4012690683)、[回退](https://pay.wechatpay.cn/doc/v3/partner/4012466854)、[退款](https://pay.wechatpay.cn/doc/v3/partner/4012760121)、[交易账单](https://pay.wechatpay.cn/doc/v3/partner/4012760132)、[分账账单](https://pay.wechatpay.cn/doc/v3/partner/4012761140)。

## 微信进件和签约

升级已有实例前，备份数据库和配置，在隔离环境验证恢复。运行 `go run ./cmd/migrate` 应用 `003_merchant_onboarding.sql`，核对存量应用、商户、订单与协议，再更新 API、Worker 和管理端。代理对图片接口允许 3 MiB JSON，请关闭请求体及敏感参数日志。

1. 使用已有的微信支付普通服务商连接，核实特约商户进件权限。在「应用管理 → 微信进件」选择应用和服务商，按官方规则填写行业名称、结算规则 ID、是否需要行业资质并确认启用。模拟渠道不能办理。
2. 业务后台按已批准租户、主体和授权小程序构造稳定的 `scope`，服务端以应用凭证查询申请、上传图片和提交。支持企业、个体工商户及以大陆居民身份证办理的法定代表人或经营者。每张 PNG/JPEG 最大 2 MiB，回执绑定应用、范围、连接、配置版本和资料类型，有效一小时。不得把 Hub 应用密钥、签约地址或证件写入客户端持久存储。
3. Hub 用同一业务编号核实超时请求，退回后按当前版本补件，撤销后可重新申请。Worker 继续查单，业务后台可主动刷新。仅向本店授权人展示本次查询取得的官方二维码，由本人微信核验和签约。停用新申请不会中止原单查询，须保留原服务商连接。
4. 仅官方 `FINISHED` 结果生成关联到该应用的未启用商户，默认无退款权限。管理员在「商家接入」核验主体全称、收款、AppID、分账与退款授权及证据，核准应用关联权限和协议。业务系统继续按店核验后开放交易。进件表只保留申请范围、业务编号、商户简称、状态、关联及调度信息，证件、银行账号和临时签约链接不落库。

微信协议依据见[服务商进件](https://pay.wechatpay.cn/doc/v3/partner/4012719997)、[按业务申请编号查询](https://pay.wechatpay.cn/doc/v3/partner/4012697168)及[签约流程](https://pay.wechatpay.cn/doc/v3/partner/4012062375)。

## 总部代办与自动核验

1. 支付超级管理员在「服务费协议」选择应用，填写实际分账接收商户号与公司全称、默认费率、新签协议上限和依据。应用、支付服务商身份和接收账户分别校验，系统不会从服务商号推断接收账户。
2. 业务总部确认委托后代办进件，只把本店登录入口交给店主。微信签约后，店主可在线确认首份服务费协议。已有商户或特殊条款可录入有授权依据的协议，填写可调整上限时需核对商家同意范围。旧协议默认固定。
3. 在「进件与签约」查看待办，在「商家接入」核实主体、受理关系、产品、AppID、退款与回退授权。核对凭据后可逐店开启自动核验。Worker 通过真实服务商连接核对本店可分账比例并登记该协议的公司接收方。启用自动核验会向微信提交接收方登记，请事先核准接收方和操作权限。
4. 成功核验后约 12 小时安排复核，过期 24 小时阻断新必分账交易。渠道请求失败即清除有效核验结果，自动重试至少间隔 5 分钟。失败、缺权限和未完成项在管理台查看，没有新增外部消息发送。新商户未默认授权自动核验、退款或收款。
5. 调价预览按当前条件估算，定时操作按北京时间选择，在生效时读取实际协议及核验情况。仅支付超级管理员可发布，使用现有按次确认和审计。更换接收商户或提高已签上限须重新签约核验。修改默认规则不改写原协议、历史订单或退款。详见[接入约定](docs/integration.md#服务费协议与生效时间)。

升级前备份并验证恢复，先执行 `004_fee_rules.sql` 对应的项目迁移，再更新 API、Worker、管理台及业务系统。不修改已有开关或连接。

## 微信小程序虚拟支付

按需将 `WECHAT_VIRTUAL_CONNECTIONS_FILE` 指向服务端只读凭据文件，空值禁用。内容为 JSON 数组，每项包含 `application_id`、`app_id`、`offer_id`、整数 `env`（0 正式或 1 沙箱）和 `app_key`。每个小程序只允许一项，应用和环境须与业务订单一致。使用微信模式，禁止在模拟实例加载真实凭据。

应用服务端调用 `/v1/virtual-payments/{operation}`。Hub 固定订单商品和金额，`launch` 返回供小程序使用的渠道签名，登录会话签名由业务服务完成。`query` 和 `deliver` 需要按应用、操作、小程序、订单及环境绑定的 60 秒加密临时授权。Hub 在发货通知前核对实付金额和原渠道订单。只在微信要求的上游协议中使用解密后的接口令牌，禁记请求 URL 和请求体。不得用普通 JSAPI 代替虚拟支付。保持旧单查验配置，见[微信虚拟支付查单](https://developers.weixin.qq.com/miniprogram/dev/server/API/VirtualPayment/api_query_order)。

## API 与 SDK

完整业务 API 见 [api/openapi.yaml](api/openapi.yaml)，运行后也可访问 `/api/openapi.yaml`。业务调用使用 `Authorization: Bearer <应用凭证>`。创建意图和退款必须提供稳定的 `Idempotency-Key`；相同键不允许更换请求参数。

```typescript
// 仅业务服务端使用，不能放在小程序或商家浏览器。
import { PaymentHub, verifyWebhook } from './sdk/typescript/index.ts';

const hub = new PaymentHub(process.env.PAYMENT_HUB_URL!, process.env.PAYMENT_HUB_KEY!);
const intent = await hub.createIntent(`order:${businessOrder.id}`, {
  merchant_id: merchant.hubMerchantID,
  business_order_no: businessOrder.id,
  amount: 10000, // 100 元，整数分；以业务服务端订单价格为准
  currency: 'CNY',
  description: '商品订单',
});
const payment = await hub.createAttempt(intent.id, {
  scene: 'JSAPI',
  openid: consumer.openidInThisMerchantMiniProgram,
});
const attempt = payment.operations?.find(o => o.kind === 'PAY');
// launch 未就绪时查询 hub.payment(intent.id)，不要另换单号重复收费。
// JSAPI 的 appId 对应当前商家小程序；Native 返回 code_url。
```

[Go 客户端](sdk/go/client.go) 提供相同业务能力。[Webhook 协议及现有系统接入说明](docs/integration.md) 包含通知验签、权限、敏感操作和恢复 API。

## 资金处理约定

- `SUCCEEDED` 支付不被分账失败、后来的处理中通知或退款覆盖。
- 所有外部资金操作先落库，网络调用不持有 SQL 事务。未知结果保留原渠道号查询；只在渠道确认不存在后按原请求重放。
- 首次分账前置校验明确证明未提交资金请求时，可以恢复待执行；这不会冒充一次远端资金失败。
- 退款预占包含排队、处理中和未知退款。服务费回退不超过原公司接收方实际成功收到的额度。
- 商家资金策略 `RETURN_FIRST` 默认先回退相应服务费，再退款；已确认余额足够的商家可配置 `CONSUMER_FIRST`。消费者退款和退佣结果分别记录。
- 已成功分账后先确认接收方 `SUCCESS`，再单独解冻。`FINISHED` 本身不证明服务费到账。
- 履约等待不无限延长。支付后第 28 天起记录临近截止告警，第 29 天对未提交分账的订单转入解冻并保留未收服务费。已提交但未知的操作必须先核对。
- 已确认最终失败的分账 / 回退可以由管理员提供凭据后重试。服务端再次查询原单，并重新检查剩余额度；不会对 `UNKNOWN` 换单重试。
- 每日北京时间 10:30 后对有资金事实的商家生成前一日对账任务，补齐最近 7 天；更早日期可手工创建，最多 90 天。
- 免佣账户不强制开通分账产品来下载交易账单。`NO_STATEMENT_EXIST` 只有与本地无成功、无未定资金操作一致时才记为无流水，否则继续重试。未知 CSV 格式、金额、商户或摘要异常不会标记核验成功。

资金事实、渠道证据、账单、协议和审计有数据库只追加约束。对账差异的“处理完成”只记录凭据，不改渠道事实，也不修改原金额。

## 验证

已运行的检查、浏览器证据及尚未验证的范围见 [验证记录](docs/validation.md)。

```powershell
# 使用独立测试数据库；每个测试创建并删除自己的 schema。
$env:TEST_DATABASE_URL='postgres://paymenthub:password@127.0.0.1:55432/paymenthub_test?sslmode=disable'
.\scripts\check.ps1

# Linux / 已配置 C 编译器时进一步运行并发检测。
go test -race ./...
```

未提供 `TEST_DATABASE_URL` 时只运行不需要数据库的测试，并明确跳过集成测试。核心测试覆盖重复请求、通知重复与乱序、并发退款、分账响应丢失、分账前置失败恢复、授权撤销、历史规则与账户、先退佣的恢复顺序、取消时发现付款、部分 / 全额退款、独立退佣失败、账单差异、Webhooks 重试、签名和只追加约束。

## 部署与边界

- API 与 Worker 必须使用同一数据库、主密钥、环境和连接身份配置。Worker 可以多实例并发领取，租约只控制任务领取，渠道操作号承担资金幂等。
- 开发、测试和生产使用独立数据库；启动时发现其他环境的应用会拒绝运行。
- 在已有认证后台中验证人的身份和操作权限，再由受信后端代理管理 API。当前独立令牌是可运行的接入边界，不替代你的现有用户认证、细粒度管理员角色和组织审计。
- 生产使用受控 HTTPS 入口、Secret 存储和 PostgreSQL 最小权限业务账号；迁移账号与业务账号分开。备份数据库的同时保管主密钥，丢失主密钥无法恢复加密的 Webhook 密钥。
- 退款余额不足、接收方未同意回退、渠道风控等需要在真实账户处理，Hub 保存异常并按原操作跟踪，不假报成功。
- MVP 每个业务订单保留一个支付意图、一个固定支付尝试。过期续付 / 多次已关单尝试序列、更多支付渠道、复杂计费和会计总账未纳入本版。
- 当前直接使用 pgx 的参数化 SQL，未引入 sqlc 生成层或 Redis。人工开通与协议核验先完成一个真实商户，再规模化接入。
- 跨业务系统的商品订单金额核验通过业务端传入的订单事实、SDK 查询和签名事件完成；本项目不会直接读取你其他应用的订单库。旧交易仍由原系统执行退款与对账，同一笔交易只能有一个资金执行方。

上线验收仍需用一个真实商户验证小额付款、分账、解冻、部分 / 全额退款、回退、业务通知和次日两类账单，核对实际资金流水后再切生产流量。
