package data

import (
	"sync"
	"testing"
	"time"
)

// TestMemoryStore_ReturnsCopies: changing a returned struct must not change the store
func TestMemoryStore_ReturnsCopies(t *testing.T) {
	ms := NewMemoryStore()
	_ = ms.CreateInterview(&Interview{ID: "i1", CandidateName: "A", Questions: StringArray{"q1"}})
	_ = ms.CreateChatSession(&ChatSession{ID: "s1", InterviewID: "i1", Status: "active"})

	session, _ := ms.GetChatSession("s1")
	session.Status = "completed"
	again, _ := ms.GetChatSession("s1")
	if again.Status != "active" {
		t.Error("mutating a returned session changed the stored one")
	}

	interview, _ := ms.GetInterview("i1")
	interview.Questions[0] = "changed"
	again2, _ := ms.GetInterview("i1")
	if again2.Questions[0] != "q1" {
		t.Error("mutating returned questions changed the stored interview")
	}
}

func TestMemoryStore_CompleteChatSessionWithEvaluation_Once(t *testing.T) {
	ms := NewMemoryStore()
	_ = ms.CreateChatSession(&ChatSession{ID: "s1", InterviewID: "i1", Status: "active"})

	var wg sync.WaitGroup
	winners := make(chan string, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			eval := &Evaluation{ID: GenerateID(), InterviewID: "i1", Score: 0.5}
			existing, err := ms.CompleteChatSessionWithEvaluation("s1", eval, time.Now())
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if existing == "" {
				winners <- eval.ID
			}
		}(i)
	}
	wg.Wait()
	close(winners)

	var won []string
	for id := range winners {
		won = append(won, id)
	}
	if len(won) != 1 {
		t.Fatalf("expected exactly one winner, got %d", len(won))
	}
	session, _ := ms.GetChatSession("s1")
	if session.Status != "completed" || session.EndedAt == nil || session.EvaluationID == nil || *session.EvaluationID != won[0] {
		t.Errorf("session not completed with the winning evaluation: %+v", session)
	}
	if len(ms.evaluations) != 1 {
		t.Errorf("expected one stored evaluation, got %d", len(ms.evaluations))
	}

	if _, err := ms.CompleteChatSessionWithEvaluation("missing", &Evaluation{ID: "x"}, time.Now()); err == nil {
		t.Error("expected an error for a missing session")
	}
}

func TestListInterviewsOptions_Normalized(t *testing.T) {
	cases := []struct {
		in                  ListInterviewsOptions
		limit, offset, page int
		sortBy, order       string
	}{
		{ListInterviewsOptions{}, DefaultListLimit, 0, 1, "date", "desc"},
		{ListInterviewsOptions{Limit: 1000}, MaxListLimit, 0, 1, "date", "desc"},
		{ListInterviewsOptions{Limit: 5, Page: 3}, 5, 10, 3, "date", "desc"},
		{ListInterviewsOptions{Limit: 5, Offset: 10}, 5, 10, 3, "date", "desc"},
		{ListInterviewsOptions{Page: 1 << 40}, DefaultListLimit, (maxListPage - 1) * DefaultListLimit, maxListPage, "date", "desc"},
		{ListInterviewsOptions{SortBy: "name; DROP TABLE", SortOrder: "asc"}, DefaultListLimit, 0, 1, "date", "asc"},
		{ListInterviewsOptions{SortBy: "status", SortOrder: "sideways"}, DefaultListLimit, 0, 1, "status", "desc"},
	}
	for i, c := range cases {
		got := c.in.normalized()
		if got.Limit != c.limit || got.Offset != c.offset || got.Page != c.page || got.SortBy != c.sortBy || got.SortOrder != c.order {
			t.Errorf("case %d: got %+v", i, got)
		}
	}
}

func TestMemoryStore_DateToIsExclusive(t *testing.T) {
	ms := NewMemoryStore()
	day := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	_ = ms.CreateInterview(&Interview{ID: "a", CreatedAt: day.Add(23 * time.Hour)})
	_ = ms.CreateInterview(&Interview{ID: "b", CreatedAt: day.AddDate(0, 0, 1)})

	res, _ := ms.GetInterviewsWithOptions(ListInterviewsOptions{DateTo: day.AddDate(0, 0, 1)})
	if res.Total != 1 || res.Interviews[0].ID != "a" {
		t.Errorf("expected only interview a, got %d", res.Total)
	}
}

// TestMemoryStore_StaleUpdateKeepsEvaluationID: a request that read the session before it
// was evaluated must not erase EvaluationID when it saves its (stale) copy.
func TestMemoryStore_StaleUpdateKeepsEvaluationID(t *testing.T) {
	ms := NewMemoryStore()
	_ = ms.CreateChatSession(&ChatSession{ID: "s1", InterviewID: "i1", Status: "active"})

	stale, _ := ms.GetChatSession("s1") // e.g. SendMessage, before a slow AI call

	if existing, err := ms.CompleteChatSessionWithEvaluation("s1", &Evaluation{ID: "e1"}, time.Now()); err != nil || existing != "" {
		t.Fatalf("first completion should win: %q, %v", existing, err)
	}

	ended := time.Now()
	stale.Status = "completed"
	stale.EndedAt = &ended
	if err := ms.UpdateChatSession(stale); err != nil {
		t.Fatal(err)
	}

	session, _ := ms.GetChatSession("s1")
	if session.EvaluationID == nil || *session.EvaluationID != "e1" {
		t.Fatalf("stale update erased EvaluationID: %+v", session.EvaluationID)
	}
	if existing, _ := ms.CompleteChatSessionWithEvaluation("s1", &Evaluation{ID: "e2"}, time.Now()); existing != "e1" {
		t.Errorf("expected the existing evaluation e1, got %q", existing)
	}
	if len(ms.evaluations) != 1 {
		t.Errorf("expected one stored evaluation, got %d", len(ms.evaluations))
	}
}
