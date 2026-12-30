ALTER TABLE escalation_policy_steps ADD COLUMN min_severity TEXT COLLATE "C" NOT NULL DEFAULT 'warning';
