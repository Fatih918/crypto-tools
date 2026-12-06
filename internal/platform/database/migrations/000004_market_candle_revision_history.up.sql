-- Preserve every material replacement of a provider candle observation.
-- The current market_candles row remains the query-optimized latest snapshot.
CREATE TABLE cip.market_candle_revisions (
    revision_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    candle_id UUID NOT NULL REFERENCES cip.market_candles(id) ON DELETE CASCADE,
    provider_id TEXT NOT NULL,
    instrument_id UUID NOT NULL,
    timeframe TEXT NOT NULL,
    open_time TIMESTAMPTZ NOT NULL,
    previous_snapshot JSONB NOT NULL,
    replacement_snapshot JSONB NOT NULL,
    previous_payload_hash BYTEA CHECK (previous_payload_hash IS NULL OR octet_length(previous_payload_hash) = 32),
    replacement_payload_hash BYTEA CHECK (replacement_payload_hash IS NULL OR octet_length(replacement_payload_hash) = 32),
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (previous_snapshot <> replacement_snapshot)
);

CREATE INDEX market_candle_revisions_identity
    ON cip.market_candle_revisions (provider_id, instrument_id, timeframe, open_time, revision_id);

CREATE FUNCTION cip.record_market_candle_revision()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    -- Ignore ingestion timestamp churn; retain changes to all market fields,
    -- quality/finality, identity metadata, and source payload hash.
    IF (to_jsonb(OLD) - 'ingested_at') IS DISTINCT FROM (to_jsonb(NEW) - 'ingested_at') THEN
        INSERT INTO cip.market_candle_revisions (
            candle_id, provider_id, instrument_id, timeframe, open_time,
            previous_snapshot, replacement_snapshot,
            previous_payload_hash, replacement_payload_hash
        ) VALUES (
            OLD.id, OLD.provider_id, OLD.instrument_id, OLD.timeframe, OLD.open_time,
            to_jsonb(OLD), to_jsonb(NEW),
            OLD.source_payload_hash, NEW.source_payload_hash
        );
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER market_candles_record_revision
AFTER UPDATE ON cip.market_candles
FOR EACH ROW
EXECUTE FUNCTION cip.record_market_candle_revision();

-- Revision records are append-only through ordinary SQL DML.
CREATE FUNCTION cip.reject_market_candle_revision_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'market candle revision history is append-only';
END;
$$;

CREATE TRIGGER market_candle_revisions_immutable
BEFORE UPDATE OR DELETE ON cip.market_candle_revisions
FOR EACH ROW
EXECUTE FUNCTION cip.reject_market_candle_revision_mutation();
