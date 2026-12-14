-- No identity documents, account data, signed URLs or raw WeChat responses.
CREATE TABLE onboarding_policies (
    application_id text PRIMARY KEY REFERENCES applications(id),
    connection_id text NOT NULL,
    rules jsonb NOT NULL,
    enabled boolean NOT NULL,
    revision bigint NOT NULL DEFAULT 1
);

CREATE TABLE merchant_onboardings (
    application_id text NOT NULL REFERENCES applications(id),
    scope text NOT NULL,
    binding jsonb NOT NULL,
    short_name text NOT NULL,
    business_code text NOT NULL UNIQUE,
    applyment_id bigint NOT NULL DEFAULT 0,
    state text NOT NULL,
    revision bigint NOT NULL DEFAULT 1,
    merchant_id text UNIQUE REFERENCES merchants(id),
    next_check timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(application_id,scope)
);
CREATE INDEX onboarding_due ON merchant_onboardings(next_check) WHERE next_check IS NOT NULL;
