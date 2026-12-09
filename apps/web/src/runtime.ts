export type RuntimeConfig = {
  apiBaseURL?: string;
  authMode?: "dev" | "oidc";
  oidcIssuer?: string;
  oidcClientID?: string;
};

export function runtimeConfig(): RuntimeConfig {
  const value = (window as Window & { __KUPILOT_CONFIG__?: RuntimeConfig })
    .__KUPILOT_CONFIG__;
  return value || {};
}
