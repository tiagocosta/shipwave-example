-- the outbox: the events the use cases published, stored in their
-- transaction, until the relay publishes them to the broker
CREATE TABLE IF NOT EXISTS outbox (
    id UUID PRIMARY KEY,
    topic VARCHAR(255) NOT NULL,
    -- JSON keeps the text as the app wrote it, the body of the message
    -- (JSONB would rewrite it)
    payload JSON NOT NULL,
    -- the id of the request or message that published the event, sent on
    -- in the message so its consumers log with it ('' when there was none)
    request_id VARCHAR(128) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ NULL
);

-- the relay looks for the pending events, oldest first
CREATE INDEX IF NOT EXISTS idx_outbox_pending ON outbox (created_at) WHERE published_at IS NULL;
-- and deletes the published ones after the retention
CREATE INDEX IF NOT EXISTS idx_outbox_published_at ON outbox (published_at) WHERE published_at IS NOT NULL;

-- the inbox: the messages each consumer processed, stored in the
-- transaction of its writes, so a redelivered message is processed once
CREATE TABLE IF NOT EXISTS inbox (
    message_id VARCHAR(255) NOT NULL,
    consumer VARCHAR(255) NOT NULL,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (message_id, consumer)
);

-- the old records are deleted after the retention
CREATE INDEX IF NOT EXISTS idx_inbox_processed_at ON inbox (processed_at);
