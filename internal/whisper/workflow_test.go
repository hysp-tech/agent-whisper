package whisper

import (
	"encoding/json"
	"strings"
	"testing"
)

func samplePlan() WorkflowPlan {
	return WorkflowPlan{Name: "csv", Objective: "Compare two formats", Tasks: []WorkflowTask{{"claude", "Assess compatibility"}, {"codex", "Check complexity"}}}
}

func workflowView(t *testing.T, s *Store, name string) Workflow {
	t.Helper()
	v, err := s.ReadActivity(t.Context(), "main", true, &DesktopPage{Workflow: &name})
	if err != nil {
		t.Fatal(err)
	}
	return *v.Workflow
}

func resolveStep(t *testing.T, s *Store, id int64, text *string) {
	t.Helper()
	drafts, err := s.Drafts(t.Context(), id)
	if err != nil || len(drafts) != 1 {
		t.Fatal(drafts, err)
	}
	if _, err := s.Resolve(t.Context(), drafts[0], text); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowFiveRecipients(t *testing.T) {
	owner := openTest(t, t.TempDir(), "user")
	plan := samplePlan()
	plan.Tasks = append(plan.Tasks, WorkflowTask{"gemini", "Review examples"}, WorkflowTask{"cursor", "Review tests"}, WorkflowTask{"muse", "Review clarity"})
	if err := owner.CreateWorkflow(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	steps := workflowView(t, owner, plan.Name).Steps
	if len(steps) != 5 || steps[4].To != "muse" || steps[4].Thread != "csv-muse" {
		t.Fatal(steps)
	}
}

func TestWorkflowReviewGate(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	owner, other := openTest(t, dir, "user"), openTest(t, dir, "local")
	if w := workflowView(t, owner, ""); w.Name != "" {
		t.Fatal(w)
	}
	if err := owner.CreateWorkflow(ctx, samplePlan()); err != nil {
		t.Fatal(err)
	}
	w := workflowView(t, other, "")
	if len(w.Steps) != 2 || w.Ready || w.Final != nil || w.Name != "csv" {
		t.Fatal(w)
	}
	b, _ := json.Marshal(w)
	if strings.Contains(string(b), "Compare") {
		t.Fatal("exposed a private brief")
	}
	if matches, err := other.Find(ctx, Find{}); err != nil || len(matches.Entries) != 0 {
		t.Fatal(matches, err)
	}
	p := Publish{Thread: "csv-summary", Kind: "handoff", To: "codex", Text: "Synthesize"}
	blocked := func() {
		t.Helper()
		if _, err := owner.DraftWorkflowStep(ctx, "csv", 0, p); err == nil {
			t.Fatal("premature or duplicate synthesis")
		}
	}
	blocked()
	for i := 1; i >= 0; i-- {
		step := w.Steps[i]
		brief := "Reviewed " + step.To
		resolveStep(t, other, step.DraftID, &brief)
		agent := openTest(t, dir, step.To)
		ack := Publish{Thread: step.Thread, Kind: "ack", HandoffRev: 1, Base: 1, Text: "reason", Status: "declined"}
		if i == 0 {
			ack.Status = "accepted"
			if _, err := agent.Publish(ctx, ack); err != nil {
				t.Fatal(err)
			}
			if err := owner.ReviewResult(ctx, step.Thread, 1, 2); err == nil {
				t.Fatal("marked acceptance reviewed")
			}
			ack.Status = "completed"
			ack.Base = 2
			ack.Text = "evidence"
		}
		result, err := agent.Publish(ctx, ack)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := agent.Publish(ctx, Publish{Thread: step.Thread, Kind: "message", Base: result.Rev, Text: "unrelated"}); err != nil {
			t.Fatal(err)
		}
		blocked()
		if err := other.ReviewResult(ctx, step.Thread, 1, result.Rev); err != nil {
			t.Fatal(err)
		}
	}
	w = workflowView(t, owner, "csv")
	if !w.Ready || w.Reviewed != 2 || w.Steps[0].Brief != "Reviewed claude" || w.Steps[0].Report != "evidence" || w.Steps[0].ReplyRev != 3 || w.Steps[1].Status != "declined" {
		t.Fatal(w)
	}
	metadata, err := owner.ReadActivity(ctx, "main", false, &DesktopPage{Workflow: &w.Name})
	if err != nil || !metadata.Workflow.Ready || metadata.Workflow.Steps[0].Brief != "" || metadata.Workflow.Steps[0].Report != "" {
		t.Fatal(metadata.Workflow, err)
	}
	for _, page := range []DesktopPage{{Workflow: &w.Name, Board: &BoardQuery{}}, {Workflow: &w.Name, InboxFilter: "waiting"}} {
		if _, err := owner.ReadActivity(ctx, "main", true, &page); err == nil {
			t.Fatal("allowed multiple desktop views")
		}
	}
	// Two windows race using different proposed thread names. Only one wins.
	results := make(chan error, 2)
	for i, store := range []*Store{owner, openTest(t, dir, "user")} {
		candidate := p
		candidate.Thread += []string{"-a", "-b"}[i]
		go func() { _, err := store.DraftWorkflowStep(ctx, "csv", 0, candidate); results <- err }()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatal("expected one synthesis", first, second)
	}
	if n, err := owner.DraftCount(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	w = workflowView(t, other, "csv")
	if w.Ready || w.Final == nil || w.Final.Status != "draft" {
		t.Fatal(w)
	}
	resolveStep(t, other, w.Final.DraftID, nil)
	if !workflowView(t, owner, "").Ready {
		t.Fatal("cannot replace discarded synthesis")
	}
	p.To = "claude"
	id, err := owner.DraftWorkflowStep(ctx, "csv", w.Final.DraftID, p)
	if err != nil {
		t.Fatal(err)
	}
	resolveStep(t, other, id, &p.Text)
	p.Thread = "extra"
	blocked()
	if final := workflowView(t, other, "").Final; final.Status != "pending" || final.Thread != "csv-summary" || final.To != p.To {
		t.Fatal(final)
	}
}

func TestWorkflowAtomicCreationAndIdentity(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	owner := openTest(t, dir, "user")
	for _, change := range []string{"duplicate", "oversize", "blank", "one"} {
		plan := samplePlan()
		switch change {
		case "duplicate":
			plan.Tasks[1].To = "claude"
		case "oversize":
			plan.Tasks[1].Focus = strings.Repeat("x", 4096)
		case "blank":
			plan.Tasks[1].Focus = " "
		case "one":
			plan.Tasks = plan.Tasks[:1]
		}
		if err := owner.CreateWorkflow(ctx, plan); err == nil {
			t.Fatal(change)
		}
		if n, err := owner.DraftCount(ctx); err != nil || n != 0 {
			t.Fatal(n, err)
		}
	}
	if err := owner.CreateWorkflow(ctx, samplePlan()); err != nil {
		t.Fatal(err)
	}
	w := workflowView(t, owner, "")
	step := w.Steps[0]
	resolveStep(t, owner, step.DraftID, nil)
	fake := Publish{Thread: step.Thread, Kind: "handoff", To: step.To, Text: "unrelated"}
	if _, err := owner.Publish(ctx, fake); err != nil {
		t.Fatal(err)
	}
	if got := workflowView(t, owner, "").Steps[0]; got.Status != "discarded" || got.Rev != 0 {
		t.Fatal(got)
	}
	fake.Thread = "replacement"
	fake.To = "codex"
	if _, err := owner.DraftWorkflowStep(ctx, "csv", step.DraftID, fake); err == nil {
		t.Fatal("changed parallel assignment recipient")
	}
	fake.To = step.To
	if _, err := owner.DraftWorkflowStep(ctx, "csv", step.DraftID, fake); err != nil {
		t.Fatal(err)
	}
	for _, s := range workflowView(t, owner, "").Steps {
		resolveStep(t, owner, s.DraftID, &fake.Text)
		if _, err := openTest(t, dir, s.To).Publish(ctx, Publish{Thread: s.Thread, Kind: "ack", HandoffRev: 1, Base: 1, Text: "no", Status: "declined"}); err != nil {
			t.Fatal(err)
		}
		if err := owner.ReviewResult(ctx, s.Thread, 1, 2); err != nil {
			t.Fatal(err)
		}
	}
	if w := workflowView(t, owner, ""); w.Ready || w.Reviewed != 2 {
		t.Fatal(w)
	}
	fake.Thread = "summary"
	if _, err := owner.DraftWorkflowStep(ctx, "csv", 0, fake); err == nil {
		t.Fatal("all declined")
	}
}
