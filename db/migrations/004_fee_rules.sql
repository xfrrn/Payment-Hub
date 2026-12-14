-- One application has its own default. An override is scoped to a single
-- negotiated agreement, so replacing a contract also ends its overrides.
CREATE TABLE fee_rules (
    id text PRIMARY KEY,
    application_id text NOT NULL REFERENCES applications(id),
    agreement_id text REFERENCES merchant_agreements(id),
    revision bigint NOT NULL,
    effective_at timestamptz NOT NULL,
    body jsonb NOT NULL,
    UNIQUE (application_id, revision)
);
CREATE INDEX fee_rules_current ON fee_rules(application_id,agreement_id,effective_at DESC,revision DESC);

CREATE TRIGGER immutable_fee_rules BEFORE UPDATE OR DELETE ON fee_rules
FOR EACH ROW EXECUTE FUNCTION immutable_financial_record();
CREATE INDEX verification_by_agreement ON merchant_verifications(agreement_id,created_at DESC);
