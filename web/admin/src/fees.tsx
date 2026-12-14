import { useState } from 'react';
import {
  cents,
  date,
  Field,
  Form,
  LoadState,
  Modal,
  Panel,
  ResourceTable,
  ReviewDetails,
  useResource,
  useSession,
} from './common';
import type { Application } from './types';

type Mode = 'DEFAULT' | 'FIXED' | 'WAIVE' | 'FOLLOW';
type Rate = {
  id: string;
  mode: Mode;
  application_id: string;
  agreement_id?: string;
  rate_bp: number;
  ceiling_bp: number;
  receiver_account: string;
  receiver_name: string;
  revision: number;
  evidence: string;
  effective_at: string;
};
type Shop = {
  merchant_id: string;
  agreement_id: string;
  name: string;
  rate_bp: number;
  ceiling_bp: number;
  receiver_account: string;
  receiver_name: string;
  max_ratio_bp: number;
  verified: boolean;
  follow_default: boolean;
};
type Settings = { revision: number; current: Rate; stores: Shop[] };
const labels: Record<Mode, string> = {
  DEFAULT: '商城默认',
  FIXED: '单店定价',
  WAIVE: '免服务费',
  FOLLOW: '跟随默认',
};
const percent = (bp: number) => (bp / 100).toFixed(2) + '%';
const text = (data: FormData, key: string) => String(data.get(key) ?? '').trim();

export function FeeSettings({ apps, readOnly }: { apps: Application[]; readOnly: boolean }) {
  const [selected, select] = useState('');
  const app = apps.find((a) => a.id === selected) ?? apps[0];
  if (!app) return null;
  return (
    <Panel
      title="收费设置"
      aside={
        <select aria-label="收费应用" value={app.id} onChange={(e) => select(e.target.value)}>
          {apps.map((a) => (
            <option key={a.id} value={a.id}>
              {a.name}
            </option>
          ))}
        </select>
      }
    >
      <AppRates key={app.id} app={app} readOnly={readOnly} />
    </Panel>
  );
}

function AppRates({ app, readOnly }: { app: Application; readOnly: boolean }) {
  const query = '?application_id=' + encodeURIComponent(app.id);
  const { data, error, loading } = useResource<Settings>('/admin/fee-settings' + query);
  const [edit, setEdit] = useState<Shop | 'default'>();
  return (
    <LoadState error={error} loading={loading}>
      {data && (
        <>
          <div className="fee-summary">
            <div>
              <span>当前默认费率</span>
              <strong>{data.current.id ? percent(data.current.rate_bp) : '尚未设置'}</strong>
            </div>
            <div>
              <span>新签协议调价上限</span>
              <strong>{data.current.id ? percent(data.current.ceiling_bp) : '—'}</strong>
            </div>
            <div>
              <span>总部接收商户</span>
              <strong>{data.current.receiver_name || '待核验'}</strong>
              <small>{data.current.receiver_account}</small>
            </div>
            {!readOnly && (
              <button className="primary" onClick={() => setEdit('default')}>
                {data.current.id ? '调整默认费率' : '设置默认费率'}
              </button>
            )}
          </div>
          <p className="muted">
            默认费率适用于已同意跟随的门店。单店定价单独保留，超出协议上限的调整不会替换原费率。微信支付手续费另计。
          </p>
          {data.stores.length > 0 && (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>门店</th>
                    <th>当前规则</th>
                    <th>服务费</th>
                    <th>协议上限</th>
                    <th>微信上限</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {data.stores.map((s) => (
                    <tr key={s.merchant_id}>
                      <td>
                        <strong>{s.name}</strong>
                        <small>{s.merchant_id}</small>
                      </td>
                      <td>
                        {!s.agreement_id
                          ? '待签协议'
                          : !s.ceiling_bp
                            ? '原固定协议'
                            : s.follow_default
                              ? '跟随默认'
                              : s.rate_bp
                                ? '单店定价'
                                : '免服务费'}
                      </td>
                      <td>{s.agreement_id ? percent(s.rate_bp) : '—'}</td>
                      <td>{s.ceiling_bp ? percent(s.ceiling_bp) : '—'}</td>
                      <td>{s.verified ? percent(s.max_ratio_bp) : '待核验'}</td>
                      <td>
                        {s.ceiling_bp
                          ? !readOnly && (
                              <button className="text-button" onClick={() => setEdit(s)}>
                                单店调价
                              </button>
                            )
                          : '需确认调价范围'}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <details className="fee-changes">
            <summary>调价记录和生效时间</summary>
            <ResourceTable<Rate> path={'/admin/fee-rules' + query} empty="暂无调价记录">
              {(items) => (
                <div className="table-scroll">
                  <table>
                    <thead>
                      <tr>
                        <th>版本</th>
                        <th>适用范围</th>
                        <th>费率</th>
                        <th>生效时间</th>
                        <th>依据</th>
                      </tr>
                    </thead>
                    <tbody>
                      {items.map((r) => (
                        <tr key={r.id}>
                          <td>#{r.revision}</td>
                          <td>
                            {labels[r.mode]}
                            <small>
                              {r.agreement_id
                                ? data.stores.find((s) => s.agreement_id === r.agreement_id)
                                    ?.name || r.agreement_id
                                : r.receiver_name}
                            </small>
                          </td>
                          <td>{r.mode === 'FOLLOW' ? '按默认' : percent(r.rate_bp)}</td>
                          <td>{date(r.effective_at)}</td>
                          <td>{r.evidence}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </ResourceTable>
          </details>
          {edit && !readOnly && (
            <ChangeRate
              shop={edit === 'default' ? undefined : edit}
              app={app}
              data={data}
              close={() => setEdit(undefined)}
            />
          )}
        </>
      )}
    </LoadState>
  );
}

function ChangeRate({
  app,
  shop,
  data,
  close,
}: {
  app: Application;
  shop?: Shop;
  data: Settings;
  close: () => void;
}) {
  const { mutate, request, notify, changed } = useSession();
  const [mode, setMode] = useState<Mode>(shop ? 'FIXED' : 'DEFAULT');
  const [later, setLater] = useState(false);
  const current = data.current;
  const [rate, setRate] = useState(
    shop ? (shop.rate_bp / 100).toFixed(2) : current.id ? (current.rate_bp / 100).toFixed(2) : '',
  );
  const [receiver, setReceiver] = useState(current.receiver_account);
  const [company, setCompany] = useState(current.receiver_name);
  const amount = Math.round(Number(rate) * 100);
  const follows = data.stores.filter((s) => s.follow_default && s.ceiling_bp > 0);
  const compatible = follows.filter(
    (s) =>
      s.receiver_account === receiver.trim() &&
      s.receiver_name === company.trim() &&
      s.ceiling_bp >= amount,
  );
  const eligible = compatible.filter((s) => s.verified && s.max_ratio_bp >= amount);
  const impact =
    '符合条件 ' +
    eligible.length +
    ' 家，待渠道核验或授权 ' +
    (compatible.length - eligible.length) +
    ' 家，超出协议或接收方不符 ' +
    (follows.length - compatible.length) +
    ' 家';
  return (
    <Modal title={shop ? '调整单店服务费' : '设置商城默认费率'} onClose={close} wide>
      <Form
        submit="核对变更"
        onSubmit={(fd) => {
          const rateBP = mode === 'WAIVE' || mode === 'FOLLOW' ? 0 : cents(rate);
          const ceiling = shop ? 0 : cents(text(fd, 'ceiling'));
          if (rateBP > 10000 || ceiling > 10000 || (!shop && (!ceiling || rateBP > ceiling)))
            throw new Error('请核对费率与新签协议上限');
          if (shop && rateBP > shop.ceiling_bp) throw new Error('超过商家已签署的费率上限');
          if (!shop && (!receiver.trim() || !company.trim()))
            throw new Error('请填写总部商户号和公司全称');
          const effective = later ? new Date(text(fd, 'effective') + '+08:00') : null;
          if (effective && !(effective.getTime() > Date.now()))
            throw new Error('生效时间应晚于当前时间');
          const input = {
            application_id: app.id,
            mode,
            agreement_id: shop?.agreement_id,
            revision: data.revision,
            rate_bp: rateBP,
            ceiling_bp: ceiling,
            receiver_account: shop ? '' : receiver.trim(),
            receiver_name: shop ? '' : company.trim(),
            evidence: text(fd, 'evidence'),
            effective_at: effective?.toISOString(),
          };
          if (!input.evidence) throw new Error('请填写变更依据');
          mutate(
            '确认服务费调整',
            <ReviewDetails
              entries={[
                ['应用', app.name],
                ['适用范围', shop ? shop.name : impact],
                ['费率', mode === 'FOLLOW' ? '恢复跟随默认费率' : percent(rateBP)],
                ['协议上限', percent(shop?.ceiling_bp ?? ceiling)],
                ['分账接收方', shop ? shop.receiver_name : company + ' · ' + receiver],
                ['生效时间', effective ? date(effective.toISOString()) : '立即，仅影响新订单'],
                ['变更依据', input.evidence],
              ]}
            />,
            async (c) => {
              await request('/admin/fee-rules', { method: 'POST', body: JSON.stringify(input) }, c);
              close();
              changed();
              notify('调价记录已保存，已创建订单保留原费率');
            },
          );
        }}
      >
        <p>
          {app.name}
          {shop
            ? ' · ' + shop.name + ' · 协议上限 ' + percent(shop.ceiling_bp)
            : ' · 调整已同意跟随的门店，并用于后续签约'}
        </p>
        <div className="form-grid">
          {shop && (
            <Field label="收费方式">
              <select value={mode} onChange={(e) => setMode(e.target.value as Mode)}>
                <option value="FIXED">单店定价</option>
                <option value="WAIVE">免服务费</option>
                <option value="FOLLOW" disabled={!current.id}>
                  恢复跟随默认
                </option>
              </select>
            </Field>
          )}
          {(mode === 'FIXED' || mode === 'DEFAULT') && (
            <Field label="技术服务费率（%）">
              <input
                required
                inputMode="decimal"
                value={rate}
                onChange={(e) => setRate(e.target.value)}
              />
            </Field>
          )}
          {!shop && (
            <>
              <Field label="新签协议调价上限（%）" hint="不会提高已有商家同意的上限">
                <input
                  name="ceiling"
                  inputMode="decimal"
                  required
                  defaultValue={current.id ? (current.ceiling_bp / 100).toFixed(2) : ''}
                />
              </Field>
              <Field label="总部接收商户号">
                <input
                  required
                  inputMode="numeric"
                  pattern="[0-9]{6,32}"
                  value={receiver}
                  onChange={(e) => setReceiver(e.target.value)}
                />
              </Field>
              <Field label="接收公司商户全称">
                <input
                  required
                  maxLength={80}
                  value={company}
                  onChange={(e) => setCompany(e.target.value)}
                />
              </Field>
            </>
          )}
          <Field label="生效方式">
            <select
              value={later ? 'later' : 'now'}
              onChange={(e) => setLater(e.target.value === 'later')}
            >
              <option value="now">立即生效</option>
              <option value="later">定时生效</option>
            </select>
          </Field>
          {later && (
            <Field label="生效时间（北京时间）">
              <input name="effective" type="datetime-local" required />
            </Field>
          )}
        </div>
        {!shop && rate && (
          <p role="status">
            按当前签约和授权情况预估，{impact}。单店定价、免服务费及未签约门店不随本次调整。
          </p>
        )}
        <Field label="变更依据" hint="填写合同或审批编号，请勿填写账户密钥。">
          <input name="evidence" required maxLength={120} />
        </Field>
        <p className="muted">
          仅影响生效后新建的订单。原有订单和退款沿用原费率，变更接收公司须重新签约并核验。
        </p>
      </Form>
    </Modal>
  );
}
