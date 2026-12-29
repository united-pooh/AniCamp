import { BrowserRouter, Navigate, Outlet, Route, Routes } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from './api/client'
import { AppShell } from './components/AppShell'
import { PageBoundary } from './components/PageBoundary'
import { PageStage } from './components/PageStage'
import { ToastProvider } from './components/Toast'
import { useAuth } from './lib/auth'
import { meQuery, preloadPage } from './lib/pageQueries'
import { HomePage } from './pages/HomePage'
import { LibraryPage } from './pages/LibraryPage'
import { LoginPage } from './pages/LoginPage'
import { PendingPage } from './pages/PendingPage'
import { PersonPage } from './pages/PersonPage'
import { play } from './pages/play'
import { SeriesPage } from './pages/SeriesPage'
import { AccountsPage } from './pages/settings/AccountsPage'
import { AssistantPage } from './pages/settings/AssistantPage'
import { EpisodePage } from './pages/EpisodePage'
import { LogsPage } from './pages/LogsPage'
import { FFmpegPage } from './pages/settings/FFmpegPage'
import { MaintenancePage } from './pages/settings/MaintenancePage'
import { McpPage } from './pages/settings/McpPage'
import { NetworkPage } from './pages/settings/NetworkPage'
import { PlaybackPage } from './pages/settings/PlaybackPage'
import { SettingsLayout } from './pages/settings/SettingsLayout'
import { SourcesPage } from './pages/settings/SourcesPage'
import { StoragePage } from './pages/settings/StoragePage'
import { SetupPage } from './pages/SetupPage'
import { TasksPage } from './pages/TasksPage'
import { WorkPage } from './pages/WorkPage'

const qc = new QueryClient({
  defaultOptions: {
    queries: {
      // 连不上才再试一次；没登录、不存在这类明确的拒绝，再试也一样，还会让刚登录的首页白等
      retry: (failures, err) => failures < 1 && !(err instanceof ApiError && err.status < 500),
      refetchOnWindowFocus: false,
    },
  },
})

// 登录状态和这一页的数据一起要，不等前一个回来再发下一个；没登录时后者被拒，不影响跳去登录页
void qc.prefetchQuery(meQuery())
void preloadPage(qc, window.location.pathname)

function RequireAuth() {
  const { isLoading, setupRequired, setupStep, user } = useAuth()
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
  if (setupStep) return <Navigate to="/setup" replace />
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
  const { isLoading, setupRequired, setupStep } = useAuth()
  if (isLoading) return null
  if (!setupRequired && !setupStep) return <Navigate to="/" replace />
  return <>{children}</>
}

export default function App() {
  return (
    <QueryClientProvider client={qc}>
      <ToastProvider>
        <BrowserRouter>
          <PageStage>
            {(location) => (
              <PageBoundary resetKey={location.key}>
                <Routes location={location}>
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
                      <Route index element={<HomePage key={location.key} />} />
                      <Route path="/library" element={<LibraryPage />} />
                      <Route path="/people/:id" element={<PersonPage key={location.key} />} />
                      <Route path="/series/:id" element={<SeriesPage key={location.key} />} />
                      <Route path="/works/:id" element={<WorkPage key={location.key} />} />
                      <Route path="/episodes/:id" element={<EpisodePage key={location.key} />} />
                      <Route path="/tasks" element={<TasksPage />} />
                      <Route path="/logs" element={<LogsPage />} />
                      <Route path="/pending" element={<PendingPage />} />
                      <Route path="/settings" element={<SettingsLayout />}>
                        <Route index element={<Navigate to="storage" replace />} />
                        <Route path="storage" element={<StoragePage />} />
                        <Route path="sources" element={<SourcesPage />} />
                        <Route path="accounts" element={<AccountsPage />} />
                        <Route path="network" element={<NetworkPage />} />
                        <Route path="playback" element={<PlaybackPage />} />
                        <Route path="ffmpeg" element={<FFmpegPage />} />
                        <Route path="assistant" element={<AssistantPage />} />
                        <Route path="mcp" element={<McpPage />} />
                        <Route path="logs" element={<Navigate to="/logs" replace />} />
                        <Route path="maintenance" element={<MaintenancePage />} />
                      </Route>
                    </Route>
                    {/* 播放页全屏，不套侧栏 */}
                    <Route path="/play/:fileId" element={<play.Page />} />
                  </Route>
                  <Route path="*" element={<Navigate to="/" replace />} />
                </Routes>
              </PageBoundary>
            )}
          </PageStage>
        </BrowserRouter>
      </ToastProvider>
    </QueryClientProvider>
  )
}
