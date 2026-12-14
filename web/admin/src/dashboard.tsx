import type { ReactNode } from 'react';
import { Badge, date, Empty, Heading, LoadState, money, Panel, useResource } from './common';
import type { Overview, Page, Payment } from './types';

// Adapted from the user's Dashboard-finance-tracker: four summary cards, tabs, and a 4:3 overview/recent-transactions grid.
export function Dashboard({
  openOrder,
  navigate,
  navigation,
}: {
  openOrder: (id: string) => void;
  navigate: (page: string) => void;
  navigation: ReactNode;
}) {
  const overview = useResource<Overview>('/admin/overview');
  const orders = useResource<Page<Payment>>('/admin/payments?page_size=6');
  const metrics = overview.data?.metrics || {};
  const exceptions =
    (metrics.failed_operations || 0) +
    (metrics.open_differences || 0) +
    (metrics.dead_webhooks || 0);
  const daily = overview.data?.daily || [];
  const maxValue = Math.max(1, ...daily.flatMap((day) => [day.paid, day.refunded]));
  const graphWidth = Math.max(daily.length * 80 + 70, 500);

  return (
    <>
      <Heading
        title="交易总览"
        description="独立收款，逐笔核对支付与服务费。"
        action={
          <button className="primary" onClick={() => navigate('reconciliation')}>
            查看财务对账
          </button>
        }
      />
      <LoadState error={overview.error} loading={overview.loading}>
        <div className="metric-strip">
          <div>
            <span>支付成功金额</span>
            <strong>{money(metrics.paid)}</strong>
            <small>{metrics.payment_count || 0} 笔支付 · 商家独立收款</small>
          </div>
          <div>
            <span>消费者已退款</span>
            <strong>{money(metrics.refunded)}</strong>
            <small>以渠道确认成功为准</small>
          </div>
          <div>
            <span>服务费净实收</span>
            <strong>
              {money((metrics.commission_collected || 0) - (metrics.commission_returned || 0))}
            </strong>
            <small>
              已分账 {money(metrics.commission_collected)} · 已退佣{' '}
              {money(metrics.commission_returned)}
            </small>
          </div>
          <div>
            <span>待处理异常</span>
            <strong className={exceptions ? 'attention' : ''}>
              {exceptions}
              <em>项</em>
            </strong>
            <small>资金失败、对账差异及通知重投</small>
          </div>
        </div>
      </LoadState>
      {navigation}
      <div className="overview-grid">
        <Panel title="资金概览" aside={<span className="muted chart-period">最近 14 天</span>}>
          <LoadState error={overview.error} loading={overview.loading}>
            {daily.length ? (
              <div className="chart">
                <div
                  className="chart-scroll"
                  tabIndex={0}
                  role="region"
                  aria-label="每日金额图表，可横向滚动"
                >
                  <svg
                    width={graphWidth}
                    height={290}
                    viewBox={`0 0 ${graphWidth} 290`}
                    role="img"
                    aria-label="近14天支付与退款金额柱状图"
                  >
                    {[0, 1, 2, 3, 4].map((step) => (
                      <g key={step}>
                        <line
                          x1="58"
                          y1={230 - step * 48}
                          x2={graphWidth - 14}
                          y2={230 - step * 48}
                          className="chart-grid"
                        />
                        <text x="49" y={234 - step * 48} textAnchor="end">
                          {Math.round(((maxValue / 100) * step) / 4)}
                        </text>
                      </g>
                    ))}
                    {daily.map((day, index) => (
                      <g key={day.date}>
                        <rect
                          className="chart-bar"
                          x={80 + index * 80}
                          y={230 - (day.paid / maxValue) * 192}
                          width="23"
                          height={Math.max(1, (day.paid / maxValue) * 192)}
                          rx="3"
                        >
                          <title>
                            {day.date} 支付：{money(day.paid)}
                          </title>
                        </rect>
                        <rect
                          className="chart-refund"
                          x={108 + index * 80}
                          y={230 - (day.refunded / maxValue) * 192}
                          width="23"
                          height={Math.max(1, (day.refunded / maxValue) * 192)}
                          rx="3"
                        >
                          <title>
                            {day.date} 退款：{money(day.refunded)}
                          </title>
                        </rect>
                        <text x={105 + index * 80} y="253" textAnchor="middle">
                          {day.date.slice(5)}
                        </text>
                      </g>
                    ))}
                  </svg>
                </div>
                <div className="chart-legend">
                  <span>
                    <i className="legend-paid" />
                    支付成功
                  </span>
                  <span>
                    <i className="legend-refunded" />
                    消费者退款
                  </span>
                  <small>单位：元</small>
                </div>
              </div>
            ) : (
              <Empty title="等待第一笔支付">真实交易或已标记的 Mock 渠道记录会出现在这里。</Empty>
            )}
          </LoadState>
        </Panel>
        <Panel
          title="最近交易"
          aside={
            <button className="text-button" onClick={() => navigate('payments')}>
              全部订单
            </button>
          }
        >
          <LoadState error={orders.error} loading={orders.loading}>
            {orders.data?.items.length ? (
              <div className="recent-transactions">
                {orders.data.items.map((payment) => (
                  <button
                    className="recent-transaction"
                    key={payment.id}
                    onClick={() => openOrder(payment.id)}
                    aria-label={`查看订单 ${payment.business_order_no}`}
                  >
                    <span className="transaction-avatar" aria-hidden="true">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7">
                        <path d="M4 8h15m-4-4 4 4-4 4M20 16H5m4-4-4 4 4 4" />
                      </svg>
                    </span>
                    <span className="transaction-description">
                      <strong>{payment.business_order_no}</strong>
                      <small>
                        {payment.description} · {date(payment.created_at)}
                      </small>
                    </span>
                    <span className="transaction-result">
                      <strong>{money(payment.amount)}</strong>
                      <Badge value={payment.status} />
                    </span>
                  </button>
                ))}
              </div>
            ) : (
              <Empty title="还没有订单">先完成商家接入，再由业务后端创建支付。</Empty>
            )}
          </LoadState>
        </Panel>
      </div>
      <Panel
        title="资金核对"
        aside={
          <button className="text-button" onClick={() => navigate('sharing')}>
            查看分账与退佣
          </button>
        }
      >
        <LoadState error={overview.error} loading={overview.loading}>
          <dl className="totals">
            <div>
              <dt>应收服务费</dt>
              <dd>{money(metrics.commission_expected)}</dd>
            </div>
            <div>
              <dt>渠道账单手续费</dt>
              <dd>{money(metrics.channel_fees)}</dd>
            </div>
            <div>
              <dt>待确认资金操作</dt>
              <dd>{metrics.pending_operations || 0} 笔</dd>
            </div>
            <div>
              <dt>待处理对账差异</dt>
              <dd>{metrics.open_differences || 0} 项</dd>
            </div>
          </dl>
          <p className="panel-note">
            服务费实收表示渠道分账成功。剩余资金解冻与银行卡结算分别核对。
          </p>
        </LoadState>
      </Panel>
    </>
  );
}
