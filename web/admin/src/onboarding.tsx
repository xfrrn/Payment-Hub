import { useState } from 'react';
import { Field, Form, LoadState, Modal, ReviewDetails, useResource, useSession } from './common';
import type { Application, Binding } from './types';

interface Rule {
  name: string;
  settlement_id: string;
  needs_documents: boolean;
}
interface Policy {
  enabled: boolean;
  revision: number;
  connection_id: string;
  rules: Rule[] | null;
}

export function OnboardingSettings({ app, close }: { app: Application; close: () => void }) {
  const path = `/admin/applications/${app.id}/onboarding`;
  const policy = useResource<Policy>(path);
  const connections = useResource<{ items: Binding[] }>('/admin/connections');
  const channels = connections.data?.items.filter((item) => item.provider === 'wechat_partner');
  return (
    <Modal title={`${app.name} · 微信支付进件`} onClose={close} wide>
      <LoadState loading={policy.loading || connections.loading} error={policy.error || connections.error}>
        {channels?.length && policy.data ? (
          <PolicyEditor policy={policy.data} channels={channels} path={path} app={app} close={close} />
        ) : (
          <p>请先配置微信支付服务商账户。模拟渠道不接收进件资料。</p>
        )}
      </LoadState>
    </Modal>
  );
}

function PolicyEditor({ policy, channels, path, app, close }: {
  policy: Policy; channels: Binding[]; path: string; app: Application; close: () => void;
}) {
  const { request, mutate, notify, changed } = useSession();
  const blank = { name: '', settlement_id: '', needs_documents: false };
  const [rules, setRules] = useState(policy.rules ?? [blank]);
  function update(index: number, change: Partial<Rule>) {
    setRules(rules.map((r, i) => (i === index ? { ...r, ...change } : r)));
  }
  return (
    <Form submit="保存进件配置" onSubmit={(form) => {
      const connection_id = String(form.get('connection'));
      const enabled = form.has('enabled');
      const input = { enabled, connection_id, revision: policy.revision, rules };
      mutate('确认进件范围', <ReviewDetails entries={[
        ['接入应用', app.name], ['服务商身份', connection_id],
        ['接受新申请', enabled ? '是' : '否'],
        ['行业与结算规则', rules.map(r => r.name + ' · ' + r.settlement_id + (r.needs_documents ? '（需资质）' : '')).join('、')],
      ]} />, async (confirmation) => {
        await request(path, { method: 'PUT', body: JSON.stringify(input) }, confirmation);
        close();
        changed();
        notify('微信支付进件配置已保存');
      });
    }}>
      <Field label="服务商接入身份">
        <select name="connection" defaultValue={policy.connection_id} required>
          <option value="">请选择签约的服务商账户</option>
          {channels.map(c => <option key={c.connection_id} value={c.connection_id}>{c.connection_id} · {c.sp_mchid}</option>)}
        </select>
      </Field>
      <p className="muted">请按微信支付的
        <a href="https://kf.qq.com/faq/220228IJb2UV220228uEjU3Q.html" target="_blank" rel="noreferrer">费率结算规则对照表</a>
        填写准确行业名称和规则 ID。商家只能选择下列行业。停用新申请不影响原单查询和签约。</p>
      {rules.map((rule, index) => (
        <fieldset key={index}>
          <legend>行业 {index + 1}</legend>
          <div className="form-grid">
            <Field label="微信行业名称">
              <input required maxLength={100} value={rule.name} onChange={e => update(index, { name: e.target.value })} />
            </Field>
            <Field label="微信结算规则 ID">
              <input required inputMode="numeric" pattern="[0-9]{1,32}" value={rule.settlement_id} onChange={e => update(index, { settlement_id: e.target.value })} />
            </Field>
          </div>
          <div className="row-actions">
            <label className="check"><input type="checkbox" checked={rule.needs_documents} onChange={e => update(index, { needs_documents: e.target.checked })} />要求特殊资质图片</label>
            {rules.length > 1 && <button type="button" onClick={() => setRules(rules.filter((_, i) => i !== index))}>移除行业</button>}
          </div>
        </fieldset>
      ))}
      <button type="button" disabled={rules.length >= 50} onClick={() => setRules([...rules, blank])}>添加行业</button>
      <label className="check"><input name="enabled" type="checkbox" defaultChecked={policy.enabled} />允许该应用提交微信支付进件</label>
    </Form>
  );
}
