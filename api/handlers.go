// HTTP handler functions for each endpoint
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/zidane0000/ai-interview-platform/ai"
	"github.com/zidane0000/ai-interview-platform/data"
	"github.com/zidane0000/ai-interview-platform/utils"
)

// Input limits. The router also caps every request body at 1 MB.
const (
	maxCandidateNameLen = 255 // matches the varchar(255) column
	maxQuestions        = 50
	maxQuestionLen      = 2000
	maxJobDescLen       = 20000
	maxMessageLen       = 10000
	maxAnswers          = 100
	maxAnswerLen        = 10000
)

// aiRequestTimeout bounds one AI provider call. The HTTP server's WriteTimeout
// (see main.go) must stay above it, or responses are cut off.
const aiRequestTimeout = 60 * time.Second

// HandlerDependencies contains dependencies needed by the AI handlers.
// AI clients themselves are created per request from user-provided keys (BYOK).
type HandlerDependencies struct {
	// allowPrivateBaseURL lets a user-supplied X-OpenAI-Base-URL reach private and
	// loopback addresses (for example a local Ollama). Off by default to prevent SSRF.
	allowPrivateBaseURL bool
}

// NewHandlerDependencies creates a new handler dependencies container
func NewHandlerDependencies(allowPrivateBaseURL bool) *HandlerDependencies {
	return &HandlerDependencies{allowPrivateBaseURL: allowPrivateBaseURL}
}

// Helper: parse integer query parameter with default value
func parseIntQuery(r *http.Request, key string, defaultValue int) int {
	if str := r.URL.Query().Get(key); str != "" {
		if val, err := strconv.Atoi(str); err == nil && val >= 0 {
			return val
		}
	}
	return defaultValue
}

// Helper: write JSON response
func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		utils.Errorf("failed to encode JSON: %v", err)
	}
}

// Helper: write JSON error response
func writeJSONError(w http.ResponseWriter, status int, msg string, details ...string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	errResp := ErrorResponseDTO{Error: msg}
	if len(details) > 0 {
		errResp.Details = details[0]
	}

	if err := json.NewEncoder(w).Encode(errResp); err != nil {
		utils.Errorf("failed to encode JSON: %v", err)
	}
}

// writeInternalError logs the real error and sends a generic message.
// Raw storage errors can reveal table names, constraints and SQL.
func writeInternalError(w http.ResponseWriter, msg string, err error) {
	utils.Errorf("%s: %v", msg, err)
	writeJSONError(w, http.StatusInternalServerError, msg)
}

// writeAIError reports an AI provider failure without its raw details.
// Upstream errors can echo request data or name internal hosts, so details stay in the log.
func writeAIError(w http.ResponseWriter, action string, err error) {
	var statusErr *ai.StatusError
	var netErr net.Error
	if errors.As(err, &statusErr) && (statusErr.StatusCode == http.StatusUnauthorized || statusErr.StatusCode == http.StatusForbidden || statusErr.StatusCode == http.StatusBadRequest) {
		// Auth error bodies can echo part of the user's key ("Incorrect API key provided: sk-ab***yz");
		// Gemini reports a bad key as 400
		utils.Errorf("%s: AI provider returned status %d", action, statusErr.StatusCode)
	} else {
		utils.Errorf("%s: %v", action, err)
	}

	switch {
	case errors.Is(err, ai.ErrBlockedAddress):
		writeJSONError(w, http.StatusBadRequest, "The custom API base URL points to a private or local network address, which this server does not allow")
	case errors.Is(err, context.Canceled):
		// The client went away; nobody reads this response
		writeJSONError(w, http.StatusServiceUnavailable, "Request cancelled")
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		writeJSONError(w, http.StatusGatewayTimeout, "The AI provider did not respond in time. Please try again")
	case errors.As(err, &statusErr) && (statusErr.StatusCode == http.StatusUnauthorized || statusErr.StatusCode == http.StatusForbidden):
		writeJSONError(w, http.StatusBadGateway, "The AI provider rejected the API key. Check your key in Settings")
	case errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusTooManyRequests:
		writeJSONError(w, http.StatusTooManyRequests, "The AI provider's rate limit or quota was reached. Please wait and try again")
	case errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusBadRequest:
		// Gemini answers an invalid key with 400 (API_KEY_INVALID); other 400s are usually
		// a model that does not accept the request parameters
		writeJSONError(w, http.StatusBadGateway, "The AI provider rejected the request. Check your API key and model in Settings")
	case errors.Is(err, ai.ErrResponseTooLarge):
		writeJSONError(w, http.StatusBadGateway, "The AI provider's response was too large")
	case errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusNotFound:
		writeJSONError(w, http.StatusBadGateway, "The AI provider could not find the model or endpoint. Check the model name and base URL in Settings")
	default:
		writeJSONError(w, http.StatusBadGateway, "The AI provider returned an error. Please try again")
	}
}

// modelNamePattern accepts provider model IDs such as "gpt-4.1-mini",
// "gemini-flash-latest" or "meta-llama/llama-3.1-70b-instruct"
var modelNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,99}$`)

// errBadAIRequest marks client errors in the AI headers; its message is safe to show
type errBadAIRequest struct{ msg string }

func (e errBadAIRequest) Error() string { return e.msg }

// validateClientBaseURL checks a user-supplied OpenAI-compatible base URL.
// The real SSRF protection is the dial-time check in the AI client, which also covers
// DNS names that resolve to private addresses; this check gives early, clear errors.
func validateClientBaseURL(raw string, allowPrivate bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", errBadAIRequest{"Custom API base URL must be an absolute URL, such as https://api.groq.com/openai/v1"}
	}
	if u.Scheme != "https" && !(allowPrivate && u.Scheme == "http") {
		return "", errBadAIRequest{"Custom API base URL must use https"}
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errBadAIRequest{"Custom API base URL must not contain credentials, a query or a fragment"}
	}
	if !allowPrivate {
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
			return "", errBadAIRequest{"Custom API base URL must not point to localhost"}
		}
		if ip := net.ParseIP(host); ip != nil && !ai.IsPublicIP(ip) {
			return "", errBadAIRequest{"Custom API base URL must not point to a private or local network address"}
		}
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// newMockClient returns the mock AI client used in demo mode (no keys)
func newMockClient() *ai.AIClient {
	client, err := ai.NewAIClient(&ai.AIConfig{
		DefaultProvider:  ai.ProviderMock,
		DefaultModel:     "mock-model",
		RequestTimeout:   aiRequestTimeout,
		DefaultMaxTokens: 1000,
		DefaultTemp:      0.7,
	})
	if err != nil {
		// The mock config is static, so this is a programming error
		panic(fmt.Sprintf("mock AI client config is invalid: %v", err))
	}
	return client
}

// createClientFromRequest creates an AI client from request headers (BYOK pattern).
// Headers: X-OpenAI-Key or X-Gemini-Key, optional X-OpenAI-Base-URL (OpenAI-compatible
// endpoints such as Groq or Together.ai) and optional X-AI-Model.
// Without a key it returns the mock provider (free demo mode). Invalid headers return
// an errBadAIRequest; the caller answers 400 instead of silently switching to mock.
func (deps *HandlerDependencies) createClientFromRequest(r *http.Request) (*ai.AIClient, error) {
	openaiKey := strings.TrimSpace(r.Header.Get("X-OpenAI-Key"))
	geminiKey := strings.TrimSpace(r.Header.Get("X-Gemini-Key"))
	model := strings.TrimSpace(r.Header.Get("X-AI-Model"))

	if openaiKey == "" && geminiKey == "" {
		return newMockClient(), nil
	}

	if model != "" && (!modelNamePattern.MatchString(model) || strings.Contains(model, "..")) {
		return nil, errBadAIRequest{"Invalid model name"}
	}

	cfg := &ai.AIConfig{
		MaxRetries:       0,
		RequestTimeout:   aiRequestTimeout,
		DefaultMaxTokens: 1000,
		DefaultTemp:      0.7,
		DefaultModel:     model,
	}

	if openaiKey != "" {
		cfg.DefaultProvider = ai.ProviderOpenAI
		cfg.OpenAIAPIKey = openaiKey
		if cfg.DefaultModel == "" {
			cfg.DefaultModel = ai.DefaultOpenAIModel
		}
		if rawBaseURL := r.Header.Get("X-OpenAI-Base-URL"); strings.TrimSpace(rawBaseURL) != "" {
			baseURL, err := validateClientBaseURL(rawBaseURL, deps.allowPrivateBaseURL)
			if err != nil {
				return nil, err
			}
			cfg.OpenAIBaseURL = baseURL
			cfg.BlockPrivateNetworks = !deps.allowPrivateBaseURL
		}
	} else {
		// The Gemini model name becomes part of the URL path
		if strings.Contains(model, "/") {
			return nil, errBadAIRequest{"Invalid Gemini model name"}
		}
		cfg.DefaultProvider = ai.ProviderGemini
		cfg.GeminiAPIKey = geminiKey
	}

	client, err := ai.NewAIClient(cfg)
	if err != nil {
		utils.Warningf("Failed to create AI client from request headers: %v", err)
		return nil, errBadAIRequest{"Invalid AI provider settings"}
	}
	return client, nil
}

// clientOrError creates the AI client and writes a 400 response on failure
func (deps *HandlerDependencies) clientOrError(w http.ResponseWriter, r *http.Request) (*ai.AIClient, bool) {
	client, err := deps.createClientFromRequest(r)
	if err != nil {
		var badReq errBadAIRequest
		if errors.As(err, &badReq) {
			writeJSONError(w, http.StatusBadRequest, badReq.msg)
		} else {
			writeJSONError(w, http.StatusBadRequest, "Invalid AI provider settings")
		}
		return nil, false
	}
	return client, true
}

// validateInterviewRequest checks sizes so oversized input fails with 400, not a database error
func validateInterviewRequest(req *CreateInterviewRequestDTO) string {
	req.CandidateName = strings.TrimSpace(req.CandidateName)
	switch {
	case req.CandidateName == "" || len(req.Questions) == 0:
		return "Missing candidate_name or questions"
	case utf8.RuneCountInString(req.CandidateName) > maxCandidateNameLen:
		return fmt.Sprintf("candidate_name must be at most %d characters", maxCandidateNameLen)
	case len(req.Questions) > maxQuestions:
		return fmt.Sprintf("At most %d questions are allowed", maxQuestions)
	case utf8.RuneCountInString(req.JobDescription) > maxJobDescLen:
		return fmt.Sprintf("job_description must be at most %d characters", maxJobDescLen)
	}
	for _, q := range req.Questions {
		if strings.TrimSpace(q) == "" {
			return "Questions must not be empty"
		}
		if utf8.RuneCountInString(q) > maxQuestionLen {
			return fmt.Sprintf("Each question must be at most %d characters", maxQuestionLen)
		}
	}
	return ""
}

// CreateInterviewHandler handles POST /interviews
func CreateInterviewHandler(w http.ResponseWriter, r *http.Request) {
	var req CreateInterviewRequestDTO
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if msg := validateInterviewRequest(&req); msg != "" {
		writeJSONError(w, http.StatusBadRequest, msg)
		return
	}

	// Validate required interview_type field
	if req.InterviewType == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing interview_type field")
		return
	}
	if !data.ValidateInterviewType(req.InterviewType) {
		writeJSONError(w, http.StatusBadRequest, "Invalid interview_type. Supported types: general, technical, behavioral")
		return
	}

	// Validate language if provided
	if req.InterviewLanguage != "" && !data.ValidateLanguage(req.InterviewLanguage) {
		writeJSONError(w, http.StatusBadRequest, "Invalid language code. Supported languages: en, zh-TW")
		return
	}
	// Process language parameter with default fallback
	interviewLanguage := data.GetValidatedLanguage(req.InterviewLanguage)

	// Generate unique ID and create interview record
	interview := &data.Interview{
		ID:                data.GenerateID(),
		CandidateName:     req.CandidateName,
		Questions:         req.Questions,
		InterviewType:     req.InterviewType,
		InterviewLanguage: interviewLanguage,
		JobDescription:    req.JobDescription,
		CreatedAt:         time.Now(),
		UpdatedAt:         time.Now(),
	}
	if err := data.GlobalStore.CreateInterview(interview); err != nil {
		writeInternalError(w, "Failed to create interview", err)
		return
	}

	writeJSON(w, http.StatusCreated, toInterviewDTO(interview))
}

func toInterviewDTO(interview *data.Interview) InterviewResponseDTO {
	return InterviewResponseDTO{
		ID:                interview.ID,
		CandidateName:     interview.CandidateName,
		Questions:         interview.Questions,
		InterviewType:     interview.InterviewType,
		InterviewLanguage: interview.InterviewLanguage,
		JobDescription:    interview.JobDescription,
		CreatedAt:         interview.CreatedAt,
	}
}

// ListInterviewsHandler handles GET /interviews
func ListInterviewsHandler(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	// Limit, page and sort values are normalized and bounded by the store
	opts := data.ListInterviewsOptions{
		Limit:         parseIntQuery(r, "limit", data.DefaultListLimit),
		Offset:        parseIntQuery(r, "offset", 0),
		Page:          parseIntQuery(r, "page", 0),
		CandidateName: query.Get("candidate_name"),
		Status:        query.Get("status"),
		SortBy:        query.Get("sort_by"),
		SortOrder:     query.Get("sort_order"),
	}

	if dateFrom := query.Get("date_from"); dateFrom != "" {
		if parsed, err := time.Parse("2006-01-02", dateFrom); err == nil {
			opts.DateFrom = parsed
		}
	}
	if dateTo := query.Get("date_to"); dateTo != "" {
		if parsed, err := time.Parse("2006-01-02", dateTo); err == nil {
			// date_to is inclusive of the whole day: filter on "before the next day"
			opts.DateTo = parsed.AddDate(0, 0, 1)
		}
	}

	result, err := data.GlobalStore.GetInterviewsWithOptions(opts)
	if err != nil {
		writeInternalError(w, "Failed to fetch interviews", err)
		return
	}

	interviewDTOs := make([]InterviewResponseDTO, len(result.Interviews))
	for i, interview := range result.Interviews {
		interviewDTOs[i] = toInterviewDTO(interview)
	}

	writeJSON(w, http.StatusOK, ListInterviewsResponseDTO{
		Interviews: interviewDTOs,
		Total:      result.Total,
	})
}

// GetInterviewHandler handles GET /interviews/{id}
func GetInterviewHandler(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		writeJSONError(w, ErrCodeBadRequest, ErrMsgMissingInterviewID)
		return
	}

	interview, err := data.GlobalStore.GetInterview(id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Interview not found")
		return
	}

	writeJSON(w, http.StatusOK, toInterviewDTO(interview))
}

// SubmitEvaluationHandler handles POST /evaluation
func (deps *HandlerDependencies) SubmitEvaluationHandler(w http.ResponseWriter, r *http.Request) {
	var req SubmitEvaluationRequestDTO
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if req.InterviewID == "" || len(req.Answers) == 0 {
		writeJSONError(w, http.StatusBadRequest, "Missing interview_id or answers")
		return
	}
	if len(req.Answers) > maxAnswers {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("At most %d answers are allowed", maxAnswers))
		return
	}
	for _, answer := range req.Answers {
		if utf8.RuneCountInString(answer) > maxAnswerLen {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("Each answer must be at most %d characters", maxAnswerLen))
			return
		}
	}

	aiClient, ok := deps.clientOrError(w, r)
	if !ok {
		return
	}

	interview, err := data.GlobalStore.GetInterview(req.InterviewID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Interview not found")
		return
	}

	// Map answers from the request ("question_<index>") to the question order
	questions := interview.Questions
	answers := make([]string, len(questions))
	for i := range questions {
		answers[i] = req.Answers[fmt.Sprintf("question_%d", i)]
	}

	jobDesc := interview.JobDescription
	if jobDesc == "" {
		jobDesc = fmt.Sprintf("General %s interview", interview.InterviewType)
	}

	score, feedback, err := aiClient.EvaluateAnswersWithContext(r.Context(), questions, answers, jobDesc, interview.InterviewLanguage)
	if err != nil {
		writeAIError(w, "Failed to generate evaluation", err)
		return
	}

	evaluation := &data.Evaluation{
		ID:          data.GenerateID(),
		InterviewID: req.InterviewID,
		Answers:     req.Answers,
		Score:       score,
		Feedback:    feedback,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}
	if err := data.GlobalStore.CreateEvaluation(evaluation); err != nil {
		writeInternalError(w, "Failed to save evaluation", err)
		return
	}

	writeJSON(w, http.StatusOK, toEvaluationDTO(evaluation))
}

func toEvaluationDTO(evaluation *data.Evaluation) EvaluationResponseDTO {
	return EvaluationResponseDTO{
		ID:          evaluation.ID,
		InterviewID: evaluation.InterviewID,
		Answers:     evaluation.Answers,
		Score:       evaluation.Score,
		Feedback:    evaluation.Feedback,
		CreatedAt:   evaluation.CreatedAt,
	}
}

// GetEvaluationHandler handles GET /evaluation/{id}
func GetEvaluationHandler(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		writeJSONError(w, ErrCodeBadRequest, ErrMsgMissingEvaluationID)
		return
	}
	evaluation, err := data.GlobalStore.GetEvaluation(id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Evaluation not found")
		return
	}

	writeJSON(w, http.StatusOK, toEvaluationDTO(evaluation))
}

func toMessageDTOs(messages []*data.ChatMessage) []ChatMessageDTO {
	dtos := make([]ChatMessageDTO, len(messages))
	for i, msg := range messages {
		dtos[i] = ChatMessageDTO{
			ID:        msg.ID,
			Type:      msg.Type,
			Content:   msg.Content,
			Timestamp: msg.Timestamp,
		}
	}
	return dtos
}

// StartChatSessionHandler handles POST /interviews/{id}/chat/start
func (deps *HandlerDependencies) StartChatSessionHandler(w http.ResponseWriter, r *http.Request) {
	interviewID := chi.URLParam(r, "id")
	if interviewID == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing interview ID")
		return
	}

	aiClient, ok := deps.clientOrError(w, r)
	if !ok {
		return
	}

	// Validate interview exists and get it for language inheritance
	interview, err := data.GlobalStore.GetInterview(interviewID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Interview not found")
		return
	}

	// Parse optional request body for language preference
	var req StartChatSessionRequestDTO
	if r.ContentLength != 0 {
		// Ignore decode errors for optional body - use interview language as fallback
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	sessionLanguage := interview.InterviewLanguage
	if req.SessionLanguage != "" {
		sessionLanguage = data.GetValidatedLanguage(req.SessionLanguage)
	}

	// Generate the greeting before storing anything, so a failed AI call leaves no
	// orphan session behind
	sessionID := data.GenerateID()
	aiResponse, err := aiClient.GenerateChatResponseWithLanguage(r.Context(), sessionID, []map[string]string{}, "", sessionLanguage)
	if err != nil {
		writeAIError(w, "Failed to generate AI greeting", err)
		return
	}

	now := time.Now()
	session := &data.ChatSession{
		ID:              sessionID,
		InterviewID:     interviewID,
		SessionLanguage: sessionLanguage,
		Status:          "active",
		StartedAt:       now,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := data.GlobalStore.CreateChatSession(session); err != nil {
		writeInternalError(w, "Failed to create chat session", err)
		return
	}

	aiMessage := &data.ChatMessage{
		ID:        data.GenerateID(),
		SessionID: sessionID,
		Type:      "ai",
		Content:   aiResponse,
		Timestamp: now,
		CreatedAt: now,
	}
	if err := data.GlobalStore.AddChatMessage(sessionID, aiMessage); err != nil {
		writeInternalError(w, "Failed to save AI message", err)
		return
	}

	writeJSON(w, http.StatusCreated, ChatInterviewSessionDTO{
		ID:              session.ID,
		InterviewID:     session.InterviewID,
		SessionLanguage: session.SessionLanguage,
		Messages:        toMessageDTOs([]*data.ChatMessage{aiMessage}),
		Status:          session.Status,
		StartedAt:       session.StartedAt,
		CreatedAt:       session.CreatedAt,
	})
}

// SendMessageHandler handles POST /chat/{sessionId}/message
func (deps *HandlerDependencies) SendMessageHandler(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "sessionId")
	if sessionID == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing session ID")
		return
	}

	var req SendMessageRequestDTO
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		writeJSONError(w, http.StatusBadRequest, "Message cannot be empty")
		return
	}
	if utf8.RuneCountInString(req.Message) > maxMessageLen {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("Message must be at most %d characters", maxMessageLen))
		return
	}

	aiClient, ok := deps.clientOrError(w, r)
	if !ok {
		return
	}

	session, err := data.GlobalStore.GetChatSession(sessionID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Chat session not found")
		return
	}
	if session.Status != "active" {
		writeJSONError(w, http.StatusBadRequest, "Chat session is not active")
		return
	}

	messages, err := data.GlobalStore.GetChatMessages(sessionID)
	if err != nil {
		writeInternalError(w, "Failed to get chat history", err)
		return
	}

	conversationHistory := make([]map[string]string, 0, len(messages))
	userMessageCount := 1 // the message being sent now
	for _, msg := range messages {
		if msg.Type == "user" {
			userMessageCount++
		}
		conversationHistory = append(conversationHistory, map[string]string{
			"role":    msg.Type,
			"content": msg.Content,
		})
	}
	shouldEndInterview := aiClient.ShouldEndInterview(userMessageCount)

	// Call the AI before storing anything. If the call fails, the session is unchanged
	// and the user can simply send the same message again without creating duplicates.
	var aiResponse string
	if shouldEndInterview {
		aiResponse, err = aiClient.GenerateClosingMessageWithLanguage(r.Context(), sessionID, conversationHistory, req.Message, session.SessionLanguage)
	} else {
		aiResponse, err = aiClient.GenerateChatResponseWithLanguage(r.Context(), sessionID, conversationHistory, req.Message, session.SessionLanguage)
	}
	if err != nil {
		writeAIError(w, "Failed to generate AI chat response", err)
		return
	}

	now := time.Now()
	userMessage := &data.ChatMessage{
		ID:        data.GenerateID(),
		SessionID: sessionID,
		Type:      "user",
		Content:   req.Message,
		Timestamp: now,
		CreatedAt: now,
	}
	if err := data.GlobalStore.AddChatMessage(sessionID, userMessage); err != nil {
		writeInternalError(w, "Failed to save user message", err)
		return
	}

	// The AI message is one tick later, so ordering by timestamp keeps the pair in order
	aiTime := now.Add(time.Microsecond)
	aiMessage := &data.ChatMessage{
		ID:        data.GenerateID(),
		SessionID: sessionID,
		Type:      "ai",
		Content:   aiResponse,
		Timestamp: aiTime,
		CreatedAt: aiTime,
	}
	if err := data.GlobalStore.AddChatMessage(sessionID, aiMessage); err != nil {
		writeInternalError(w, "Failed to save AI message", err)
		return
	}

	if shouldEndInterview {
		session.Status = "completed"
		session.UpdatedAt = time.Now()
		endedAt := time.Now()
		session.EndedAt = &endedAt
		if err := data.GlobalStore.UpdateChatSession(session); err != nil {
			utils.Errorf("Failed to update chat session: %v", err)
		}
	}

	userDTO := toMessageDTOs([]*data.ChatMessage{userMessage})[0]
	aiDTO := toMessageDTOs([]*data.ChatMessage{aiMessage})[0]
	writeJSON(w, http.StatusOK, SendMessageResponseDTO{
		Message:       userDTO,
		AIResponse:    &aiDTO,
		SessionStatus: session.Status,
	})
}

// GetChatSessionHandler handles GET /chat/{sessionId}
func GetChatSessionHandler(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "sessionId")
	if sessionID == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing session ID")
		return
	}
	session, err := data.GlobalStore.GetChatSession(sessionID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Chat session not found")
		return
	}

	messages, err := data.GlobalStore.GetChatMessages(sessionID)
	if err != nil {
		writeInternalError(w, "Failed to get chat messages", err)
		return
	}

	writeJSON(w, http.StatusOK, ChatInterviewSessionDTO{
		ID:              session.ID,
		InterviewID:     session.InterviewID,
		SessionLanguage: session.SessionLanguage,
		Messages:        toMessageDTOs(messages),
		Status:          session.Status,
		StartedAt:       session.StartedAt,
		CreatedAt:       session.CreatedAt,
	})
}

// pairQuestionsAndAnswers pairs each user message with the interviewer message right
// before it. Interviewer messages that got no answer (such as the closing message) are
// left out, so question i always matches answer i.
func pairQuestionsAndAnswers(messages []*data.ChatMessage) (questions, answers []string, answerMap map[string]string) {
	answerMap = make(map[string]string)
	lastQuestion := ""
	for _, msg := range messages {
		switch msg.Type {
		case "ai":
			lastQuestion = msg.Content
		case "user":
			answerMap[fmt.Sprintf("question_%d", len(answers))] = msg.Content
			questions = append(questions, lastQuestion)
			answers = append(answers, msg.Content)
			lastQuestion = ""
		}
	}
	return questions, answers, answerMap
}

// EndChatSessionHandler handles POST /chat/{sessionId}/end
// It is idempotent: once a session has an evaluation, repeated calls return that
// evaluation without calling the AI again.
func (deps *HandlerDependencies) EndChatSessionHandler(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "sessionId")
	if sessionID == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing session ID")
		return
	}

	session, err := data.GlobalStore.GetChatSession(sessionID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Chat session not found")
		return
	}
	if session.EvaluationID != nil {
		deps.writeExistingEvaluation(w, *session.EvaluationID)
		return
	}

	aiClient, ok := deps.clientOrError(w, r)
	if !ok {
		return
	}

	messages, err := data.GlobalStore.GetChatMessages(sessionID)
	if err != nil {
		writeInternalError(w, "Failed to get chat messages", err)
		return
	}

	interview, err := data.GlobalStore.GetInterview(session.InterviewID)
	if err != nil {
		writeInternalError(w, "Failed to get interview details", err)
		return
	}

	questions, userAnswers, answers := pairQuestionsAndAnswers(messages)

	jobDesc := interview.JobDescription
	if jobDesc == "" {
		jobDesc = fmt.Sprintf("General %s interview", interview.InterviewType)
	}

	score, feedback, err := aiClient.EvaluateAnswersWithContext(r.Context(), questions, userAnswers, jobDesc, session.SessionLanguage)
	if err != nil {
		writeAIError(w, "Failed to generate evaluation", err)
		return
	}

	now := time.Now()
	evaluation := &data.Evaluation{
		ID:          data.GenerateID(),
		InterviewID: session.InterviewID,
		Answers:     answers,
		Score:       score,
		Feedback:    feedback,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	existingID, err := data.GlobalStore.CompleteChatSessionWithEvaluation(sessionID, evaluation, now)
	if err != nil {
		writeInternalError(w, "Failed to save evaluation", err)
		return
	}
	if existingID != "" {
		// A concurrent request finished first; return its evaluation
		deps.writeExistingEvaluation(w, existingID)
		return
	}

	writeJSON(w, http.StatusOK, toEvaluationDTO(evaluation))
}

func (deps *HandlerDependencies) writeExistingEvaluation(w http.ResponseWriter, evaluationID string) {
	evaluation, err := data.GlobalStore.GetEvaluation(evaluationID)
	if err != nil {
		writeInternalError(w, "Failed to load evaluation", err)
		return
	}
	writeJSON(w, http.StatusOK, toEvaluationDTO(evaluation))
}
