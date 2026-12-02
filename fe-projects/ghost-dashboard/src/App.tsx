import {
  BrowserRouter,
  Navigate,
  Route,
  Routes,
  useLocation,
} from "react-router-dom";
import AppShell from "./layout/AppShell";
import ApiDocsPage from "./pages/ApiDocsPage";
import ChatPage from "./pages/ChatPage";
import DebugPage from "./pages/DebugPage";
import EventsPage from "./pages/EventsPage";
import GisPage from "./pages/GisPage";
import InsightsPage from "./pages/InsightsPage";
import DangerResetPage from "./pages/DangerResetPage";
import ConfigPage from "./pages/ConfigPage";
import ReportPage from "./pages/ReportPage";
import TasksPage from "./pages/TasksPage";

/** Preserves query string (e.g. `?tab=knowledge`). Used for `/gis` and legacy `/core-entities`. */
function RedirectToAgents() {
  const { search } = useLocation();
  return <Navigate to={`/agents${search}`} replace />;
}

export default function App() {
  const raw = import.meta.env.BASE_URL ?? "/";
  const basename = raw === "/" ? undefined : raw.replace(/\/$/, "");
  return (
    <BrowserRouter basename={basename}>
      <Routes>
        <Route path="/" element={<AppShell />}>
          <Route index element={<Navigate to="/agents" replace />} />
          <Route path="danger" element={<DangerResetPage />} />
          <Route path="agents" element={<GisPage />} />
          <Route path="core-entities" element={<RedirectToAgents />} />
          <Route path="gis" element={<RedirectToAgents />} />
          <Route path="insights" element={<InsightsPage />} />
          <Route path="tasks" element={<TasksPage />} />
          <Route path="report" element={<ReportPage />} />
          <Route path="events" element={<EventsPage />} />
          <Route path="chat" element={<ChatPage />} />
          <Route path="debug" element={<DebugPage />} />
          <Route path="api-docs" element={<ApiDocsPage />} />
          <Route path="config" element={<ConfigPage />} />
        </Route>
        <Route path="*" element={<Navigate to="/agents" replace />} />
      </Routes>
    </BrowserRouter>
  );
}
