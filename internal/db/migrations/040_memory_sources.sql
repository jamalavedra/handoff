-- The messages a noticed fact was read from: when one is edited or deleted, the fact goes and the chat is read again.
ALTER TABLE agent_memory ADD COLUMN source_comments uuid[] NOT NULL DEFAULT '{}';
