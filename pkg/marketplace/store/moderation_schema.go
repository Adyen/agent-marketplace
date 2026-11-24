package store

// ResourceModerationSchema adds the durable per-coordinate moderation record.
const ResourceModerationSchema = `
CREATE TABLE resource_moderation (
    marketplace_id TEXT NOT NULL, registry_id TEXT NOT NULL, kind TEXT NOT NULL, name TEXT NOT NULL,
    accepted_content_digest TEXT, accepted_evidence_digest TEXT, rejected BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (marketplace_id, registry_id, kind, name)
);
`
