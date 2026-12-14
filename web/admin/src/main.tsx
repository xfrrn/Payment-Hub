import { StrictMode, useCallback, useState, type FormEvent, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { Modal, SessionContext, type Session } from './common';
import { Dashboard } from './dashboard';
import { Operations, OrderDetail, Payments } from './payments';
import { Agreements, Applications, Connections, Merchants } from './settings';
import { AuditLog, Notifications, Reconciliation } from './finance';
import './style.css';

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
  const [sessionInfo, setSessionInfo] = useState({ environment: '', provider: '' });
  const readOnly = sessionInfo.provider === 'disabled';
  const [view, setView] = useState('overview');
  const [revision, setRevision] = useState(0);
  const [order, setOrder] = useState('');
  const [actionError, setActionError] = useState('');
  const [notice, setNotice] = useState<{ message: string; error: boolean }>();
  const [action, setAction] = useState<Action>();
  const [busy, setBusy] = useState(false);
  const [loginError, setLoginError] = useState('');
  const notify = useCallback((message: string, error = false) => setNotice({ message, error }), []);
  const changed = useCallback(() => setRevision((n) => n + 1), []);
  const request = useCallback(
    async <T,>(path: string, init: RequestInit = {}, confirmation?: string): Promise<T> => {
      const headers = new Headers(init.headers);
      headers.set('Authorization', `Bearer ${token}`);
      if (init.body) headers.set('Content-Type', 'application/json');
      if (confirmation) headers.set('X-Admin-Confirmation', confirmation);
      const response = await fetch(path, { ...init, headers, redirect: 'error' });
      const data = await response.json();
      if (!response.ok) {
        if (response.status === 401) {
          setToken('');
          setAction(undefined);
          setActionError('');
          setOrder('');
        }
        throw new Error(data.error?.message || `请求失败（HTTP ${response.status}）`);
      }
      return data as T;
    },
    [token],
  );
  const mutate = useCallback(
    (title: string, detail: ReactNode, run: (confirmation: string) => Promise<void>) => {
      if (readOnly) {
        notify('支付渠道尚未启用，当前只能查看数据。', true);
        return;
      }
      setActionError('');
      setAction({ title, detail, run });
    },
    [readOnly, notify],
  );
  const closeOrder = useCallback(() => setOrder(''), []);
  const context: Session = { token, request, mutate, notify, revision, changed };
  const login = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    const key = String(form.get('token'));
    setBusy(true);
    setLoginError('');
    try {
      const response = await fetch('/admin/session', {
        headers: { Authorization: `Bearer ${key}` },
        redirect: 'error',
      });
      const result = await response.json();
      if (!response.ok) throw new Error(result.error?.message || '管理令牌无效');
      setToken(key);
      setSessionInfo(result);
    } catch (error) {
      setLoginError((error as Error).message);
    } finally {
      setBusy(false);
    }
  };
  if (!token)
    return (
      <div className="login-shell">
        <div className="login-brand">
          <span className="wordmark">Payment Hub</span>
          <span>统一支付中心</span>
          <p>
            商家独立收款
            <br />
            资金事实逐笔可核验
          </p>
        </div>
        <main className="login-main">
          <form className="login-form" onSubmit={login}>
            <h1>进入支付工作台</h1>
            <p>使用现有后台代理或部署环境提供的管理令牌。</p>
            <label className="field">
              <span>管理令牌</span>
              <input
                name="token"
                type="password"
                required
                minLength={32}
                autoComplete="off"
                autoFocus
                placeholder="输入 ADMIN_TOKEN"
              />
            </label>
            {loginError && (
              <p className="error-text" role="alert">
                {loginError}
              </p>
            )}
            <button className="primary" disabled={busy}>
              {busy ? '正在验证…' : '进入工作台'}
            </button>
            <small>令牌仅保存在当前页面内存，关闭页面后需重新验证。</small>
          </form>
        </main>
      </div>
    );
  const tabs = (
    <nav className="workspace-tabs" aria-label="主要导航">
      {navigation.map((group) => (
        <div className="nav-group" key={group.label}>
          {group.items.map(([key, label]) => (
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
              setView('overview');
            }}
          >
            <span className="wordmark">Payment Hub</span>
            <span>统一支付中心</span>
          </a>
          <div>
            <span className="environment">
              {readOnly ? '支付未启用' : sessionInfo.provider === 'mock' ? 'Mock 开发环境' : '微信普通服务商'}
            </span>
            <button className="text-button" onClick={changed}>
              刷新数据
            </button>
            <button
              className="text-button"
              onClick={() => {
                setToken('');
                setOrder('');
                setAction(undefined);
                setNotice(undefined);
              }}
            >
              退出
            </button>
          </div>
        </header>
        <main className="main-content" id="main-content">
          {readOnly && (
            <div className="demo-notice" role="status">
              <strong>只读模式</strong>
              <span>尚未启用微信支付。商户进件、签约和交易已关闭。</span>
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
          {view === 'applications' && <Applications />}
          {view === 'agreements' && <Agreements />}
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
                {actionError}。请核对确认令牌或输入后重试；资金结果不明时先查原单。
              </p>
            )}
            <label className="field">
              <span>敏感操作确认令牌</span>
              <input
                name="confirmation"
                type="password"
                autoComplete="off"
                required
                minLength={32}
                disabled={busy}
              />
              <small>使用独立的 ADMIN_CONFIRMATION_TOKEN，操作将记录到审计日志。</small>
            </label>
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
