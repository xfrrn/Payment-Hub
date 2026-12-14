CREATE TABLE applications (
    id text PRIMARY KEY, name text NOT NULL, environment text NOT NULL,
    active boolean NOT NULL DEFAULT true, key_hash text NOT NULL UNIQUE,
    webhook_url text NOT NULL DEFAULT '', webhook_secret text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE merchants (id text PRIMARY KEY, name text NOT NULL, body jsonb NOT NULL);
CREATE TABLE application_merchants (
    application_id text REFERENCES applications(id), merchant_id text REFERENCES merchants(id),
    can_refund boolean NOT NULL DEFAULT false, active boolean NOT NULL DEFAULT true, PRIMARY KEY(application_id, merchant_id)
);
CREATE TABLE merchant_agreements (
    id text PRIMARY KEY, application_id text NOT NULL, merchant_id text NOT NULL,
    version bigint NOT NULL, effective_at timestamptz NOT NULL, body jsonb NOT NULL,
    UNIQUE(application_id,merchant_id,version),
    FOREIGN KEY(application_id,merchant_id) REFERENCES application_merchants(application_id,merchant_id)
);
CREATE INDEX agreements_effective ON merchant_agreements(application_id,merchant_id,effective_at DESC,version DESC);
CREATE TABLE payment_intents (
    id text PRIMARY KEY, application_id text NOT NULL, merchant_id text NOT NULL,
    business_order_no text NOT NULL, amount bigint NOT NULL CHECK(amount>0 AND amount<=100000000),
    status text NOT NULL, body jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(application_id,merchant_id,business_order_no),
    FOREIGN KEY(application_id,merchant_id) REFERENCES application_merchants(application_id,merchant_id)
);
CREATE INDEX payment_list ON payment_intents(created_at DESC,id);
CREATE TABLE money_operations (
    id text PRIMARY KEY, payment_id text NOT NULL REFERENCES payment_intents(id),
    kind text NOT NULL CHECK(kind IN ('PAY','REFUND','SPLIT','RETURN','UNFREEZE','CLOSE')),
    channel_no text NOT NULL UNIQUE, business_key text NOT NULL DEFAULT '',
    amount bigint NOT NULL CHECK(amount>=0), status text NOT NULL, body jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX one_fixed_operation ON money_operations(payment_id,kind) WHERE kind IN ('PAY','SPLIT','UNFREEZE','CLOSE');
CREATE UNIQUE INDEX refund_business_key ON money_operations(payment_id,business_key) WHERE kind='REFUND';
CREATE INDEX operations_payment ON money_operations(payment_id,created_at,id);
CREATE TABLE idempotency_keys (
    application_id text NOT NULL REFERENCES applications(id), key text NOT NULL,
    request_hash text NOT NULL, resource_id text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(application_id,key)
);
CREATE TABLE jobs (
    payment_id text PRIMARY KEY REFERENCES payment_intents(id), next_at timestamptz NOT NULL DEFAULT now(),
    lease_id text NOT NULL DEFAULT '', lease_until timestamptz, attempts integer NOT NULL DEFAULT 0,
    last_error text NOT NULL DEFAULT ''
);
CREATE INDEX jobs_due ON jobs(next_at,lease_until);
CREATE TABLE inbox (
    connection_id text NOT NULL, event_id text NOT NULL, payment_id text NOT NULL REFERENCES payment_intents(id),
    operation_id text NOT NULL REFERENCES money_operations(id), body jsonb NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(), processed_at timestamptz,
    PRIMARY KEY(connection_id,event_id)
);
CREATE TABLE outbox (
    id text PRIMARY KEY, application_id text NOT NULL REFERENCES applications(id),
    event_key text NOT NULL UNIQUE, event_type text NOT NULL, body jsonb NOT NULL,
    webhook_url text NOT NULL, webhook_secret text NOT NULL, status text NOT NULL DEFAULT 'PENDING',
    attempts integer NOT NULL DEFAULT 0, next_at timestamptz NOT NULL DEFAULT now(),
    lease_id text NOT NULL DEFAULT '', lease_until timestamptz,
    last_error text NOT NULL DEFAULT '', delivered_at timestamptz, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX outbox_due ON outbox(status,next_at,lease_until);
CREATE TABLE operation_evidence (
    id bigserial PRIMARY KEY, operation_id text NOT NULL REFERENCES money_operations(id),
    body jsonb NOT NULL, observed_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE fund_facts (
    id text PRIMARY KEY, event_key text NOT NULL UNIQUE, payment_id text NOT NULL REFERENCES payment_intents(id),
    operation_id text NOT NULL REFERENCES money_operations(id), kind text NOT NULL,
    amount bigint NOT NULL CHECK(amount>=0), currency text NOT NULL DEFAULT 'CNY',
    evidence jsonb NOT NULL, occurred_at timestamptz NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE audit_log (
    id bigserial PRIMARY KEY, actor text NOT NULL, action text NOT NULL, subject text NOT NULL,
    metadata jsonb NOT NULL DEFAULT '{}', created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE reconciliation_runs (
    id text PRIMARY KEY, merchant_id text NOT NULL REFERENCES merchants(id), bill_date date NOT NULL,
    connection_id text NOT NULL, sub_mchid text NOT NULL, binding jsonb NOT NULL, status text NOT NULL DEFAULT 'PENDING',
    trade_hash text NOT NULL DEFAULT '', sharing_hash text NOT NULL DEFAULT '',
    body jsonb NOT NULL DEFAULT '{}', last_error text NOT NULL DEFAULT '',
    attempts integer NOT NULL DEFAULT 0, next_at timestamptz NOT NULL DEFAULT now(),
    lease_id text NOT NULL DEFAULT '', lease_until timestamptz, created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(merchant_id,bill_date,connection_id,sub_mchid)
);
CREATE TABLE channel_bills (
    run_id text NOT NULL REFERENCES reconciliation_runs(id), kind text NOT NULL,
    digest text NOT NULL, body bytea NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(run_id,kind)
);
CREATE TABLE reconciliation_differences (
    id text PRIMARY KEY, run_id text NOT NULL REFERENCES reconciliation_runs(id),
    difference_key text NOT NULL, kind text NOT NULL, channel_no text NOT NULL,
    expected bigint NOT NULL, actual bigint NOT NULL, detail text NOT NULL,
    status text NOT NULL DEFAULT 'OPEN', resolution text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(), resolved_at timestamptz,
    UNIQUE(run_id,difference_key)
);
CREATE TABLE mock_channel_operations (
    number text PRIMARY KEY, kind text NOT NULL, request jsonb NOT NULL, result jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE FUNCTION immutable_financial_record() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'financial evidence is append-only'; END;
$$;
CREATE TRIGGER immutable_facts BEFORE UPDATE OR DELETE ON fund_facts FOR EACH ROW EXECUTE FUNCTION immutable_financial_record();
CREATE TRIGGER immutable_evidence BEFORE UPDATE OR DELETE ON operation_evidence FOR EACH ROW EXECUTE FUNCTION immutable_financial_record();
CREATE TRIGGER immutable_audit BEFORE UPDATE OR DELETE ON audit_log FOR EACH ROW EXECUTE FUNCTION immutable_financial_record();
CREATE TRIGGER immutable_agreement BEFORE UPDATE OR DELETE ON merchant_agreements FOR EACH ROW EXECUTE FUNCTION immutable_financial_record();
CREATE TRIGGER immutable_bills BEFORE UPDATE OR DELETE ON channel_bills FOR EACH ROW EXECUTE FUNCTION immutable_financial_record();
