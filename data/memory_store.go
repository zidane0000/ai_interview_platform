package data

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryStore provides in-memory storage for development and testing.
//
// It stores and returns copies, never the caller's pointers. Handlers modify the
// structs they get back (for example session.Status), so sharing pointers would let
// concurrent requests read and write the same struct without the lock.
type MemoryStore struct {
	interviews   map[string]*Interview
	evaluations  map[string]*Evaluation
	chatSessions map[string]*ChatSession
	chatMessages map[string][]*ChatMessage
	mu           sync.RWMutex
}

// NewMemoryStore creates a new in-memory store
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		interviews:   make(map[string]*Interview),
		evaluations:  make(map[string]*Evaluation),
		chatSessions: make(map[string]*ChatSession),
		chatMessages: make(map[string][]*ChatMessage),
	}
}

// --- copy helpers ---

func copyInterview(i *Interview) *Interview {
	c := *i
	if i.Questions != nil {
		c.Questions = append(StringArray(nil), i.Questions...)
	}
	return &c
}

func copyEvaluation(e *Evaluation) *Evaluation {
	c := *e
	if e.Answers != nil {
		c.Answers = make(StringMap, len(e.Answers))
		for k, v := range e.Answers {
			c.Answers[k] = v
		}
	}
	return &c
}

func copyChatSession(s *ChatSession) *ChatSession {
	c := *s
	if s.EndedAt != nil {
		endedAt := *s.EndedAt
		c.EndedAt = &endedAt
	}
	if s.EvaluationID != nil {
		evaluationID := *s.EvaluationID
		c.EvaluationID = &evaluationID
	}
	return &c
}

func copyChatMessage(m *ChatMessage) *ChatMessage {
	c := *m
	return &c
}

// Interview operations
func (ms *MemoryStore) CreateInterview(interview *Interview) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.interviews[interview.ID] = copyInterview(interview)
	return nil
}

func (ms *MemoryStore) GetInterview(id string) (*Interview, error) {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	interview, exists := ms.interviews[id]
	if !exists {
		return nil, fmt.Errorf("interview not found")
	}
	return copyInterview(interview), nil
}

func (ms *MemoryStore) GetInterviews() ([]*Interview, error) {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	interviews := make([]*Interview, 0, len(ms.interviews))
	for _, interview := range ms.interviews {
		interviews = append(interviews, copyInterview(interview))
	}
	return interviews, nil
}

// Pagination limits for listing interviews
const (
	DefaultListLimit = 10
	MaxListLimit     = 100
	maxListPage      = 1_000_000 // keeps (page-1)*limit far from integer overflow
)

// ListInterviewsOptions defines options for listing interviews with pagination, filtering and sorting
type ListInterviewsOptions struct {
	Limit         int       // Page size (default: 10, max: 100)
	Offset        int       // Number of records to skip (default: 0)
	Page          int       // Page number (1-based; when set, it overrides Offset)
	CandidateName string    // Filter by candidate name (case-insensitive partial match)
	Status        string    // Filter by status
	DateFrom      time.Time // Filter: created at or after this time (inclusive)
	DateTo        time.Time // Filter: created before this time (exclusive)
	SortBy        string    // Sort field: "date", "name", "status" (default: "date")
	SortOrder     string    // Sort order: "asc", "desc" (default: "desc")
}

// normalized applies defaults and bounds, so both storage backends page and sort the same way
func (o ListInterviewsOptions) normalized() ListInterviewsOptions {
	if o.Limit <= 0 {
		o.Limit = DefaultListLimit
	}
	if o.Limit > MaxListLimit {
		o.Limit = MaxListLimit
	}
	if o.Offset < 0 {
		o.Offset = 0
	}
	if o.Page > maxListPage {
		o.Page = maxListPage
	}
	if o.Page > 0 {
		o.Offset = (o.Page - 1) * o.Limit
	} else {
		o.Page = o.Offset/o.Limit + 1
	}
	switch o.SortBy {
	case "date", "name", "status":
	default:
		o.SortBy = "date"
	}
	if o.SortOrder != "asc" {
		o.SortOrder = "desc"
	}
	return o
}

// ListInterviewsResult contains the result of listing interviews with pagination info
type ListInterviewsResult struct {
	Interviews []*Interview
	Total      int
	Page       int
	Limit      int
	TotalPages int
}

// GetInterviewsWithOptions returns interviews with pagination, filtering, and sorting
func (ms *MemoryStore) GetInterviewsWithOptions(opts ListInterviewsOptions) (*ListInterviewsResult, error) {
	opts = opts.normalized()

	ms.mu.RLock()
	defer ms.mu.RUnlock()

	// Get all interviews and apply filters
	allInterviews := make([]*Interview, 0)
	for _, interview := range ms.interviews {
		if opts.CandidateName != "" {
			if !strings.Contains(strings.ToLower(interview.CandidateName), strings.ToLower(opts.CandidateName)) {
				continue
			}
		}

		if opts.Status != "" && interview.Status != opts.Status {
			continue
		}

		if !opts.DateFrom.IsZero() && interview.CreatedAt.Before(opts.DateFrom) {
			continue
		}

		if !opts.DateTo.IsZero() && !interview.CreatedAt.Before(opts.DateTo) {
			continue
		}

		allInterviews = append(allInterviews, interview)
	}

	// Sort interviews; ID breaks ties so pages are stable
	less := func(a, b *Interview) bool {
		switch opts.SortBy {
		case "name":
			an, bn := strings.ToLower(a.CandidateName), strings.ToLower(b.CandidateName)
			if an != bn {
				return an < bn
			}
		case "status":
			if a.Status != b.Status {
				return a.Status < b.Status
			}
		default: // "date"
			if !a.CreatedAt.Equal(b.CreatedAt) {
				return a.CreatedAt.Before(b.CreatedAt)
			}
		}
		return a.ID < b.ID
	}
	sort.Slice(allInterviews, func(i, j int) bool {
		if opts.SortOrder == "asc" {
			return less(allInterviews[i], allInterviews[j])
		}
		return less(allInterviews[j], allInterviews[i])
	})

	total := len(allInterviews)
	totalPages := (total + opts.Limit - 1) / opts.Limit
	if totalPages == 0 {
		totalPages = 1
	}

	result := &ListInterviewsResult{
		Interviews: []*Interview{},
		Total:      total,
		Page:       opts.Page,
		Limit:      opts.Limit,
		TotalPages: totalPages,
	}
	if opts.Offset >= total {
		return result, nil
	}

	end := opts.Offset + opts.Limit
	if end > total {
		end = total
	}
	for _, interview := range allInterviews[opts.Offset:end] {
		result.Interviews = append(result.Interviews, copyInterview(interview))
	}
	return result, nil
}

// Evaluation operations
func (ms *MemoryStore) CreateEvaluation(evaluation *Evaluation) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.evaluations[evaluation.ID] = copyEvaluation(evaluation)
	return nil
}

func (ms *MemoryStore) GetEvaluation(id string) (*Evaluation, error) {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	evaluation, exists := ms.evaluations[id]
	if !exists {
		return nil, fmt.Errorf("evaluation not found")
	}
	return copyEvaluation(evaluation), nil
}

// Chat session operations
func (ms *MemoryStore) CreateChatSession(session *ChatSession) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.chatSessions[session.ID] = copyChatSession(session)
	ms.chatMessages[session.ID] = []*ChatMessage{}
	return nil
}

func (ms *MemoryStore) GetChatSession(id string) (*ChatSession, error) {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	session, exists := ms.chatSessions[id]
	if !exists {
		return nil, fmt.Errorf("chat session not found")
	}
	return copyChatSession(session), nil
}

// UpdateChatSession updates only Status and EndedAt, like the database backend.
// Writing back the whole struct would let a caller holding a stale copy erase
// fields set meanwhile, such as EvaluationID.
func (ms *MemoryStore) UpdateChatSession(session *ChatSession) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	current, exists := ms.chatSessions[session.ID]
	if !exists {
		return fmt.Errorf("chat session not found")
	}
	updated := copyChatSession(current)
	updated.Status = session.Status
	updated.EndedAt = nil
	if session.EndedAt != nil {
		endedAt := *session.EndedAt
		updated.EndedAt = &endedAt
	}
	updated.UpdatedAt = time.Now()
	ms.chatSessions[session.ID] = updated
	return nil
}

// CompleteChatSessionWithEvaluation stores the evaluation and marks the session completed,
// at most once per session. See HybridStore.CompleteChatSessionWithEvaluation.
func (ms *MemoryStore) CompleteChatSessionWithEvaluation(sessionID string, evaluation *Evaluation, endedAt time.Time) (string, error) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	session, exists := ms.chatSessions[sessionID]
	if !exists {
		return "", fmt.Errorf("chat session not found")
	}
	if session.EvaluationID != nil {
		return *session.EvaluationID, nil
	}

	ms.evaluations[evaluation.ID] = copyEvaluation(evaluation)

	updated := copyChatSession(session)
	evaluationID := evaluation.ID
	updated.EvaluationID = &evaluationID
	updated.Status = "completed"
	ended := endedAt
	updated.EndedAt = &ended
	updated.UpdatedAt = time.Now()
	ms.chatSessions[sessionID] = updated
	return "", nil
}

// Chat message operations
func (ms *MemoryStore) AddChatMessage(message *ChatMessage) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if _, exists := ms.chatMessages[message.SessionID]; !exists {
		return fmt.Errorf("chat session not found")
	}
	ms.chatMessages[message.SessionID] = append(ms.chatMessages[message.SessionID], copyChatMessage(message))
	return nil
}

func (ms *MemoryStore) GetChatMessages(sessionID string) ([]*ChatMessage, error) {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	messages, exists := ms.chatMessages[sessionID]
	if !exists {
		return nil, fmt.Errorf("chat session not found")
	}
	result := make([]*ChatMessage, len(messages))
	for i, message := range messages {
		result[i] = copyChatMessage(message)
	}
	return result, nil
}
