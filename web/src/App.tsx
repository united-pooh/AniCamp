import { BrowserRouter, Navigate, Outlet, Route, Routes } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AppShell } from './components/AppShell'
import { ToastProvider } from './components/Toast'
import { useAuth } from './lib/auth'
import { HomePage } from './pages/HomePage'
import { FFmpegSettingsPage } from './pages/FFmpegSettingsPage'
import { LibraryPage } from './pages/LibraryPage'
import { LoginPage } from './pages/LoginPage'
import { PendingPage } from './pages/PendingPage'
import { PlayPage } from './pages/PlayPage'
import { SeriesListPage } from './pages/SeriesListPage'
import { SeriesPage } from './pages/SeriesPage'
import { SettingsPage } from './pages/SettingsPage'
import { SetupPage } from './pages/SetupPage'
import { TasksPage } from './pages/TasksPage'
import { WorkPage } from './pages/WorkPage'

const qc = new QueryClient({
  defaultOptions: {
    queries: { retry: 1, refetchOnWindowFocus: false },
  },
})

function RequireAuth() {
  const { isLoading, setupRequired, user } = useAuth()
  if (isLoading) {
    return (
      <div className="boot">
        <span className="boot__mark" aria-hidden />
        <p className="dim">正在进入营地…</p>
      </div>
    )
  }
  if (setupRequired) return <Navigate to="/setup" replace />
  if (!user) return <Navigate to="/login" replace />
  return <Outlet />
}

function GuestOnly({ children }: { children: React.ReactNode }) {
  const { isLoading, setupRequired, user } = useAuth()
  if (isLoading) return null
  if (setupRequired) return <Navigate to="/setup" replace />
  if (user) return <Navigate to="/" replace />
  return <>{children}</>
}

function SetupOnly({ children }: { children: React.ReactNode }) {
  const { isLoading, setupRequired } = useAuth()
  if (isLoading) return null
  if (!setupRequired) return <Navigate to="/" replace />
  return <>{children}</>
}

export default function App() {
  return (
    <QueryClientProvider client={qc}>
      <ToastProvider>
        <BrowserRouter>
          <Routes>
            <Route
              path="/setup"
              element={
                <SetupOnly>
                  <SetupPage />
                </SetupOnly>
              }
            />
            <Route
              path="/login"
              element={
                <GuestOnly>
                  <LoginPage />
                </GuestOnly>
              }
            />
            <Route element={<RequireAuth />}>
              <Route element={<AppShell />}>
                <Route index element={<HomePage />} />
                <Route path="/library" element={<LibraryPage />} />
                <Route path="/series" element={<SeriesListPage />} />
                <Route path="/series/:id" element={<SeriesPage />} />
                <Route path="/works/:id" element={<WorkPage />} />
                <Route path="/tasks" element={<TasksPage />} />
                <Route path="/pending" element={<PendingPage />} />
                <Route path="/settings" element={<SettingsPage />} />
                <Route path="/settings/ffmpeg" element={<FFmpegSettingsPage />} />
              </Route>
              {/* 播放页全屏，不套侧栏 */}
              <Route path="/play/:fileId" element={<PlayPage />} />
            </Route>
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </BrowserRouter>
      </ToastProvider>
    </QueryClientProvider>
  )
}
