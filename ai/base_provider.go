// Base provider with shared logic for all AI providers
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ProviderAdapter defines provider-specific behavior that each provider must implement
type ProviderAdapter interface {
	// SetAuth sets provider-specific authentication on the HTTP request
	SetAuth(req *http.Request)

	// GetEndpointURL returns the full URL for the given endpoint
	GetEndpointURL(endpoint string) string
}

// StatusError is returned when the provider answers with a non-200 status.
// Callers can read StatusCode to tell a bad key (401/403) from an upstream outage.
type StatusError struct {
	StatusCode int
	Body       string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("API returned status %d: %s", e.StatusCode, e.Body)
}

// BaseProvider contains shared logic and configuration for all AI providers
type BaseProvider struct {
	config     *AIConfig
	httpClient *http.Client
	baseURL    string
}

// NewBaseProvider creates a new BaseProvider with the given configuration
func NewBaseProvider(config *AIConfig, baseURL string, timeout time.Duration) BaseProvider {
	client := &http.Client{Timeout: timeout}
	if config != nil && config.BlockPrivateNetworks {
		// One shared transport: clients are created per request, and a new transport
		// each time would leave idle keep-alive connections behind
		client.Transport = guardedTransport
		// A user-supplied endpoint must answer directly. Redirects could downgrade to
		// plain http, and 301/302 silently turn the POST into a GET.
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return errRedirectRefused
		}
	}
	return BaseProvider{
		config:     config,
		baseURL:    baseURL,
		httpClient: client,
	}
}

// maxErrorBodyLen caps how much of an upstream error body goes into error messages and logs
const maxErrorBodyLen = 500

// maxResponseBytes caps how much of a provider response is read into memory.
// A user-supplied endpoint could otherwise stream gigabytes and exhaust the server.
const maxResponseBytes = 4 << 20

// errRedirectRefused is returned when a user-supplied endpoint answers with a redirect
var errRedirectRefused = errors.New("redirects are not followed for custom AI endpoints")

// ErrResponseTooLarge is returned when a provider response exceeds maxResponseBytes
var ErrResponseTooLarge = errors.New("AI provider response is too large")

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// Cut on a rune boundary so log lines stay valid UTF-8
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "...(truncated)"
}

// MakeRequest performs an HTTP request with provider-specific authentication
func (b *BaseProvider) MakeRequest(ctx context.Context, adapter ProviderAdapter, endpoint string, payload interface{}) ([]byte, error) {
	jsonData, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	endpointURL := adapter.GetEndpointURL(endpoint)
	req, err := http.NewRequestWithContext(ctx, "POST", endpointURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	adapter.SetAuth(req)

	resp, err := b.httpClient.Do(req)
	if err != nil {
		// *url.Error embeds the full request URL, which can name a private host.
		// Keep only the operation and the cause.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return nil, fmt.Errorf("HTTP request failed: %s: %w", urlErr.Op, urlErr.Err)
		}
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, ErrResponseTooLarge
	}

	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{StatusCode: resp.StatusCode, Body: truncate(string(body), maxErrorBodyLen)}
	}

	return body, nil
}

// GetModelName returns the model name, using the default if not specified
func (b *BaseProvider) GetModelName(model, defaultModel string) string {
	if model == "" {
		if defaultModel != "" {
			return defaultModel
		}
		return b.config.DefaultModel
	}
	return model
}

// --- Shared Prompt Builders ---

// BuildQuestionGenerationPrompt creates the prompt for generating interview questions
func BuildQuestionGenerationPrompt(req *QuestionGenerationRequest) string {
	return fmt.Sprintf(`You are an expert interviewer tasked with generating high-quality interview questions.

Experience Level: %s
Interview Type: %s
Difficulty: %s

Job Description:
%s

Candidate Resume:
%s

Generate %d relevant interview questions that:
1. Assess the candidate's skills and experience based on the job description
2. Are appropriate for the %s level
3. Focus on %s aspects
4. Match the difficulty level: %s

Format each question as:
Question: [question text]
Category: [technical/behavioral/situational]
Difficulty: [easy/medium/hard]
Expected Time: [minutes]

Provide diverse questions that thoroughly evaluate the candidate for this role.`,
		req.ExperienceLevel, req.InterviewType, req.Difficulty,
		req.JobDescription, req.ResumeContent, req.NumQuestions,
		req.ExperienceLevel, req.InterviewType, req.Difficulty)
}

// BuildEvaluationPrompt creates the prompt for evaluating interview answers
func BuildEvaluationPrompt(req *EvaluationRequest) string {
	criteriaText := strings.Join(req.Criteria, ", ")

	return fmt.Sprintf(`You are an expert interview evaluator. Evaluate the candidate's answers objectively and provide detailed feedback.

Job Description: %s
Evaluation Criteria: %s
Detail Level: %s

Provide evaluation in this format:
Overall Score: [0.0-1.0]
Category Scores:
- Technical Skills: [0.0-1.0]
- Communication: [0.0-1.0]
- Problem Solving: [0.0-1.0]
- Experience: [0.0-1.0]

Feedback: [comprehensive feedback paragraph]

Strengths:
- [strength 1]
- [strength 2]

Areas for Improvement:
- [area 1]
- [area 2]

Recommendations:
- [specific recommendation 1]
- [specific recommendation 2]

Be specific, constructive, and fair in your evaluation.
Keep the labels above (Overall Score, Category Scores, Feedback, Strengths, Areas for Improvement, Recommendations) exactly in English so they can be parsed. %s`,
		req.JobDesc, criteriaText, req.DetailLevel, evaluationLanguageInstruction(req.Language))
}

// evaluationLanguageInstruction tells the model which language to write the feedback in
func evaluationLanguageInstruction(language string) string {
	if strings.EqualFold(language, "zh-TW") {
		return "Write all feedback, strengths, areas for improvement and recommendations in Traditional Chinese (繁體中文)."
	}
	return "Write all feedback, strengths, areas for improvement and recommendations in English."
}

// FormatAnswersForEvaluation formats questions and answers for evaluation
func FormatAnswersForEvaluation(questions, answers []string) string {
	var content strings.Builder
	content.WriteString("Interview Questions and Candidate Answers:\n\n")

	for i := 0; i < len(questions) && i < len(answers); i++ {
		content.WriteString(fmt.Sprintf("Q%d: %s\n", i+1, questions[i]))
		content.WriteString(fmt.Sprintf("A%d: %s\n\n", i+1, answers[i]))
	}

	return content.String()
}

// --- Shared Response Parsers ---

// ParseQuestionResponse parses the AI response to extract interview questions
func ParseQuestionResponse(content string) []InterviewQuestion {
	lines := strings.Split(content, "\n")
	var questions []InterviewQuestion

	var currentQuestion InterviewQuestion
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Question:") {
			currentQuestion.Question = strings.TrimSpace(line[9:])
		} else if strings.HasPrefix(line, "Category:") {
			currentQuestion.Category = strings.TrimSpace(line[9:])
		} else if strings.HasPrefix(line, "Difficulty:") {
			currentQuestion.Difficulty = strings.TrimSpace(line[11:])
		} else if strings.HasPrefix(line, "Expected Time:") {
			currentQuestion.ExpectedTime = 5 // Default 5 minutes

			if currentQuestion.Question != "" {
				questions = append(questions, currentQuestion)
				currentQuestion = InterviewQuestion{}
			}
		}
	}

	return questions
}

// ParseEvaluationResponse parses the AI response to extract evaluation data.
// It returns an error when the response has no readable "Overall Score" line,
// so callers never report a made-up score.
func ParseEvaluationResponse(content string) (*EvaluationResponse, error) {
	evaluation := &EvaluationResponse{
		CategoryScores:  make(map[string]float64),
		Strengths:       []string{},
		Weaknesses:      []string{},
		Recommendations: []string{},
	}

	lines := strings.Split(content, "\n")
	var feedbackLines []string
	scoreFound := false
	currentSection := "" // "feedback", "categories", "strengths", "weaknesses", "recommendations"

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		label, value, isLabel := splitLabel(line)

		if isLabel {
			switch label {
			case "overall score":
				if score, ok := parseScore(value); ok {
					evaluation.OverallScore = score
					scoreFound = true
				}
				currentSection = ""
				continue
			case "category scores":
				currentSection = "categories"
				continue
			case "feedback":
				currentSection = "feedback"
				if value != "" {
					feedbackLines = append(feedbackLines, value)
				}
				continue
			case "strengths":
				currentSection = "strengths"
				continue
			case "areas for improvement":
				currentSection = "weaknesses"
				continue
			case "recommendations":
				currentSection = "recommendations"
				continue
			}
		}

		if line == "" {
			continue
		}

		if currentSection == "feedback" {
			feedbackLines = append(feedbackLines, line)
			continue
		}

		item, isBullet := bulletText(line)
		if !isBullet {
			continue
		}
		switch currentSection {
		case "categories":
			if name, value, ok := splitLabel(item); ok {
				if key, known := categoryKeys[name]; known {
					if score, ok := parseScore(value); ok {
						evaluation.CategoryScores[key] = score
					}
				}
			}
		case "strengths":
			evaluation.Strengths = append(evaluation.Strengths, item)
		case "weaknesses":
			evaluation.Weaknesses = append(evaluation.Weaknesses, item)
		case "recommendations":
			evaluation.Recommendations = append(evaluation.Recommendations, item)
		}
	}

	evaluation.Feedback = strings.Join(feedbackLines, " ")

	if !scoreFound {
		return nil, fmt.Errorf("evaluation response has no readable overall score")
	}
	return evaluation, nil
}

// categoryKeys maps the category labels in BuildEvaluationPrompt to score keys
var categoryKeys = map[string]string{
	"technical skills": "technical",
	"communication":    "communication",
	"problem solving":  "problem_solving",
	"experience":       "experience",
}

// splitLabel splits "Label: value" and normalizes the label: lower case, with
// Markdown emphasis and heading marks removed (models often write "**Overall Score:** 0.8").
func splitLabel(line string) (label, value string, ok bool) {
	clean := strings.ReplaceAll(line, "*", "")
	clean = strings.TrimLeft(clean, "# ")
	idx := strings.Index(clean, ":")
	if idx <= 0 {
		return "", "", false
	}
	label = strings.ToLower(strings.TrimSpace(clean[:idx]))
	value = strings.TrimSpace(clean[idx+1:])
	return label, value, true
}

// bulletText returns the text of a "- item", "* item" or "• item" line
func bulletText(line string) (string, bool) {
	for _, prefix := range []string{"- ", "* ", "• "} {
		if strings.HasPrefix(line, prefix) {
			item := strings.TrimSpace(line[len(prefix):])
			return item, item != ""
		}
	}
	return "", false
}

// parseScore reads a score such as "0.85", "0.85/1.0", "85/100", "8.5 out of 10" or "85%"
// and normalizes it to the 0.0-1.0 range. A bare number above 1 (such as "8" or "85")
// is rejected: its scale is ambiguous, and guessing wrong would store a wrong score.
func parseScore(value string) (float64, bool) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "*", ""))
	num, rest, ok := leadingNumber(value)
	if !ok {
		return 0, false
	}

	rest = strings.TrimSpace(rest)
	lower := strings.ToLower(rest)
	switch {
	case strings.HasPrefix(rest, "%"):
		num /= 100
	case strings.HasPrefix(rest, "/") || strings.HasPrefix(lower, "out of"):
		if strings.HasPrefix(rest, "/") {
			rest = rest[1:]
		} else {
			rest = rest[len("out of"):]
		}
		maxVal, _, ok := leadingNumber(strings.TrimSpace(rest))
		if !ok || maxVal <= 0 {
			return 0, false
		}
		num /= maxVal
	case num > 1:
		return 0, false
	}

	if num < 0 || num > 1 {
		return 0, false
	}
	return num, true
}

// leadingNumber parses the number at the start of s and returns it with the rest of s
func leadingNumber(s string) (float64, string, bool) {
	end := 0
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || s[end] == '.') {
		end++
	}
	if end == 0 {
		return 0, s, false
	}
	num, err := strconv.ParseFloat(s[:end], 64)
	if err != nil {
		return 0, s, false
	}
	return num, s[end:], true
}
