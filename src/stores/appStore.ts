import { create } from "zustand";
import { api, fullCapabilities, isDesktop } from "../lib/ipc";
import { reportFrontendReady } from "../lib/wails";
import { mockSnapshot } from "../lib/mock";
import type {
  ConnectionFolder,
  BackendCapabilities,
  ConnectionProfile,
  KeyProfile,
  ProcessSortState,
  ProxyProfile,
  RouteProfile,
  ServerSnapshot,
  SessionDescriptor,
  TunnelProfile,
  WorkspaceKind,
  WorkspaceTab,
  ThemeMode,
} from "../types";

interface AppStore {
  capabilities: BackendCapabilities;
  initialized: boolean;
  busy: boolean;
  connections: ConnectionProfile[];
  folders: ConnectionFolder[];
  keys: KeyProfile[];
  proxies: ProxyProfile[];
  routes: RouteProfile[];
  tunnelProfiles: TunnelProfile[];
  sessions: SessionDescriptor[];
  tabs: WorkspaceTab[];
  activeTabId: string | null;
  snapshots: Record<string, ServerSnapshot>;
  quickConnectionCollapsedFolderIds: string[];
  processSort: ProcessSortState;
  theme: ThemeMode;
  connectionManagerOpen: boolean;
  connectionEditorOpen: boolean;
  keyManagerOpen: boolean;
  settingsOpen: boolean;
  editingConnection: ConnectionProfile | null;
  newConnectionFolderId: string | null;
  toolsOpen: boolean;
  toast: string | null;
  initialize: () => Promise<void>;
  refreshConnections: () => Promise<void>;
  connect: (connection: ConnectionProfile) => Promise<void>;
  reconnect: (sessionId: string) => Promise<boolean>;
  closeTab: (id: string) => Promise<void>;
  setActiveTab: (id: string) => void;
  openWorkspace: (kind: Exclude<WorkspaceKind, "terminal">) => void;
  setSnapshot: (sessionId: string, snapshot: ServerSnapshot) => void;
  setQuickConnectionFolderCollapsed: (folderId: string, collapsed: boolean) => Promise<void>;
  setProcessSort: (sort: ProcessSortState) => Promise<void>;
  setTheme: (theme: ThemeMode) => Promise<void>;
  openConnectionManager: (open: boolean) => void;
  editConnection: (connection?: ConnectionProfile, folderId?: string | null) => void;
  closeConnectionEditor: () => void;
  openKeyManager: (open: boolean) => void;
  openSettings: (open: boolean) => void;
  toggleTools: () => void;
  notify: (message: string | null) => void;
}

function parseHostKey(error: unknown) {
  const message = String(error);
  const marker = message.includes("HOST_KEY_CHANGED|") ? "HOST_KEY_CHANGED|" : "HOST_KEY_REQUIRED|";
  const index = message.indexOf(marker);
  if (index < 0) return null;
  const [host, port, algorithm, fingerprint] = message.slice(index + marker.length).split("|");
  return { changed: marker.startsWith("HOST_KEY_CHANGED"), host, port: Number(port), algorithm, fingerprint };
}

function newSessionId() {
  return typeof crypto.randomUUID === "function" ? crypto.randomUUID() : `session-${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

async function connectWithHostTrust(connectionId: string, sessionId: string, isCurrent: () => boolean) {
  const confirmed = new Set<string>();
  for (;;) {
    if (!isCurrent()) throw new Error("连接已取消");
    try {
      return await api.connectSession(connectionId, 120, 32, sessionId);
    } catch (error) {
      if (!isCurrent()) throw error;
      const hostKey = parseHostKey(error);
      if (!hostKey) throw error;
      const key = `${hostKey.host}:${hostKey.port}:${hostKey.fingerprint}`;
      if (confirmed.has(key)) throw error;
      const accepted = window.confirm(`${hostKey.changed ? "服务器主机指纹已变化" : "首次连接需要确认主机指纹"}\n\n${hostKey.host}:${hostKey.port}\n${hostKey.algorithm}\n${hostKey.fingerprint}\n\n确认信任此主机？`);
      if (!accepted || !isCurrent()) throw new Error("已取消主机指纹确认");
      await api.trustHost(hostKey.host, hostKey.port, hostKey.algorithm, hostKey.fingerprint);
      confirmed.add(key);
    }
  }
}

function emitTerminalStatus(tabId: string, state: "connecting" | "connected" | "disconnected" | "reconnecting" | "reconnected" | "error", message: string) {
  if (typeof window !== "undefined") {
    window.dispatchEvent(new CustomEvent("funshell-terminal-status", { detail: { tabId, state, message } }));
  }
}

export const useAppStore = create<AppStore>((set, get) => ({
  capabilities: { ...fullCapabilities },
  initialized: false,
  busy: false,
  connections: [],
  folders: [],
  keys: [],
  proxies: [],
  routes: [],
  tunnelProfiles: [],
  sessions: [],
  tabs: [],
  activeTabId: null,
  snapshots: {},
  quickConnectionCollapsedFolderIds: [],
  processSort: { key: "pid", direction: "asc" },
  theme: "system",
  connectionManagerOpen: false,
  connectionEditorOpen: false,
  keyManagerOpen: false,
  settingsOpen: false,
  editingConnection: null,
  newConnectionFolderId: null,
  toolsOpen: false,
  toast: null,

  initialize: async () => {
    if (get().initialized) return;
    set({ busy: true });
    try {
      const [connections, folders, keys, proxies, routes, tunnelProfiles, settings, capabilities] = await Promise.all([
        api.listConnections(), api.listFolders(), api.listKeys(), api.listProxies(), api.listRoutes(), api.tunnelProfiles(), api.getSettings(), api.capabilities(),
      ]);
      set({
        connections,
        folders,
        keys,
        proxies,
        routes,
        tunnelProfiles,
        quickConnectionCollapsedFolderIds: settings.quickConnectionCollapsedFolderIds,
        processSort: { key: settings.processSortKey, direction: settings.processSortDirection },
        theme: settings.theme,
        capabilities,
        initialized: true,
      });
      await reportFrontendReady();
    } catch (error) {
      set({ toast: String(error), initialized: true });
    } finally {
      set({ busy: false });
    }
  },

  refreshConnections: async () => {
    const [connections, folders, keys, routes] = await Promise.all([
      api.listConnections(), api.listFolders(), api.listKeys(), api.listRoutes(),
    ]);
    set({ connections, folders, keys, routes });
  },

  connect: async (connection) => {
    const existing = get().tabs.find((tab) => tab.kind === "terminal" && tab.connectionId === connection.id && tab.state === "connecting");
    if (existing) {
      set({ activeTabId: existing.id, toast: null });
      return;
    }
    const requestedSessionId = newSessionId();
    const pendingSession: SessionDescriptor = {
      id: requestedSessionId,
      connectionId: connection.id,
      title: connection.name,
      state: "connecting",
    };
    const pendingTab: WorkspaceTab = {
      id: requestedSessionId,
      sessionId: requestedSessionId,
      connectionId: connection.id,
      title: connection.name,
      kind: "terminal",
      state: "connecting",
    };
    set((state) => ({
      sessions: [...state.sessions, pendingSession],
      tabs: [...state.tabs, pendingTab],
      activeTabId: pendingTab.id,
      toast: null,
    }));
    try {
      const session = await connectWithHostTrust(connection.id, requestedSessionId, () => get().tabs.some((tab) => tab.id === pendingTab.id && tab.sessionId === requestedSessionId));
      if (!get().tabs.some((tab) => tab.id === pendingTab.id)) {
        await api.disconnectSession(session.id).catch(() => undefined);
        set((state) => ({ sessions: state.sessions.filter((item) => item.id !== requestedSessionId) }));
        return;
      }
      set((state) => ({
        sessions: [...state.sessions.filter((item) => item.id !== requestedSessionId), session],
        tabs: state.tabs.map((tab) => tab.id === pendingTab.id ? { ...tab, sessionId: session.id, state: session.state } : tab),
        toast: [`已连接 ${connection.name}`, ...(session.warnings ?? [])].join("；"),
      }));
      if (!isDesktop()) set((state) => ({ snapshots: { ...state.snapshots, [session.id]: mockSnapshot } }));
      emitTerminalStatus(pendingTab.id, "connected", "连接成功");
    } catch (error) {
      if (!get().tabs.some((tab) => tab.id === pendingTab.id)) {
        set((state) => ({ sessions: state.sessions.filter((item) => item.id !== requestedSessionId) }));
        return;
      }
      const message = `连接失败: ${String(error)}`;
      set((state) => ({
        sessions: state.sessions.map((item) => item.id === requestedSessionId ? { ...item, state: "error" } : item),
        tabs: state.tabs.map((tab) => tab.id === pendingTab.id ? { ...tab, state: "error" } : tab),
        toast: message,
      }));
      emitTerminalStatus(pendingTab.id, "error", message);
    }
  },

  reconnect: async (sessionId) => {
    const state = get();
    const related = state.tabs.filter((tab) => tab.sessionId === sessionId);
    const terminal = related.find((tab) => tab.kind === "terminal");
    const connection = state.connections.find((item) => item.id === terminal?.connectionId);
    if (!terminal || !connection) return false;
    if (terminal.state === "connecting") return false;
    const requestedSessionId = newSessionId();
    emitTerminalStatus(terminal.id, "reconnecting", "正在重连...");
    set((current) => ({
      tabs: current.tabs.map((tab) => tab.sessionId === sessionId ? { ...tab, sessionId: requestedSessionId, state: "connecting" } : tab),
      sessions: [...current.sessions.filter((item) => item.id !== sessionId), { id: requestedSessionId, connectionId: connection.id, title: connection.name, state: "connecting" }],
      toast: null,
    }));
    try {
      await api.disconnectSession(sessionId).catch(() => undefined);
      if (!get().tabs.some((tab) => tab.id === terminal.id && tab.sessionId === requestedSessionId)) return false;
      const session = await connectWithHostTrust(connection.id, requestedSessionId, () => get().tabs.some((tab) => tab.id === terminal.id && tab.sessionId === requestedSessionId));
      if (!get().tabs.some((tab) => tab.id === terminal.id)) {
        await api.disconnectSession(session.id).catch(() => undefined);
        set((current) => ({ sessions: current.sessions.filter((item) => item.id !== requestedSessionId) }));
        return false;
      }
      set((current) => {
        const snapshots = { ...current.snapshots };
        delete snapshots[sessionId];
        if (!isDesktop()) snapshots[session.id] = mockSnapshot;
        return {
          sessions: [...current.sessions.filter((item) => item.id !== requestedSessionId), session],
          tabs: current.tabs.map((tab) => tab.sessionId === requestedSessionId ? { ...tab, sessionId: session.id, state: session.state } : tab),
          snapshots,
          toast: ["服务器已重新连接", ...(session.warnings ?? [])].join("；"),
        };
      });
      emitTerminalStatus(terminal.id, "reconnected", "已重新连接");
      return true;
    } catch (error) {
      set((current) => ({
        tabs: current.tabs.map((tab) => tab.sessionId === requestedSessionId ? { ...tab, state: "error" } : tab),
        sessions: current.sessions.map((item) => item.id === requestedSessionId ? { ...item, state: "error" } : item),
        toast: `重新连接失败: ${String(error)}`,
      }));
      emitTerminalStatus(terminal.id, "error", `重连失败: ${String(error)}`);
      return false;
    }
  },

  closeTab: async (id) => {
    const state = get();
    const tab = state.tabs.find((item) => item.id === id);
    const remaining = state.tabs.filter((item) => item.id !== id);
    const disconnect = Boolean(tab && !remaining.some((item) => item.sessionId === tab.sessionId));
    const snapshots = { ...state.snapshots };
    if (disconnect && tab) delete snapshots[tab.sessionId];
    set({
      tabs: remaining,
      sessions: disconnect && tab ? state.sessions.filter((item) => item.id !== tab.sessionId) : state.sessions,
      snapshots,
      activeTabId: state.activeTabId === id ? remaining.at(-1)?.id ?? null : state.activeTabId,
    });
    if (disconnect && tab) {
      await api.disconnectSession(tab.sessionId).catch(() => undefined);
    }
  },

  setActiveTab: (activeTabId) => set({ activeTabId }),

  openWorkspace: (kind) => {
    const state = get();
    if (!(kind === "tunnels" ? state.capabilities.tunnels : state.capabilities.monitor)) {
      set({ toast: "当前版本暂不支持此功能" });
      return;
    }
    const active = state.tabs.find((tab) => tab.id === state.activeTabId);
    const terminal = active?.sessionId
      ? state.tabs.find((tab) => tab.sessionId === active.sessionId && tab.kind === "terminal")
      : state.tabs.find((tab) => tab.kind === "terminal");
    if (!terminal) {
      set({ toast: "请先连接服务器" });
      return;
    }
    const id = `${terminal.id}:${kind}`;
    if (state.tabs.some((tab) => tab.id === id)) {
      set({ activeTabId: id });
      return;
    }
    const names: Record<string, string> = { system: "系统信息", processes: "进程", network: "网络", tunnels: "隧道" };
    const tab: WorkspaceTab = { ...terminal, id, title: `${names[kind]}-${terminal.title}`, kind };
    set({ tabs: [...state.tabs, tab], activeTabId: id, toolsOpen: false });
  },

  setSnapshot: (sessionId, snapshot) => set((state) => ({ snapshots: { ...state.snapshots, [sessionId]: snapshot } })),
  setQuickConnectionFolderCollapsed: async (folderId, collapsed) => {
    let folderIds: string[] = [];
    set((state) => {
      const next = new Set(state.quickConnectionCollapsedFolderIds);
      if (collapsed) next.add(folderId);
      else next.delete(folderId);
      folderIds = [...next];
      return { quickConnectionCollapsedFolderIds: folderIds };
    });
    try {
      await api.saveQuickConnectionCollapsedFolders(folderIds);
    } catch (error) {
      set({ toast: String(error) });
    }
  },
  setProcessSort: async (processSort) => {
    set({ processSort });
    try {
      await api.saveProcessSort(processSort.key, processSort.direction);
    } catch (error) {
      set({ toast: String(error) });
    }
  },
  setTheme: async (theme) => {
    set({ theme });
    try {
      await api.saveTheme(theme);
    } catch (error) {
      set({ toast: String(error) });
    }
  },
  openConnectionManager: (connectionManagerOpen) => set({ connectionManagerOpen }),
  editConnection: (editingConnection, folderId = null) => set({
    editingConnection: editingConnection ?? null,
    newConnectionFolderId: editingConnection ? null : folderId,
    connectionEditorOpen: true,
  }),
  closeConnectionEditor: () => set({ connectionEditorOpen: false, editingConnection: null, newConnectionFolderId: null }),
  openKeyManager: (keyManagerOpen) => set({ keyManagerOpen }),
  openSettings: (settingsOpen) => set({ settingsOpen }),
  toggleTools: () => set((state) => ({ toolsOpen: !state.toolsOpen })),
  notify: (toast) => set({ toast }),
}));
