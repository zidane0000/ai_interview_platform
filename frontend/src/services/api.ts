import axios from 'axios';
import type {
  Interview,
  CreateInterviewRequest,
  SubmitEvaluationRequest,
  Evaluation,
  ListInterviewsResponse,
  ChatInterviewSession,
  SendMessageRequest,
  SendMessageResponse,
  StartChatSessionRequest,
} from '../types';
import { mockApi } from './mockApi';
import { logger } from '../utils/logger';
import { retryApiCall } from './retryService';
import { getAIRequestHeaders } from '../utils/apiKeyStorage';

const API_BASE_URL = import.meta.env.VITE_API_BASE_URL || '/api';
const USE_MOCK_DATA = import.meta.env.VITE_USE_MOCK_DATA === 'true';

const api = axios.create({
  baseURL: API_BASE_URL,
  headers: {
    'Content-Type': 'application/json',
  },
  timeout: 10000, // 10 seconds timeout for plain data calls
});

// AI calls can take much longer. Keep this above the backend AI timeout (60s) so the
// backend answers first; the server write timeout is 90s.
const AI_TIMEOUT_MS = 95000;

// Request interceptor - debug logging only. BYOK headers are added per AI call
// (see aiRequestConfig), so keys are not sent with plain data requests.
api.interceptors.request.use(
  (config) => {
    logger.apiDebug(config.url || 'unknown', config.method?.toUpperCase() || 'UNKNOWN');
    return config;
  },
  (error) => {
    return Promise.reject(error);
  }
);

// Request options for calls that reach the AI provider: the selected provider's
// key headers and a timeout long enough for the model
const aiRequestConfig = () => ({ timeout: AI_TIMEOUT_MS, headers: getAIRequestHeaders() });

// Response interceptor with enhanced error handling
api.interceptors.response.use(
  (response) => {
    return response;
  },
  (error) => {
    logger.error('API Error', {
      component: 'API',
      data: {
        url: error.config?.url,
        method: error.config?.method,
        status: error.response?.status,
        message: error.message,
      }
    });
    
    return Promise.reject(error);
  }
);

// Real API functions.
// Only reads (GET) are retried automatically. POST requests are not idempotent:
// a retry after a timeout or a 5xx could create a second interview, session or
// message, and repeat a paid AI call.
const realApi = {
  createInterview: async (data: CreateInterviewRequest): Promise<Interview> => {
    const response = await api.post<Interview>('/interviews', data);
    return response.data;
  },

  // Get all interviews with optional query parameters for pagination, filtering, and sorting
  getInterviews: async (params?: {
    limit?: number;
    offset?: number;
    page?: number;
    candidate_name?: string;
    status?: string;
    date_from?: string;
    date_to?: string;
    sort_by?: 'date' | 'name' | 'status';
    sort_order?: 'asc' | 'desc';
  }): Promise<ListInterviewsResponse> => {
    return retryApiCall(
      async () => {
        const response = await api.get<ListInterviewsResponse>('/interviews', { params });
        return response.data;
      },
      '/interviews',
      'GET'
    );
  },

  // Get specific interview
  getInterview: async (id: string): Promise<Interview> => {
    const response = await api.get<Interview>(`/interviews/${id}`);
    return response.data;
  },

  // Submit evaluation (AI call)
  submitEvaluation: async (data: SubmitEvaluationRequest): Promise<Evaluation> => {
    const response = await api.post<Evaluation>('/evaluation', data, aiRequestConfig());
    return response.data;
  },

  // Get evaluation results
  getEvaluation: async (id: string): Promise<Evaluation> => {
    const response = await api.get<Evaluation>(`/evaluation/${id}`);
    return response.data;
  },

  // Chat-based interview functions (AI calls)
  startChatSession: async (interviewId: string, options?: StartChatSessionRequest): Promise<ChatInterviewSession> => {
    const response = await api.post<ChatInterviewSession>(`/interviews/${interviewId}/chat/start`, options || {}, aiRequestConfig());
    return response.data;
  },

  sendMessage: async (sessionId: string, data: SendMessageRequest): Promise<SendMessageResponse> => {
    const response = await api.post<SendMessageResponse>(`/chat/${sessionId}/message`, data, aiRequestConfig());
    return response.data;
  },

  getChatSession: async (sessionId: string): Promise<ChatInterviewSession> => {
    const response = await api.get<ChatInterviewSession>(`/chat/${sessionId}`);
    return response.data;
  },

  endChatSession: async (sessionId: string): Promise<Evaluation> => {
    // Safe to repeat: the backend returns the same evaluation for a session
    const response = await api.post<Evaluation>(`/chat/${sessionId}/end`, undefined, aiRequestConfig());
    return response.data;
  },
};

// Export the appropriate API based on environment
export const interviewApi = USE_MOCK_DATA ? mockApi : realApi;

export default api;
