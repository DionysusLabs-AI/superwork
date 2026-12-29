import { Navigate, Route, Routes } from 'react-router-dom'
import { useAuth } from './auth'
import Layout from './Layout'
import Login from './pages/Login'
import Dashboard from './pages/Dashboard'
import Apps from './pages/Apps'
import Agents from './pages/Agents'
import AppEditor from './pages/AppEditor'
import PluginFrame from './pages/PluginFrame'
import Plugins from './pages/Plugins'
import WorkflowEditor from './pages/WorkflowEditor'
import Knowledge from './pages/Knowledge'
import Templates from './pages/Templates'
import { Skills, Tools, Models, Memory, Credentials, Prompts } from './pages/Resources'
import Runs from './pages/Runs'
import RunDetail from './pages/RunDetail'
import Approvals from './pages/Approvals'
import Eval from './pages/Eval'
import { Usage, Permissions, Ops, Audit } from './pages/Ops'
import Billing from './pages/Billing'
import ContentSafety from './pages/ContentSafety'
import CloudDrive from './pages/CloudDrive'
import CodeSandbox from './pages/CodeSandbox'

function Protected({ children }) {
  const { session } = useAuth()
  if (!session?.access_token) return <Navigate to="/login" replace />
  return children
}

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={<Login />} />
      <Route element={<Protected><Layout /></Protected>}>
        <Route path="/" element={<Dashboard />} />
        <Route path="/apps" element={<Apps />} />
        <Route path="/apps/:id" element={<AppEditor />} />
        <Route path="/plugins" element={<Plugins />} />
        <Route path="/plugins/:key" element={<PluginFrame />} />
        <Route path="/agents" element={<Agents />} />
        <Route path="/workflows/:id" element={<WorkflowEditor />} />
        <Route path="/templates" element={<Templates />} />
        <Route path="/knowledge" element={<Knowledge />} />
        <Route path="/skills" element={<Skills />} />
        <Route path="/tools" element={<Tools />} />
        <Route path="/models" element={<Models />} />
        <Route path="/memory" element={<Memory />} />
        <Route path="/drive" element={<CloudDrive />} />
        <Route path="/code" element={<CodeSandbox />} />
        <Route path="/credentials" element={<Credentials />} />
        <Route path="/prompts" element={<Prompts />} />
        <Route path="/runs" element={<Runs />} />
        <Route path="/runs/:id" element={<RunDetail />} />
        <Route path="/approvals" element={<Approvals />} />
        <Route path="/eval" element={<Eval />} />
        <Route path="/usage" element={<Usage />} />
        <Route path="/billing" element={<Billing />} />
        <Route path="/permissions" element={<Permissions />} />
        <Route path="/safety" element={<ContentSafety />} />
        <Route path="/ops" element={<Ops />} />
        <Route path="/audit" element={<Audit />} />
        <Route path="/portal" element={<Navigate to="/" replace />} />
      </Route>
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  )
}
