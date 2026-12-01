-- Canonical assets are independent from venue-specific tradable instruments.
CREATE TABLE cip.assets (
    id UUID PRIMARY KEY,
    asset_kind TEXT NOT NULL CHECK (asset_kind IN ('native', 'token', 'fiat', 'other')),
    name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
    symbol TEXT NOT NULL CHECK (length(btrim(symbol)) > 0),
    chain_id TEXT,
    contract_address TEXT,
    decimals SMALLINT CHECK (decimals IS NULL OR decimals >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((chain_id IS NULL) = (contract_address IS NULL)),
    CHECK (contract_address IS NULL OR length(btrim(contract_address)) > 0)
);
CREATE UNIQUE INDEX assets_chain_contract_identity ON cip.assets (chain_id, contract_address)
    WHERE chain_id IS NOT NULL AND contract_address IS NOT NULL;
CREATE INDEX assets_symbol_lookup ON cip.assets (upper(symbol));

CREATE TABLE cip.asset_provider_mappings (
    id UUID PRIMARY KEY,
    asset_id UUID NOT NULL REFERENCES cip.assets(id) ON DELETE CASCADE,
    provider_id TEXT NOT NULL CHECK (length(btrim(provider_id)) > 0),
    external_asset_id TEXT NOT NULL CHECK (length(btrim(external_asset_id)) > 0),
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider_id, external_asset_id)
);
CREATE INDEX asset_provider_mappings_asset_id ON cip.asset_provider_mappings (asset_id);

CREATE TABLE cip.venues (
    id UUID PRIMARY KEY,
    venue_code TEXT NOT NULL CHECK (length(btrim(venue_code)) > 0),
    name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (venue_code)
);

CREATE TABLE cip.instruments (
    id UUID PRIMARY KEY,
    venue_id UUID NOT NULL REFERENCES cip.venues(id),
    base_asset_id UUID NOT NULL REFERENCES cip.assets(id),
    quote_asset_id UUID NOT NULL REFERENCES cip.assets(id),
    market_type TEXT NOT NULL CHECK (market_type IN ('spot', 'perpetual', 'future')),
    venue_symbol TEXT NOT NULL CHECK (length(btrim(venue_symbol)) > 0),
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive', 'delisted')),
    price_tick NUMERIC(38, 18) CHECK (price_tick IS NULL OR price_tick > 0),
    quantity_step NUMERIC(38, 18) CHECK (quantity_step IS NULL OR quantity_step > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (base_asset_id <> quote_asset_id),
    UNIQUE (venue_id, market_type, venue_symbol)
);
CREATE INDEX instruments_base_quote_lookup ON cip.instruments (base_asset_id, quote_asset_id);

CREATE TABLE cip.instrument_provider_mappings (
    id UUID PRIMARY KEY,
    instrument_id UUID NOT NULL REFERENCES cip.instruments(id) ON DELETE CASCADE,
    provider_id TEXT NOT NULL CHECK (length(btrim(provider_id)) > 0),
    external_instrument_id TEXT NOT NULL CHECK (length(btrim(external_instrument_id)) > 0),
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider_id, external_instrument_id)
);
CREATE INDEX instrument_provider_mappings_instrument_id ON cip.instrument_provider_mappings (instrument_id);

-- Keep provider observations separate so conflicting vendor data is not silently overwritten.
CREATE TABLE cip.market_candles (
    id UUID PRIMARY KEY,
    instrument_id UUID NOT NULL REFERENCES cip.instruments(id),
    provider_id TEXT NOT NULL CHECK (length(btrim(provider_id)) > 0),
    timeframe TEXT NOT NULL CHECK (length(btrim(timeframe)) > 0),
    interval_seconds BIGINT NOT NULL CHECK (interval_seconds > 0),
    open_time TIMESTAMPTZ NOT NULL,
    close_time TIMESTAMPTZ NOT NULL,
    open NUMERIC(38, 18) NOT NULL CHECK (open >= 0),
    high NUMERIC(38, 18) NOT NULL CHECK (high >= 0),
    low NUMERIC(38, 18) NOT NULL CHECK (low >= 0),
    close NUMERIC(38, 18) NOT NULL CHECK (close >= 0),
    volume NUMERIC(38, 18) NOT NULL CHECK (volume >= 0),
    quote_volume NUMERIC(38, 18) CHECK (quote_volume IS NULL OR quote_volume >= 0),
    trade_count BIGINT CHECK (trade_count IS NULL OR trade_count >= 0),
    is_final BOOLEAN NOT NULL DEFAULT FALSE,
    quality_status TEXT NOT NULL DEFAULT 'valid' CHECK (quality_status IN ('valid', 'suspect', 'rejected')),
    source_payload_hash BYTEA CHECK (source_payload_hash IS NULL OR octet_length(source_payload_hash) = 32),
    ingested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (close_time > open_time),
    CHECK (close_time <= open_time + make_interval(secs => interval_seconds)),
    CHECK (high >= GREATEST(open, close)),
    CHECK (low <= LEAST(open, close)),
    CHECK (high >= low),
    UNIQUE (instrument_id, provider_id, timeframe, open_time)
);
CREATE INDEX market_candles_history_lookup ON cip.market_candles (instrument_id, timeframe, open_time);
CREATE INDEX market_candles_provider_history_lookup ON cip.market_candles (provider_id, instrument_id, timeframe, open_time);

CREATE TABLE cip.market_data_sync_cursors (
    provider_id TEXT NOT NULL CHECK (length(btrim(provider_id)) > 0),
    instrument_id UUID NOT NULL REFERENCES cip.instruments(id) ON DELETE CASCADE,
    timeframe TEXT NOT NULL CHECK (length(btrim(timeframe)) > 0),
    next_cursor TEXT,
    last_open_time TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (provider_id, instrument_id, timeframe)
);

CREATE TABLE cip.market_data_coverage (
    provider_id TEXT NOT NULL CHECK (length(btrim(provider_id)) > 0),
    instrument_id UUID NOT NULL REFERENCES cip.instruments(id) ON DELETE CASCADE,
    timeframe TEXT NOT NULL CHECK (length(btrim(timeframe)) > 0),
    first_open_time TIMESTAMPTZ,
    last_open_time TIMESTAMPTZ,
    candle_count BIGINT NOT NULL DEFAULT 0 CHECK (candle_count >= 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (provider_id, instrument_id, timeframe),
    CHECK (
        (first_open_time IS NULL AND last_open_time IS NULL AND candle_count = 0)
        OR
        (first_open_time IS NOT NULL AND last_open_time IS NOT NULL
            AND first_open_time <= last_open_time AND candle_count > 0)
    )
);
