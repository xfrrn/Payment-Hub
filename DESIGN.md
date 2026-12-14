---
name: Payment Hub
description: 商家独立收款、资金事实逐笔核验的中性财务工作台
colors:
  ink: "#18181b"
  surface: "#fff"
  muted: "#71717a"
  rule: "#e4e4e7"
  control-border: "#d4d4d8"
  secondary-text: "#52525b"
  soft-surface: "#f4f4f5"
  quiet-surface: "#fafafa"
  primary-hover: "#333338"
  danger: "#b42318"
  success-text: "#166534"
  success-surface: "#ecfdf1"
  waiting-text: "#92400e"
  waiting-surface: "#fffbeb"
  error-text: "#a02121"
  error-surface: "#fef2f2"
  error-border: "#f1c8c8"
  chart-paid: "#22c55e"
  chart-refunded: "#ef4444"
typography:
  headline:
    fontFamily: "Geist, Segoe UI, Microsoft YaHei, PingFang SC, sans-serif"
    fontSize: "25px"
    fontWeight: 700
    lineHeight: 1.4
    letterSpacing: "-0.025em"
  title:
    fontFamily: "Geist, Segoe UI, Microsoft YaHei, PingFang SC, sans-serif"
    fontSize: "16px"
    fontWeight: 650
  body:
    fontFamily: "Geist, Segoe UI, Microsoft YaHei, PingFang SC, sans-serif"
    fontSize: "14px"
    fontWeight: 400
  body-copy:
    fontFamily: "Geist, Segoe UI, Microsoft YaHei, PingFang SC, sans-serif"
    fontSize: "14px"
    lineHeight: 1.7
  label:
    fontFamily: "Geist, Segoe UI, Microsoft YaHei, PingFang SC, sans-serif"
    fontSize: "13px"
    fontWeight: 500
  metric:
    fontFamily: "Geist, Segoe UI, Microsoft YaHei, PingFang SC, sans-serif"
    fontSize: "27px"
    fontWeight: 700
    lineHeight: 1.3
    letterSpacing: "-0.025em"
  small:
    fontFamily: "Geist, Segoe UI, Microsoft YaHei, PingFang SC, sans-serif"
    fontSize: "12px"
    lineHeight: 1.6
  mono:
    fontFamily: "Geist Mono, Consolas, monospace"
    fontSize: "12px"
rounded:
  compact: "4px"
  control: "6px"
  panel: "8px"
  dialog: "10px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  field: "18px"
  section: "20px"
  panel: "24px"
  page: "32px"
components:
  button-primary:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.surface}"
    rounded: "{rounded.control}"
    padding: "8px 14px"
  button-primary-hover:
    backgroundColor: "{colors.primary-hover}"
    textColor: "{colors.surface}"
  button-secondary:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "8px 14px"
  button-text:
    textColor: "#27272a"
    padding: "3px 0"
  input:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "8px 11px"
    width: "100%"
  navigation:
    backgroundColor: "{colors.soft-surface}"
    rounded: "{rounded.control}"
    padding: "4px"
  status:
    backgroundColor: "{colors.soft-surface}"
    textColor: "{colors.secondary-text}"
    rounded: "{rounded.compact}"
    padding: "3px 7px"
  card:
    backgroundColor: "{colors.surface}"
    rounded: "{rounded.panel}"
  metric-card:
    rounded: "{rounded.panel}"
    padding: "22px 24px"
  dialog:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.dialog}"
    padding: "25px"
---

# Design System: Payment Hub

## Overview

**Creative North Star: "资金核验工作台"**

Payment Hub 沿用用户指定的 Dashboard-finance-tracker：白色工作面、黑色主按钮、灰底页签和紧凑财务信息。视觉服务于管理员逐笔核验资金事实，颜色主要区分渠道状态与支付／退款数据。

本文件从最终 CSS 与 React 提取；源码发生变化时同步更新。模板出处为 D:/codes/SEO/前端模板/Dashboard-finance-tracker，映射见 docs/frontend-template.md；用户的模板选择覆盖此前随机探索方向。

**Key Characteristics:**

- 中性白底、细灰边框、克制阴影。
- 等宽数字便于核账，业务 ID 与结构化证据使用等宽字体。
- 状态同时有中文文字，Mock、等待、错误和成功各有明确语义。

## Colors

### Primary

墨黑用于正文、主操作、焦点和输入光标；主按钮悬停使用 primary-hover。绿色不是品牌主色。

### Neutral

surface 是白色工作面；muted 用于说明，secondary-text 用于次要状态文字。rule 分隔卡片与表格，control-border 用于表单。soft-surface 承载页签和证据块，quiet-surface 承载提示、行悬停与资金分组。

### Semantic

success-*、waiting-*、error-* 分别表示成功、处理中／未知、失败／差异。danger 用于异常计数和错误强调。chart-paid、chart-refunded 只编码支付与退款系列；保留图例、数值和状态文字，不能仅靠颜色传达结论。

## Typography

正文完整栈见 frontmatter：Geist → Segoe UI → Microsoft YaHei → PingFang SC → sans-serif。当前源码没有字体导入或内置字体文件；Geist 不可用时使用系统 fallback，中文由可用中文字体渲染。保留模板的 Geist／Geist Mono 选择。

基础字号为 body；页面标题用 headline，卡片标题用 title，汇总数值用 metric，说明用 small。三级标题（15px / 650）和对话框标题（19px）按现有组件使用，不扩展营销展示字体。根节点启用 tabular-nums 与 font-synthesis: none；业务／渠道 ID 使用 mono，结构化证据块使用 Consolas（11px / 1.7）。

## Layout

以源码 web/admin/src/style.css、dashboard.tsx、common.tsx、main.tsx 为准。内容区居中，最大宽度（1600px），桌面水平边距使用 page，上边距使用 panel；顶栏高（72px）。常规卡片间距使用 panel，四张 KPI 卡间距使用 lg，表单列距使用 field。

交易总览的顺序为标题与对账入口、四张 KPI（支付成功金额、消费者已退款、服务费净实收、待处理异常）、灰色页签、资金概览与最近交易、资金核对。两块概览面板按 **4:3 宽度比例**分栏；这不是图表的纵横比。柱图保持高度（290px），宽度为 max(日数 × 80 + 70, 500)px，在可聚焦的独立区域横向滚动；保留日期、坐标、图例和元单位。

- 视口 ≤1080px：概览面板单列，KPI 两列。
- 视口 ≤720px：内容边距（18px 16px 0），顶栏高（66px）；标题（23px）、KPI 数值（23px）；KPI 仍为两列，间距（12px）、内边距（17px 15px）。
- 同一手机断点：表单、核验项与详情单列；资金三分组纵排；表格保留最小宽度（640px）并独立横滚。主导航保留单行横滚。
- 对话框桌面宽 min(530px, 100% − 32px)，宽版上限（840px）；手机宽 100% − 20px、内边距（20px），最大高度 100dvh − 24px，可纵向滚动。

## Elevation & Depth

细边框构成主要层次，阴影只做结构提示：卡片（0 1px 2px #18181b05）、选中页签（0 1px 3px #18181b14）、对话框（0 18px 60px #18181b30）。原生模态背景使用（#09090b66）。不引入渐变或发光层。

## Shapes

控件使用 control 圆角，选中页签与状态使用 compact，卡片和资金分组使用 panel，对话框使用 dialog。分隔线为（1px）；最近交易图标容器为圆形（36px），图例标记圆角（2px），柱端圆角（3px）。

## Components

- **Buttons:** 主按钮墨黑白字；次按钮白底细边框，悬停 soft-surface；文字按钮在悬停时出现下划线。按钮背景过渡（120ms ease-out）；禁用状态透明度（0.48）且显示禁止光标。普通按钮最小高（38px），文字按钮最小高（30px），内容可撑高。
- **Inputs:** 白底、control-border 边框，真实 label；输入控件最小高（40px），textarea 最小高（84px）。按钮、链接和表单的 focus-visible 为墨黑轮廓（2px），外偏（3px）。不删除原生校验。
- **Navigation:** 灰底页签容器、白色当前项，当前页面保留 aria-current；通知子页签使用 aria-pressed。主导航在小屏自身横滚。
- **Cards / tables:** 白底细边框；卡头内边距（22px 24px 16px），KPI 内边距见 frontmatter。金额列右对齐且不换行；长 ID／URL 可断行，表格在自身容器滚动。
- **Status:** 紧凑矩形标签，文字（11px / 500 / 1.4）；中文状态与颜色共同表达渠道结果，未知与处理中不能视作成功。
- **Dialogs / feedback:** 使用原生 dialog.showModal() 与标题关联，保留键盘、关闭与焦点行为。表单校验和执行错误在当前对话框以 role=alert 呈现；加载和一般结果用 role=status。执行中禁用重复提交，prefers-reduced-motion 下移除过渡。
- **Fund flow:** 订单详情把消费者支付、服务费净实收、剩余资金并列分组；手机纵排。Mock 标识同时出现在工作台和对应订单内。最近交易整行可操作，提供具体订单的可访问名称。

**The Money Meaning Rule.** 支付成功、服务费净实收、剩余资金解冻分开呈现；解冻不能表述为银行卡到账。

**The Real State Rule.** 读取失败或仍在加载时，显示当前状态，不把缺失数据展示成已确认的零金额。成功返回且无记录时才显示空态。

**The Confirmation Rule.** 受保护写操作提交前展示具体对象与适用金额／接收方；对话框内保留错误、核验凭据和执行中状态。结果未知时先查原单。

## Do's and Don'ts

### Do

- Do 保留用户选定模板的白底、黑色操作按钮与灰色页签。
- Do 从 API 读取真实记录；Mock 环境和 Mock 订单都明确标注。
- Do 保留金额右对齐、状态文字、表单标签、键盘焦点与当前任务内的错误。
- Do 小屏保留图表字号和高度，让图表、页签及表格在各自容器内横向滚动。

### Don't

- Don't 把绿色图表或成功状态扩展成全站主色。
- Don't 用虚构增长率、经营数据或假零填充加载失败。
- Don't 合并支付、服务费分账和解冻的资金含义，或提供手动改为真实支付成功的入口。
- Don't 在模板适配中引入未使用的理财示例、装饰资产或框架依赖。
