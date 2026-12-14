# 管理台模板来源

用户指定从 `SEO/模版` 文件夹选模板参考。实际目录为 `D:/codes/SEO/前端模板`，本项目选择 `Dashboard-finance-tracker`。

| 模板文件 | 本项目适配 |
|---|---|
| `components/dashboard-page.tsx` | 四张汇总卡、页签导航、4:3 财务概览与最近交易 |
| `components/overview.tsx` | 带坐标网格和图例的支付 / 退款柱状图 |
| `components/recent-transactions.tsx` | 交易标识、描述、金额和状态的紧凑列表 |
| `components/ui/card.tsx` | 白色背景、细边框、8px 圆角及卡片留白 |
| `components/ui/button.tsx` | 黑色主按钮、白色次按钮与明确焦点样式 |
| `app/globals.css` | 中性色、表单、表格和状态语言 |

保留现有 React + TypeScript / Vite 工程，通过 CSS 和页面组件适配，不复制模板中未使用的贷款、储蓄、个人理财示例、分析埋点或 Next.js 依赖。所有数据由 Hub API 返回；Mock 环境及订单明确标注。

资金操作仍保持原生对话框的键盘和焦点处理，当前任务内显示错误，提交前核对具体商家、应用、订单、接收方与适用金额。视觉约定见 `DESIGN.md`，截图及浏览器检查见 `.impeccable/review/`。
