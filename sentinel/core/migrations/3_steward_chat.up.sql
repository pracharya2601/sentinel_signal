-- Phase A1: chat layer for agentic stewardship.
-- See SYSTEM-DESIGN.md (steward agent section, to be appended).
--
-- Four tables:
--   chat_sessions       — one per (proposal × steward); holds staged_decisions JSONB
--   chat_messages       — full conversation history per session
--   steward_preferences — semantic memory across proposals (per steward)
--   procedural_rules    — learned rules ("auto-approve fintech > 0.7")
--
-- steward_id is TEXT (not FK to a stewards table) for hackathon scope —
-- v2 promotes it to a UUID FK once real auth lands.

-- ---------------------------------------------------------------------------
-- chat_sessions: per (proposal × steward) conversation, with staged decisions.
-- ---------------------------------------------------------------------------

CREATE TABLE chat_sessions (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    proposal_id      UUID NOT NULL REFERENCES enrichment_proposals(id) ON DELETE CASCADE,
    steward_id       TEXT NOT NULL,
    -- staged_decisions shape (Go struct: enrichment.Decisions):
    --   {
    --     "accepted_fields":     ["headcount", "founded_year"],
    --     "rejected_fields":     [{"name": "recent_news_titles", "reason": "weak sources"}],
    --     "conflict_resolutions": {"headcount": 0},
    --     "accepted_contacts":   [0, 2],
    --     "rejected_contacts":   [{"index": 1, "reason": "wrong person"}],
    --     "steward_reason":      "high-confidence fintech, approved per rule X"
    --   }
    staged_decisions JSONB NOT NULL DEFAULT '{}',
    status           TEXT NOT NULL DEFAULT 'active'
                     CHECK (status IN ('active', 'applied', 'abandoned')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (proposal_id, steward_id)
);

CREATE INDEX idx_chat_sessions_proposal ON chat_sessions(proposal_id);
CREATE INDEX idx_chat_sessions_steward  ON chat_sessions(steward_id);

-- ---------------------------------------------------------------------------
-- chat_messages: append-only conversation log.
-- ---------------------------------------------------------------------------

CREATE TABLE chat_messages (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id    UUID NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
    role          TEXT NOT NULL
                  CHECK (role IN ('user', 'assistant', 'tool', 'system')),
    content       TEXT,
    -- tool_call_id matches OpenAI's tool_call format so we can round-trip
    -- the conversation through Chat Completions on each turn.
    tool_call_id  TEXT,
    tool_name     TEXT,
    tool_args     JSONB,
    tool_result   JSONB,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_chat_messages_session    ON chat_messages(session_id);
CREATE INDEX idx_chat_messages_created_at ON chat_messages(created_at);

-- ---------------------------------------------------------------------------
-- steward_preferences: semantic memory across all proposals (per steward).
-- ---------------------------------------------------------------------------
--
-- preferences shape (free-form JSONB, agent reads + writes via set_preference tool):
--   {
--     "trusted_sources":   ["linkedin_company", "crunchbase"],
--     "distrusted_sources": ["serp"],
--     "auto_approve_floor": 0.85,
--     "notes": ["I trust Crunchbase for funding facts above all else."]
--   }

CREATE TABLE steward_preferences (
    steward_id  TEXT PRIMARY KEY,
    preferences JSONB NOT NULL DEFAULT '{}',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------------------
-- procedural_rules: learned rules the agent can apply on the steward's behalf.
-- ---------------------------------------------------------------------------
--
-- condition_json shape (matcher for "does this proposal qualify?"):
--   {
--     "min_confidence": 0.7,
--     "industries_includes_any": ["fintech", "SaaS"],
--     "max_headcount": 5000
--   }
--
-- action_json shape (what to do when matched):
--   {
--     "action": "auto-approve" | "flag" | "auto-reject",
--     "accept_fields": "*" | ["headcount", "founded_year"],
--     "reason_template": "Matched rule: high-confidence fintech"
--   }

CREATE TABLE procedural_rules (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    steward_id      TEXT NOT NULL,
    description     TEXT NOT NULL,
    condition_json  JSONB NOT NULL,
    action_json     JSONB NOT NULL,
    enabled         BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_procedural_rules_steward ON procedural_rules(steward_id);
CREATE INDEX idx_procedural_rules_enabled ON procedural_rules(enabled);
