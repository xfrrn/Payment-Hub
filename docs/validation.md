# MVP 验证记录

## 总部账号登录（2026-12-14）

隔离 PostgreSQL 上通过 42 项 Go 测试，无跳过。通过 Go vet、build、TypeScript SDK 两项测试与管理端构建。验证授权范围、角色越权、登录发起浏览器绑定、退出、过期、撤权、敏感操作确认、静态管理令牌隔离和渠道关闭保护。

与总部 API 在本机使用测试身份完成 Chromium 联调。验证密码、短信、未授权账号拒绝、双入口、刷新、退出、只读进件列表。另在独立测试库使用开发渠道验证发送确认短信不写入应用，正确验证码只执行一次并按操作人审计。没有调用真实短信或微信渠道。

## 既有资金流程

最后验证：2026-11-05，北京时间。验证对象为本工作区代码、真实 PostgreSQL 18.3 与持久化 Mock 渠道，未使用真实微信商户凭证。

| 检查 | 结果与范围 |
|---|---|
| `go test ./... -count=1` | 通过。已设置 `TEST_DATABASE_URL`，运行 PostgreSQL 与 HTTP 集成测试，未跳过数据库测试。各测试使用独立 schema，结束后清理。 |
| `go vet ./...` | 通过。 |
| Linux 编译 | Go 1.27.3，`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o .cache/linux/ ./cmd/...` 通过，包含 API、Worker、迁移与 seed。 |
| 前端构建 | `npm --prefix web/admin run build` 通过 TypeScript 检查与 Vite 生产构建。 |
| TypeScript SDK | `node --test sdk/typescript/index.test.ts` 两项通过，覆盖原文签名、时效、篡改、整数金额和 URL 边界。 |
| 退款保护的变异检查 | 临时反转可退额度比较，`TestUnknownRefundReservesFunds` 按预期失败；恢复原文件后测试通过。 |
| 环境隔离 | 以 `HUB_ENV=test` 启动到已有开发应用的数据库，服务按预期拒绝启动。 |
| 依赖检查 | 已执行 `govulncheck`，未发现漏洞；安装前端依赖时 npm audit 报告 0 项。此结果不代替后续持续扫描。 |
| 部署配置 | `docker compose config --quiet` 通过；OpenAPI YAML 已解析，包含 20 个路径。 |
| 本地服务 | API、Worker 已运行；`/healthz`、管理台首页与 `/api/openapi.yaml` 返回 HTTP 200。 |
| 浏览器 | 已检查 11 个页面，未捕获页面脚本异常；覆盖 1440px 桌面与 390px 手机、订单弹窗、输入错误和请求失败反馈。 |

数据库回归覆盖支付与退款幂等、并发退款额度预占、重复和乱序通知、分账响应丢失后查原单、撤销授权后历史退款、不可变规则与账户快照、消费者退款与退佣各自失败、先退佣的恢复顺序、履约和冻结截止、已付款订单取消、Webhook 重试与死信、对账差异及只追加约束。

补充的 `TestPostgresMissingBillCannotHideMoneyOrPoisonRetry` 已单独运行通过：无流水日允许渠道无账单；未知或成功资金存在时拒绝缓存空账单；随后正常账单可以重试并完成核对。

微信 Adapter 的解析测试覆盖：只有目标接收方明确 `SUCCESS` 才计入分账收入；整体 `FINISHED` 缺少目标结果时继续核验原单；退款 `ABNORMAL` 保留预占；成功流水使用渠道实际完成时间。查询结果允许省略固定人民币币种，但显式其他币种仍保留并由资金验证拒绝。

## 界面证据

使用用户指定目录 `D:\codes\SEO\前端模板\Dashboard-finance-tracker` 作为参考，适配记录见 [frontend-template.md](frontend-template.md)。

- [桌面管理台](../.impeccable/review/desktop.png)、[手机管理台](../.impeccable/review/mobile.png)。
- [手机订单弹窗](../.impeccable/review/order-mobile.png)、[表单错误](../.impeccable/review/form-error.png)、[敏感操作请求失败](../.impeccable/review/confirmation-error.png)。
- [14 天图表](../.impeccable/review/chart-14-days.png)：浏览器内注入的 UI 测试数据，无数据库写入；390px 根页面无溢出，图表局部横滚，标签 12px、缩放比例 1。
- [总览请求失败](../.impeccable/review/overview-error.png)：浏览器内模拟 HTTP 503，资金核对区域展示错误，不显示假零金额。

独立界面复核将最后两项修复均评为 resolved，最终 disposition 为 ship；该次结论仅覆盖这两项修复。字体检测的 Geist / Geist Mono 提示因与用户所选模板一致而保留。

## 尚未验证

- 真实微信支付、商户授权、风控、退款资金来源与次日实际账单；上线前须按 [integration.md](integration.md) 完成真实商户小额验收。
- Docker 引擎未运行，未构建或启动容器镜像；已验证 Compose 配置和 Linux 二进制编译。
- 本机未配置 C 编译器，未运行 Go race 检测；CI 已配置 PostgreSQL 与 `go test -race ./...`，远端 CI 尚未运行。
- 本工作区没有现有认证系统或 backend-sdk，已交付独立管理令牌边界、服务端 SDK 与接入说明，未改动其他应用。
