import { useEffect, useState } from 'react';
import axios from 'axios';
import type { AIServerConfig } from '../types';

// Own axios call (not the shared client in api.ts) so api.ts can import this module without a cycle
const API_BASE_URL = import.meta.env.VITE_API_BASE_URL || '/api';
const USE_MOCK_DATA = import.meta.env.VITE_USE_MOCK_DATA === 'true';

// Fallback when the backend is unreachable or older: behave like plain BYOK
const BYOK_ONLY: AIServerConfig = {
  server_configured: false,
  allow_client_keys: true,
  allow_client_base_url: false,
  request_timeout_seconds: 0, // unknown
};

// Browser wait time when the server timeout is unknown (config fetch failed); errs on the long side
const UNKNOWN_SERVER_TIMEOUT_MS = 300000;

// Extra time on top of the server AI timeout, so the server responds (or times out) first
const AI_TIMEOUT_MARGIN_MS = 30000;

let cached: Promise<AIServerConfig> | null = null;

// fetchAIServerConfig asks the backend how it picks an AI model. The result is cached per page load.
export function fetchAIServerConfig(): Promise<AIServerConfig> {
  if (USE_MOCK_DATA) {
    return Promise.resolve(BYOK_ONLY);
  }
  if (!cached) {
    cached = axios
      .get<AIServerConfig>(`${API_BASE_URL}/ai/config`, { timeout: 10000 })
      .then((res) => res.data)
      .catch(() => {
        cached = null; // allow a retry on the next call
        return BYOK_ONLY;
      });
  }
  return cached;
}

// useAIServerConfig returns the server AI config, or null while loading
export function useAIServerConfig(): AIServerConfig | null {
  const [config, setConfig] = useState<AIServerConfig | null>(null);
  useEffect(() => {
    let active = true;
    fetchAIServerConfig().then((c) => {
      if (active) setConfig(c);
    });
    return () => {
      active = false;
    };
  }, []);
  return config;
}

// aiRequestTimeoutMs returns how long the browser should wait for an AI call
export async function aiRequestTimeoutMs(): Promise<number> {
  const cfg = await fetchAIServerConfig();
  if (!(cfg.request_timeout_seconds > 0)) {
    return UNKNOWN_SERVER_TIMEOUT_MS;
  }
  return cfg.request_timeout_seconds * 1000 + AI_TIMEOUT_MARGIN_MS;
}
