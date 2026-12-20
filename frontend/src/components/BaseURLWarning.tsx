import { Alert, Button, Container } from '@mui/material';
import { Link, useLocation } from 'react-router-dom';
import { getOpenAIBaseURL, getOpenAIKey } from '../utils/apiKeyStorage';
import { useAIServerConfig } from '../services/aiConfig';

// BaseURLWarning tells users with a saved custom base URL that this server rejects it.
// Without it, every AI call fails with a generic 400 and no hint about the cause.
function BaseURLWarning() {
  useLocation(); // re-check localStorage on every navigation, e.g. after clearing it in Settings
  const serverConfig = useAIServerConfig();

  // The server rejects a base URL only when it honors client keys, refuses client base URLs,
  // and the request carries an OpenAI key together with the URL
  const rejected =
    serverConfig !== null &&
    serverConfig.allow_client_keys &&
    !serverConfig.allow_client_base_url &&
    !!getOpenAIBaseURL() &&
    !!getOpenAIKey();
  if (!rejected) {
    return null;
  }

  return (
    <Container maxWidth="lg" sx={{ mt: 2 }}>
      <Alert
        severity="warning"
        action={
          <Button component={Link} to="/settings" color="inherit" size="small">
            Settings
          </Button>
        }
      >
        This server does not accept the custom API base URL saved in your browser, so AI requests will fail.
        Clear the base URL in Settings.
      </Alert>
    </Container>
  );
}

export default BaseURLWarning;
