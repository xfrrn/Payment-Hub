import { useState } from 'react';
import {
  Badge,
  cents,
  date,
  Empty,
  Field,
  Form,
  Heading,
  Json,
  kindName,
  LoadState,
  Modal,
  modeName,
  money,
  Panel,
  ReviewDetails,
  ResourceTable,
  useResource,
  useSession,
} from './common';
import type { Merchant, Operation, Page, Payment } from './types';

export function Payments({ openOrder }: { openOrder: (id: string) => void }) {
  const [search, setSearch] = useState('');
  const [query, setQuery] = useState('');
  const [merchant, setMerchant] = useState('');
  const [status, setStatus] = useState('');
  const merchants = useResource<Page<Merchant>>('/admin/merchants?page_size=100');
  const path = `/admin/payments?q=${encodeURIComponent(query)}&merchant_id=${merchant}&status=${status}`;
  return (
    <>
      <Heading title="支付订单" description="按业务订单追踪支付、退款、服务费和剩余资金。" />
      <div className="filters">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            setQuery(search);
          }}
        >
          <label className="sr-only" htmlFor="order-search">
            业务订单号或支付 ID
          </label>
          <input
            id="order-search"
            placeholder="搜索业务订单号或支付 ID"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          <button>搜索</button>
        </form>
        <label>
          <span className="sr-only">筛选商家</span>
          <select value={merchant} onChange={(e) => setMerchant(e.target.value)}>
            <option value="">全部商家</option>
            {merchants.data?.items.map((m) => (
              <option value={m.id} key={m.id}>
                {m.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          <span className="sr-only">筛选支付状态</span>
          <select value={status} onChange={(e) => setStatus(e.target.value)}>
            <option value="">全部状态</option>
            <option value="SUCCEEDED">支付成功</option>
            <option value="PROCESSING">待支付或处理中</option>
            <option value="CLOSED">已关闭</option>
          </select>
        </label>
      </div>
      <Panel title="订单记录">
        <ResourceTable<Payment> path={path} empty="没有符合条件的订单">
          {(items) => (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>业务订单 / 描述</th>
                    <th>收款商家</th>
                    <th>支付状态</th>
                    <th className="number">订单金额</th>
                    <th className="number">服务费净实收</th>
                    <th>创建时间</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((p) => (
                    <tr key={p.id}>
                      <td>
                        <strong>{p.business_order_no}</strong>
                        <small>{p.description}</small>
                      </td>
                      <td>
                        {merchants.data?.items.find((m) => m.id === p.merchant_id)?.name ||
                          p.merchant_id}
                      </td>
                      <td>
                        <Badge value={p.status} />
                      </td>
                      <td className="number">{money(p.amount)}</td>
                      <td className="number">
                        {money(p.commission.collected - p.commission.returned)}
                      </td>
                      <td>{date(p.created_at)}</td>
                      <td>
                        <button className="text-button" onClick={() => openOrder(p.id)}>
                          查看明细
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </ResourceTable>
      </Panel>
    </>
  );
}

export function OrderDetail({ id, onClose }: { id: string; onClose: () => void }) {
  const { request, mutate, notify, changed } = useSession();
  const order = useResource<Payment>(`/admin/payments/${id}`);
  const [refund, setRefund] = useState(false);
  const [retry, setRetry] = useState<Operation>();
  const [evidence, setEvidence] = useState<unknown>();
  const p = order.data;
  const action = (title: string, detail: string, path: string, body: unknown = {}) =>
    mutate(
      title,
      <>
        <ReviewDetails
          entries={[
            ['业务订单', p?.business_order_no || id],
            ['支付意图', id],
            ['收款商户', p?.snapshot.binding.sub_mchid],
            ['原订单金额', money(p?.amount)],
          ]}
        />
        <p>{detail}</p>
      </>,
      async (confirmation) => {
        await request(path, { method: 'POST', body: JSON.stringify(body) }, confirmation);
        changed();
        notify('操作已受理，最终结果由渠道确认');
      },
    );
  return (
    <Modal title={p ? `订单 ${p.business_order_no}` : '订单资金明细'} onClose={onClose} wide>
      <LoadState error={order.error} loading={order.loading}>
        {p && (
          <>
            {p.snapshot.binding.provider === 'mock' && (
              <div className="demo-notice">
                <strong>Mock 演示</strong>
                <span>本订单来自开发渠道，不产生真实资金交易。</span>
              </div>
            )}
            <div className="detail-top">
              <div>
                <p>{p.description}</p>
                <code>{p.id}</code>
              </div>
              <Badge value={p.status} />
            </div>
            <div className="fund-flow">
              <div>
                <span>消费者支付</span>
                <strong>{money(p.amount)}</strong>
                <small>{p.status === 'SUCCEEDED' ? '已获渠道确认' : '等待渠道确认'}</small>
              </div>
              <div>
                <span>服务费净实收</span>
                <strong>{money(p.commission.collected - p.commission.returned)}</strong>
                <small>应收 {money(p.commission.expected)}</small>
              </div>
              <div>
                <span>剩余资金</span>
                <Badge value={p.commission.unfreeze_status} />
                <small>解冻与银行卡结算分别核对</small>
              </div>
            </div>
            <dl className="detail-grid">
              <div>
                <dt>实际收款特约商户</dt>
                <dd>{p.snapshot.binding.sub_mchid}</dd>
              </div>
              <div>
                <dt>商家小程序 AppID</dt>
                <dd>{p.snapshot.binding.sub_appid}</dd>
              </div>
              <div>
                <dt>渠道交易号</dt>
                <dd>{p.transaction_id || '尚未确认'}</dd>
              </div>
              <div>
                <dt>协议与费率快照</dt>
                <dd>
                  {modeName[p.snapshot.agreement.mode]} ·{' '}
                  {(p.snapshot.agreement.rate_bp / 100).toFixed(2)}% · v
                  {p.snapshot.agreement.version}
                </dd>
              </div>
              <div>
                <dt>累计成功退款</dt>
                <dd>
                  {money(
                    p.operations
                      ?.filter((o) => o.kind === 'REFUND' && o.status === 'SUCCEEDED')
                      .reduce((sum, o) => sum + o.amount, 0),
                  )}
                </dd>
              </div>
              <div>
                <dt>服务费累计退回 / 待退</dt>
                <dd>
                  {money(p.commission.returned)} / {money(p.commission.return_due)}
                </dd>
              </div>
              <div>
                <dt>分账接收账户</dt>
                <dd>{p.snapshot.agreement.receiver_account || '无需分账'}</dd>
              </div>
              <div>
                <dt>冻结处理截止</dt>
                <dd>{date(p.freeze_deadline)}</dd>
              </div>
            </dl>
            <div className="detail-actions">
              {p.status === 'SUCCEEDED' && (
                <button onClick={() => setRefund((v) => !v)}>发起消费者退款</button>
              )}
              {p.status === 'SUCCEEDED' &&
                !p.fulfilled_at &&
                p.snapshot.agreement.trigger === 'AFTER_FULFILLMENT' && (
                  <button
                    onClick={() =>
                      action(
                        '确认履约条件',
                        '确认此订单已达到协议约定的分账条件。',
                        `/admin/payments/${id}/fulfillment`,
                      )
                    }
                  >
                    确认履约
                  </button>
                )}
              {p.snapshot.binding.provider === 'mock' && p.status === 'PROCESSING' && (
                <button
                  className="primary"
                  onClick={() =>
                    action(
                      '确认 Mock 渠道付款',
                      '这是开发演示：在 Mock 渠道记录付款成功，Hub 随后通过查单确认。',
                      `/admin/mock/payments/${id}/complete`,
                    )
                  }
                >
                  模拟渠道付款
                </button>
              )}
            </div>
            {refund && (
              <section className="inline-form">
                <h3>消费者退款</h3>
                <Form
                  submit="核对退款"
                  onSubmit={(form) => {
                    const amount = cents(String(form.get('amount')));
                    if (amount <= 0) throw new Error('退款金额必须大于 0');
                    const body = {
                      payment_intent_id: id,
                      amount,
                      business_refund_no: String(form.get('number')),
                      reason: String(form.get('reason')),
                    };
                    const key = crypto.randomUUID();
                    mutate(
                      '确认消费者退款',
                      <ReviewDetails
                        entries={[
                          ['业务订单', p.business_order_no],
                          ['消费者退款', money(amount)],
                          ['业务退款号', body.business_refund_no],
                          ['实际收款商户', p.snapshot.binding.sub_mchid],
                          ['服务费回退', '按原协议及累计退款金额单独计算'],
                        ]}
                      />,
                      async (confirmation) => {
                        await request(
                          '/admin/refunds',
                          {
                            method: 'POST',
                            body: JSON.stringify(body),
                            headers: { 'Idempotency-Key': key },
                          },
                          confirmation,
                        );
                        setRefund(false);
                        changed();
                        notify('退款已受理');
                      },
                    );
                  }}
                >
                  <div className="form-grid">
                    <Field label="退款金额（元）">
                      <input name="amount" inputMode="decimal" required placeholder="40.00" />
                    </Field>
                    <Field label="业务退款号">
                      <input
                        name="number"
                        defaultValue={`refund-${Date.now()}`}
                        maxLength={64}
                        required
                      />
                    </Field>
                  </div>
                  <Field label="退款原因">
                    <input name="reason" maxLength={80} required />
                  </Field>
                </Form>
              </section>
            )}
            <h3 className="section-title">资金操作时间线</h3>
            <div className="operation-list">
              {p.operations?.map((o) => (
                <div className="operation-row" key={o.id}>
                  <div>
                    <strong>{kindName[o.kind]}</strong>
                    <small>
                      {date(o.created_at)} ·{' '}
                      {o.kind === 'UNFREEZE' || o.kind === 'CLOSE' ? '渠道确认' : money(o.amount)}
                    </small>
                    <code>{o.channel_no}</code>
                    {o.last_error && <p className="error-text">{o.last_error}</p>}
                  </div>
                  <div>
                    <Badge value={o.status} />
                    <button
                      className="text-button"
                      onClick={() =>
                        action(
                          '查询渠道原操作',
                          `${kindName[o.kind]}，原操作 ${o.id}，金额 ${money(o.amount)}，渠道单号 ${o.channel_no}。`,
                          `/admin/operations/${o.id}/query`,
                        )
                      }
                    >
                      查原单
                    </button>
                    {o.status === 'FAILED' && (o.kind === 'SPLIT' || o.kind === 'RETURN') && (
                      <button className="text-button" onClick={() => setRetry(o)}>
                        核验后重试
                      </button>
                    )}
                    {o.evidence !== undefined && (
                      <button className="text-button" onClick={() => setEvidence(o.evidence)}>
                        证据
                      </button>
                    )}
                  </div>
                </div>
              )) || <Empty title="尚未发起支付尝试" />}
            </div>
            {retry && (
              <section className="inline-form">
                <h3>渠道最终失败后的重试</h3>
                <p className="muted">
                  先核验原操作已最终失败，再由系统确定剩余额度和接收方。结果未知时不会新建渠道单号。
                </p>
                <Form
                  submit="核对重试"
                  onSubmit={(form) => {
                    const reason = String(form.get('reason'));
                    mutate(
                      '确认已失败操作的恢复',
                      <ReviewDetails
                        entries={[
                          ['业务订单', p.business_order_no],
                          ['操作类型', kindName[retry.kind]],
                          ['原操作', retry.id],
                          ['原渠道单号', retry.channel_no],
                          ['原操作金额', money(retry.amount)],
                          ['接收账户', p.snapshot.agreement.receiver_account],
                          ['核验凭据', reason],
                        ]}
                      />,
                      async (confirmation) => {
                        await request(
                          `/admin/operations/${retry.id}/retry`,
                          { method: 'POST', body: JSON.stringify({ reason }) },
                          confirmation,
                        );
                        setRetry(undefined);
                        changed();
                        notify('已完成原单核验并创建恢复操作');
                      },
                    );
                  }}
                >
                  <Field label="已排除失败原因及核验凭据">
                    <textarea name="reason" required minLength={8} maxLength={2000} />
                  </Field>
                </Form>
              </section>
            )}
            {evidence !== undefined && (
              <div className="evidence">
                <h3>渠道结果证据</h3>
                <Json value={evidence} />
                <button onClick={() => setEvidence(undefined)}>收起证据</button>
              </div>
            )}
          </>
        )}
      </LoadState>
    </Modal>
  );
}

export function Operations({
  kind,
  openOrder,
}: {
  kind: 'sharing' | 'refunds';
  openOrder: (id: string) => void;
}) {
  const [filter, setFilter] = useState(kind === 'refunds' ? 'REFUND' : 'SPLIT');
  const [status, setStatus] = useState('');
  return (
    <>
      <Heading
        title={kind === 'sharing' ? '分账与退佣' : '退款管理'}
        description={
          kind === 'sharing'
            ? '应收服务费与渠道实收分别核对，失败不会改变消费者的支付结果。'
            : '消费者退款与服务费回退独立执行，结果未知的退款持续占用额度。'
        }
      />
      <div className="filters">
        <label>
          <span className="sr-only">操作类型</span>
          <select value={filter} onChange={(e) => setFilter(e.target.value)}>
            {(kind === 'sharing' ? ['SPLIT', 'RETURN', 'UNFREEZE'] : ['REFUND', 'RETURN']).map(
              (k) => (
                <option key={k} value={k}>
                  {kindName[k as keyof typeof kindName]}
                </option>
              ),
            )}
          </select>
        </label>
        <label>
          <span className="sr-only">操作状态</span>
          <select value={status} onChange={(e) => setStatus(e.target.value)}>
            <option value="">全部状态</option>
            <option value="UNKNOWN">结果未知</option>
            <option value="PROCESSING">处理中</option>
            <option value="SUCCEEDED">已成功</option>
            <option value="FAILED">失败待处理</option>
          </select>
        </label>
      </div>
      <Panel title="资金操作记录">
        <ResourceTable<Operation> path={`/admin/operations?kind=${filter}&status=${status}`}>
          {(items) => (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>业务订单 / 商家</th>
                    <th>操作类型</th>
                    <th className="number">金额</th>
                    <th>渠道结果</th>
                    <th>最近更新</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((o) => (
                    <tr key={o.id}>
                      <td>
                        <strong>{o.business_order_no}</strong>
                        <small>{o.merchant_name}</small>
                      </td>
                      <td>{kindName[o.kind]}</td>
                      <td className="number">
                        {o.kind === 'UNFREEZE' ? '以解冻证据为准' : money(o.amount)}
                      </td>
                      <td>
                        <Badge value={o.status} />
                        {o.last_error && <small className="error-text">{o.last_error}</small>}
                      </td>
                      <td>{date(o.updated_at)}</td>
                      <td>
                        <button className="text-button" onClick={() => openOrder(o.payment_id)}>
                          订单资金明细
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </ResourceTable>
      </Panel>
    </>
  );
}
