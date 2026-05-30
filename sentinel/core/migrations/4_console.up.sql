-- Steward queue console — a chat session NOT scoped to a single proposal.
--
-- The per-proposal chat lives in chat_sessions/chat_messages (migration 3).
-- The console is the queue-level surface: the steward triages the whole
-- pending queue ("approve the high-confidence ones", "show conflicts"). The
-- agent never commits on its own — it stages a pending_action that the human
-- confirms with one click (see steward/console.go). That keeps the
-- human-in-the-loop spine intact (HACKATHON-PITCH §2).

CREATE TABLE console_sessions (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    steward_id     TEXT UNIQUE NOT NULL,
    -- pending_action holds the bulk approve/reject the agent has staged for
    -- the steward to confirm: {action, proposal_ids[], reason, items[]}.
    -- NULL when nothing is staged.
    pending_action JSONB,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE console_messages (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id   UUID NOT NULL REFERENCES console_sessions(id) ON DELETE CASCADE,
    role         TEXT NOT NULL,
    content      TEXT,
    tool_call_id TEXT,
    tool_name    TEXT,
    tool_args    JSONB,
    tool_result  JSONB,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_console_messages_session ON console_messages(session_id, created_at);
