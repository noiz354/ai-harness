CREATE TYPE agent_state AS ENUM (
    'RECEIVED',
    'EVALUATING',
    'PENDING_APPROVAL',
    'APPROVED',
    'EXECUTING',
    'COMPLETED',
    'REJECTED'
);

CREATE TABLE agent_executions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    trace_id VARCHAR(64) NOT NULL,
    span_id VARCHAR(64) NOT NULL,
    state agent_state NOT NULL DEFAULT 'RECEIVED',
    tool_name VARCHAR(255) NOT NULL,
    arguments JSONB NOT NULL DEFAULT '{}'::jsonb,
    decision_heuristics TEXT,
    risk_score NUMERIC(5, 2) NOT NULL DEFAULT 0.00,
    rejection_reason TEXT,
    stdout TEXT,
    stderr TEXT,
    exit_code INTEGER,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP NOT NULL
);

-- Trigger to automatically update updated_at timestamps
CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ language 'plpgsql';

CREATE TRIGGER update_agent_executions_updated_at
    BEFORE UPDATE ON agent_executions
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at_column();

-- Create performant lookup indices for polling and tracing queries
CREATE INDEX idx_agent_executions_trace_id ON agent_executions(trace_id);
CREATE INDEX idx_agent_executions_state ON agent_executions(state) WHERE state = 'PENDING_APPROVAL';
CREATE INDEX idx_agent_executions_created_at ON agent_executions(created_at DESC);
