import { createContext, useContext, useState } from 'react'
import { clearSession, getSession, setSession } from './api'

const AuthCtx = createContext(null)

export function AuthProvider({ children }) {
  const [session, setSess] = useState(getSession())
  const login = (data) => { setSession(data); setSess(data) }
  const logout = () => { clearSession(); setSess(null) }
  const refreshSession = (patch) => {
    const next = { ...(getSession() || session), ...patch }
    setSession(next)
    setSess(next)
  }
  return <AuthCtx.Provider value={{ session, login, logout, refreshSession }}>{children}</AuthCtx.Provider>
}

export function useAuth() { return useContext(AuthCtx) }
