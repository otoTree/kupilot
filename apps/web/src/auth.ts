import { UserManager, WebStorageStateStore } from "oidc-client-ts";
import { runtimeConfig } from "./runtime";

const runtime = runtimeConfig();
export const authMode =
  runtime.authMode || import.meta.env.VITE_AUTH_MODE || "dev";

const manager = new UserManager({
  authority:
    runtime.oidcIssuer ||
    import.meta.env.VITE_OIDC_ISSUER ||
    "http://127.0.0.1:18081/dex",
  client_id:
    runtime.oidcClientID ||
    import.meta.env.VITE_OIDC_CLIENT_ID ||
    "kupilot-web",
  redirect_uri: `${window.location.origin}/callback`,
  post_logout_redirect_uri: window.location.origin,
  response_type: "code",
  scope: "openid profile email",
  userStore: new WebStorageStateStore({ store: window.sessionStorage }),
});

export async function initializeAuth() {
  if (authMode === "dev") return "";
  if (window.location.pathname === "/callback") {
    const user = await manager.signinRedirectCallback();
    window.history.replaceState({}, "", "/");
    return user.access_token;
  }
  return (await manager.getUser())?.access_token || "";
}

export function login() {
  return manager.signinRedirect();
}

export function logout() {
  return manager.signoutRedirect();
}
