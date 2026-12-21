"use client";

import { useEffect, useState } from "react";

import { api } from "@/lib/api";
import type { CurrentUser } from "@/lib/auth";
import { MOCK } from "@/lib/mock/enabled";

const FALLBACK: CurrentUser = { id: "1", name: "ARTEX", username: "artex", email: "", avatar: "", role: "operator" };

// useCurrentUser reads the signed-in user from GET /api/me: the session is an
// HttpOnly cookie, so the console cannot read the user name from the token.
// It shows the fallback until the answer arrives, and keeps it on an error.
export function useCurrentUser(): CurrentUser {
  const [user, setUser] = useState<CurrentUser>(FALLBACK);

  useEffect(() => {
    if (MOCK) return;
    let live = true;
    api
      .me()
      .then((me) => {
        if (live && me?.username) setUser({ ...FALLBACK, id: String(me.id), name: me.username, username: me.username });
      })
      .catch(() => {
        // A 401 already signed out (apiFetch); anything else keeps the fallback.
      });
    return () => {
      live = false;
    };
  }, []);

  return user;
}
