import React, { createContext, useCallback, useContext, useEffect, useState } from 'react';
import { api, AuthUser, GUEST_ID_STORAGE_KEY } from '../api/client';
import { invalidateSWRCache } from '../utils/swrCache';

interface AuthContextValue {
  user: AuthUser | null;
  isAdmin: boolean;
  isGuest: boolean;
  loading: boolean;
  login: (username: string, password: string, mergeGuest?: boolean) => Promise<AuthUser>;
  register: (username: string, password: string) => Promise<AuthUser>;
  logout: () => Promise<AuthUser>;
  refresh: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

function syncGuestId(user: AuthUser | null): void {
  try {
    if (user?.is_guest && user.id) {
      window.localStorage.setItem(GUEST_ID_STORAGE_KEY, user.id);
    } else if (user && !user.is_guest) {
      window.localStorage.removeItem(GUEST_ID_STORAGE_KEY);
    }
  } catch {
    // Ignore storage quota or private-mode errors
  }
}

export const AuthProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [user, setUser] = useState<AuthUser | null>(null);
  const [loading, setLoading] = useState(true);

  const refresh = useCallback(async () => {
    try {
      const res = await api.authMe();
      setUser(res.user);
      syncGuestId(res.user);
    } catch {
      // Leave current state intact on transient network failure
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const login = useCallback(async (username: string, password: string, mergeGuest = true) => {
    const res = await api.authLogin(username, password, mergeGuest);
    setUser(res.user);
    syncGuestId(res.user);
    invalidateSWRCache();
    return res.user;
  }, []);

  const register = useCallback(async (username: string, password: string) => {
    const res = await api.authRegister(username, password);
    setUser(res.user);
    syncGuestId(res.user);
    invalidateSWRCache();
    return res.user;
  }, []);

  const logout = useCallback(async () => {
    const res = await api.authLogout();
    setUser(res.user);
    syncGuestId(res.user);
    invalidateSWRCache();
    return res.user;
  }, []);

  const isAdmin = user?.role === 'admin';
  const isGuest = Boolean(user?.is_guest || user?.role === 'guest');

  return (
    <AuthContext.Provider
      value={{
        user,
        isAdmin,
        isGuest,
        loading,
        login,
        register,
        logout,
        refresh,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
};

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used inside AuthProvider');
  return ctx;
}
