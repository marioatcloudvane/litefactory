package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/naming"
	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/redact"
	"github.com/cloudvane/litefactory/internal/store"
)

// QuestionQueue is the ordered question list of one posted Research or Plan
// question. The agent prepares every open question in one run; the owner sees
// them one at a time. The posted comment shows the first, the factory posts
// each next one when the previous is answered, and only the last answer (or
// `proceed`) resumes the agent, once, with every answer.
type QuestionQueue struct {
	// Key identifies the posted question the queue belongs to.
	Key       string
	Questions []agentresult.Question
}

// QueuedQuestionNext reports what the owner's answers so far call for: the
// index of the next question to post, or run when every question is answered
// or the last answer asks to proceed. Answers are the owner's comments since
// the first question, oldest first, one per question.
func QueuedQuestionNext(q QuestionQueue, answers []string) (next int, run bool) {
	if len(answers) == 0 {
		return 0, false
	}
	if len(answers) >= len(q.Questions) || proceedAnswer(answers[len(answers)-1]) {
		return 0, true
	}
	return len(answers), false
}

// proceedAnswer is an owner comment that ends the questions early: every
// question still open takes its recommended answer.
func proceedAnswer(body string) bool {
	word := strings.ToLower(strings.Trim(strings.TrimSpace(body), ".!`"))
	return word == "proceed" || word == "continue"
}

// firstQueuedQuestion is the one question a comment shows from an ordered
// list, and the line telling the owner how the rest follow. A list of one is
// shown as it is.
func firstQueuedQuestion(questions []agentresult.Question) ([]agentresult.Question, string) {
	if len(questions) < 2 {
		return questions, ""
	}
	return questions[:1], queuedQuestionNote(1, len(questions))
}

func queuedQuestionNote(index, total int) string {
	if index >= total {
		return fmt.Sprintf("This is question %d of %d, the last one. Your answer continues the work with all your answers.", index, total)
	}
	return fmt.Sprintf("This is question %d of %d. The next question follows when you answer; reply `proceed` to take the recommended answer for every remaining question.", index, total)
}

// ResearchQuestionQueue reads the ordered questions of the Research question
// an open owner wait rests on. It reports false for anything else: another
// workflow, a review, a stop question, or a single question.
func ResearchQuestionQueue(ctx context.Context, db *store.DB, wait store.GraphOwnerWait) (QuestionQueue, bool, error) {
	if wait.OriginNode != "" || wait.DeliveryKey == "" {
		return QuestionQueue{}, false, nil
	}
	instance, err := db.GetGraphInstance(ctx, wait.InstanceID)
	if err != nil {
		return QuestionQueue{}, false, err
	}
	definition, err := db.GetGraphDefinition(ctx, instance.DefinitionID)
	if err != nil {
		return QuestionQueue{}, false, err
	}
	if definition.Mode != "research" {
		return QuestionQueue{}, false, nil
	}
	intent, err := db.GetGraphComment(ctx, wait.DeliveryKey)
	if err != nil {
		return QuestionQueue{}, false, err
	}
	if intent.Kind != "question" {
		return QuestionQueue{}, false, nil
	}
	var candidate agentresult.Result
	if err := json.Unmarshal(intent.Candidate, &candidate); err != nil {
		return QuestionQueue{}, false, err
	}
	if len(candidate.Questions) < 2 {
		return QuestionQueue{}, false, nil
	}
	return QuestionQueue{Key: wait.DeliveryKey, Questions: candidate.Questions}, true, nil
}

// PlanQuestionQueue reads the ordered questions of the Plan story question a
// story's open wait rests on. It reports false for a review, a retirement or
// a single question.
func PlanQuestionQueue(ctx context.Context, db *store.DB, wait *planbrief.PlanWait) (QuestionQueue, bool, error) {
	if wait == nil || wait.Kind != "question" {
		return QuestionQueue{}, false, nil
	}
	// The wait names the publication: plan-review:<instance>:<source>:<node>.
	parts := strings.Split(wait.ID, ":")
	if len(parts) != 4 || parts[0] != "plan-review" {
		return QuestionQueue{}, false, nil
	}
	instanceID, instanceErr := strconv.ParseInt(parts[1], 10, 64)
	sourceID, sourceErr := strconv.ParseInt(parts[2], 10, 64)
	if instanceErr != nil || sourceErr != nil {
		return QuestionQueue{}, false, fmt.Errorf("plan wait %q does not name its publication: %w", wait.ID, errors.Join(instanceErr, sourceErr))
	}
	for after := ""; ; {
		page, err := db.ListGraphComments(ctx, instanceID, after, 100)
		if err != nil {
			return QuestionQueue{}, false, err
		}
		for _, intent := range page {
			if intent.SourceAttemptID != sourceID || intent.Node != parts[3] {
				continue
			}
			full, err := db.GetGraphComment(ctx, intent.Key)
			if err != nil {
				return QuestionQueue{}, false, err
			}
			var retained planPublication
			if err := json.Unmarshal(full.Candidate, &retained); err != nil {
				return QuestionQueue{}, false, err
			}
			if len(retained.Questions) < 2 {
				return QuestionQueue{}, false, nil
			}
			return QuestionQueue{Key: wait.ID, Questions: retained.Questions}, true, nil
		}
		if len(page) < 100 {
			return QuestionQueue{}, false, nil
		}
		after = page[len(page)-1].Key
	}
}

// ReportQueuedQuestion posts question index (zero-based) of a queue as its own
// comment. The delivery is keyed by the queue and the index, so a retry posts
// it once. No agent runs.
func (r *Reporter) ReportQueuedQuestion(ctx context.Context, ref naming.Ref, sessionID, triggerID int64, q QuestionQueue, index int) (Posted, error) {
	if index < 1 || index >= len(q.Questions) || q.Key == "" {
		return Posted{}, errors.New("queued question index out of range")
	}
	intent := r.deliveryIntent(ref, ref, sessionID, triggerID, 0, fmt.Sprintf("queued-question:%s:%d", q.Key, index))
	return r.deliver(ctx, intent, func() (redact.Body, error) {
		question := q.Questions[index]
		var b strings.Builder
		fmt.Fprintf(&b, "## Question %d  ·  %s\n\n_Answer with `%s`_", index+1, strings.TrimSpace(question.Text), question.ID)
		if len(question.Options) > 0 {
			b.WriteString("\n\n### Options\n")
			for _, o := range question.Options {
				fmt.Fprintf(&b, "\n- **`%s`** — %s", o.ID, strings.TrimSpace(o.Text))
				if o.ID == question.RecommendedOption {
					b.WriteString("  ✅ **recommended**")
				}
			}
		}
		b.WriteString("\n\n---\n\n**Next:** " + queuedQuestionNote(index+1, len(q.Questions)))
		return r.renderer.RenderReportDelivery(ctx, b.String(), "")
	})
}
