DROP INDEX one_fixed_operation;
CREATE UNIQUE INDEX one_fixed_operation ON money_operations(payment_id,kind) WHERE kind IN ('PAY','UNFREEZE','CLOSE');
CREATE UNIQUE INDEX one_successful_split ON money_operations(payment_id,kind)
WHERE kind='SPLIT' AND status IN ('QUEUED','UNKNOWN','PROCESSING','SUCCEEDED');
CREATE TABLE merchant_verifications (
    id text PRIMARY KEY, merchant_id text NOT NULL REFERENCES merchants(id),
    agreement_id text NOT NULL REFERENCES merchant_agreements(id),
    success boolean NOT NULL, evidence jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER immutable_merchant_verifications BEFORE UPDATE OR DELETE ON merchant_verifications
FOR EACH ROW EXECUTE FUNCTION immutable_financial_record();
ALTER TABLE channel_bills ADD COLUMN source_state text NOT NULL DEFAULT 'DOWNLOADED';
