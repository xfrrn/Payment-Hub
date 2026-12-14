import {
  createContext,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from 'react';
import type { Kind, Page } from './types';

export const money = (value = 0) =>
  new Intl.NumberFormat('zh-CN', { style: 'currency', currency: 'CNY' }).format(value / 100);
export const date = (value?: string) =>
  value
    ? new Intl.DateTimeFormat('zh-CN', {
        timeZone: 'Asia/Shanghai',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      }).format(new Date(value))
    : '—';
export const kindName: Record<Kind, string> = {
  PAY: '消费者支付',
  REFUND: '消费者退款',
  SPLIT: '服务费分账',
  RETURN: '服务费回退',
  UNFREEZE: '剩余资金解冻',
  CLOSE: '渠道关单',
};
const states: Record<string, string> = {
  QUEUED: '待执行',
  UNKNOWN: '结果未知',
  PROCESSING: '处理中',
  SUCCEEDED: '已成功',
  FAILED: '失败待处理',
  CLOSED: '已关闭',
  PENDING: '待处理',
  DELIVERED: '已送达',
  DEAD: '待人工重投',
  DISABLED: '未配置通知',
  DIFFERENCES: '存在差异',
  OPEN: '待处理',
  RESOLVED: '已处理',
  WAITING: '待解冻',
  NOT_REQUIRED: '无需解冻',
};
export function Badge({ value }: { value: string }) {
  return <span className={`status s-${value.toLowerCase()}`}>{states[value] || value}</span>;
}
export const modeName: Record<string, string> = {
  REQUIRED_SPLIT: '订单分账',
  NO_COMMISSION: '免佣',
  OFFLINE_BILLING: '线下结算',
};
export function cents(value: string): number {
  if (!/^\d+(\.\d{1,2})?$/.test(value)) throw new Error('请输入最多两位小数的金额或费率');
  const [whole, decimal = ''] = value.split('.');
  const result = Number(whole) * 100 + Number(decimal.padEnd(2, '0'));
  if (!Number.isSafeInteger(result) || result > 100_000_000) throw new Error('金额或费率超过范围');
  return result;
}

export interface Session {
  token: string;
  role: string;
  request: <T>(path: string, init?: RequestInit, confirmation?: string) => Promise<T>;
  mutate: (title: string, detail: ReactNode, run: (confirmation: string) => Promise<void>) => void;
  notify: (message: string, error?: boolean) => void;
  revision: number;
  changed: () => void;
}
export const SessionContext = createContext<Session | null>(null);
export function useSession() {
  const s = useContext(SessionContext);
  if (!s) throw new Error('缺少会话');
  return s;
}

export function useResource<T>(path: string) {
  const { request, revision } = useSession();
  const [data, setData] = useState<T>();
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    request<T>(path, { signal: controller.signal })
      .then(setData)
      .catch((e) => {
        if (e.name !== 'AbortError') setError(e.message);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [path, revision, request]);
  return { data, error, loading };
}

export function LoadState({
  error,
  loading,
  children,
}: {
  error: string;
  loading: boolean;
  children: ReactNode;
}) {
  if (error)
    return (
      <div role="alert" className="empty error-text">
        {error}
        <p>请刷新页面重试，资金操作请先查询原单。</p>
      </div>
    );
  if (loading)
    return (
      <div role="status" className="empty">
        正在读取数据…
      </div>
    );
  return <>{children}</>;
}
export function Empty({
  title = '暂时没有记录',
  children,
}: {
  title?: string;
  children?: ReactNode;
}) {
  return (
    <div className="empty">
      <strong>{title}</strong>
      {children && <p>{children}</p>}
    </div>
  );
}
export function Heading({
  title,
  description,
  action,
}: {
  title: string;
  description: string;
  action?: ReactNode;
}) {
  return (
    <div className="page-heading">
      <div>
        <h1>{title}</h1>
        <p>{description}</p>
      </div>
      {action && <div className="heading-action">{action}</div>}
    </div>
  );
}
export function Panel({
  title,
  aside,
  children,
}: {
  title: string;
  aside?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="panel">
      <div className="panel-heading">
        <h2>{title}</h2>
        {aside}
      </div>
      {children}
    </section>
  );
}

export function Modal({
  title,
  children,
  onClose,
  wide = false,
}: {
  title: string;
  children: ReactNode;
  onClose: () => void;
  wide?: boolean;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const titleID = useId();
  useEffect(() => {
    const el = ref.current;
    el?.showModal();
    const cancel = (e: Event) => {
      e.preventDefault();
      closeRef.current();
    };
    el?.addEventListener('cancel', cancel);
    return () => {
      el?.removeEventListener('cancel', cancel);
      el?.close();
    };
  }, []);
  return (
    <dialog ref={ref} className={wide ? 'modal modal-wide' : 'modal'} aria-labelledby={titleID}>
      <div className="modal-heading">
        <h2 id={titleID}>{title}</h2>
        <button className="text-button" type="button" onClick={onClose}>
          关闭
        </button>
      </div>
      {children}
    </dialog>
  );
}

export function Field({
  label,
  children,
  hint,
}: {
  label: string;
  children: ReactNode;
  hint?: string;
}) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
      {hint && <small>{hint}</small>}
    </label>
  );
}
export function Form({
  children,
  onSubmit,
  submit = '保存',
  disabled = false,
}: {
  children: ReactNode;
  onSubmit: (form: FormData) => void;
  submit?: string;
  disabled?: boolean;
}) {
  const [error, setError] = useState('');
  return (
    <form
      onSubmit={(e: FormEvent<HTMLFormElement>) => {
        e.preventDefault();
        setError('');
        try {
          onSubmit(new FormData(e.currentTarget));
        } catch (cause) {
          setError((cause as Error).message);
        }
      }}
    >
      {children}
      {error && (
        <p className="form-error" role="alert">
          {error}，请检查输入后重试。
        </p>
      )}
      <div className="form-footer">
        <button className="primary" disabled={disabled}>
          {submit}
        </button>
      </div>
    </form>
  );
}
export function ReviewDetails({ entries }: { entries: [string, ReactNode][] }) {
  return (
    <dl className="review-details">
      {entries.map(([label, content]) => (
        <div key={label}>
          <dt>{label}</dt>
          <dd>{content}</dd>
        </div>
      ))}
    </dl>
  );
}

export function Pagination({
  page,
  hasMore,
  setPage,
}: {
  page: number;
  hasMore: boolean;
  setPage: (page: number) => void;
}) {
  return (
    <div className="pagination">
      <span>第 {page} 页</span>
      <div>
        <button disabled={page === 1} onClick={() => setPage(page - 1)}>
          上一页
        </button>
        <button disabled={!hasMore} onClick={() => setPage(page + 1)}>
          下一页
        </button>
      </div>
    </div>
  );
}
export function Json({ value }: { value: unknown }) {
  return <pre className="json">{JSON.stringify(value, null, 2)}</pre>;
}
export function ResourceTable<T>({
  path,
  empty,
  children,
}: {
  path: string;
  empty?: string;
  children: (items: T[]) => ReactNode;
}) {
  const [page, setPage] = useState(1);
  useEffect(() => setPage(1), [path]);
  const { data, error, loading } = useResource<Page<T>>(
    `${path}${path.includes('?') ? '&' : '?'}page=${page}`,
  );
  return (
    <LoadState error={error} loading={loading}>
      {data?.items.length ? children(data.items) : <Empty title={empty} />}
      <Pagination page={page} hasMore={!!data?.has_more} setPage={setPage} />
    </LoadState>
  );
}
