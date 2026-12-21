// API Key storage helpers for BYOK (Bring Your Own Key) pattern.
// Keys are stored in browser LocalStorage. With each AI request, the selected
// provider's key is sent to this app's backend, which forwards it to the provider
// and does not store it.

const OPENAI_KEY_STORAGE = 'ai_interview_openai_key';
const GEMINI_KEY_STORAGE = 'ai_interview_gemini_key';
const OPENAI_BASE_URL_STORAGE = 'ai_interview_openai_base_url';
const SELECTED_PROVIDER_STORAGE = 'ai_interview_selected_provider';
// One model per provider: an OpenAI model name means nothing to Gemini
const modelStorageKey = (provider: 'openai' | 'gemini') => `ai_interview_model_${provider}`;

export type AIProvider = 'openai' | 'gemini' | 'mock';

// OpenAI key management
export const getOpenAIKey = (): string | null => {
  return localStorage.getItem(OPENAI_KEY_STORAGE);
};

export const setOpenAIKey = (key: string): void => {
  localStorage.setItem(OPENAI_KEY_STORAGE, key);
};

export const clearOpenAIKey = (): void => {
  localStorage.removeItem(OPENAI_KEY_STORAGE);
};

// OpenAI custom base URL management (for OpenAI-compatible providers)
export const getOpenAIBaseURL = (): string | null => {
  return localStorage.getItem(OPENAI_BASE_URL_STORAGE);
};

export const setOpenAIBaseURL = (url: string): void => {
  localStorage.setItem(OPENAI_BASE_URL_STORAGE, url);
};

export const clearOpenAIBaseURL = (): void => {
  localStorage.removeItem(OPENAI_BASE_URL_STORAGE);
};

// Model override (optional). Empty means the backend default for the provider.
export const getModel = (provider: 'openai' | 'gemini'): string | null => {
  return localStorage.getItem(modelStorageKey(provider));
};

export const setModel = (provider: 'openai' | 'gemini', model: string): void => {
  const trimmed = model.trim();
  if (trimmed) {
    localStorage.setItem(modelStorageKey(provider), trimmed);
  } else {
    localStorage.removeItem(modelStorageKey(provider));
  }
};

// Gemini key management
export const getGeminiKey = (): string | null => {
  return localStorage.getItem(GEMINI_KEY_STORAGE);
};

export const setGeminiKey = (key: string): void => {
  localStorage.setItem(GEMINI_KEY_STORAGE, key);
};

export const clearGeminiKey = (): void => {
  localStorage.removeItem(GEMINI_KEY_STORAGE);
};

// Provider selection
export const getSelectedProvider = (): AIProvider => {
  const provider = localStorage.getItem(SELECTED_PROVIDER_STORAGE);
  if (provider === 'openai' || provider === 'gemini') {
    return provider;
  }
  return 'mock'; // Default to mock
};

export const setSelectedProvider = (provider: AIProvider): void => {
  localStorage.setItem(SELECTED_PROVIDER_STORAGE, provider);
};

// Check if user has any keys configured
export const hasAnyKeys = (): boolean => {
  return getOpenAIKey() !== null || getGeminiKey() !== null;
};

// Clear all keys
export const clearAllKeys = (): void => {
  clearOpenAIKey();
  clearGeminiKey();
  clearOpenAIBaseURL();
  localStorage.removeItem(modelStorageKey('openai'));
  localStorage.removeItem(modelStorageKey('gemini'));
  localStorage.removeItem(SELECTED_PROVIDER_STORAGE);
};

// Headers for AI requests: only the selected provider's key (and its settings).
// Sending every stored key made the backend use the OpenAI key even after the user
// switched to Gemini or to mock mode.
export const getAIRequestHeaders = (): Record<string, string> => {
  const headers: Record<string, string> = {};
  const provider = getSelectedProvider();
  if (provider === 'mock') {
    return headers; // mock mode: no key, no model
  }
  const model = getModel(provider);

  if (provider === 'openai') {
    const key = getOpenAIKey();
    if (!key) return headers;
    headers['X-OpenAI-Key'] = key;
    const baseURL = getOpenAIBaseURL();
    if (baseURL) headers['X-OpenAI-Base-URL'] = baseURL;
  } else if (provider === 'gemini') {
    const key = getGeminiKey();
    if (!key) return headers;
    headers['X-Gemini-Key'] = key;
  }

  if (model) headers['X-AI-Model'] = model;
  return headers;
};

// Get active key based on selected provider
export const getActiveKey = (): string | null => {
  const provider = getSelectedProvider();
  if (provider === 'openai') {
    return getOpenAIKey();
  } else if (provider === 'gemini') {
    return getGeminiKey();
  }
  return null;
};

// Validate key format
// For standard OpenAI, check for sk- prefix
// For custom endpoints, accept any non-empty key (JWT, Bearer, etc.)
export const validateOpenAIKey = (key: string, customBaseURL?: string): boolean => {
  if (!key || key.length === 0) {
    return false;
  }

  // If using custom base URL, accept any non-empty key format
  // (Together.ai, Groq, custom endpoints often use JWT or different formats)
  if (customBaseURL && customBaseURL.trim() !== '') {
    return key.length > 10;
  }

  // For standard OpenAI, require sk- prefix
  return key.startsWith('sk-') && key.length > 20;
};

export const validateGeminiKey = (key: string): boolean => {
  return key.length > 10; // Gemini keys don't have specific prefix
};
