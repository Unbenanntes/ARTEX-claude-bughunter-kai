// The session lives in an HttpOnly cookie the server sets at login (and at
// first-time setup); no script in the console can read it, and the console
// sends no Authorization header. Next to it the server sets artex_token=1, a
// non-secret marker with the same lifetime that the route guards read
// (src/proxy.ts, the (main) layout). Logout clears both on the server; a 401
// clears the marker here.
const MARKER = "artex_token";
// Releases before the cookie session kept the bearer token in localStorage
// under this key. It is removed on load (takeLegacyToken).
const LEGACY_TOKEN_KEY = "artex_token";

export interface CurrentUser {
  id: string;
  name: string;
  username: string;
  email: string;
  avatar: string;
  role: string;
}

// clearMarker expires the login marker with the attributes the server sets it
// with (Path=/, SameSite=Lax, Secure over HTTPS).
function clearMarker(): void {
  const secure = window.location.protocol === "https:" ? "; Secure" : "";
  document.cookie = `${MARKER}=; path=/; max-age=0; SameSite=Lax${secure}`;
}

// takeLegacyToken removes a bearer token an older release left in
// localStorage and returns it, so the caller can revoke its session. A script
// running in the console could read it there, so it must not stay.
export function takeLegacyToken(): string | null {
  if (typeof window === "undefined") return null;
  try {
    const token = localStorage.getItem(LEGACY_TOKEN_KEY);
    if (token !== null) localStorage.removeItem(LEGACY_TOKEN_KEY);
    return token;
  } catch {
    return null;
  }
}

// clearSession ends the session after the API answered 401: it drops the
// login marker and sends the browser to /login. The HttpOnly session cookie
// is already invalid on the server.
export function clearSession(): void {
  if (typeof window === "undefined") return;
  takeLegacyToken();
  clearMarker();
  window.location.href = "/login";
}

export const auth = {
  // isSignedIn reports whether the login marker is set. It says nothing
  // about whether the session is still valid; the first API call that gets a
  // 401 clears it (clearSession).
  isSignedIn(): boolean {
    if (typeof window === "undefined") return false;
    // Mock demo: no real login; the route guard allows going straight into the main UI.
    if (process.env.NEXT_PUBLIC_MOCK === "1") return true;
    return document.cookie.split(";").some((c) => c.trim() === `${MARKER}=1`);
  },

  clearMarker(): void {
    if (typeof window === "undefined") return;
    clearMarker();
  },
};
