import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { TenantProvider } from "./context/TenantContext";
import AppShell from "./layout/AppShell";
import CollectionsPage from "./pages/CollectionsPage";
import ConfigPage from "./pages/ConfigPage";
import InjectPage from "./pages/InjectPage";
import RetrievalPage from "./pages/RetrievalPage";
import TenantsPage from "./pages/TenantsPage";

export default function App() {
  const raw = import.meta.env.BASE_URL ?? "/";
  const basename = raw === "/" ? undefined : raw.replace(/\/$/, "");
  return (
    <TenantProvider>
      <BrowserRouter basename={basename}>
        <Routes>
          <Route path="/" element={<AppShell />}>
            <Route index element={<InjectPage />} />
            <Route path="tenants" element={<TenantsPage />} />
            <Route path="collections" element={<CollectionsPage />} />
            <Route path="retrieval" element={<RetrievalPage />} />
            <Route path="config" element={<ConfigPage />} />
          </Route>
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </BrowserRouter>
    </TenantProvider>
  );
}
