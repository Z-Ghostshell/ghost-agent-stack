import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import AppShell from './layout/AppShell'
import ApiDocsPage from './pages/ApiDocsPage'
import ChatPage from './pages/ChatPage'
import DebugPage from './pages/DebugPage'
import EventsPage from './pages/EventsPage'
import GisPage from './pages/GisPage'
import InsightsPage from './pages/InsightsPage'
import DangerResetPage from './pages/DangerResetPage'
import ConfigPage from './pages/ConfigPage'
import ReportPage from './pages/ReportPage'

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/" element={<AppShell />}>
          <Route index element={<Navigate to="/gis" replace />} />
          <Route path="danger" element={<DangerResetPage />} />
          <Route path="gis" element={<GisPage />} />
          <Route path="insights" element={<InsightsPage />} />
          <Route path="report" element={<ReportPage />} />
          <Route path="events" element={<EventsPage />} />
          <Route path="chat" element={<ChatPage />} />
          <Route path="debug" element={<DebugPage />} />
          <Route path="api-docs" element={<ApiDocsPage />} />
          <Route path="config" element={<ConfigPage />} />
        </Route>
        <Route path="*" element={<Navigate to="/gis" replace />} />
      </Routes>
    </BrowserRouter>
  )
}
