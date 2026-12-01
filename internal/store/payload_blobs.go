package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/cloudvane/litefactory/internal/planbrief"
)

// payload_blobs holds payload parts that many rows repeat (captured team files,
// Plan story drafts) once, keyed by the sha256 of the exact bytes. Rows keep the
// digest instead of a copy. Blobs are write-once and never deleted.

type blobExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type blobQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func blobDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// putPayloadBlob stores body once and returns its digest.
func putPayloadBlob(ctx context.Context, tx blobExecer, body []byte) (string, error) {
	digest := blobDigest(body)
	if body == nil {
		body = []byte{}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payload_blobs(digest,body) VALUES(?,?) ON CONFLICT(digest) DO NOTHING`, digest, body); err != nil {
		return "", fmt.Errorf("store payload blob: %w", err)
	}
	return digest, nil
}

// blobCache resolves digests, reading each one at most once.
type blobCache struct {
	q    blobQuerier
	seen map[string][]byte
}

func newBlobCache(q blobQuerier) *blobCache { return &blobCache{q: q, seen: map[string][]byte{}} }

func (c *blobCache) get(ctx context.Context, digest string) ([]byte, error) {
	if body, ok := c.seen[digest]; ok {
		return body, nil
	}
	var body []byte
	if err := c.q.QueryRowContext(ctx, `SELECT body FROM payload_blobs WHERE digest=?`, digest).Scan(&body); err != nil {
		return nil, fmt.Errorf("read payload blob %s: %w", digest, err)
	}
	if blobDigest(body) != digest {
		return nil, graphInvariant("payload blob digest mismatch")
	}
	c.seen[digest] = body
	return body, nil
}

// splitCaptureFiles turns captured files (a JSON object of path to value) into
// a manifest of path to blob digest. ok is false when the bytes are not such an
// object or would not rebuild byte for byte; the caller then keeps them inline.
func splitCaptureFiles(ctx context.Context, tx blobExecer, files []byte) (manifest string, ok bool, err error) {
	parts, splittable := captureFileParts(files)
	if !splittable {
		return "", false, nil
	}
	refs := make(map[string]string, len(parts))
	for path, value := range parts {
		if refs[path], err = putPayloadBlob(ctx, tx, value); err != nil {
			return "", false, err
		}
	}
	raw, err := json.Marshal(refs)
	if err != nil {
		return "", false, err
	}
	return string(raw), true, nil
}

// captureFileParts decodes captured files and reports whether re-encoding the
// parts gives back exactly the same bytes.
func captureFileParts(files []byte) (map[string]json.RawMessage, bool) {
	var parts map[string]json.RawMessage
	if json.Unmarshal(files, &parts) != nil || len(parts) == 0 {
		return nil, false
	}
	rebuilt, err := json.Marshal(parts)
	return parts, err == nil && bytes.Equal(rebuilt, files)
}

// joinCaptureFiles returns the captured files: inline bytes when refs is NULL,
// otherwise the object rebuilt from its blobs.
func joinCaptureFiles(ctx context.Context, q blobQuerier, files []byte, refs sql.NullString) ([]byte, error) {
	if !refs.Valid {
		return files, nil
	}
	if len(files) != 0 {
		return nil, graphInvariant("captured files are both inline and referenced")
	}
	var manifest map[string]string
	if err := json.Unmarshal([]byte(refs.String), &manifest); err != nil {
		return nil, graphInvariant("invalid captured files manifest")
	}
	blobs := newBlobCache(q)
	parts := make(map[string]json.RawMessage, len(manifest))
	for path, digest := range manifest {
		body, err := blobs.get(ctx, digest)
		if err != nil {
			return nil, err
		}
		parts[path] = body
	}
	return json.Marshal(parts)
}

// planDraftRefKey replaces a story's "draft" in compacted Plan history.
const planDraftRefKey = "draft_ref"

// compactPlanState replaces every story draft with a blob reference. The
// result expands back to the same JSON value; other fields are kept as they are.
func compactPlanState(ctx context.Context, tx blobExecer, raw []byte) ([]byte, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, err
	}
	stories, found := planStoryObjects(top["stories"])
	if !found {
		return raw, nil
	}
	changed := false
	for _, story := range stories {
		draft, ok := story["draft"]
		if !ok {
			continue
		}
		digest, err := putPayloadBlob(ctx, tx, draft)
		if err != nil {
			return nil, err
		}
		delete(story, "draft")
		story[planDraftRefKey], _ = json.Marshal(digest)
		changed = true
	}
	if !changed {
		return raw, nil
	}
	var err error
	if top["stories"], err = json.Marshal(stories); err != nil {
		return nil, err
	}
	return json.Marshal(top)
}

// planStoryObjects decodes the stories array of a Plan state; found is false
// when there is none.
func planStoryObjects(raw json.RawMessage) (stories []map[string]json.RawMessage, found bool) {
	if len(raw) == 0 || json.Unmarshal(raw, &stories) != nil {
		return nil, false
	}
	return stories, true
}

// expandPlanState restores the drafts of a compacted Plan history row. A row
// without references is returned unchanged.
func expandPlanState(ctx context.Context, blobs *blobCache, raw []byte) ([]byte, error) {
	if !bytes.Contains(raw, []byte(`"`+planDraftRefKey+`"`)) {
		return raw, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, err
	}
	var stories []map[string]json.RawMessage
	if len(top["stories"]) == 0 {
		return raw, nil
	}
	if err := json.Unmarshal(top["stories"], &stories); err != nil {
		return nil, err
	}
	for _, story := range stories {
		ref, ok := story[planDraftRefKey]
		if !ok {
			continue
		}
		var digest string
		if err := json.Unmarshal(ref, &digest); err != nil {
			return nil, err
		}
		body, err := blobs.get(ctx, digest)
		if err != nil {
			return nil, err
		}
		delete(story, planDraftRefKey)
		story["draft"] = body
	}
	var err error
	if top["stories"], err = json.Marshal(stories); err != nil {
		return nil, err
	}
	return json.Marshal(top)
}

// appendPlanHistoryTx copies the Plan state the transaction just saved into
// plan_workflow_history, compacted, when one of its stories has a named draft
// with a want. Judge reads these revisions as Plan sources.
func appendPlanHistoryTx(ctx context.Context, tx *sql.Tx, parent string) error {
	var revision int64
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT revision,state_json FROM plan_workflow_states WHERE parent=?`, parent).Scan(&revision, &raw); err != nil {
		return fmt.Errorf("read saved Plan state: %w", err)
	}
	if !hasNamedDraft(raw) {
		return nil
	}
	compact, err := compactPlanState(ctx, tx, []byte(raw))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO plan_workflow_history(parent,revision,state_json) VALUES(?,?,?)`, parent, revision, string(compact))
	return err
}

// hasNamedDraft reports whether a saved Plan state has a story whose draft has
// a name and a want, the condition for entering Judge history.
func hasNamedDraft(raw string) bool {
	var state planbrief.PlanState
	if json.Unmarshal([]byte(raw), &state) != nil {
		return false
	}
	for _, story := range state.Stories {
		if story.Draft.Name != "" && story.Draft.UserStory.Want != "" {
			return true
		}
	}
	return false
}
