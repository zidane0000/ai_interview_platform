# AI Interview Platform

A full-stack AI-powered interview platform with Bring Your Own Key (BYOK) support. Conduct intelligent, conversational interviews using your own OpenAI, Gemini, or any OpenAI-compatible API. No vendor lock-in, no hidden costs.

## Key Features

**BYOK Architecture**
- Use your own AI provider API keys (OpenAI, Gemini, Groq, Perplexity, etc.)
- Support for custom OpenAI-compatible endpoints
- Zero platform AI costs - users pay providers directly
- Keys stored in browser LocalStorage; the backend forwards them per request and never stores them

**Interview Platform**
- Real-time AI conversational interviews
- Multiple interview types: General, Technical, Behavioral
- Detailed AI-powered evaluations with scoring
- Multi-language support: English and Traditional Chinese

**Developer Experience**
- Monorepo: Single repo, single deployment
- Mock AI mode: Develop and demo without API keys
- Production-ready: PaaS compatible (single binary deployment)
- Automated tests: Go unit and API tests, plus end-to-end tests against a running server

## Quick Start

### Prerequisites

- Go 1.26+
- Node.js 20+
- (Optional) PostgreSQL

### Local Development

**1. Clone and setup:**
```bash
git clone https://github.com/zidane0000/ai_interview_platform.git
cd ai_interview_platform
```

**2. Build the frontend once** (the Go binary embeds `frontend/dist`, so the backend does not compile without it):
```bash
cd frontend && npm ci && npm run build && cd ..
```

**3. Start backend:**
```bash
go run main.go
# Runs on http://localhost:8080
# Uses in-memory storage (no database needed)
# Defaults to mock AI (no API keys required)
```

**4. Start the frontend dev server (in another terminal):**
```bash
cd frontend
npm install
npm run dev
# Runs on http://localhost:5173
```

**5. Visit http://localhost:5173**
- First-time prompt will ask for API key or skip to demo mode
- Enter your OpenAI/Gemini key to use real AI
- Or click "Try Demo Mode" for mock AI responses

### Production Build

**Build as single binary:**
```bash
# Build frontend
cd frontend && npm install && npm run build

# Build backend (embeds frontend)
cd .. && go build -o app

# Run
./app
# Serves both frontend and API on :8080
```

## BYOK Configuration

### Supported Providers

- **OpenAI** - Default endpoint (api.openai.com/v1), default model `gpt-4.1-mini`
- **Google Gemini** - Default model `gemini-flash-latest` (Google's alias for the current Flash model)
- **Groq** - Fast inference (api.groq.com/openai/v1)
- **Perplexity** - Search-enhanced AI (api.perplexity.ai)
- **Any OpenAI-compatible API over https** - Together.ai, OpenRouter, etc.
- **Local models (Ollama, LM Studio)** - only when you run the server on your own machine; see [Using Custom Endpoints](#using-custom-endpoints)

Model names change often. You can set the model for each provider in Settings.

### How BYOK Works

1. **User enters API key** in Settings or first-time prompt
2. **Key stored in browser** (LocalStorage)
3. **Every AI request** sends the selected provider's key to this app's backend in an HTTPS header
4. **Backend creates ephemeral client** - forwards the key to the provider, then discards it
5. **User pays provider directly** - no markup, full cost control

**Privacy:** The backend does not store or log API keys. Error messages sent to the browser never include provider responses, and auth-error responses (which can echo part of a key) are not logged.

### Using Custom Endpoints

In Settings, configure:
- **API Key:** Your provider's key (format varies by provider)
- **Custom Base URL (optional):** e.g., `https://api.groq.com/openai/v1`
- **Model (optional):** e.g., `llama-3.1-8b-instant` on Groq. Most custom endpoints need this, because the default OpenAI model does not exist there.

Leave base URL empty for standard OpenAI.

**Network rules for custom base URLs:** The URL must use https and point to a public address. The server refuses private, loopback and link-local addresses, including hostnames that resolve to them. Without this rule, anyone could use the server to reach internal services (SSRF).

To use a local model such as Ollama (`http://localhost:11434/v1`), run the server on your own machine with `AI_ALLOW_PRIVATE_BASE_URL=true`. Do not enable it on a shared or public server.

## Tech Stack

**Backend:**
- Go 1.26+
- Chi Router (lightweight HTTP routing)
- GORM (PostgreSQL ORM)
- Hybrid storage: Memory (dev) or PostgreSQL (prod)

**Frontend:**
- React 19 with TypeScript
- Material-UI v7
- React Router v7
- Axios with retry logic
- i18next (internationalization)
- Vite (build tool)

**AI Integration:**
- OpenAI API (default model `gpt-4.1-mini`, configurable)
- Google Gemini API
- OpenAI-compatible endpoints
- Mock provider (development/demo)

## Project Structure

```
ai-interview-platform/
├── api/              # HTTP handlers and routing
├── ai/               # AI provider integrations
├── data/             # Database models and repositories
├── config/           # Configuration management
├── utils/            # Logging and utilities
├── e2e/              # End-to-end tests
├── frontend/         # React frontend application
│   ├── src/
│   │   ├── pages/       # Page components
│   │   ├── components/  # Shared UI components
│   │   ├── services/    # API client and mock
│   │   ├── theme/       # Material-UI theme
│   │   └── types/       # TypeScript definitions
│   └── package.json
├── main.go           # Application entry point
├── go.mod            # Go dependencies
└── README.md
```

## Environment Configuration

**All environment variables are optional.** The app runs with sensible defaults.

| Variable | Default | Description |
|----------|---------|-------------|
| `PORT` | `8080` | HTTP server port |
| `DATABASE_URL` | *(none)* | PostgreSQL connection (uses memory if not set) |
| `SHUTDOWN_TIMEOUT` | `30s` | Graceful shutdown timeout |
| `AI_ALLOW_PRIVATE_BASE_URL` | `false` | Let users' custom base URLs reach private and loopback addresses (e.g. local Ollama). Only for a server on your own machine. Must be `true` or `false`. |

**Note:** With BYOK, you don't configure AI provider keys on the server. Users provide their own keys via the UI.

**Frontend environment variables:**
- Automatically configured for monorepo deployment
- See `frontend/.env.development`, `frontend/.env.production` for reference

## API Endpoints

All API routes are prefixed with `/api`:

- `POST /api/interviews` - Create interview
- `GET /api/interviews` - List interviews (with pagination, filtering, sorting)
- `GET /api/interviews/:id` - Get interview details
- `POST /api/interviews/:id/chat/start` - Start AI chat session
- `POST /api/chat/:sessionId/message` - Send message to AI
- `GET /api/chat/:sessionId` - Get chat session
- `POST /api/chat/:sessionId/end` - End session and get evaluation
- `POST /api/evaluation` - Submit traditional evaluation
- `GET /api/evaluation/:id` - Get evaluation results
- `GET /health` - Health check

## Deployment

### PaaS Platforms

The app works with any platform that supports Go + Node.js builds (Render, Fly.io, etc.):

**General deployment steps:**
1. Push code to GitHub
2. Connect your PaaS platform to the repository
3. Configure build and start commands (see below)
4. (Optional) Add PostgreSQL database
5. Deploy

**Build command:**
```bash
cd frontend && npm ci && npm run build && cd .. && go build -o app
```

**Start command:**
```bash
./app
```

**Requirements:**
- Go 1.26+ runtime
- Node.js 20+ for build step
- HTTPS enabled (for secure API key transmission)

**No environment variables required** - BYOK handles AI keys, memory storage works out of the box.

**Optional PostgreSQL:**
Most PaaS platforms provide managed PostgreSQL. Set `DATABASE_URL` environment variable to enable persistent storage.

## Testing

**Backend tests:**
```bash
# Unit and API tests (no server needed)
go test -race ./api/... ./data/... ./ai/... ./config/... ./utils/...

# E2E tests: start the server first (go run main.go), then run
go test ./e2e/...
```

**Frontend:**
```bash
cd frontend

# Build test
npm run build

# Lint
npm run lint

# Mock mode test
npm run mock
```

## Development

### Running with Mock AI (No API Keys)

Default mode - no configuration needed:
```bash
go run main.go              # Backend with mock AI
cd frontend && npm run dev  # Frontend
```

All AI responses will be mock/canned responses. Perfect for development and testing.

### Running with Your Own Keys

- Visit the Settings page
- Choose a provider and enter your OpenAI or Gemini API key (and optionally a model)
- Keys are stored in your browser only

The server has no AI keys of its own. Without a key in Settings, it uses the mock AI.

### Database Options

**Memory (Default):**
```bash
go run main.go
# Uses in-memory storage, data resets on restart
```

**PostgreSQL:**
```bash
export DATABASE_URL=postgres://user:password@localhost:5432/ai_interview
go run main.go
# Persistent storage, auto-migrates schema
```

## Architecture Highlights

**BYOK-First Design:**
- No shared AI client
- Ephemeral clients created per-request from user-provided keys
- Falls back to mock if no keys provided
- Backend never stores user API keys

**Hybrid Storage:**
- Adapter pattern switches between Memory and PostgreSQL
- Auto-detects based on DATABASE_URL
- Zero-config development, database-backed production

**Monorepo Deployment:**
- Frontend embedded in Go binary via `//go:embed`
- Single artifact deployment
- Frontend at `/`, API at `/api`

## Security

**API Key Handling:**
- User keys stored in browser LocalStorage only
- Transmitted via HTTPS headers (encrypted)
- Backend creates ephemeral clients (never persisted)
- No server-side key storage, logging, or caching

**CORS:**
- Localhost origins allowed for development
- Configure allowed origins for production

**Timeouts:**
- Read/Write/Idle timeouts configured
- Graceful shutdown with cleanup

## Browser Support

- Chrome 90+
- Firefox 88+
- Safari 14+
- Edge 90+

## License

MIT License - see LICENSE file for details

## Contributing

This is a personal MVP project. Bug reports and suggestions welcome via GitHub Issues.

---

**Built with Go, React, TypeScript, and AI**
