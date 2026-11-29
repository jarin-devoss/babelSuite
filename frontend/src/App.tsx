import type { ReactNode } from 'react'
import { BrowserRouter, Navigate, Route, Routes, useLocation } from 'react-router-dom'
import ErrorBoundary from './components/ErrorBoundary'
import { getSession } from './lib/api'
import { useRouteTracking } from './hooks/useRouteTracking'
import AuthCallback from './pages/AuthCallback'
import Catalog from './pages/Catalog'
import ChangePassword from './pages/ChangePassword'
import CronJobs from './pages/CronJobs'
import ForgotPassword from './pages/ForgotPassword'
import Home from './pages/Home'
import LiveExecution from './pages/LiveExecution'
import Profiles from './pages/Profiles'
import Sandbox from './pages/Sandbox'
import Sandboxes from './pages/Sandboxes'
import Settings from './pages/Settings'
import General from './pages/settings/General'
import Agents from './pages/settings/Agents'
import Registries from './pages/settings/Registries'
import Secrets from './pages/settings/Secrets'
import Notifications from './pages/settings/Notifications'
import Plugins from './pages/settings/Plugins'
import ResetPassword from './pages/ResetPassword'
import SignIn from './pages/SignIn'
import SignUp from './pages/Signup'
import Suites from './pages/Suites'

/** Pages for a signed-in user, whatever their password still owes. */
function SignedIn({ children }: { children: ReactNode }) {
  return getSession() ? <>{children}</> : <Navigate to='/sign-in' replace />
}

function Guard({ children }: { children: ReactNode }) {
  const location = useLocation()
  if (!getSession()) {
    const returnTo = encodeURIComponent(location.pathname + location.search)
    return <Navigate to={`/sign-in?returnTo=${returnTo}`} replace />
  }
  if (getSession()?.passwordChangeRequired) {
    return <Navigate to='/change-password' replace />
  }
  return <>{children}</>
}

function AdminGuard({ children }: { children: ReactNode }) {
  const location = useLocation()
  const session = getSession()
  if (!session) {
    const returnTo = encodeURIComponent(location.pathname + location.search)
    return <Navigate to={`/sign-in?returnTo=${returnTo}`} replace />
  }
  if (session.passwordChangeRequired) {
    return <Navigate to='/change-password' replace />
  }
  return session.user.isAdmin ? <>{children}</> : <Navigate to='/' replace />
}

function GuestOnly({ children }: { children: ReactNode }) {
  return getSession() ? <Navigate to='/' replace /> : <>{children}</>
}

function RouteTracker() {
  useRouteTracking()
  return null
}

export default function App() {
  return (
    <ErrorBoundary>
      <BrowserRouter>
        <RouteTracker />
        <Routes>
          <Route path='/' element={<Guard><Home /></Guard>} />
          <Route path='/catalog' element={<Guard><Catalog /></Guard>} />
          <Route path='/suites' element={<Guard><Suites /></Guard>} />
          <Route path='/suites/:suiteId' element={<Guard><Suites /></Guard>} />
          <Route path='/executions/:executionId' element={<Guard><LiveExecution /></Guard>} />
          <Route path='/profiles' element={<Guard><Profiles /></Guard>} />
          <Route path='/sandbox' element={<Guard><Sandbox /></Guard>} />
          <Route path='/environments' element={<Guard><Sandboxes /></Guard>} />
          <Route path='/cron-jobs' element={<Guard><CronJobs /></Guard>} />
          <Route path='/sandboxes' element={<Navigate to='/environments' replace />} />
          <Route path='/settings' element={<AdminGuard><Settings /></AdminGuard>} />
          <Route path='/settings/general' element={<AdminGuard><General /></AdminGuard>} />
          <Route path='/settings/agents' element={<AdminGuard><Agents /></AdminGuard>} />
          <Route path='/settings/registries' element={<AdminGuard><Registries /></AdminGuard>} />
          <Route path='/settings/secrets' element={<AdminGuard><Secrets /></AdminGuard>} />
          <Route path='/settings/notifications' element={<AdminGuard><Notifications /></AdminGuard>} />
          <Route path='/settings/plugins' element={<AdminGuard><Plugins /></AdminGuard>} />
          <Route path='/auth/callback' element={<AuthCallback />} />
          <Route path='/change-password' element={<SignedIn><ChangePassword /></SignedIn>} />
          <Route path='/sign-in' element={<GuestOnly><SignIn /></GuestOnly>} />
          <Route path='/sign-up' element={<GuestOnly><SignUp /></GuestOnly>} />
          <Route path='/forgot-password' element={<GuestOnly><ForgotPassword /></GuestOnly>} />
          <Route path='/reset-password' element={<GuestOnly><ResetPassword /></GuestOnly>} />
          <Route path='*' element={<Navigate to='/' replace />} />
        </Routes>
      </BrowserRouter>
    </ErrorBoundary>
  )
}
