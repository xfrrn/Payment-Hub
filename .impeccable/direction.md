# Payment Hub · 本地模板适配

MODE: Operate。用户明确要求从 SEO 模板文件夹选择模板参考，沿用既有模板语言，不重新发明视觉世界。

REFERENCE: `D:/codes/SEO/前端模板/Dashboard-finance-tracker`。依据为 `components/dashboard-page.tsx`、`overview.tsx`、`recent-transactions.tsx`、`components/ui/card.tsx`、`components/ui/button.tsx` 和 `app/globals.css`。模板未带已渲染截图；已读取其完整页面与组件源码。

## THESIS

管理员能在一个工作台区分消费者支付、服务费净实收、剩余资金解冻，并能逐笔追溯证据。

## OWN-WORLD

继承用户模板：白底与中性色、黑色按钮、8px 汇总卡、紧凑页签、绿色支付与红色退款柱、原生表单及数据表。品牌为 Payment Hub。仅业务 ID 使用等宽字体，中文采用系统无衬线。

## STORY

Operate 的任务顺序：核对环境 → 阅读实际资金汇总 → 在页签切换交易/接入/核验 → 查看原订单与资金操作 → 核对具体对象和金额 → 提交受保护写操作 → 查看当前任务内的结果或错误。没有营销 hero 或虚构收益数据。

## FIRST VIEWPORT

顶部品牌及会话工具；明确 Mock 提示；交易标题和对账入口；四张真实汇总卡；灰底页签；4:3 比例的资金柱状图与最近交易列表。手机端卡片两列，两个工作区纵排，页签和表格在自身容器内滚动。

## FORM

模板的四卡 + 页签 + 财务概览 / 最近交易为布局基线。订单详情独立展示支付、服务费实收、解冻，手机纵向排列。所有写操作的确认包含对象与适用金额；表单校验和请求失败在当前对话框内以 role=alert 展示。订单对话框本身保留 Mock 标识。

## Seed and precedence

此前探索的实际 seed 为 `f7afd05d`、assigned index 3。之后用户明确指定模板，该指令覆盖此前探索；本轮直接继承模板，不生成新的随机方向、decision comp、QUALITY BAR 图片或位图资产，也不声称存在这些证据。

## Evidence

浏览器检查 1440×1000、390×844，11 个功能页面；总览与订单详情截图在 review/。这份契约对应用户指定模板适配后的最终截图，不沿用旧的深绿侧栏截图。
