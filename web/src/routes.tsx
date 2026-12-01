import { Suspense, lazy } from 'react';
import { Navigate, Route, Routes } from 'react-router';
import { AppShell } from './components/shell/AppShell';
import { RootRedirect } from './components/shell/RootRedirect';
import { WorkspaceLoadingShell } from './components/shell/WorkspaceLoadingShell';
import { useUiScaleSync } from './lib/uiScale';
import { useThemeSync } from './themes/useThemeSync';
import { AuthBoundary } from './components/auth/AuthBoundary';

// Each workspace is code-split into its own chunk.
const StackWorkspace = lazy(() => import('./components/workspaces/StackWorkspace'));
const LibraryWorkspace = lazy(() => import('./components/workspaces/LibraryWorkspace'));
const VaultWorkspace = lazy(() => import('./components/workspaces/VaultWorkspace'));
const ToolsWorkspace = lazy(() => import('./components/workspaces/ToolsWorkspace'));
const MetricsWorkspace = lazy(() => import('./components/workspaces/MetricsWorkspace'));
const PinsWorkspace = lazy(() => import('./components/workspaces/PinsWorkspace'));
const LogsWorkspace = lazy(() => import('./components/workspaces/LogsWorkspace'));
const TracesWorkspace = lazy(() => import('./components/workspaces/TracesWorkspace'));
const ConnectionsWorkspace = lazy(() => import('./components/workspaces/ConnectionsWorkspace'));

const DetachedLogsPage = lazy(() => import('./pages/DetachedLogsPage').then((m) => ({ default: m.DetachedLogsPage })));
const DetachedSidebarPage = lazy(() => import('./pages/DetachedSidebarPage').then((m) => ({ default: m.DetachedSidebarPage })));
const DetachedEditorPage = lazy(() => import('./pages/DetachedEditorPage').then((m) => ({ default: m.DetachedEditorPage })));
const DetachedRegistryPage = lazy(() => import('./pages/DetachedRegistryPage').then((m) => ({ default: m.DetachedRegistryPage })));
const DetachedMetricsPage = lazy(() => import('./pages/DetachedMetricsPage').then((m) => ({ default: m.DetachedMetricsPage })));
const DetachedTracesPage = lazy(() => import('./pages/DetachedTracesPage').then((m) => ({ default: m.DetachedTracesPage })));

// Bookmark redirects for removed paths. Keep through v1.0 so existing links
// don't 404. The Runs tab lives at /traces?view=runs; /runs and /runs/:runID
// land there without carrying the id (the Runs view has no selection
// parameter). /agent lands on the Library's Agents segment.
// eslint-disable-next-line react-refresh/only-export-components -- shared with the redirect tests so the mirror cannot drift
export const LEGACY_REDIRECTS: ReadonlyArray<{ from: string; to: string }> = [
  { from: '/skills', to: '/library' },
  { from: '/runs', to: '/traces?view=runs' },
  { from: '/runs/:runID', to: '/traces?view=runs' },
  { from: '/topology', to: '/stack' },
  { from: '/agent', to: '/library?kind=agent' },
];

export function AppRoutes() {
  // Single mount point for theme and interface-scale application. Covers the
  // main shell and every detached popout route below.
  useThemeSync();
  useUiScaleSync();

  return (
    <AuthBoundary><Routes>
      {/* Unified shell parent route. Workspaces render as children inside
          <AppShell>'s <Outlet />. */}
      <Route element={<AppShell />}>
        <Route
          path="/stack"
          element={
            <Suspense fallback={<WorkspaceLoadingShell />}>
              <StackWorkspace />
            </Suspense>
          }
        />
        <Route
          path="/library"
          element={
            <Suspense fallback={<WorkspaceLoadingShell />}>
              <LibraryWorkspace />
            </Suspense>
          }
        />
        {/* /library/:skillName deep-links the editor for a single skill;
            the workspace component looks up the name and either mounts
            the SkillEditor or falls back with a toast. */}
        <Route
          path="/library/:skillName"
          element={
            <Suspense fallback={<WorkspaceLoadingShell />}>
              <LibraryWorkspace />
            </Suspense>
          }
        />
        <Route
          path="/vault"
          element={
            <Suspense fallback={<WorkspaceLoadingShell />}>
              <VaultWorkspace />
            </Suspense>
          }
        />
        <Route
          path="/tools"
          element={
            <Suspense fallback={<WorkspaceLoadingShell />}>
              <ToolsWorkspace />
            </Suspense>
          }
        />
        <Route
          path="/metrics"
          element={
            <Suspense fallback={<WorkspaceLoadingShell />}>
              <MetricsWorkspace />
            </Suspense>
          }
        />
        <Route
          path="/pins"
          element={
            <Suspense fallback={<WorkspaceLoadingShell />}>
              <PinsWorkspace />
            </Suspense>
          }
        />
        <Route
          path="/logs"
          element={
            <Suspense fallback={<WorkspaceLoadingShell />}>
              <LogsWorkspace />
            </Suspense>
          }
        />
        <Route
          path="/traces"
          element={
            <Suspense fallback={<WorkspaceLoadingShell />}>
              <TracesWorkspace />
            </Suspense>
          }
        />
        <Route
          path="/connections"
          element={
            <Suspense fallback={<WorkspaceLoadingShell />}>
              <ConnectionsWorkspace />
            </Suspense>
          }
        />
      </Route>

      {/* Root redirect — chooses a workspace based on stack + storage. */}
      <Route path="/" element={<RootRedirect />} />

      {LEGACY_REDIRECTS.map((redirect) => (
        <Route
          key={redirect.from}
          path={redirect.from}
          element={<Navigate to={redirect.to} replace />}
        />
      ))}

      {/* Detached windows stay frameless — outside AppShell on purpose. */}
      <Route path="/sidebar" element={<Suspense fallback={<WorkspaceLoadingShell />}><DetachedSidebarPage /></Suspense>} />
      <Route path="/editor" element={<Suspense fallback={<WorkspaceLoadingShell />}><DetachedEditorPage /></Suspense>} />
      <Route path="/library-window" element={<Suspense fallback={<WorkspaceLoadingShell />}><DetachedRegistryPage /></Suspense>} />
      {/* /registry → /library-window: silent redirect for bookmarks and
          existing detached window handles. */}
      <Route path="/registry" element={<Navigate to="/library-window" replace />} />
      {/* /metrics, /logs, and /traces are in-shell workspaces; each detached
          popout renders at /<type>-window (window type keys stay put). */}
      <Route path="/metrics-window" element={<Suspense fallback={<WorkspaceLoadingShell />}><DetachedMetricsPage /></Suspense>} />
      <Route path="/logs-window" element={<Suspense fallback={<WorkspaceLoadingShell />}><DetachedLogsPage /></Suspense>} />
      <Route path="/traces-window" element={<Suspense fallback={<WorkspaceLoadingShell />}><DetachedTracesPage /></Suspense>} />

      {/* Catch-all: any unmatched URL (typo, stale bookmark, removed route)
          redirects to the root, where RootRedirect resolves the landing
          workspace. Keeps unknown paths from rendering a blank page. */}
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes></AuthBoundary>
  );
}
