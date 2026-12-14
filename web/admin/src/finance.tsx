import { useState } from 'react';
import {
  Badge,
  date,
  Field,
  Form,
  Heading,
  Json,
  Modal,
  money,
  Panel,
  ReviewDetails,
  ResourceTable,
  useResource,
  useSession,
} from './common';
import type { Audit, Delivery, Difference, Merchant, Page, Run } from './types';

export function Reconciliation() {
  const { request, mutate, changed, notify, token } = useSession();
  const [creating, setCreating] = useState(false);
  const [run, setRun] = useState('');
  const merchants = useResource<Page<Merchant>>('/admin/merchants?page_size=100');
  const yesterday = new Date(Date.now() + 8 * 3600_000 - 86400_000).toISOString().slice(0, 10);
  const download = async (id: string, kind: string) => {
    try {
      const response = await fetch(`/admin/reconciliation-runs/${id}/bills/${kind}`, {
        headers: token ? { Authorization: `Bearer ${token}` } : {},
        redirect: 'error',
      });
      if (!response.ok) throw new Error('账单尚未下载或无访问权限');
      const url = URL.createObjectURL(await response.blob());
      const a = document.createElement('a');
      a.href = url;
      a.download = `${id}-${kind}.csv`;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (e) {
      notify((e as Error).message, true);
    }
  };
  return (
    <>
      <Heading
        title="财务对账"
        description="核对渠道支付、退款、分账、回退及手续费。原始账单和差异处理证据持续保留。"
        action={
          <button className="primary" onClick={() => setCreating(true)}>
            创建对账任务
          </button>
        }
      />
      <p className="notice">
        每日北京时间 10:30 后自动创建前一日账单任务，并补齐最近 7 天。尚未生成的渠道账单会退避重试。
      </p>
      <Panel title="账单核验记录">
        <ResourceTable<Run> path="/admin/reconciliation-runs" empty="账单将在交易次日生成">
          {(items) => (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>账单日期 / 商家</th>
                    <th>核验结果</th>
                    <th>支付 / 分账明细数</th>
                    <th className="number">渠道手续费</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((r) => (
                    <tr key={r.id}>
                      <td>
                        <strong>{r.bill_date}</strong>
                        <small>{r.merchant_name}</small>
                      </td>
                      <td>
                        <Badge value={r.status} />
                        {r.last_error && <small className="error-text">{r.last_error}</small>}
                      </td>
                      <td>
                        {r.body.trade_entries ?? '—'} / {r.body.sharing_entries ?? '—'}
                      </td>
                      <td className="number">{money(r.body.channel_fees)}</td>
                      <td>
                        <div className="row-actions">
                          <button className="text-button" onClick={() => setRun(r.id)}>
                            差异
                          </button>
                          <button
                            className="text-button"
                            disabled={!r.trade_hash}
                            onClick={() => download(r.id, 'TRADE')}
                          >
                            交易账单
                          </button>
                          <button
                            className="text-button"
                            disabled={!r.sharing_hash}
                            onClick={() => download(r.id, 'SHARING')}
                          >
                            分账账单
                          </button>
                          {r.status === 'FAILED' && (
                            <button
                              className="text-button"
                              onClick={() =>
                                mutate(
                                  '重试原对账任务',
                                  <ReviewDetails
                                    entries={[
                                      ['对账任务', r.id],
                                      ['商家', r.merchant_name],
                                      ['账单日期', r.bill_date],
                                      ['处理方式', '重试原任务，已保存账单不会覆盖'],
                                    ]}
                                  />,
                                  async (c) => {
                                    await request(
                                      `/admin/reconciliation-runs/${r.id}/retry`,
                                      { method: 'POST' },
                                      c,
                                    );
                                    changed();
                                    notify('任务已重新排队');
                                  },
                                )
                              }
                            >
                              重试
                            </button>
                          )}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </ResourceTable>
      </Panel>
      <Panel
        title={run ? '当前账单差异' : '全部对账差异'}
        aside={
          run && (
            <button className="text-button" onClick={() => setRun('')}>
              显示全部
            </button>
          )
        }
      >
        <ResourceTable<Difference>
          path={`/admin/differences?run_id=${run}`}
          empty="没有待核对的差异"
        >
          {(items) => (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>差异 / 渠道单号</th>
                    <th className="number">Hub 金额</th>
                    <th className="number">渠道金额</th>
                    <th>状态</th>
                    <th>处理</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((d) => (
                    <DifferenceRow key={d.id} difference={d} />
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </ResourceTable>
      </Panel>
      {creating && (
        <Modal title="创建渠道账单核验任务" onClose={() => setCreating(false)}>
          <Form
            submit="创建任务"
            onSubmit={(fd) => {
              const body = {
                merchant_id: String(fd.get('merchant')),
                bill_date: String(fd.get('date')),
              };
              mutate(
                '确认账单范围',
                <ReviewDetails
                  entries={[
                    [
                      '商家',
                      merchants.data?.items.find((m) => m.id === body.merchant_id)?.name ||
                        body.merchant_id,
                    ],
                    ['商家 ID', body.merchant_id],
                    ['账单日期', body.bill_date],
                    ['核验范围', '原账户的支付、退款、服务费分账与回退'],
                  ]}
                />,
                async (c) => {
                  await request(
                    '/admin/reconciliation-runs',
                    { method: 'POST', body: JSON.stringify(body) },
                    c,
                  );
                  setCreating(false);
                  changed();
                  notify('对账任务已排队');
                },
              );
            }}
          >
            <Field label="收款商家">
              <select name="merchant" required>
                <option value="">选择商家</option>
                {merchants.data?.items.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="账单日期（北京时间）">
              <input name="date" type="date" defaultValue={yesterday} max={yesterday} required />
            </Field>
          </Form>
        </Modal>
      )}
    </>
  );
}

function DifferenceRow({ difference: d }: { difference: Difference }) {
  const { mutate, request, notify, changed } = useSession();
  const [resolving, setResolving] = useState(false);
  return (
    <tr>
      <td>
        <strong>{d.detail}</strong>
        <small className="mono">{d.channel_no}</small>
        {d.resolution && <small>{d.resolution}</small>}
      </td>
      <td className="number">{money(d.expected)}</td>
      <td className="number">{money(d.actual)}</td>
      <td>
        <Badge value={d.status} />
      </td>
      <td>
        {d.status === 'OPEN' && (
          <button className="text-button" onClick={() => setResolving(true)}>
            记录处理
          </button>
        )}
        {resolving && (
          <Modal title="记录差异处理凭据" onClose={() => setResolving(false)}>
            <p>{d.detail}</p>
            <Form
              onSubmit={(fd) => {
                const resolution = String(fd.get('resolution'));
                mutate(
                  '保存差异处理说明',
                  <ReviewDetails
                    entries={[
                      ['对账差异', d.id],
                      ['渠道单号', d.channel_no],
                      ['Hub / 渠道金额', `${money(d.expected)} / ${money(d.actual)}`],
                      ['处理凭据', resolution],
                    ]}
                  />,
                  async (c) => {
                    await request(
                      `/admin/differences/${d.id}/resolve`,
                      { method: 'POST', body: JSON.stringify({ resolution }) },
                      c,
                    );
                    setResolving(false);
                    changed();
                    notify('处理凭据已保存，资金事实保持原始记录');
                  },
                );
              }}
            >
              <Field label="核验结果与凭据位置">
                <textarea name="resolution" minLength={8} maxLength={2000} required />
              </Field>
            </Form>
          </Modal>
        )}
      </td>
    </tr>
  );
}

export function Notifications() {
  const { mutate, request, notify, changed } = useSession();
  const [tab, setTab] = useState('outbox');
  const [detail, setDetail] = useState<unknown>();
  return (
    <>
      <Heading
        title="通知记录"
        description="渠道通知先验签入库，业务通知至少投递一次；接收应用按事件 ID 幂等处理。"
      />
      <div className="tabs">
        <button aria-pressed={tab === 'outbox'} onClick={() => setTab('outbox')}>
          业务通知投递
        </button>
        <button aria-pressed={tab === 'inbox'} onClick={() => setTab('inbox')}>
          渠道通知接收
        </button>
      </div>
      <Panel title={tab === 'outbox' ? 'Outbox 投递记录' : 'Inbox 接收记录'}>
        {tab === 'outbox' ? (
          <ResourceTable<Delivery> path="/admin/outbox">
            {(items) => (
              <div className="table-scroll">
                <table>
                  <thead>
                    <tr>
                      <th>事件类型 / ID</th>
                      <th>投递状态</th>
                      <th>尝试次数</th>
                      <th>创建时间</th>
                      <th>操作</th>
                    </tr>
                  </thead>
                  <tbody>
                    {items.map((d) => (
                      <tr key={d.id}>
                        <td>
                          <strong>{d.event_type}</strong>
                          <small className="mono">{d.id}</small>
                        </td>
                        <td>
                          <Badge value={d.status} />
                          {d.last_error && <small className="error-text">{d.last_error}</small>}
                        </td>
                        <td>{d.attempts}</td>
                        <td>{date(d.created_at)}</td>
                        <td>
                          <div className="row-actions">
                            <button className="text-button" onClick={() => setDetail(d.body)}>
                              内容
                            </button>
                            {d.status === 'DEAD' && (
                              <button
                                className="text-button"
                                onClick={() =>
                                  mutate(
                                    '重投同一业务事件',
                                    <ReviewDetails
                                      entries={[
                                        ['事件 ID', d.id],
                                        ['事件类型', d.event_type],
                                        ['目标地址', d.webhook_url],
                                        ['投递方式', '复用相同事件 ID，接收端按事件 ID 幂等处理'],
                                      ]}
                                    />,
                                    async (c) => {
                                      await request(
                                        `/admin/outbox/${d.id}/retry`,
                                        { method: 'POST' },
                                        c,
                                      );
                                      changed();
                                      notify('通知已重新排队');
                                    },
                                  )
                                }
                              >
                                重新投递
                              </button>
                            )}
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </ResourceTable>
        ) : (
          <ResourceTable<{
            connection_id: string;
            event_id: string;
            payment_id: string;
            processed_at?: string;
            received_at: string;
            body: unknown;
          }> path="/admin/inbox">
            {(items) => (
              <div className="table-scroll">
                <table>
                  <thead>
                    <tr>
                      <th>渠道 / 通知 ID</th>
                      <th>处理状态</th>
                      <th>收到时间</th>
                      <th>证据</th>
                    </tr>
                  </thead>
                  <tbody>
                    {items.map((i) => (
                      <tr key={i.connection_id + i.event_id}>
                        <td>
                          <strong>{i.connection_id}</strong>
                          <small className="mono">{i.event_id}</small>
                        </td>
                        <td>
                          <Badge value={i.processed_at ? 'SUCCEEDED' : 'PENDING'} />
                        </td>
                        <td>{date(i.received_at)}</td>
                        <td>
                          <button className="text-button" onClick={() => setDetail(i.body)}>
                            查看已验签内容
                          </button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </ResourceTable>
        )}
      </Panel>
      {detail !== undefined && (
        <Modal title="通知内容" onClose={() => setDetail(undefined)} wide>
          <Json value={detail} />
        </Modal>
      )}
    </>
  );
}

export function AuditLog() {
  const [detail, setDetail] = useState<unknown>();
  return (
    <>
      <Heading
        title="操作审计"
        description="账户、协议、权限和资金操作的变更均保留操作者及证据。"
      />
      <Panel title="只追加的审计记录">
        <ResourceTable<Audit> path="/admin/audit">
          {(items) => (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>时间</th>
                    <th>操作者</th>
                    <th>操作</th>
                    <th>关联对象</th>
                    <th>详情</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((a) => (
                    <tr key={a.id}>
                      <td>{date(a.created_at)}</td>
                      <td className="mono">{a.actor}</td>
                      <td>{a.action}</td>
                      <td className="mono">{a.subject}</td>
                      <td>
                        <button className="text-button" onClick={() => setDetail(a.metadata)}>
                          查看记录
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
      {detail !== undefined && (
        <Modal title="审计记录" onClose={() => setDetail(undefined)}>
          <Json value={detail} />
        </Modal>
      )}
    </>
  );
}
