package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zidane0000/ai-interview-platform/config"
	"github.com/zidane0000/ai-interview-platform/data"
)

// fakeOpenAI is an OpenAI-compatible endpoint for handler tests.
// Set status to make it fail; it records the model and key it receives.
type fakeOpenAI struct {
	*httptest.Server
	calls     atomic.Int32
	status    atomic.Int32
	mu        sync.Mutex
	lastModel string
	lastAuth  string
	reply     string
}

func (f *fakeOpenAI) seen() (model, auth string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastModel, f.lastAuth
}

func newFakeOpenAI(t *testing.T, reply string) *fakeOpenAI {
	t.Helper()
	f := &fakeOpenAI{reply: reply}
	f.status.Store(http.StatusOK)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.lastModel = body.Model
		f.lastAuth = r.Header.Get("Authorization")
		f.mu.Unlock()

		if status := int(f.status.Load()); status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"message":"upstream secret detail"}}`))
			return
		}
		content, _ := json.Marshal(f.reply)
		_, _ = w.Write([]byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":` + string(content) + `},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(f.Close)
	return f
}

// localRouter allows private base URLs, so tests can use a loopback fake provider
func localRouter() http.Handler {
	return SetupRouter(&config.Config{AllowPrivateBaseURL: true}, nil)
}

func doJSON(router http.Handler, method, path string, body interface{}, headers map[string]string) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func byokHeaders(baseURL string) map[string]string {
	return map[string]string{"X-OpenAI-Key": "sk-user-key", "X-OpenAI-Base-URL": baseURL}
}

func newTestInterview(t *testing.T, router http.Handler) InterviewResponseDTO {
	t.Helper()
	return createTestInterview(t, router, CreateInterviewRequestDTO{
		CandidateName: "Test User",
		Questions:     []string{"Tell me about yourself"},
		InterviewType: "general",
	})
}

func TestValidateClientBaseURL(t *testing.T) {
	cases := []struct {
		url          string
		allowPrivate bool
		ok           bool
	}{
		{"https://api.groq.com/openai/v1", false, true},
		{"https://api.groq.com/openai/v1/", false, true},
		{"http://api.groq.com/openai/v1", false, false}, // https required
		{"https://127.0.0.1:8080/v1", false, false},
		{"https://169.254.169.254/latest", false, false},
		{"https://[::1]/v1", false, false},
		{"https://localhost/v1", false, false},
		{"https://user:pass@api.example.com/v1", false, false},
		{"https://api.example.com/v1?x=1", false, false},
		{"api.example.com/v1", false, false},
		{"http://localhost:11434/v1", true, true}, // local Ollama when allowed
		{"ftp://localhost/v1", true, false},
	}
	for _, c := range cases {
		_, err := validateClientBaseURL(c.url, c.allowPrivate)
		if (err == nil) != c.ok {
			t.Errorf("validateClientBaseURL(%q, %v): err=%v, want ok=%v", c.url, c.allowPrivate, err, c.ok)
		}
	}
}

// TestClientBaseURL_PrivateBlockedByDefault: the default config refuses a loopback endpoint
// and the user's key never leaves the server
func TestClientBaseURL_PrivateBlockedByDefault(t *testing.T) {
	clearMemoryStore()
	fake := newFakeOpenAI(t, "hi")
	router := SetupRouter(&config.Config{}, nil)
	interview := newTestInterview(t, router)

	w := doJSON(router, "POST", "/api/interviews/"+interview.ID+"/chat/start", nil, byokHeaders(fake.URL))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if fake.calls.Load() != 0 {
		t.Fatal("request reached the private endpoint")
	}
}

func TestModelHeader(t *testing.T) {
	clearMemoryStore()
	fake := newFakeOpenAI(t, "hi")
	router := localRouter()
	interview := newTestInterview(t, router)

	headers := byokHeaders(fake.URL)
	headers["X-AI-Model"] = "llama-3.1-70b-versatile"
	w := doJSON(router, "POST", "/api/interviews/"+interview.ID+"/chat/start", nil, headers)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if model, auth := fake.seen(); model != "llama-3.1-70b-versatile" || auth != "Bearer sk-user-key" {
		t.Errorf("unexpected upstream request: model=%q auth=%q", model, auth)
	}

	// Default model when none is chosen
	delete(headers, "X-AI-Model")
	doJSON(router, "POST", "/api/interviews/"+interview.ID+"/chat/start", nil, headers)
	if model, _ := fake.seen(); model == "" || model == "gpt-4" {
		t.Errorf("expected a current default model, got %q", model)
	}

	for _, bad := range []string{"../../etc", "model with spaces", strings.Repeat("a", 101)} {
		headers["X-AI-Model"] = bad
		w := doJSON(router, "POST", "/api/interviews/"+interview.ID+"/chat/start", nil, headers)
		if w.Code != http.StatusBadRequest {
			t.Errorf("model %q: expected 400, got %d", bad, w.Code)
		}
	}

	// A Gemini model name becomes part of the URL path, so "/" is refused
	w = doJSON(router, "POST", "/api/interviews/"+interview.ID+"/chat/start", nil,
		map[string]string{"X-Gemini-Key": "g-key", "X-AI-Model": "a/b"})
	if w.Code != http.StatusBadRequest {
		t.Errorf("gemini model with '/': expected 400, got %d", w.Code)
	}
}

// TestAIErrors_AreGenericAndMapped: upstream details never reach the client
func TestAIErrors_AreGenericAndMapped(t *testing.T) {
	clearMemoryStore()
	fake := newFakeOpenAI(t, "hi")
	router := localRouter()
	interview := newTestInterview(t, router)

	cases := []struct {
		upstream int
		want     int
	}{
		{http.StatusUnauthorized, http.StatusBadGateway},
		{http.StatusBadRequest, http.StatusBadGateway}, // Gemini reports a bad key as 400
		{http.StatusTooManyRequests, http.StatusTooManyRequests},
		{http.StatusInternalServerError, http.StatusBadGateway},
	}
	for _, c := range cases {
		fake.status.Store(int32(c.upstream))
		w := doJSON(router, "POST", "/api/interviews/"+interview.ID+"/chat/start", nil, byokHeaders(fake.URL))
		if w.Code != c.want {
			t.Errorf("upstream %d: expected %d, got %d", c.upstream, c.want, w.Code)
		}
		if strings.Contains(w.Body.String(), "upstream secret detail") || strings.Contains(w.Body.String(), "127.0.0.1") {
			t.Errorf("upstream %d: response leaks details: %s", c.upstream, w.Body.String())
		}
	}
}

// TestSendMessage_FailedAICallStoresNothing: a failed send can be retried without duplicates
func TestSendMessage_FailedAICallStoresNothing(t *testing.T) {
	clearMemoryStore()
	fake := newFakeOpenAI(t, "Next question?")
	router := localRouter()
	interview := newTestInterview(t, router)
	headers := byokHeaders(fake.URL)

	w := doJSON(router, "POST", "/api/interviews/"+interview.ID+"/chat/start", nil, headers)
	var session ChatInterviewSessionDTO
	_ = json.Unmarshal(w.Body.Bytes(), &session)

	fake.status.Store(http.StatusInternalServerError)
	for i := 0; i < 3; i++ {
		w = doJSON(router, "POST", "/api/chat/"+session.ID+"/message", SendMessageRequestDTO{Message: "my answer"}, headers)
		if w.Code != http.StatusBadGateway {
			t.Fatalf("expected 502, got %d", w.Code)
		}
	}

	stored, _ := data.GlobalStore.GetChatMessages(session.ID)
	if len(stored) != 1 {
		t.Fatalf("failed sends must not store messages; got %d messages", len(stored))
	}

	fake.status.Store(http.StatusOK)
	w = doJSON(router, "POST", "/api/chat/"+session.ID+"/message", SendMessageRequestDTO{Message: "my answer"}, headers)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 after recovery, got %d: %s", w.Code, w.Body.String())
	}
	stored, _ = data.GlobalStore.GetChatMessages(session.ID)
	if len(stored) != 3 || stored[1].Type != "user" || stored[2].Type != "ai" {
		t.Fatalf("expected greeting, user, ai; got %d messages", len(stored))
	}
}

// TestStartChat_FailedGreetingLeavesNoSession
func TestStartChat_FailedGreetingLeavesNoSession(t *testing.T) {
	clearMemoryStore()
	fake := newFakeOpenAI(t, "hi")
	fake.status.Store(http.StatusInternalServerError)
	router := localRouter()
	interview := newTestInterview(t, router)

	w := doJSON(router, "POST", "/api/interviews/"+interview.ID+"/chat/start", nil, byokHeaders(fake.URL))
	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), `"id"`) {
		t.Fatalf("no session should be returned: %s", w.Body.String())
	}
}

// TestEndChat_IsIdempotent: repeated and concurrent end calls produce one evaluation
func TestEndChat_IsIdempotent(t *testing.T) {
	clearMemoryStore()
	fake := newFakeOpenAI(t, "Overall Score: 0.6\nFeedback: Fine.")
	router := localRouter()
	interview := newTestInterview(t, router)
	headers := byokHeaders(fake.URL)

	w := doJSON(router, "POST", "/api/interviews/"+interview.ID+"/chat/start", nil, headers)
	var session ChatInterviewSessionDTO
	_ = json.Unmarshal(w.Body.Bytes(), &session)
	doJSON(router, "POST", "/api/chat/"+session.ID+"/message", SendMessageRequestDTO{Message: "answer"}, headers)

	callsBefore := fake.calls.Load()
	ids := make(chan string, 5)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := doJSON(router, "POST", "/api/chat/"+session.ID+"/end", nil, headers)
			var eval EvaluationResponseDTO
			_ = json.Unmarshal(w.Body.Bytes(), &eval)
			if w.Code != http.StatusOK {
				t.Errorf("expected 200, got %d: %s", w.Code, w.Body.String())
			}
			ids <- eval.ID
		}()
	}
	wg.Wait()
	close(ids)

	first := ""
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first || id == "" {
			t.Fatalf("expected one evaluation ID for all calls, got %q and %q", first, id)
		}
	}

	// A later call returns the stored evaluation without another AI call
	callsAfterConcurrent := fake.calls.Load()
	w = doJSON(router, "POST", "/api/chat/"+session.ID+"/end", nil, headers)
	var eval EvaluationResponseDTO
	_ = json.Unmarshal(w.Body.Bytes(), &eval)
	if eval.ID != first || fake.calls.Load() != callsAfterConcurrent {
		t.Errorf("repeat end should reuse the evaluation without an AI call")
	}
	if eval.Score != 0.6 {
		t.Errorf("expected the parsed score 0.6, got %v", eval.Score)
	}
	if callsAfterConcurrent == callsBefore {
		t.Error("expected at least one evaluation AI call")
	}
}

func TestPairQuestionsAndAnswers(t *testing.T) {
	msgs := []*data.ChatMessage{
		{Type: "ai", Content: "Hi, tell me about yourself."},
		{Type: "user", Content: "I am Dana."},
		{Type: "ai", Content: "Why this job?"},
		{Type: "user", Content: "I like it."},
		{Type: "ai", Content: "Thanks, goodbye."}, // closing message, no answer
	}
	questions, answers, answerMap := pairQuestionsAndAnswers(msgs)
	if len(questions) != 2 || len(answers) != 2 {
		t.Fatalf("expected 2 pairs, got %d/%d", len(questions), len(answers))
	}
	if questions[1] != "Why this job?" || answers[1] != "I like it." || answerMap["question_1"] != "I like it." {
		t.Errorf("pairs misaligned: %v / %v", questions, answers)
	}
}

func TestListInterviews_LimitAndDateBounds(t *testing.T) {
	clearMemoryStore()
	router := SetupRouter(&config.Config{}, nil)
	for i := 0; i < 3; i++ {
		newTestInterview(t, router)
	}

	for _, q := range []string{"limit=0", "limit=100000", "page=999999999999", "limit=2&page=2", "sort_by=;DROP&sort_order=x"} {
		w := doJSON(router, "GET", "/api/interviews?"+q, nil, nil)
		if w.Code != http.StatusOK {
			t.Errorf("%s: expected 200, got %d", q, w.Code)
		}
	}

	w := doJSON(router, "GET", "/api/interviews?limit=2&page=2", nil, nil)
	var resp ListInterviewsResponseDTO
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Interviews) != 1 || resp.Total != 3 {
		t.Errorf("page 2 of size 2: expected 1 of 3, got %d of %d", len(resp.Interviews), resp.Total)
	}

	// date_to includes the whole day
	today := time.Now().UTC().Format("2006-01-02")
	w = doJSON(router, "GET", "/api/interviews?date_to="+today, nil, nil)
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Total != 3 {
		t.Errorf("date_to=%s should include interviews created today, got %d", today, resp.Total)
	}
}

func TestCreateInterview_InputLimits(t *testing.T) {
	clearMemoryStore()
	router := SetupRouter(&config.Config{}, nil)
	tooMany := make([]string, maxQuestions+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("q%d", i)
	}
	cases := []CreateInterviewRequestDTO{
		{CandidateName: strings.Repeat("a", maxCandidateNameLen+1), Questions: []string{"q"}, InterviewType: "general"},
		{CandidateName: "   ", Questions: []string{"q"}, InterviewType: "general"},
		{CandidateName: "a", Questions: tooMany, InterviewType: "general"},
		{CandidateName: "a", Questions: []string{" "}, InterviewType: "general"},
		{CandidateName: "a", Questions: []string{strings.Repeat("q", maxQuestionLen+1)}, InterviewType: "general"},
	}
	for i, c := range cases {
		w := doJSON(router, "POST", "/api/interviews", c, nil)
		if w.Code != http.StatusBadRequest {
			t.Errorf("case %d: expected 400, got %d", i, w.Code)
		}
	}
}
