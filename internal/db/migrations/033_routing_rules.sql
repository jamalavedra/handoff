-- takes_on: what an agent takes on, in plain words ("Bug reports and anything in Engineering"). Triage
-- hands a new task nobody owns to the agent whose text clearly covers it. Empty: it's never offered.
ALTER TABLE members ADD COLUMN takes_on text NOT NULL DEFAULT '' CHECK (length(takes_on) <= 500);
