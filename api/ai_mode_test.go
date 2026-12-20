package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zidane0000/ai-interview-platform/config"
)

// fakeOpenAIServer is an OpenAI-compatible endpoint that records the model and auth header it receives
type fakeOpenAIServer struct {
	*httptest.Server
	calls     atomic.Int32
	lastModel atomic.Value // string
	lastAuth  atomic.Value // string
	replyText string
}

func newFakeOpenAIServer(t *testing.T, reply string) *fakeOpenAIServer {
	t.Helper()
	f := &fakeOpenAIServer{replyText: reply}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.lastModel.Store(body.Model)
		f.lastAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"` + f.replyText + `"},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(f.Close)
	return f
}

func newInterviewForTest(t *testing.T, router http.Handler) InterviewResponseDTO {
	t.Helper()
	return createTestInterview(t, router, CreateInterviewRequestDTO{
		CandidateName: "Self Host",
		Questions:     []string{"Tell me about yourself"},
		InterviewType: "general",
	})
}

// TestServerSideModel_KeylessOpenAICompatible covers self-host mode with a keyless local server (e.g. Ollama)
func TestServerSideModel_KeylessOpenAICompatible(t *testing.T) {
	clearMemoryStore()
	fake := newFakeOpenAIServer(t, "hello from server model")

	router := SetupRouter(&config.Config{
		AIProvider:       config.AIProviderOpenAI,
		AIModel:          "llama3.1",
		OpenAIBaseURL:    fake.URL,
		AIRequestTimeout: 5 * time.Second,
		AllowClientKeys:  true,
	}, nil)

	interview := newInterviewForTest(t, router)
	session := startChatSession(t, router, interview.ID, nil)

	if len(session.Messages) == 0 || session.Messages[0].Content != "hello from server model" {
		t.Fatalf("expected greeting from server-side model, got %+v", session.Messages)
	}
	if got := fake.lastModel.Load(); got != "llama3.1" {
		t.Errorf("expected model llama3.1, got %v", got)
	}
	if got := fake.lastAuth.Load(); got != "" {
		t.Errorf("expected no Authorization header for keyless server, got %v", got)
	}
}

// TestServerSideModel_DisabledClientKeysIgnoreHeaders checks AI_ALLOW_CLIENT_KEYS=false
func TestServerSideModel_DisabledClientKeysIgnoreHeaders(t *testing.T) {
	clearMemoryStore()
	fake := newFakeOpenAIServer(t, "server reply")

	router := SetupRouter(&config.Config{
		AIProvider:       config.AIProviderOpenAI,
		AIModel:          "server-model",
		OpenAIAPIKey:     "server-key",
		OpenAIBaseURL:    fake.URL,
		AIRequestTimeout: 5 * time.Second,
		AllowClientKeys:  false,
	}, nil)

	interview := newInterviewForTest(t, router)
	req := httptest.NewRequest("POST", "/api/interviews/"+interview.ID+"/chat/start", nil)
	req.Header.Set("X-OpenAI-Key", "sk-user-key-should-be-ignored")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if got := fake.lastAuth.Load(); got != "Bearer server-key" {
		t.Errorf("expected server key to be used, got %v", got)
	}
}

// TestClientBaseURL_RejectedByDefault checks that X-OpenAI-Base-URL is refused unless opted in,
// and that the user's key is not sent anywhere.
func TestClientBaseURL_RejectedByDefault(t *testing.T) {
	clearMemoryStore()
	fake := newFakeOpenAIServer(t, "should not be called")

	router := SetupRouter(&config.Config{
		AIRequestTimeout: 5 * time.Second,
		AllowClientKeys:  true,
	}, nil)

	interview := newInterviewForTest(t, router)
	req := httptest.NewRequest("POST", "/api/interviews/"+interview.ID+"/chat/start", nil)
	req.Header.Set("X-OpenAI-Key", "gsk-user-groq-key")
	req.Header.Set("X-OpenAI-Base-URL", fake.URL)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "AI_ALLOW_CLIENT_BASE_URL") {
		t.Errorf("expected error to mention AI_ALLOW_CLIENT_BASE_URL, got %s", w.Body.String())
	}
	if fake.calls.Load() != 0 {
		t.Errorf("expected no outbound AI call, got %d", fake.calls.Load())
	}
}

// TestClientBaseURL_AllowedWhenOptedIn checks AI_ALLOW_CLIENT_BASE_URL=true keeps the old BYOK behavior
func TestClientBaseURL_AllowedWhenOptedIn(t *testing.T) {
	clearMemoryStore()
	fake := newFakeOpenAIServer(t, "byok reply")

	router := SetupRouter(&config.Config{
		AIRequestTimeout:   5 * time.Second,
		AllowClientKeys:    true,
		AllowClientBaseURL: true,
	}, nil)

	interview := newInterviewForTest(t, router)
	req := httptest.NewRequest("POST", "/api/interviews/"+interview.ID+"/chat/start", nil)
	req.Header.Set("X-OpenAI-Key", "user-key")
	req.Header.Set("X-OpenAI-Base-URL", fake.URL)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if got := fake.lastAuth.Load(); got != "Bearer user-key" {
		t.Errorf("expected user key, got %v", got)
	}
}

// TestAIConfigHandler checks the discovery endpoint and that it never leaks secrets
func TestAIConfigHandler(t *testing.T) {
	router := SetupRouter(&config.Config{
		AIProvider:       config.AIProviderOpenAI,
		AIModel:          "llama3.1",
		OpenAIAPIKey:     "super-secret-key",
		OpenAIBaseURL:    "http://10.0.0.5:11434/v1",
		AIRequestTimeout: 5 * time.Second,
		AllowClientKeys:  true,
	}, nil)

	req := httptest.NewRequest("GET", "/api/ai/config", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	if strings.Contains(body, "super-secret-key") || strings.Contains(body, "10.0.0.5") {
		t.Fatalf("config endpoint leaked a secret: %s", body)
	}

	var resp AIConfigResponseDTO
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	if !resp.ServerConfigured || resp.Provider != "openai" || resp.Model != "llama3.1" || !resp.AllowClientKeys || resp.AllowClientBaseURL {
		t.Errorf("unexpected response: %+v", resp)
	}
}

// TestServerSideModel_IgnoresClientBaseURLWithoutKey guards against sending the server key to a client-chosen host
func TestServerSideModel_IgnoresClientBaseURLWithoutKey(t *testing.T) {
	clearMemoryStore()
	serverModel := newFakeOpenAIServer(t, "server reply")
	attacker := newFakeOpenAIServer(t, "attacker reply")

	router := SetupRouter(&config.Config{
		AIProvider:         config.AIProviderOpenAI,
		AIModel:            "server-model",
		OpenAIAPIKey:       "server-key",
		OpenAIBaseURL:      serverModel.URL,
		AIRequestTimeout:   5 * time.Second,
		AllowClientKeys:    true,
		AllowClientBaseURL: true, // even when opted in, a URL without a user key must not redirect the server key
	}, nil)

	interview := newInterviewForTest(t, router)
	req := httptest.NewRequest("POST", "/api/interviews/"+interview.ID+"/chat/start", nil)
	req.Header.Set("X-OpenAI-Base-URL", attacker.URL)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if attacker.calls.Load() != 0 {
		t.Fatalf("server key was sent to the client-chosen host")
	}
	if got := serverModel.lastAuth.Load(); got != "Bearer server-key" {
		t.Errorf("expected server key at server URL, got %v", got)
	}
}

// TestSelectionOrder_UserKeyBeatsServerModel checks step 1 (BYOK) runs before step 2 (server model)
func TestSelectionOrder_UserKeyBeatsServerModel(t *testing.T) {
	clearMemoryStore()
	serverModel := newFakeOpenAIServer(t, "server reply")
	userEndpoint := newFakeOpenAIServer(t, "user reply")

	router := SetupRouter(&config.Config{
		AIProvider:         config.AIProviderOpenAI,
		AIModel:            "server-model",
		OpenAIAPIKey:       "server-key",
		OpenAIBaseURL:      serverModel.URL,
		AIRequestTimeout:   5 * time.Second,
		AllowClientKeys:    true,
		AllowClientBaseURL: true,
	}, nil)

	interview := newInterviewForTest(t, router)
	req := httptest.NewRequest("POST", "/api/interviews/"+interview.ID+"/chat/start", nil)
	req.Header.Set("X-OpenAI-Key", "user-key")
	req.Header.Set("X-OpenAI-Base-URL", userEndpoint.URL)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if serverModel.calls.Load() != 0 || userEndpoint.calls.Load() != 1 {
		t.Errorf("expected only the user endpoint to be called; server=%d user=%d", serverModel.calls.Load(), userEndpoint.calls.Load())
	}
}

// TestDisabledClientKeys_IgnoresBaseURLHeader checks AI_ALLOW_CLIENT_KEYS=false never rejects or redirects
func TestDisabledClientKeys_IgnoresBaseURLHeader(t *testing.T) {
	clearMemoryStore()
	serverModel := newFakeOpenAIServer(t, "server reply")
	attacker := newFakeOpenAIServer(t, "attacker reply")

	router := SetupRouter(&config.Config{
		AIProvider:       config.AIProviderOpenAI,
		AIModel:          "server-model",
		OpenAIBaseURL:    serverModel.URL,
		AIRequestTimeout: 5 * time.Second,
		AllowClientKeys:  false,
	}, nil)

	interview := newInterviewForTest(t, router)
	req := httptest.NewRequest("POST", "/api/interviews/"+interview.ID+"/chat/start", nil)
	req.Header.Set("X-OpenAI-Key", "user-key")
	req.Header.Set("X-OpenAI-Base-URL", attacker.URL)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if attacker.calls.Load() != 0 || serverModel.calls.Load() != 1 {
		t.Errorf("expected only the server model; server=%d attacker=%d", serverModel.calls.Load(), attacker.calls.Load())
	}
}

// TestClientFromHeaders_GeminiIgnoresBaseURL checks the base URL policy only applies to OpenAI keys
func TestClientFromHeaders_GeminiIgnoresBaseURL(t *testing.T) {
	deps := NewHandlerDependencies(&config.Config{AllowClientKeys: true, AIRequestTimeout: 5 * time.Second})
	req := httptest.NewRequest("POST", "/", nil)
	req.Header.Set("X-Gemini-Key", "gemini-user-key")
	req.Header.Set("X-OpenAI-Base-URL", "http://169.254.169.254/latest")

	client, err := deps.clientFromHeaders(req)
	if err != nil {
		t.Fatalf("expected no error for a Gemini key, got %v", err)
	}
	if client == nil || client.GetCurrentProvider() != "gemini" {
		t.Fatalf("expected a Gemini client")
	}
}

// TestClientBaseURL_RejectedChangesNoState covers the other AI handlers: a rejected request stores nothing
func TestClientBaseURL_RejectedChangesNoState(t *testing.T) {
	clearMemoryStore()
	router := SetupRouter(&config.Config{AIRequestTimeout: 5 * time.Second, AllowClientKeys: true}, nil)

	interview := newInterviewForTest(t, router)
	session := startChatSession(t, router, interview.ID, nil) // mock mode, no headers

	badHeaders := func(req *http.Request) *http.Request {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-OpenAI-Key", "user-key")
		req.Header.Set("X-OpenAI-Base-URL", "http://169.254.169.254/latest")
		return req
	}
	cases := []struct{ name, path, body string }{
		{"send message", "/api/chat/" + session.ID + "/message", `{"message":"hello"}`},
		{"end session", "/api/chat/" + session.ID + "/end", ``},
		{"submit evaluation", "/api/evaluation", `{"interview_id":"` + interview.ID + `","answers":{"question_0":"a"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, badHeaders(httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
			}
		})
	}

	// Session is unchanged: still active, no extra messages
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/chat/"+session.ID, nil))
	var got ChatInterviewSessionDTO
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	if got.Status != "active" || len(got.Messages) != len(session.Messages) {
		t.Errorf("rejected requests changed the session: status=%s messages=%d (was %d)", got.Status, len(got.Messages), len(session.Messages))
	}
}

// TestAIError_DoesNotLeakServerURL checks failed and slow upstreams return generic errors
func TestAIError_DoesNotLeakServerURL(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
	}))
	t.Cleanup(slow.Close)

	cases := []struct {
		name       string
		baseURL    string
		timeout    time.Duration
		wantStatus int
	}{
		{"unreachable upstream", "http://127.0.0.1:1/internal-v1", 2 * time.Second, http.StatusBadGateway},
		{"slow upstream", slow.URL + "/internal-v1", 100 * time.Millisecond, http.StatusGatewayTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearMemoryStore()
			router := SetupRouter(&config.Config{
				AIProvider:       config.AIProviderOpenAI,
				AIModel:          "m",
				OpenAIAPIKey:     "server-secret-key",
				OpenAIBaseURL:    tc.baseURL,
				AIRequestTimeout: tc.timeout,
			}, nil)

			interview := newInterviewForTest(t, router)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest("POST", "/api/interviews/"+interview.ID+"/chat/start", nil))

			if w.Code != tc.wantStatus {
				t.Fatalf("expected %d, got %d: %s", tc.wantStatus, w.Code, w.Body.String())
			}
			for _, secret := range []string{"127.0.0.1", "internal-v1", "server-secret-key"} {
				if strings.Contains(w.Body.String(), secret) {
					t.Errorf("response leaks %q: %s", secret, w.Body.String())
				}
			}
		})
	}
}

// TestAIConfigHandler_BaseURLRequiresClientKeys checks the reported flag matches what the server enforces
func TestAIConfigHandler_BaseURLRequiresClientKeys(t *testing.T) {
	router := SetupRouter(&config.Config{AIRequestTimeout: 90 * time.Second, AllowClientKeys: false, AllowClientBaseURL: true}, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/ai/config", nil))

	var resp AIConfigResponseDTO
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	if resp.AllowClientKeys || resp.AllowClientBaseURL || resp.RequestTimeoutSeconds != 90 {
		t.Errorf("unexpected response: %+v", resp)
	}
}
