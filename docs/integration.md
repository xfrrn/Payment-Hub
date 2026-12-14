# 接入现有应用

Payment Hub 不负责消费者认证、商品价格、库存或履约决策。现有业务服务端负责这些事项，再通过应用凭证调用 Hub。每个应用一套密钥，可关联多个商家；OpenID 必须来自实际调起支付的商家小程序。

## 应用权限

所有 `/v1` 接口使用应用 Bearer 凭证。每次读写都会核对应用与商家的有效关联。退款还要求关联上的 `can_refund=true`。商家撤销分账授权只阻止新的必分账交易；历史查单和退款继续使用原交易快照。

金额一律为整数分，币种首期固定 `CNY`，单笔范围 1 到 100,000,000 分。费率只来自生效协议。客户端不能传任意渠道商户号、接收人、费率或转账金额。

创建意图、发起退款时把幂等键保存到业务订单。请求超时后复用原键及原参数；不要生成新订单重试扣款。支付尝试自身固定渠道号、场景和 OpenID，重复调用不会新增渠道交易。

## 服务费协议与生效时间

- `GET /v1/merchant-onboarding/{scope}` 在微信进件完成后附带 `checks`，符合条件且尚无协议时返回 `fee_offer`。业务服务端限定店主身份，展示接收全称与尾号、费率、最高比例、含运费实付基数、四舍五入到分、调价和退费规则。代办人员不得获得临时微信签约链接或代签。
- 店主明确同意后，业务服务端用当前会话的操作者标识与原应用凭证提交 `POST /v1/merchant-onboarding/{scope}/accept-fees`。Hub 依次核实范围、签约状态、商户绑定和当前规则。相同协议重复确认幂等，已变更则刷新重读。成功后重新查询进件状态。确认商业协议不会授予微信收款、分账、回退或退款权限。
- `GET /admin/fee-settings?application_id=…` 返回当前版本、默认规则和各店情况。`POST /admin/fee-rules` 要求支付超级管理员和操作确认，带读取时的应用级 `revision` 及依据。`DEFAULT` 包含接收商户、全称、费率和新签上限。`FIXED`、`WAIVE`、`FOLLOW` 必须指定对应应用当时生效的 `agreement_id`，不能修改接收方或上限。时间为空立即生效，预约须提交带时区的未来时间。历史记录见 `GET /admin/fee-rules?application_id=…`。
- 每 100 基点等于 1%。固定旧协议没有 `ceiling_bp`，不参与调价。单店规则优先。跟随默认时只选择同一接收方、协议范围内且符合已核验微信上限的最新规则。更换接收方不迁移旧协议。比例为零不解除必分账协议的其他准入检查。授权失效、核验过期或渠道不可用时，停止新必分账支付。费率按读取时生效，不依赖通知送达。
- 可调价业务在创建订单时立即创建支付意图，传 `expected` 及 `order_expires_at`（晚于当前且不超过 24 小时），保存意图 ID。此步不发起微信下单。用户支付时复用意图和原费率，重新核对收款绑定、渠道授权与原协议。若业务建单未提交，不得为孤立意图发起支付尝试。已支付订单按原费率及累计成功退款后剩余成交额计算应收。
- 本地验收用隔离 PostgreSQL 和测试渠道，覆盖两端代办与店主确认、不同角色、调价并发与定时、授权失败、待付款保价、退款回退和对账。未用真实微信账户或资金验收。

## Webhook

Hub 在确认资金事实与写入 Outbox 的同一个事务里生成业务事件。Worker 至少投递一次；连续 12 次失败后进入 `DEAD`，管理员可以重投同一事件 ID。

标准事件：`merchant.readiness_changed`、`payment.succeeded`、`payment.closed`、`refund.succeeded`、`refund.failed`、`commission.collected`、`commission.returned`。异常还会产生 `commission.failed`、`commission.return_failed`、`funds.unfreeze_failed`，解冻成功产生 `funds.unfrozen`。

通知头：

| Header | 内容 |
|---|---|
| `Payment-Hub-Event-ID` | 不变的事件 ID |
| `Payment-Hub-Timestamp` | 本次投递的 Unix 秒时间戳 |
| `Payment-Hub-Version` | `v1` |
| `Payment-Hub-Signature` | `v1=` 加 HMAC-SHA256 十六进制摘要 |

签名原文：`v1\n{事件ID}\n{时间戳}\n{HTTP原始body}\n`。使用创建应用时发放的独立 Webhook 密钥，不能使用应用 API key 或微信 APIv3 密钥。时间偏差容许五分钟，每次重投重新签名；事件 ID 保持不变。

```typescript
import { verifyWebhook } from '../sdk/typescript/index.ts';

const rawBody = await request.text();
const event = await verifyWebhook(webhookSecret, request.headers, rawBody);
// 在自己的一个数据库事务内：
// 1. INSERT processed_events(event.id)，唯一约束实现幂等；
// 2. 匹配 application_id / merchant_id / business_order_no；
// 3. payment.succeeded 时校验订单金额，更新业务支付状态；
// 4. 创建履约任务，然后提交。
// 重复事件返回 2xx；不能在事务提交前应答成功。
```

商家账户、协议、授权或核验变化会发送 `merchant.readiness_changed`。该事件用于提示重新调用准备度 API，不作为授权凭证；新交易仍逐请求校验。

Go 使用 `paymenthub.VerifyWebhook(secret, request.Header, rawBody, time.Now())`。

各资金事件的 `data.amount` 是原订单金额；本次具体操作由 `data.operation_id` 关联，可查询支付意图的 `operations` 获得操作金额。退款事件不要把原订单金额误当作本次退款金额。协议版本为 `2026-01`，接收方应忽略未知事件类型，并用主动查单补偿。

## 管理 API

生产管理 API 仅供支付中心使用。启用总部登录后，`GET /auth/start` 写入临时 HttpOnly 验证 Cookie，仅向固定总部源发出 S256 挑战。总部核验当前账号后将 60 秒一次性授权码通过表单 POST 到 `/auth/callback`。Hub 校验来源，并使用专用服务端密钥和浏览器证明换取仅能复核身份的授权。禁止记录请求正文、Cookie、授权头及验证码。角色配置见[总部账号一键登录](../README.md#总部账号一键登录)。

后续请求使用仅限本站的 Secure、HttpOnly 会话 Cookie。每次请求校验支付角色及当前总部账号有效性。服务端验证失败时拒绝请求。`POST /auth/logout` 及管理写请求均要求同源与 `X-Hub-Request: 1`。仅给本次操作发送短信时携带 `X-Hub-Proof: send`，此时不执行业务。执行时移除发送头并用 `X-Admin-Confirmation` 提交验证码。验证码绑定当前会话、HTTP 方法、目标、幂等键及正文，消费成功后不可复用。只读部署不发送操作短信。

未配置总部登录时，独立服务端代理使用 `ADMIN_TOKEN`，写操作额外使用 `ADMIN_CONFIRMATION_TOKEN`。仅 development 管理台允许本地令牌调试。

| 路径 | 能力 |
|---|---|
| `GET /admin/overview` | 基于资金事实汇总 |
| `GET/POST /admin/applications` | 应用列表 / 创建及一次性凭证 |
| `PUT /admin/applications/{id}` | 通知地址与启用状态 |
| `POST /admin/applications/{id}/rotate-key` | 应用密钥轮换 |
| `GET/POST /admin/application-merchants` | 商家范围及独立退款权限 |
| `GET/POST /admin/merchants` | 商家列表 / 人工配置 |
| `PUT /admin/merchants/{id}` | 绑定、开通凭据、授权、风险及退款策略 |
| `GET /admin/merchants/{id}/readiness?application_id=...` | 两类准备度 |
| `POST /admin/merchants/{id}/verify` | `{application_id}`，渠道核验 |
| `GET/POST /admin/agreements` | 协议历史 / 新增生效版本 |
| `GET /admin/connections` | 非敏感渠道身份 |
| `GET /admin/payments` | 按商家、状态、业务订单筛选 |
| `GET /admin/payments/{id}` | 订单全链路和结果证据 |
| `POST /admin/payments/{id}/fulfillment` | 确认履约条件 |
| `GET /admin/operations` | 退款、分账、回退和解冻操作 |
| `POST /admin/operations/{id}/query` | 核验原渠道操作 |
| `POST /admin/operations/{id}/retry` | `{reason}`，先确认原单最终失败，再新建剩余额度重试 |
| `POST /admin/refunds` | 人工退款，参数及幂等规则同业务接口 |
| `GET /admin/fund-facts?payment_id=...` | 不可覆盖的资金事实 |
| `GET/POST /admin/reconciliation-runs` | 原账户按日对账 |
| `POST /admin/reconciliation-runs/{id}/retry` | 重试失败任务 |
| `GET /admin/reconciliation-runs/{id}/bills/{kind}` | 下载保存的 `TRADE` / `SHARING` 账单 |
| `GET /admin/differences?run_id=...` | 双向对账差异 |
| `POST /admin/differences/{id}/resolve` | `{resolution}`，保存处理证据 |
| `GET /admin/outbox`、`GET /admin/inbox` | 通知送达及渠道接收 |
| `POST /admin/outbox/{id}/retry` | 重投 `DEAD` 通知 |
| `GET /admin/audit` | 只追加的审计日志 |

列表使用 `page` / `page_size`，返回 `{items,page,page_size,has_more}`，每页最多 100 条。只读列表不返回应用 key、加密后的 Webhook secret 或微信私钥。

商家人工配置的能力状态须附凭据；只有渠道核验能设置核验时间、接收关系和比例上限。核验结果有效 24 小时，Worker 在 12 小时后刷新。真实回退同意、受理关系、AppID 关联和风控须在商户平台核验，录入商户号不能代替授权。

服务端应用的 `GET /v1/merchants/{id}/readiness` 同时返回渠道绑定、生效协议摘要、核验时间及 `can_refund`。真实微信下，应用的退款权限与商户的服务商 API 退款授权证据都齐备时才报告 `can_refund=true`。管理员应从微信支付已签约商户资料抄录并核对收款主体全称，将名称和审核证据分别保存。应用可以将 `verified_legal_name` 和自身的已批准主体对照。

已接入多租户绑定的应用创建支付意图时附 `expected`，其中包含 `connection_id`、`provider`、`sub_mchid`、`sub_appid`、`agreement_id`、`agreement_version`、`refund_strategy`，真实微信还应附 `verified_legal_name`。Hub 在事务内核对快照及退款权限后才创建意图，在新建渠道支付尝试前再次核对。旧应用继续使用原请求格式。

## 异常恢复

- 支付、退款、分账、回退或解冻结果未知：查原操作，不能换渠道或换单号补扣。
- 分账前置校验失败但从未发出资金请求：暂停该分账，退款和截止解冻仍能推进。
- 分账接收方明确失败：修复真实接收关系 / 账户后，在仍冻结且无退款占用时提交核验后重试。已经解冻不能继续补分账，差额保持待处理。
- 回退明确失败：先在接收账户修复原因，再核验后重试。`RETURN_FIRST` 策略下退款等待实际回退成功；`CONSUMER_FIRST` 下已成功消费者退款不会被回退失败覆盖。
- 消费者退款 `ABNORMAL`：保留退款额度，按微信原退款单处理异常，不能新建一笔重退。
- 账单未出或格式不能识别：保留错误并重试 / 人工处理，不能把空文件当成零差异。下载先核对受信 URL 和渠道给出的 SHA1，再保存自身 SHA256 摘要。
- 对账差异只记录处理凭据；查单获得的渠道证据才能改变资金结果。

## 真实资金验收

用真实商家从小额开始，逐项核对：商家独立小程序下单、实际收款商户、平台接收方、当前比例、成功分账接收人、剩余资金解冻、先退佣及先退款两种条件、重复通知、查询补偿、部分和全额退款、次日交易与分账账单。

商家原后台仍负责原有用户和组织授权。切换按应用进行，旧交易由原资金执行系统继续处理，不让新旧 Worker 同时重试。
