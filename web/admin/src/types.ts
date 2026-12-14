export type Status = 'QUEUED' | 'UNKNOWN' | 'PROCESSING' | 'SUCCEEDED' | 'FAILED' | 'CLOSED';
export type Kind = 'PAY' | 'REFUND' | 'SPLIT' | 'RETURN' | 'UNFREEZE' | 'CLOSE';
export interface Binding {
  connection_id: string;
  provider: string;
  sp_mchid: string;
  sp_appid: string;
  sub_mchid: string;
  sub_appid: string;
  scenes: string[];
}
export interface Merchant {
  id: string;
  name: string;
  verified_legal_name?: string;
  binding: Binding;
  account_active: boolean;
  provider_bound: boolean;
  appid_bound: boolean;
  payment_enabled: boolean;
  risk_blocked: boolean;
  split_product_enabled: boolean;
  split_authorized: boolean;
  auto_verify?: boolean;
  max_ratio_bp: number;
  verified_at?: string;
  verified_receiver: string;
  return_authorized: boolean;
  api_refund_authorized: boolean;
  refund_strategy: string;
  evidence: string;
  revision: number;
  created_at: string;
}
export interface Application {
  id: string;
  name: string;
  environment: string;
  active: boolean;
  webhook_url: string;
  created_at: string;
}
export interface Agreement {
  id: string;
  application_id: string;
  merchant_id: string;
  version: number;
  mode: string;
  rate_bp: number;
  trigger: string;
  delay_seconds: number;
  receiver_account: string;
  receiver_name: string;
  effective_at: string;
  evidence: string;
}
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
  kind: Kind;
  channel_no: string;
  business_key?: string;
  amount: number;
  status: Status;
  reason?: string;
  evidence?: unknown;
  launch?: Record<string, unknown>;
  submit_count: number;
  query_count: number;
  last_error?: string;
  created_at: string;
  updated_at: string;
  business_order_no?: string;
  merchant_name?: string;
}
export interface Payment {
  id: string;
  application_id: string;
  merchant_id: string;
  business_order_no: string;
  description: string;
  amount: number;
  currency: string;
  status: Status;
  snapshot: { binding: Binding; agreement: Agreement };
  transaction_id: string;
  paid_at?: string;
  fulfilled_at?: string;
  freeze_deadline?: string;
  created_at: string;
  updated_at: string;
  operations?: Operation[];
  commission: Commission;
}
export interface Page<T> {
  items: T[];
  page: number;
  page_size: number;
  has_more: boolean;
}
export interface Check {
  code: string;
  label: string;
  passed: boolean;
  scope: string;
}
export interface Readiness {
  agreement?: Agreement;
  can_accept_payment: boolean;
  can_collect_service_fee: boolean;
  checks: Check[];
}
export interface Overview {
  metrics: Record<string, number>;
  daily: { date: string; paid: number; refunded: number }[];
  environment: string;
  provider: string;
}
export interface Link {
  application_id: string;
  merchant_id: string;
  can_refund: boolean;
  active: boolean;
  application_name: string;
  merchant_name: string;
}
export interface Run {
  id: string;
  merchant_id: string;
  merchant_name: string;
  bill_date: string;
  status: string;
  body: {
    channel_fees?: number;
    differences?: number;
    trade_entries?: number;
    sharing_entries?: number;
  };
  last_error: string;
  trade_hash: string;
  sharing_hash: string;
  created_at: string;
}
export interface Difference {
  id: string;
  run_id: string;
  kind: string;
  channel_no: string;
  expected: number;
  actual: number;
  detail: string;
  status: string;
  resolution: string;
}
export interface Delivery {
  id: string;
  event_type: string;
  application_id: string;
  status: string;
  attempts: number;
  last_error: string;
  webhook_url: string;
  created_at: string;
  body: unknown;
}
export interface Audit {
  id: number;
  actor: string;
  action: string;
  subject: string;
  metadata: unknown;
  created_at: string;
}
