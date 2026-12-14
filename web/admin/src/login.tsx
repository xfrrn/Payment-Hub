import { useEffect, useState } from 'react';

export const roleLabels = {
  super_admin: '支付超级管理员',
  finance: '财务人员',
  operations: '运营人员',
  viewer: '只读查看',
};

export type SessionInfo = { environment: string; provider: string; role: keyof typeof roleLabels };
export const home = (role: SessionInfo['role']) =>
  role === 'operations' ? 'onboarding' : 'overview';
export function visible(role: SessionInfo['role'], view: string) {
  if (role === 'operations') return ['merchants', 'onboarding'].includes(view);
  if (role === 'finance')
    return ['overview', 'payments', 'refunds', 'sharing', 'reconciliation'].includes(view);
  return role === 'super_admin' || role === 'viewer';
}

type Options = { sso: boolean; development: boolean; session: boolean };
type Props = { onLogin: (session: SessionInfo, token: string) => void };
const feedback: Record<string, string> = {
  denied: '当前总部账号没有支付权限，请联系管理员授权。',
  invalid: '登录验证已失效，请重新使用总部账号登录。',
  busy: '登录人数过多，请稍后重试。',
  expired: '登录已过期，请重新登录。',
};

async function readSession(token: string, signal?: AbortSignal) {
  const response = await fetch('/admin/session', {
    signal,
    headers: token ? { Authorization: `Bearer ${token}` } : {},
    redirect: 'error',
  });
  const info = await response.json();
  if (!response.ok) throw new Error(info.error?.message || '无法验证登录，请重试。');
  if (!Object.hasOwn(roleLabels, info.role)) throw new Error('未获得有效的支付权限。');
  return info as SessionInfo;
}

export function Login({ onLogin }: Props) {
  const [options, setOptions] = useState<Options>();
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState(() => {
    const reason = new URLSearchParams(location.search).get('login') || '';
    return Object.hasOwn(feedback, reason) ? feedback[reason] : '';
  });
  useEffect(() => {
    const controller = new AbortController();
    const signal = controller.signal;
    async function connect() {
      try {
        const response = await fetch('/auth/options', { signal, redirect: 'error' });
        if (!response.ok) throw new Error();
        const data: Options = await response.json();
        setOptions(data);
        if (data.sso && data.session && !location.search.includes('login=')) {
          onLogin(await readSession('', signal), '');
        }
      } catch (e) {
        if (!signal.aborted) setError((e as Error).message || '暂时无法连接支付中心，请重试。');
      } finally {
        if (!signal.aborted) setBusy(false);
      }
    }
    void connect();
    return () => controller.abort();
  }, [onLogin]);
  return (
    <div className="login-shell">
      <div className="login-brand">
        <span className="wordmark">Payment Hub</span>
        <span>统一支付中心</span>
        <p>
          商家独立收款
          <br />
          逐笔跟踪交易与分账
        </p>
      </div>
      <main className="login-main">
        <section className="login-form">
          <h1>登录支付中心</h1>
          {error && (
            <p className="error-text" role="alert">
              {error}
            </p>
          )}
          {busy ? (
            <p role="status">正在核验登录状态…</p>
          ) : options?.sso ? (
            <>
              <p>使用已获支付权限的总部账号进入工作台。</p>
              <button
                type="button"
                className="primary"
                onClick={() => location.assign('/auth/start')}
              >
                总部账号一键登录
              </button>
              <div className="login-methods">
                <button type="button" onClick={() => location.assign('/auth/start?mode=password')}>
                  手机号密码登录
                </button>
                <button type="button" onClick={() => location.assign('/auth/start?mode=sms')}>
                  短信验证码登录
                </button>
              </div>
              <small>身份由总部验证。支付权限由支付中心单独授予。</small>
            </>
          ) : options?.development ? (
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                const token = String(new FormData(e.currentTarget).get('token'));
                setBusy(true);
                setError('');
                try {
                  onLogin(await readSession(token), token);
                } catch (e) {
                  setError((e as Error).message);
                } finally {
                  setBusy(false);
                }
              }}
            >
              <label className="field">
                本地开发令牌
                <input name="token" type="password" required minLength={32} autoComplete="off" />
              </label>
              <button className="primary">进入开发环境</button>
            </form>
          ) : (
            <>
              <p>{options ? '尚未配置总部登录，请联系部署管理员。' : '暂时无法获取登录方式。'}</p>
              <button type="button" onClick={() => location.reload()}>
                重新连接
              </button>
            </>
          )}
        </section>
      </main>
    </div>
  );
}
