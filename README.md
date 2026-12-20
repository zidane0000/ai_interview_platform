# AI Interview Platform

A full-stack AI-powered interview platform with Bring Your Own Key (BYOK) support. Conduct intelligent, conversational interviews using your own OpenAI, Gemini, or any OpenAI-compatible API. No vendor lock-in, no hidden costs.

## Key Features

**BYOK Architecture**
- Use your own AI provider API keys (OpenAI, Gemini, Groq, Perplexity, etc.)
- Support for custom OpenAI-compatible endpoints
- Zero platform AI costs - users pay providers directly
- Secure: Keys stored in browser LocalStorage only, never on servers

**Interview Platform**
- Real-time AI conversational interviews
- Multiple interview types: General, Technical, Behavioral
- Detailed AI-powered evaluations with scoring
- Multi-language support: English and Traditional Chinese

**Developer Experience**
- Monorepo: Single repo, single deployment
- Mock AI mode: Develop and demo without API keys
- Production-ready: PaaS compatible (single binary deployment)
- Comprehensive test coverage

## Quick Start

### Prerequisites

- Go 1.23+
- Node.js 20+
- (Optional) PostgreSQL

### Local Development

**1. Clone and setup:**
```bash
git clone https://github.com/YOUR_USERNAME/ai-interview-platform.git
cd ai-interview-platform
```

**2. Start backend:**
```bash
go run main.go
# Runs on http://localhost:8080
# Uses in-memory storage (no database needed)
# Defaults to mock AI (no API keys required)
```

**3. Start frontend (in another terminal):**
```bash
cd frontend
npm install
npm run dev
# Runs on http://localhost:5173
```

**4. Visit http://localhost:5173**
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

## Self-Hosting with Your Own Model

This project does not ship with a hosted model. Whoever deploys it chooses the model and pays for it, or runs one locally for free.

1. Copy `.env.example` to `.env`.
2. Set `AI_PROVIDER` and `AI_MODEL`, plus a key or base URL.
3. Start the server. Every visitor now uses this model, and the key never leaves the server.

**Free, fully local with Ollama:**
```bash
ollama pull llama3.1
AI_PROVIDER=openai OPENAI_BASE_URL=http://localhost:11434/v1 AI_MODEL=llama3.1 go run main.go
```

`AI_PROVIDER=openai` works with any OpenAI-compatible API: OpenAI, OpenRouter, Groq, vLLM, LM Studio and Ollama. `OPENAI_API_KEY` is optional when `OPENAI_BASE_URL` points to a keyless server.

When a server-side model is set, the first-visit API key prompt is skipped. The frontend reads the mode from `GET /api/ai/config`. That endpoint returns the provider and model name, but never keys or the base URL. AI errors sent to the browser are generic; details stay in the server log.

**Which model a request uses:**
1. A key the visitor saved in Settings (BYOK), unless `AI_ALLOW_CLIENT_KEYS=false`
2. The server-side model (`AI_PROVIDER` / `AI_MODEL`)
3. Mock AI

## BYOK Configuration

### Supported Providers

- **OpenAI** - Default (api.openai.com/v1)
- **Google Gemini** - Google's AI
- **Groq** - Fast inference (api.groq.com/openai/v1)
- **Perplexity** - Search-enhanced AI (api.perplexity.ai)
- **Any OpenAI-compatible API** - Together.ai, local Ollama, etc.

### How BYOK Works

1. **User enters API key** in Settings or first-time prompt
2. **Key stored in browser** (LocalStorage) - the server never stores it
3. **Every AI request** sends the key to this app's server in an HTTPS header; the server forwards it to the provider
4. **Backend creates ephemeral client** - used once, discarded immediately
5. **User pays provider directly** - no markup, full cost control

**Privacy guarantee:** Backend never logs, stores, or persists user API keys.

### Using Custom Endpoints

In Settings, configure:
- **API Key:** Your provider's key (format varies by provider)
- **Custom Base URL (optional):** e.g., `https://api.groq.com/openai/v1`

Leave base URL empty for standard OpenAI.

**The custom base URL is off by default.** A visitor-chosen URL lets anyone make the server send requests to any host, including private network addresses (SSRF). The server rejects requests that carry one unless the deployer sets `AI_ALLOW_CLIENT_BASE_URL=true`. Enable it only on a trusted network. For a public deployment, set the endpoint on the server with `OPENAI_BASE_URL` instead.

## Tech Stack

**Backend:**
- Go 1.23+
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
- OpenAI API (GPT-4, GPT-3.5)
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
| `AI_PROVIDER` | *(none)* | Server-side model: `openai` (any OpenAI-compatible API) or `gemini`. `mock` is the same as unset; to force mock AI for everyone, also set `AI_ALLOW_CLIENT_KEYS=false` |
| `AI_MODEL` | *(none)* | Model name; required when `AI_PROVIDER` is `openai` or `gemini` |
| `OPENAI_API_KEY` | *(none)* | Key for `AI_PROVIDER=openai`; optional for keyless servers such as Ollama |
| `OPENAI_BASE_URL` | `https://api.openai.com/v1` | OpenAI-compatible endpoint for the server-side model |
| `GEMINI_API_KEY` | *(none)* | Key for `AI_PROVIDER=gemini` |
| `AI_REQUEST_TIMEOUT` | `60s` | Timeout for one AI call, with a unit (e.g. `90s`, `5m`). The server write timeout and the browser wait time are this + 30s |
| `AI_ALLOW_CLIENT_KEYS` | `true` | Use keys that visitors save in the browser (BYOK). Must be `true` or `false` |
| `AI_ALLOW_CLIENT_BASE_URL` | `false` | Accept a visitor-chosen base URL. Enabling it allows SSRF; see above |

See `.env.example` for complete examples. Invalid AI settings stop the server at startup with an error that names the variable.

**Note:** Without `AI_PROVIDER`, the server has no model of its own. Visitors use their own keys via the UI, or mock AI.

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
- `GET /api/ai/config` - AI mode for the frontend (server-side model or BYOK; no secrets)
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
- Go 1.23+ runtime
- Node.js 20+ for build step
- HTTPS enabled (for secure API key transmission)

**No environment variables required** - BYOK handles AI keys, memory storage works out of the box.

**Optional PostgreSQL:**
Most PaaS platforms provide managed PostgreSQL. Set `DATABASE_URL` environment variable to enable persistent storage.

## Testing

**Backend tests:**
```bash
# All tests
go test ./...

# Unit tests only
go test ./api ./data ./ai ./config ./utils

# E2E tests (requires running server)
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

**Option 1: Via UI (Recommended)**
- Visit Settings page
- Enter your OpenAI/Gemini API key
- Keys stored in your browser only

**Option 2: Server-side model**
```bash
export AI_PROVIDER=openai
export OPENAI_API_KEY=sk-your-key-here
export AI_MODEL=gpt-4o-mini
go run main.go
```

Note: UI-provided keys (BYOK) take precedence over the server-side model. See [Self-Hosting with Your Own Model](#self-hosting-with-your-own-model).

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
- Server-side keys (`OPENAI_API_KEY`, `GEMINI_API_KEY`) stay on the server and are never sent to the browser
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
