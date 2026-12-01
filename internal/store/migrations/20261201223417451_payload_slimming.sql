-- Heavy payloads that repeat across rows are stored once, by sha256, in
-- payload_blobs. Rows then keep a reference instead of a full copy:
-- * research_launch_definitions.files_refs maps each captured file path to the
--   digest of its value; files is then empty. NULL keeps files inline.
-- * plan_workflow_history stories carry "draft_ref" in place of "draft".
-- Blobs are global, write-once and never deleted, so archived rows that name a
-- digest stay resolvable.
CREATE TABLE payload_blobs (
 digest TEXT PRIMARY KEY CHECK(length(digest)=64),
 body BLOB NOT NULL
);
CREATE TRIGGER payload_blobs_immutable BEFORE UPDATE ON payload_blobs BEGIN SELECT RAISE(ABORT,'immutable payload blob'); END;

ALTER TABLE research_launch_definitions ADD COLUMN files_refs TEXT;

-- Plan history is now appended by the store, compacted, in the same
-- transaction that saves the Plan state, with the same "a story has a named
-- draft with a want" condition these triggers applied.
DROP TRIGGER IF EXISTS judge_plan_saved_insert;
DROP TRIGGER IF EXISTS judge_plan_saved_update;

-- Retention may replace the evidence of a judge request whose report is saved
-- with a small summary, exactly once, stamping evidence_pruned_at. Every other
-- change stays refused.
ALTER TABLE judge_requests ADD COLUMN evidence_pruned_at TEXT;
DROP TRIGGER IF EXISTS judge_requests_pin;
CREATE TRIGGER judge_requests_pin BEFORE UPDATE OF task,ticket_key,comment_id,session_id,trigger_comment_id,source_json,configuration ON judge_requests BEGIN SELECT RAISE(ABORT,'immutable judge request'); END;
CREATE TRIGGER judge_evidence_pin BEFORE UPDATE OF evidence,evidence_pruned_at ON judge_requests
 WHEN NOT (OLD.evidence_pruned_at IS NULL AND NEW.evidence_pruned_at IS NOT NULL AND OLD.report IS NOT NULL AND NEW.report IS OLD.report)
 BEGIN SELECT RAISE(ABORT,'immutable judge request'); END;
DROP TRIGGER IF EXISTS workflow_judge_binding_immutable;
CREATE TRIGGER workflow_judge_binding_immutable BEFORE UPDATE ON judge_requests
 WHEN OLD.caller_kind<>NEW.caller_kind OR OLD.graph_instance_id IS NOT NEW.graph_instance_id
 OR OLD.judge_node_attempt_id IS NOT NEW.judge_node_attempt_id OR OLD.source_node<>NEW.source_node
 OR OLD.source_node_attempt_id IS NOT NEW.source_node_attempt_id OR OLD.source_json<>NEW.source_json
 OR OLD.configuration<>NEW.configuration OR (OLD.evidence<>NEW.evidence AND NEW.evidence_pruned_at IS NULL)
 BEGIN SELECT RAISE(ABORT,'immutable judge request binding'); END;
