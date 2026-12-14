// Server-side only: never send the API key to a browser or mini program.
export type Status = 'QUEUED' | 'UNKNOWN' | 'PROCESSING' | 'SUCCEEDED' | 'FAILED' | 'CLOSED';
export interface Commission {
  expected: number;
  collected: number;
  processing: number;
  returned: number;
  return_processing: number;
  outstanding: number;
  return_due: number;
  offline_due: number;
  unfreeze_status: string;
}
export interface Operation {
  id: string;
  payment_id: string;
  kind: 'PAY' | 'REFUND' | 'SPLIT' | 'RETURN' | 'UNFREEZE' | 'CLOSE';
  channel_no: string;
  amount: number;
  status: Status;
  launch?: Record<string, unknown>;
  last_error?: string;
}
export interface Payment {
  id: string;
  merchant_id: string;
  application_id: string;
  business_order_no: string;
  amount: number;
  currency: 'CNY';
  status: Status;
  operations?: Operation[];
  commission: Commission;
}
export interface IntentInput {
  merchant_id: string;
  business_order_no: string;
  amount: number;
  currency: 'CNY';
  description: string;
  expected?: IntentExpectation;
}
export interface IntentExpectation {
  connection_id: string;
  provider: string;
  sub_mchid: string;
  sub_appid: string;
  agreement_id: string;
  agreement_version: number;
  verified_legal_name?: string;
  refund_strategy: string;
}
export interface RefundInput {
  payment_intent_id: string;
  business_refund_no: string;
  amount: number;
  reason: string;
}
export interface Readiness {
  can_accept_payment: boolean;
  can_collect_service_fee: boolean;
  can_refund: boolean;
  binding?: {
    connection_id: string;
    provider: string;
    sp_mchid: string;
    sp_appid: string;
    sub_mchid: string;
    sub_appid: string;
    scenes: string[];
  };
  agreement?: { id: string; version: number; mode: string; trigger: string };
  refund_strategy?: string;
  verified_at?: string;
  verified_legal_name?: string;
  checks: { code: string; label: string; passed: boolean; scope: string }[];
}
export interface MoneyEvent {
  id: string;
  type:
    | 'payment.succeeded'
    | 'payment.closed'
    | 'refund.succeeded'
    | 'refund.failed'
    | 'commission.collected'
    | 'commission.returned'
    | 'commission.failed'
    | 'commission.return_failed'
    | 'funds.unfreeze_failed'
    | 'funds.unfrozen';
  version: '2026-01';
  occurred_at: string;
  data: {
    payment_intent_id: string;
    merchant_id: string;
    business_order_no: string;
    amount: number;
    payment_status: Status;
    operation_id: string;
    commission: Commission;
  };
}

export interface MerchantReadinessEvent {
  id: string;
  type: 'merchant.readiness_changed';
  version: '2026-01';
  occurred_at: string;
  data: {
    application_id: string;
    merchant_id: string;
    merchant_revision: number;
    agreement_version: number;
    can_refund: boolean;
    readiness: Readiness;
  };
}
export type PaymentEvent = MoneyEvent | MerchantReadinessEvent;

export class PaymentHubError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.name = 'PaymentHubError';
    this.status = status;
  }
}

export class PaymentHub {
  private baseURL: string;
  private apiKey: string;
  constructor(baseURL: string, apiKey: string) {
    const url = new URL(baseURL);
    if (
      !['https:', 'http:'].includes(url.protocol) ||
      url.username ||
      url.password ||
      url.search ||
      url.hash
    )
      throw new Error('Invalid Payment Hub URL');
    this.baseURL = baseURL.replace(/\/$/, '');
    this.apiKey = apiKey;
  }
  private async request<T>(method: string, path: string, body?: unknown, key?: string): Promise<T> {
    const headers: Record<string, string> = { Authorization: `Bearer ${this.apiKey}` };
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    if (key) headers['Idempotency-Key'] = key;
    const response = await fetch(this.baseURL + path, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
      redirect: 'error',
      signal: AbortSignal.timeout(20_000),
    });
    const data = await response.json();
    if (!response.ok)
      throw new PaymentHubError(
        response.status,
        data.error?.message || 'Payment Hub request failed',
      );
    return data as T;
  }
  createIntent(key: string, input: IntentInput): Promise<Payment> {
    if (!Number.isSafeInteger(input.amount) || input.amount <= 0)
      throw new Error('Amount must be integer cents');
    return this.request('POST', '/v1/payment-intents', input, key);
  }
  createAttempt(
    id: string,
    input: { scene: 'JSAPI' | 'NATIVE'; openid?: string },
  ): Promise<Payment> {
    return this.request('POST', `/v1/payment-intents/${encodeURIComponent(id)}/attempts`, input);
  }
  payment(id: string): Promise<Payment> {
    return this.request('GET', `/v1/payment-intents/${encodeURIComponent(id)}`);
  }
  createRefund(key: string, input: RefundInput): Promise<Operation> {
    if (!Number.isSafeInteger(input.amount) || input.amount <= 0)
      throw new Error('Amount must be integer cents');
    return this.request('POST', '/v1/refunds', input, key);
  }
  refund(
    id: string,
  ): Promise<{ refund: Operation; commission: Commission; operations: Operation[] }> {
    return this.request('GET', `/v1/refunds/${encodeURIComponent(id)}`);
  }
  confirmFulfillment(id: string): Promise<{ status: string }> {
    return this.request(
      'POST',
      `/v1/payment-intents/${encodeURIComponent(id)}/fulfillment-confirmations`,
      {},
    );
  }
  cancel(id: string): Promise<{ status: string }> {
    return this.request('POST', `/v1/payment-intents/${encodeURIComponent(id)}/cancel`, {});
  }
  merchantReadiness(id: string): Promise<Readiness> {
    return this.request('GET', `/v1/merchants/${encodeURIComponent(id)}/readiness`);
  }
}

export async function verifyWebhook(
  secret: string,
  headers: Headers,
  rawBody: string,
  now = Date.now(),
): Promise<PaymentEvent> {
  const id = headers.get('Payment-Hub-Event-ID') || '';
  const timestamp = headers.get('Payment-Hub-Timestamp') || '';
  const signature = headers.get('Payment-Hub-Signature') || '';
  if (
    headers.get('Payment-Hub-Version') !== 'v1' ||
    !id ||
    !/^\d+$/.test(timestamp) ||
    Math.abs(now - Number(timestamp) * 1000) > 300_000 ||
    !/^v1=[0-9a-f]{64}$/.test(signature)
  )
    throw new Error('Invalid or expired Payment Hub webhook');
  const encoder = new TextEncoder();
  const key = await crypto.subtle.importKey(
    'raw',
    encoder.encode(secret),
    { name: 'HMAC', hash: 'SHA-256' },
    false,
    ['verify'],
  );
  const bytes = Uint8Array.from(signature.slice(3).match(/.{2}/g)!, (pair) => parseInt(pair, 16));
  if (
    !(await crypto.subtle.verify(
      'HMAC',
      key,
      bytes,
      encoder.encode(`v1\n${id}\n${timestamp}\n${rawBody}\n`),
    ))
  )
    throw new Error('Invalid Payment Hub webhook signature');
  const event = JSON.parse(rawBody) as PaymentEvent;
  if (event.id !== id || event.version !== '2026-01')
    throw new Error('Payment Hub webhook envelope mismatch');
  return event;
}
