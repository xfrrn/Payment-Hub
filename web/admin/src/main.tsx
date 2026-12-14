import { StrictMode, useCallback, useState, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { Modal, SessionContext, type Session } from './common';
import { Dashboard } from './dashboard';
import { Operations, OrderDetail, Payments } from './payments';
import { Agreements, Applications, Connections, Merchants } from './settings';
import { AuditLog, Notifications, Reconciliation } from './finance';
import { Login, home, visible, roleLabels, type SessionInfo } from './login';
import { OnboardingProgress } from './progress';
import './style.css';

const proofSent = Symbol('proofSent');

const navigation = [
  {
    label: '交易运营',
    items: [
      ['overview', '交易总览'],
      ['payments', '支付订单'],
      ['sharing', '分账与退佣'],
      ['refunds', '退款管理'],
    ],
  },
  {
    label: '接入配置',
    items: [
      ['merchants', '商家接入'],
      ['onboarding', '进件与签约'],
      ['applications', '应用管理'],
      ['connections', '渠道账户'],
      ['agreements', '服务费协议'],
    ],
  },
  {
    label: '核验与追踪',
    items: [
      ['reconciliation', '财务对账'],
      ['notifications', '通知记录'],
      ['audit', '操作审计'],
    ],
  },
];

interface Action {
  title: string;
  detail: ReactNode;
  run: (confirmation: string) => Promise<void>;
}

function App() {
  const [token, setToken] = useState('');
  const [sessionInfo, setSessionInfo] = useState<SessionInfo>();
  const readOnly = sessionInfo?.provider === 'disabled' || sessionInfo?.role === 'viewer';
  const [view, setView] = useState('overview');
  const [revision, setRevision] = useState(0);
  const [order, setOrder] = useState('');
  const [actionError, setActionError] = useState('');
  const [notice, setNotice] = useState<{ message: string; error: boolean }>();
  const [action, setAction] = useState<Action>();
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);
  const notify = useCallback((message: string, error = false) => setNotice({ message, error }), []);
  const changed = useCallback(() => setRevision((n) => n + 1), []);
  const request = useCallback(
    async <T,>(path: string, init: RequestInit = {}, confirmation?: string): Promise<T> => {
      const headers = new Headers(init.headers);
      if (token) headers.set('Authorization', `Bearer ${token}`);
      if (init.body) headers.set('Content-Type', 'application/json');
      headers.set('X-Hub-Request', '1');
      const send = !token && confirmation === 'send-proof';
      if (send) headers.set('X-Hub-Proof', 'send');
      else if (confirmation) headers.set('X-Admin-Confirmation', confirmation);
      const response = await fetch(path, { ...init, headers, redirect: 'error' });
      const data = await response.json();
      if (!response.ok) {
        if (response.status === 401) {
          location.replace('/?login=expired');
          setAction(undefined);
          setActionError('');
          setOrder('');
        }
        throw new Error(data.error?.message || `请求失败（HTTP ${response.status}）`);
      }
      if (send) {
        if (!data.sent) throw new Error('验证码发送失败。');
        throw proofSent;
      }
      return data as T;
    },
    [token],
  );
  const mutate = useCallback(
    (title: string, detail: ReactNode, run: (confirmation: string) => Promise<void>) => {
      if (readOnly) {
        notify('当前仅可查看数据。', true);
        return;
      }
      setActionError('');
      setSent(false);
      setAction({ title, detail, run });
    },
    [readOnly, notify],
  );
  const closeOrder = useCallback(() => setOrder(''), []);
  const onLogin = useCallback((info: SessionInfo, key: string) => {
    setSessionInfo(info);
    setToken(key);
    setView(home(info.role));
  }, []);
  if (!sessionInfo) return <Login onLogin={onLogin} />;
  const context: Session = {
    token,
    role: sessionInfo.role,
    request,
    mutate,
    notify,
    revision,
    changed,
  };
  const signOut = async () => {
    try {
      if (!token) {
        const result = await fetch('/auth/logout', {
          method: 'POST',
          redirect: 'error',
          headers: { 'X-Hub-Request': '1' },
        });
        if (!result.ok) throw new Error();
      }
      location.replace('/');
    } catch {
      notify('未能退出支付中心，请检查网络并重试。', true);
    }
  };
  const tabs = (
    <nav className="workspace-tabs" aria-label="主要导航">
      {navigation.map((group) => (
        <div className="nav-group" key={group.label}>
          {group.items
            .filter(([key]) => visible(sessionInfo.role, key))
            .map(([key, label]) => (
              <button
                key={key}
                className={view === key ? 'nav-item active' : 'nav-item'}
                aria-current={view === key ? 'page' : undefined}
                onClick={() => {
                  setView(key);
                  setNotice(undefined);
                }}
              >
                {label}
              </button>
            ))}
        </div>
      ))}
    </nav>
  );
  return (
    <SessionContext.Provider value={context}>
      <div className="app-shell">
        <header className="topbar">
          <a
            className="brand"
            href="#overview"
            onClick={(e) => {
              e.preventDefault();
              setView(home(sessionInfo.role));
            }}
          >
            <span className="wordmark">Payment Hub</span>
            <span>统一支付中心</span>
          </a>
          <div>
            <span>{roleLabels[sessionInfo.role]}</span>
            <span className="environment">
              {sessionInfo.provider === 'disabled'
                ? '支付未启用'
                : sessionInfo.provider === 'mock'
                  ? 'Mock 开发环境'
                  : '微信普通服务商'}
            </span>
            <button className="text-button" onClick={changed}>
              刷新数据
            </button>
            <button className="text-button" onClick={signOut}>
              退出
            </button>
          </div>
        </header>
        <main className="main-content" id="main-content">
          {readOnly && (
            <div className="demo-notice" role="status">
              <strong>只读模式</strong>
              <span>
                {sessionInfo.provider === 'disabled'
                  ? '尚未启用微信支付。商户进件、签约和交易已关闭。'
                  : '当前账号仅可查看数据。'}
              </span>
            </div>
          )}
          {sessionInfo.provider === 'mock' && (
            <div className="demo-notice">
              <strong>Mock 演示</strong>
              <span>当前记录来自开发渠道，不会产生真实资金交易。</span>
            </div>
          )}
          {notice && (
            <div
              className={notice.error ? 'toast error-toast' : 'toast'}
              role={notice.error ? 'alert' : 'status'}
            >
              <span>{notice.message}</span>
              <button className="text-button" onClick={() => setNotice(undefined)}>
                关闭
              </button>
            </div>
          )}
          {view !== 'overview' && tabs}
          {view === 'overview' && (
            <Dashboard openOrder={setOrder} navigate={setView} navigation={tabs} />
          )}
          {view === 'payments' && <Payments openOrder={setOrder} />}
          {(view === 'sharing' || view === 'refunds') && (
            <Operations key={view} kind={view} openOrder={setOrder} />
          )}
          {view === 'merchants' && <Merchants />}
          {view === 'onboarding' && <OnboardingProgress />}
          {view === 'applications' && <Applications />}
          {view === 'agreements' && (
            <Agreements readOnly={sessionInfo.role !== 'super_admin' || readOnly} />
          )}
          {view === 'connections' && <Connections />}
          {view === 'reconciliation' && <Reconciliation />}
          {view === 'notifications' && <Notifications />}
          {view === 'audit' && <AuditLog />}
          <footer className="page-footer">
            金额单位：人民币元 · 时间：北京时间 · 支付、分账、解冻分别核验
          </footer>
        </main>
      </div>
      {order && <OrderDetail id={order} onClose={closeOrder} />}
      {action && (
        <Modal
          title={action.title}
          onClose={() => {
            if (!busy) setAction(undefined);
          }}
        >
          <div className="confirmation-detail">{action.detail}</div>
          <form
            onSubmit={async (e) => {
              e.preventDefault();
              const confirmation = String(new FormData(e.currentTarget).get('confirmation'));
              setActionError('');
              setBusy(true);
              try {
                await action.run(confirmation);
                setAction(undefined);
              } catch (error) {
                setActionError((error as Error).message);
              } finally {
                setBusy(false);
              }
            }}
          >
            {actionError && (
              <p className="form-error" role="alert">
                {actionError}
              </p>
            )}
            <label className="field">
              <span>{token ? '开发环境确认令牌' : '短信验证码'}</span>
              <input
                name="confirmation"
                type={token ? 'password' : 'text'}
                autoComplete={token ? 'off' : 'one-time-code'}
                inputMode={token ? 'text' : 'numeric'}
                pattern={token ? undefined : '[0-9]{6}'}
                required
                minLength={token ? 32 : 6}
                maxLength={token ? undefined : 6}
                disabled={busy}
              />
              <small>仅确认上方操作。操作人和结果将记录到审计日志。</small>
            </label>
            {!token && (
              <button
                type="button"
                disabled={busy}
                onClick={async () => {
                  setBusy(true);
                  setActionError('');
                  try {
                    await action.run('send-proof');
                  } catch (error) {
                    if (error === proofSent) setSent(true);
                    else setActionError((error as Error).message);
                  } finally {
                    setBusy(false);
                  }
                }}
              >
                {sent ? '重新发送验证码' : '获取验证码'}
              </button>
            )}
            {sent && <p role="status">已发至当前总部账号绑定的手机号。</p>}
            <div className="form-footer">
              <button type="button" disabled={busy} onClick={() => setAction(undefined)}>
                取消
              </button>
              <button className="primary" disabled={busy}>
                {busy ? '正在执行…' : '确认执行'}
              </button>
            </div>
          </form>
        </Modal>
      )}
    </SessionContext.Provider>
  );
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
