import { useCallback, useState } from 'react';
import { FeeSettings } from './fees';
import { OnboardingSettings } from './onboarding';
import {
  Badge,
  cents,
  date,
  Empty,
  Field,
  Form,
  Heading,
  LoadState,
  Modal,
  modeName,
  Panel,
  ReviewDetails,
  ResourceTable,
  useResource,
  useSession,
} from './common';
import type { Agreement, Application, Binding, Link, Merchant, Page, Readiness } from './types';

const value = (form: FormData, key: string) => String(form.get(key) || '');

export function Applications() {
  const { request, mutate, notify, changed } = useSession();
  const [form, setForm] = useState<Application | 'new'>();
  const [onboarding, setOnboarding] = useState<Application>();
  const [credentials, setCredentials] = useState<Record<string, unknown>>();
  const [link, setLink] = useState(false);
  const apps = useResource<Page<Application>>('/admin/applications?page_size=100');
  const merchants = useResource<Page<Merchant>>('/admin/merchants?page_size=100');
  const close = useCallback(() => setForm(undefined), []);
  return (
    <>
      <Heading
        title="应用管理"
        description="一个 SaaS 应用可以操作多个商家，退款权限单独授权。"
        action={
          <button className="primary" onClick={() => setForm('new')}>
            创建应用
          </button>
        }
      />
      <Panel title="接入应用">
        <ResourceTable<Application> path="/admin/applications">
          {(items) => (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>应用名称 / ID</th>
                    <th>状态</th>
                    <th>业务通知地址</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((a) => (
                    <tr key={a.id}>
                      <td>
                        <strong>{a.name}</strong>
                        <small className="mono">{a.id}</small>
                      </td>
                      <td>
                        <Badge value={a.active ? 'SUCCEEDED' : 'DISABLED'} />
                      </td>
                      <td className="url-cell">{a.webhook_url || '未配置，应用可主动查单'}</td>
                      <td>
                        <div className="row-actions">
                          <button className="text-button" onClick={() => setForm(a)}>
                            配置
                          </button>
                          <button className="text-button" onClick={() => setOnboarding(a)}>
                            微信进件
                          </button>
                          <button
                            className="text-button"
                            onClick={() =>
                              mutate(
                                '轮换应用凭证',
                                <ReviewDetails
                                  entries={[
                                    ['应用', a.name],
                                    ['应用 ID', a.id],
                                    ['影响', '旧应用凭证立即失效，请更新业务后端配置'],
                                  ]}
                                />,
                                async (c) => {
                                  const result = await request<Record<string, unknown>>(
                                    `/admin/applications/${a.id}/rotate-key`,
                                    { method: 'POST' },
                                    c,
                                  );
                                  setCredentials(result);
                                  notify('凭证已轮换');
                                },
                              )
                            }
                          >
                            轮换凭证
                          </button>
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
      <Panel title="应用与商家权限" aside={<button onClick={() => setLink(true)}>关联商家</button>}>
        <ResourceTable<Link> path="/admin/application-merchants">
          {(items) => (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>应用</th>
                    <th>商家</th>
                    <th>允许退款</th>
                    <th>访问状态</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((l) => (
                    <tr key={l.application_id + l.merchant_id}>
                      <td>{l.application_name}</td>
                      <td>{l.merchant_name}</td>
                      <td>{l.can_refund ? '已授权' : '未授权'}</td>
                      <td>{l.active ? '可访问' : '已停用'}</td>
                      <td>
                        <button
                          className="text-button"
                          onClick={() =>
                            mutate(
                              l.active ? '停用商家访问权限' : '恢复商家访问权限',
                              <ReviewDetails
                                entries={[
                                  ['应用', `${l.application_name} · ${l.application_id}`],
                                  ['商家', `${l.merchant_name} · ${l.merchant_id}`],
                                  ['访问状态', l.active ? '停用' : '恢复'],
                                  ['退款权限', l.can_refund ? '已授予' : '未授予'],
                                ]}
                              />,
                              async (c) => {
                                await request(
                                  '/admin/application-merchants',
                                  {
                                    method: 'POST',
                                    body: JSON.stringify({
                                      application_id: l.application_id,
                                      merchant_id: l.merchant_id,
                                      can_refund: l.can_refund,
                                      active: !l.active,
                                    }),
                                  },
                                  c,
                                );
                                changed();
                                notify('权限已更新');
                              },
                            )
                          }
                        >
                          {l.active ? '停用访问' : '恢复访问'}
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
      {onboarding && <OnboardingSettings app={onboarding} close={() => setOnboarding(undefined)} />}
      {form && (
        <Modal title={form === 'new' ? '创建接入应用' : '应用配置'} onClose={close}>
          <Form
            onSubmit={(fd) => {
              const input = {
                name: value(fd, 'name'),
                webhook_url: value(fd, 'url'),
                ...(form !== 'new' ? { active: fd.has('active') } : {}),
              };
              mutate(
                '保存应用配置',
                <ReviewDetails
                  entries={[
                    ['应用', input.name],
                    ['应用 ID', form === 'new' ? '创建时分配' : form.id],
                    ['通知地址', input.webhook_url || '暂不投递 Webhook'],
                    ['启用状态', form === 'new' || input.active ? '启用' : '停用'],
                  ]}
                />,
                async (c) => {
                  const out = await request<Record<string, unknown>>(
                    form === 'new' ? '/admin/applications' : `/admin/applications/${form.id}`,
                    { method: form === 'new' ? 'POST' : 'PUT', body: JSON.stringify(input) },
                    c,
                  );
                  setForm(undefined);
                  if (form === 'new') setCredentials(out);
                  changed();
                  notify('应用已保存');
                },
              );
            }}
          >
            <Field label="应用名称">
              <input
                name="name"
                required
                maxLength={100}
                defaultValue={form === 'new' ? '' : form.name}
              />
            </Field>
            <Field
              label="业务 Webhook 地址"
              hint="生产环境使用公网 HTTPS；留空时通过主动查单补偿。"
            >
              <input name="url" type="url" defaultValue={form === 'new' ? '' : form.webhook_url} />
            </Field>
            {form !== 'new' && (
              <label className="check">
                <input name="active" type="checkbox" defaultChecked={form.active} />
                启用应用凭证
              </label>
            )}
          </Form>
        </Modal>
      )}
      {link && (
        <Modal title="关联应用与商家" onClose={() => setLink(false)}>
          <Form
            onSubmit={(fd) => {
              const input = {
                application_id: value(fd, 'app'),
                merchant_id: value(fd, 'merchant'),
                can_refund: fd.has('refund'),
                active: true,
              };
              mutate(
                '授予商家访问权限',
                <ReviewDetails
                  entries={[
                    [
                      '应用',
                      apps.data?.items.find((a) => a.id === input.application_id)?.name ||
                        input.application_id,
                    ],
                    ['应用 ID', input.application_id],
                    [
                      '商家',
                      merchants.data?.items.find((m) => m.id === input.merchant_id)?.name ||
                        input.merchant_id,
                    ],
                    ['商家 ID', input.merchant_id],
                    ['发起退款权限', input.can_refund ? '授予' : '关闭'],
                  ]}
                />,
                async (c) => {
                  await request(
                    '/admin/application-merchants',
                    { method: 'POST', body: JSON.stringify(input) },
                    c,
                  );
                  setLink(false);
                  changed();
                  notify('关联已保存');
                },
              );
            }}
          >
            <Field label="业务应用">
              <select name="app" required>
                <option value="">选择应用</option>
                {apps.data?.items.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name}
                  </option>
                ))}
              </select>
            </Field>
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
            <label className="check">
              <input type="checkbox" name="refund" />
              单独授权发起退款
            </label>
          </Form>
        </Modal>
      )}
      {credentials && (
        <Modal title="保存一次性接入凭证" onClose={() => setCredentials(undefined)}>
          <p>凭证仅在此时展示。请保存至业务后端的密钥配置，Webhook 密钥与应用凭证分开使用。</p>
          <pre className="credentials">{JSON.stringify(credentials, null, 2)}</pre>
          <button
            onClick={() => {
              navigator.clipboard
                .writeText(JSON.stringify(credentials, null, 2))
                .then(() => notify('凭证已复制'))
                .catch(() => notify('无法访问剪贴板，请手动复制', true));
            }}
          >
            复制凭证
          </button>
        </Modal>
      )}
    </>
  );
}

const flags = [
  ['account_active', '特约商户账户有效'],
  ['provider_bound', '服务商受理关系已核验'],
  ['appid_bound', '小程序绑定已核验'],
  ['payment_enabled', '支付产品已开通'],
  ['split_product_enabled', '分账产品已开通'],
  ['split_authorized', '商家已授权分账'],
  ['auto_verify', '自动查询微信分账授权并登记协议接收方'],
  ['return_authorized', '接收方已同意回退'],
  ['api_refund_authorized', '商家已授权服务商 API 退款'],
  ['risk_blocked', '存在阻断交易的风险限制'],
] as const;

export function Merchants() {
  const { request, mutate, changed, notify, role } = useSession();
  const [editing, setEditing] = useState<Merchant | 'new'>();
  const [inspect, setInspect] = useState<Merchant>();
  const connections = useResource<{ items: Binding[] }>('/admin/connections');
  const close = useCallback(() => setEditing(undefined), []);
  return (
    <>
      <Heading
        title="商家接入"
        description="分别核验能否收款、能否收取服务费；每个特约商户建立自己的接收关系。"
        action={role === 'super_admin' &&
          <button className="primary" onClick={() => setEditing('new')}>
            录入商家
          </button>
        }
      />
      <Panel title="商家及支付账户">
        <ResourceTable<Merchant> path="/admin/merchants" empty="先录入第一个真实商家">
          {(items) => (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>商家 / 特约商户号</th>
                    <th>小程序 AppID</th>
                    <th>分账授权</th>
                    <th>已核验比例上限</th>
                    <th>最近渠道核验</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((m) => (
                    <tr key={m.id}>
                      <td>
                        <strong>{m.name}</strong>
                        <small className="mono">{m.binding.sub_mchid}</small>
                      </td>
                      <td className="mono">{m.binding.sub_appid}</td>
                      <td>
                        <Badge
                          value={m.split_authorized && !m.risk_blocked ? 'SUCCEEDED' : 'FAILED'}
                        />
                      </td>
                      <td>
                        {m.verified_at ? `${(m.max_ratio_bp / 100).toFixed(2)}%` : '尚未核验'}
                      </td>
                      <td>
                        {date(m.verified_at)}
                        {m.auto_verify && (
                          <small>
                            {!m.verified_at || Date.now() - Date.parse(m.verified_at) > 86400000
                              ? '自动核验待通过'
                              : '已启用自动复核'}
                          </small>
                        )}
                      </td>
                      <td>
                        <div className="row-actions">
                          <button className="text-button" onClick={() => setInspect(m)}>
                            接入检查
                          </button>
                          {role === 'super_admin' && <button className="text-button" onClick={() => setEditing(m)}>
                            配置
                          </button>}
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
      {editing && (
        <Modal title={editing === 'new' ? '录入商家' : `配置 ${editing.name}`} onClose={close} wide>
          <Form
            onSubmit={(fd) => {
              const current = editing === 'new' ? {} : editing;
              const input = {
                ...current,
                name: value(fd, 'name'),
                verified_legal_name: value(fd, 'verifiedLegalName'),
                refund_strategy: value(fd, 'strategy'),
                binding: {
                  connection_id: value(fd, 'connection'),
                  sub_mchid: value(fd, 'mchid'),
                  sub_appid: value(fd, 'appid'),
                  scenes: fd.getAll('scenes').map(String),
                },
                evidence: value(fd, 'evidence'),
                ...Object.fromEntries(flags.map(([key]) => [key, fd.has(key)])),
              };
              mutate(
                '保存商家账户与授权',
                <ReviewDetails
                  entries={[
                    ['商家', input.name],
                    ['官方核验收款主体', input.verified_legal_name || '待核验'],
                    ['收款特约商户', input.binding.sub_mchid],
                    ['商家 AppID', input.binding.sub_appid],
                    ['服务商连接', input.binding.connection_id],
                    [
                      '自动核验分账',
                      fd.has('auto_verify') ? '已启用，按微信结果更新授权状态' : '未启用',
                    ],
                    ['分账授权', fd.has('split_authorized') ? '已授权' : '未授权'],
                    ['风险限制', fd.has('risk_blocked') ? '阻止新交易' : '无阻断'],
                    [
                      '退款资金策略',
                      input.refund_strategy === 'RETURN_FIRST'
                        ? '先退佣，再退消费者'
                        : '先退消费者，独立退佣',
                    ],
                  ]}
                />,
                async (c) => {
                  await request(
                    editing === 'new' ? '/admin/merchants' : `/admin/merchants/${editing.id}`,
                    { method: editing === 'new' ? 'POST' : 'PUT', body: JSON.stringify(input) },
                    c,
                  );
                  setEditing(undefined);
                  changed();
                  notify('商家配置已保存，必要时重新做渠道核验');
                },
              );
            }}
          >
            <div className="form-grid">
              <Field label="商家名称">
                <input
                  name="name"
                  required
                  maxLength={100}
                  defaultValue={editing === 'new' ? '' : editing.name}
                />
              </Field>
              <Field label="微信支付已核验的收款主体全称">
                <input
                  name="verifiedLegalName"
                  maxLength={120}
                  defaultValue={editing === 'new' ? '' : editing.verified_legal_name}
                  placeholder="按微信支付签约主体填写，并在下方记录核验凭据"
                />
              </Field>
              <Field label="服务商接入身份">
                <select
                  name="connection"
                  defaultValue={
                    editing === 'new'
                      ? connections.data?.items[0]?.connection_id
                      : editing.binding.connection_id
                  }
                  required
                >
                  {connections.data?.items.map((c) => (
                    <option key={c.connection_id} value={c.connection_id}>
                      {c.connection_id} · {c.sp_mchid}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="特约商户号">
                <input
                  name="mchid"
                  pattern="[0-9]{6,32}"
                  required
                  defaultValue={editing === 'new' ? '' : editing.binding.sub_mchid}
                />
              </Field>
              <Field label="商家小程序 AppID">
                <input
                  name="appid"
                  pattern="wx[A-Za-z0-9]{16}"
                  required
                  defaultValue={editing === 'new' ? '' : editing.binding.sub_appid}
                />
              </Field>
            </div>
            <Field
              label="分账后退款资金策略"
              hint="商家余额不足时先退佣再退款；已确认足额余额的商家可先退消费者。"
            >
              <select
                name="strategy"
                defaultValue={
                  editing === 'new' ? 'RETURN_FIRST' : editing.refund_strategy || 'CONSUMER_FIRST'
                }
              >
                <option value="RETURN_FIRST">先回退服务费，再退消费者</option>
                <option value="CONSUMER_FIRST">先退消费者，服务费回退独立跟踪</option>
              </select>
            </Field>
            <fieldset>
              <legend>已开通的支付场景</legend>
              <div className="check-grid">
                {['JSAPI', 'NATIVE'].map((scene) => (
                  <label className="check" key={scene}>
                    <input
                      type="checkbox"
                      name="scenes"
                      value={scene}
                      defaultChecked={
                        editing === 'new'
                          ? scene === 'JSAPI'
                          : editing.binding.scenes.includes(scene)
                      }
                    />
                    {scene === 'JSAPI' ? '小程序支付' : 'Native 扫码支付'}
                  </label>
                ))}
              </div>
            </fieldset>
            <fieldset>
              <legend>商户平台核验与授权</legend>
              <p className="muted">
                根据真实商户平台证据勾选。分账比例和接收关系还需要调用渠道核验。
              </p>
              <div className="check-grid">
                {flags.map(([key, label]) => (
                  <label className="check" key={key}>
                    <input
                      name={key}
                      type="checkbox"
                      defaultChecked={editing === 'new' ? false : editing[key]}
                    />
                    {label}
                  </label>
                ))}
              </div>
            </fieldset>
            <Field label="核验及授权凭据" hint="记录协议编号、工单或受控凭据位置，不填写私钥。">
              <textarea
                name="evidence"
                required
                maxLength={2000}
                defaultValue={editing === 'new' ? '' : editing.evidence}
              />
            </Field>
          </Form>
        </Modal>
      )}
      {inspect && <ReadinessDialog merchant={inspect} onClose={() => setInspect(undefined)} />}
    </>
  );
}

function ReadinessDialog({ merchant, onClose }: { merchant: Merchant; onClose: () => void }) {
  const { request, mutate, changed, notify } = useSession();
  const links = useResource<Page<Link>>('/admin/application-merchants?page_size=100');
  const [app, setApp] = useState('');
  const available =
    links.data?.items.filter((l) => l.merchant_id === merchant.id && l.active) || [];
  const appID = app || available[0]?.application_id || '';
  const readiness = useResource<Readiness>(
    `/admin/merchants/${merchant.id}/readiness?application_id=${appID}`,
  );
  return (
    <Modal title={`${merchant.name} · 接入检查`} onClose={onClose}>
      <Field label="业务应用">
        <select value={appID} onChange={(e) => setApp(e.target.value)}>
          <option value="">选择已关联应用</option>
          {available.map((l) => (
            <option key={l.application_id} value={l.application_id}>
              {l.application_name}
            </option>
          ))}
        </select>
      </Field>
      <LoadState error={readiness.error} loading={readiness.loading}>
        {readiness.data && (
          <>
            <div className="readiness-summary">
              <div>
                <span>可以收款</span>
                <strong>{readiness.data.can_accept_payment ? '已就绪' : '缺少条件'}</strong>
              </div>
              <div>
                <span>可以收服务费</span>
                <strong>{readiness.data.can_collect_service_fee ? '已就绪' : '缺少条件'}</strong>
              </div>
            </div>
            <ul className="checks">
              {readiness.data.checks.map((c) => (
                <li key={c.code}>
                  <span>{c.label}</span>
                  <Badge value={c.passed ? 'SUCCEEDED' : 'FAILED'} />
                </li>
              ))}
            </ul>
          </>
        )}
      </LoadState>
      <button
        className="primary"
        disabled={!appID || readiness.data?.agreement?.mode !== 'REQUIRED_SPLIT'}
        onClick={() =>
          mutate(
            '核验商家分账能力',
            <ReviewDetails
              entries={[
                ['商家', merchant.name],
                ['收款特约商户', merchant.binding.sub_mchid],
                [
                  '应用',
                  available.find((link) => link.application_id === appID)?.application_name ||
                    appID,
                ],
                [
                  '接收方',
                  readiness.data?.agreement
                    ? `${readiness.data.agreement.receiver_name} · ${readiness.data.agreement.receiver_account}`
                    : '先配置并读取生效协议',
                ],
                [
                  '协议费率',
                  readiness.data?.agreement
                    ? `${(readiness.data.agreement.rate_bp / 100).toFixed(2)}%`
                    : '尚未配置',
                ],
                ['核验内容', '查询渠道比例上限，并添加当前商家的接收关系'],
              ]}
            />,
            async (c) => {
              await request(
                `/admin/merchants/${merchant.id}/verify`,
                { method: 'POST', body: JSON.stringify({ application_id: appID }) },
                c,
              );
              changed();
              notify('渠道核验已完成');
            },
          )
        }
      >
        执行渠道核验
      </button>
    </Modal>
  );
}

export function Agreements({ readOnly = false }: { readOnly?: boolean }) {
  const { request, mutate, changed, notify } = useSession();
  const [creating, setCreating] = useState(false);
  const [mode, setMode] = useState('REQUIRED_SPLIT');
  const apps = useResource<Page<Application>>('/admin/applications?page_size=100');
  const merchants = useResource<Page<Merchant>>('/admin/merchants?page_size=100');
  return (
    <>
      <Heading
        title="服务费协议"
        description="费率、接收账户和退费规则按版本保存，历史订单继续使用原协议快照。"
        action={
          !readOnly && (
            <button className="primary" onClick={() => setCreating(true)}>
              新增协议版本
            </button>
          )
        }
      />
      <FeeSettings apps={apps.data?.items ?? []} readOnly={readOnly} />
      <Panel title="协议版本记录">
        <ResourceTable<Agreement> path="/admin/agreements">
          {(items) => (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>商家 / 应用</th>
                    <th>收费方式</th>
                    <th>费率</th>
                    <th>分账条件</th>
                    <th>接收账户</th>
                    <th>版本 / 生效时间</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((a) => (
                    <tr key={a.id}>
                      <td>
                        <strong>
                          {merchants.data?.items.find((m) => m.id === a.merchant_id)?.name ||
                            a.merchant_id}
                        </strong>
                        <small>
                          {apps.data?.items.find((app) => app.id === a.application_id)?.name ||
                            a.application_id}
                        </small>
                      </td>
                      <td>{modeName[a.mode]}</td>
                      <td>{(a.rate_bp / 100).toFixed(2)}%</td>
                      <td>
                        {a.trigger === 'AFTER_PAYMENT' ? '支付后' : '确认履约后'}
                        {a.delay_seconds > 0 && ` · 延迟 ${a.delay_seconds} 秒`}
                      </td>
                      <td>{a.receiver_account || '无需分账'}</td>
                      <td>
                        v{a.version}
                        <small>{date(a.effective_at)}</small>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </ResourceTable>
      </Panel>
      {creating && (
        <Modal title="新增不可覆盖的协议版本" onClose={() => setCreating(false)} wide>
          <Form
            onSubmit={(fd) => {
              const rate = mode === 'NO_COMMISSION' ? 0 : cents(value(fd, 'rate'));
              if (rate > 10000) throw new Error('费率不能超过 100%');
              const input = {
                application_id: value(fd, 'app'),
                merchant_id: value(fd, 'merchant'),
                mode,
                rate_bp: rate,
                ceiling_bp:
                  mode === 'REQUIRED_SPLIT' && value(fd, 'ceiling')
                    ? cents(value(fd, 'ceiling'))
                    : 0,
                follow_default: mode === 'REQUIRED_SPLIT' && fd.has('follow'),
                trigger: value(fd, 'trigger'),
                delay_seconds: Number(value(fd, 'delay')),
                receiver_account: mode === 'REQUIRED_SPLIT' ? value(fd, 'receiver') : '',
                receiver_name: mode === 'REQUIRED_SPLIT' ? value(fd, 'receiverName') : '',
                effective_at: new Date(value(fd, 'effective') + '+08:00').toISOString(),
                evidence: value(fd, 'evidence'),
              };
              mutate(
                '确认新协议',
                <ReviewDetails
                  entries={[
                    [
                      '应用',
                      apps.data?.items.find((a) => a.id === input.application_id)?.name ||
                        input.application_id,
                    ],
                    [
                      '商家',
                      merchants.data?.items.find((m) => m.id === input.merchant_id)?.name ||
                        input.merchant_id,
                    ],
                    ['收费方式', modeName[mode]],
                    [
                      '调价范围',
                      input.ceiling_bp
                        ? '已获授权至 ' +
                          (input.ceiling_bp / 100).toFixed(2) +
                          '%' +
                          (input.follow_default ? '，跟随默认' : '，单独定价')
                        : '固定协议',
                    ],
                    ['服务费率', `${(rate / 100).toFixed(2)}%`],
                    [
                      '接收账户',
                      input.receiver_account
                        ? `${input.receiver_name} · ${input.receiver_account}`
                        : '不通过订单分账收取',
                    ],
                    ['生效时间', value(fd, 'effective').replace('T', ' ') + '（北京时间）'],
                    [
                      '分账条件',
                      input.trigger === 'AFTER_PAYMENT'
                        ? `支付后 ${input.delay_seconds} 秒`
                        : '确认履约后',
                    ],
                    ['退款退费', '按累计剩余成交金额重新计算；仅影响新建订单'],
                  ]}
                />,
                async (c) => {
                  await request(
                    '/admin/agreements',
                    { method: 'POST', body: JSON.stringify(input) },
                    c,
                  );
                  setCreating(false);
                  changed();
                  notify('新协议版本已保存');
                },
              );
            }}
          >
            <div className="form-grid">
              <Field label="应用">
                <select name="app" required>
                  <option value="">选择应用</option>
                  {apps.data?.items.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="商家">
                <select name="merchant" required>
                  <option value="">选择已关联的商家</option>
                  {merchants.data?.items.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="收费方式">
                <select value={mode} onChange={(e) => setMode(e.target.value)}>
                  {Object.entries(modeName).map(([k, v]) => (
                    <option value={k} key={k}>
                      {v}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="技术服务费率（%）">
                <input
                  name="rate"
                  inputMode="decimal"
                  required={mode !== 'NO_COMMISSION'}
                  disabled={mode === 'NO_COMMISSION'}
                  defaultValue="5.00"
                />
              </Field>
              <Field label="分账触发条件">
                <select name="trigger">
                  <option value="AFTER_PAYMENT">支付确认后</option>
                  <option value="AFTER_FULFILLMENT">业务确认履约后</option>
                </select>
              </Field>
              <Field label="支付后延迟（秒）">
                <input type="number" name="delay" min={0} max={2332800} defaultValue={0} required />
              </Field>
              {mode === 'REQUIRED_SPLIT' && (
                <>
                  <Field
                    label="协议允许的调价上限（%）"
                    hint="仅已获商家授权才填写，留空为固定协议"
                  >
                    <input name="ceiling" inputMode="decimal" />
                  </Field>
                  <label className="check">
                    <input type="checkbox" name="follow" />
                    商家已同意跟随商城默认费率
                  </label>
                  <Field label="公司商户接收账号">
                    <input name="receiver" pattern="[0-9]{6,32}" required />
                  </Field>
                  <Field label="接收公司商户全称">
                    <input name="receiverName" required maxLength={200} />
                  </Field>
                </>
              )}
              <Field label="生效时间（北京时间）">
                <input
                  type="datetime-local"
                  name="effective"
                  required
                  defaultValue={new Date(Date.now() + 8 * 3600_000).toISOString().slice(0, 16)}
                />
              </Field>
            </div>
            <Field label="商家协议凭据">
              <textarea name="evidence" required maxLength={2000} />
            </Field>
            <p className="muted">
              按整笔成交金额计费，精确到分，四舍五入。多次部分退款累计重算，消费者退款金额不会扣除服务费。
            </p>
          </Form>
        </Modal>
      )}
    </>
  );
}

export function Connections() {
  const resource = useResource<{ items: Binding[] }>('/admin/connections');
  return (
    <>
      <Heading
        title="渠道接入身份"
        description="服务商身份、商家收款账户与服务费接收账户分别配置。私钥由服务端部署环境管理。"
      />
      <Panel title="已加载的服务商连接">
        <LoadState error={resource.error} loading={resource.loading}>
          {resource.data?.items.length ? (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>接入身份</th>
                    <th>渠道模式</th>
                    <th>服务商商户号</th>
                    <th>服务商 AppID</th>
                  </tr>
                </thead>
                <tbody>
                  {resource.data.items.map((c) => (
                    <tr key={c.connection_id}>
                      <td>{c.connection_id}</td>
                      <td>{c.provider === 'mock' ? 'Mock 开发演示' : '微信普通服务商'}</td>
                      <td className="mono">{c.sp_mchid}</td>
                      <td className="mono">{c.sp_appid}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <Empty />
          )}
        </LoadState>
      </Panel>
    </>
  );
}
