import { invoke } from "@tauri-apps/api/core";
import { normalizeCommandText } from "./commandText";
import { listen, type EventCallback, type UnlistenFn } from "@tauri-apps/api/event";
import { invokeGo, isWails, wailsRuntime } from "./wails";
import {
  mockConnections,
  mockFolders,
  mockProcesses,
  mockRemoteFiles,
  mockSnapshot,
  mockSockets,
  mockSystemInfo,
} from "./mock";
import type {
  AppSettings,
  BackendCapabilities,
  CommandHistoryEntry,
  CommandPreset,
  ConnectionFolder,
  ConnectionProfile,
  KeyProfile,
  ProcessDetails,
  ProcessInfo,
  ProxyProfile,
  RemoteFileEntry,
  RemoteIdentities,
  RouteProfile,
  SaveConnectionInput,
  ServerSnapshot,
  SessionDescriptor,
  SocketInfo,
  SocketListenerSnapshot,
  SocketListenerSummary,
  SystemInfo,
  TunnelProfile,
  TunnelRuntime,
  TransferProgressEvent,
  VaultStatus,
  GeoIpInfo,
} from "../types";

export const isTauri = () => "__TAURI_INTERNALS__" in window;
export const isDesktop = () => isTauri() || isWails();
export const fullCapabilities: BackendCapabilities = { ssh: true, monitor: true, files: true, tunnels: true, sshCompression: true };

const terminalWrites = new Map<string, Promise<void>>();
function serializeTerminalWrite(sessionId: string, action: () => Promise<void>): Promise<void> {
  const next = (terminalWrites.get(sessionId) ?? Promise.resolve()).catch(() => undefined).then(action);
  terminalWrites.set(sessionId, next);
  const release = () => { if (terminalWrites.get(sessionId) === next) terminalWrites.delete(sessionId); };
  void next.then(release, release);
  return next;
}

const mockHistory: CommandHistoryEntry[] = [];
const mockTransferHistory: TransferProgressEvent[] = [];
const mockPresets: CommandPreset[] = [
  { id: "preset-health", scope: "global", scopeId: null, name: "服务健康检查", command: "systemctl --no-pager --failed", tags: ["systemd"], sortOrder: 0 },
  { id: "preset-disk", scope: "global", scopeId: null, name: "磁盘占用", command: "du -sh * | sort -h", tags: ["storage"], sortOrder: 1 },
  { id: "preset-restart", scope: "global", scopeId: null, name: "重启服务", command: "systemctl restart ${service}", tags: ["systemd"], sortOrder: 2 },
];
let mockSettings: AppSettings = {
  geoipEnabled: true,
  confirmCloseActiveSessions: true,
  terminalFontFamily: '"Cascadia Mono", Consolas, "Microsoft YaHei UI", monospace',
  terminalFontSize: 13,
  terminalScrollbackLines: 3000,
  quickConnectionCollapsedFolderIds: [],
  processSortKey: "pid",
  processSortDirection: "asc",
  theme: "system",
};
let mockSessionSequence = 0;
let mockSocketTick = 0;
let mockSnapshotTick = 0;
const mockSessionConnections = new Map<string, string>();
const mockNetworkTotals = new Map(mockSnapshot.interfaces.map((item) => [item.name, { receivedBytes: item.receivedBytes, transmittedBytes: item.transmittedBytes }]));
const mockRootDirectories: RemoteFileEntry[] = ["bin", "boot", "dev", "etc", "home", "opt", "proc", "root", "run", "srv", "tmp", "usr", "var"].map((name) => ({
  name,
  path: `/${name}`,
  kind: "directory",
  linkTarget: null,
  size: 0,
  modified: 1_784_000_000,
  permissions: 0o755,
  user: "root",
  group: "root",
}));

function recordMockHistory(connectionId: string | null, command: string) {
  const commandText = normalizeCommandText(command);
  if (!commandText.trim()) return;
  const existingIndex = mockHistory.findIndex((item) => item.connectionId === connectionId && item.command === commandText);
  const existing = existingIndex >= 0 ? mockHistory.splice(existingIndex, 1)[0] : undefined;
  mockHistory.unshift({
    id: existing?.id ?? String(Date.now()),
    connectionId,
    command: commandText,
    favorite: existing?.favorite ?? false,
    executedAt: new Date().toISOString(),
  });
}

async function call<T>(command: string, args?: Record<string, unknown>): Promise<T> {
  if (isWails()) return invokeGo<T>(command, args);
  if (isTauri()) return invoke<T>(command, args);
  return mockCall(command, args) as T;
}

function mockCall(command: string, args?: Record<string, unknown>): unknown {
  switch (command) {
    case "list_connections": return [...mockConnections];
    case "list_folders": return [...mockFolders];
    case "list_keys": return [];
    case "list_proxies": return [];
    case "list_routes": return [];
    case "list_tunnel_profiles": return [];
    case "list_tunnel_statuses": return [];
    case "vault_status": return { mode: "dpapi", initialized: false, unlocked: true } satisfies VaultStatus;
    case "get_settings": return { ...mockSettings };
    case "save_settings": {
      mockSettings = { ...(args?.settings as AppSettings) };
      return { ...mockSettings };
    }
    case "save_quick_connection_collapsed_folders": {
      mockSettings = {
        ...mockSettings,
        quickConnectionCollapsedFolderIds: [...(args?.folderIds as string[])],
      };
      return { ...mockSettings };
    }
    case "save_process_sort": {
      mockSettings = {
        ...mockSettings,
        processSortKey: args?.key as AppSettings["processSortKey"],
        processSortDirection: args?.direction as AppSettings["processSortDirection"],
      };
      return { ...mockSettings };
    }
    case "save_theme": {
      mockSettings = { ...mockSettings, theme: args?.theme as AppSettings["theme"] };
      return { ...mockSettings };
    }
    case "lookup_geo_ip": {
      const ip = String(args?.ip ?? "");
      const privateAddress = ip.startsWith("10.") || ip.startsWith("192.168.") || ip === "127.0.0.1" || ip === "::1" || ip === "0.0.0.0";
      return {
        ip,
        private: privateAddress,
        country: privateAddress ? null : "中国",
        region: privateAddress ? null : "广东",
        city: privateAddress ? null : "深圳",
        isp: privateAddress ? null : "演示网络",
        latitude: privateAddress ? null : 22.5431,
        longitude: privateAddress ? null : 114.0579,
        cachedAt: new Date().toISOString(),
      } satisfies GeoIpInfo;
    }
    case "connect_session": {
      const connection = mockConnections.find((item) => item.id === args?.connectionId) ?? mockConnections[0];
      const session = { id: String(args?.requestedSessionId ?? `mock-${Date.now()}-${++mockSessionSequence}`), connectionId: connection.id, title: connection.name, state: "connected" } satisfies SessionDescriptor;
      mockSessionConnections.set(session.id, connection.id);
      return session;
    }
    case "collect_server_snapshot": {
      mockSnapshotTick += 1;
      return {
        ...mockSnapshot,
        interfaces: mockSnapshot.interfaces.map((item, index) => {
          const receiveBps = Math.round(item.receiveBps * (0.45 + Math.abs(Math.sin(mockSnapshotTick * 0.73 + index)) * 0.9));
          const transmitBps = Math.round(item.transmitBps * (0.35 + Math.abs(Math.cos(mockSnapshotTick * 0.61 + index)) * 1.05));
          const totals = mockNetworkTotals.get(item.name) ?? { receivedBytes: item.receivedBytes, transmittedBytes: item.transmittedBytes };
          totals.receivedBytes += Math.round(receiveBps * 2.2);
          totals.transmittedBytes += Math.round(transmitBps * 2.2);
          mockNetworkTotals.set(item.name, totals);
          return { ...item, ...totals, receiveBps, transmitBps };
        }),
      } satisfies ServerSnapshot;
    }
    case "measure_session_latency": return 24;
    case "get_system_info": return mockSystemInfo;
    case "list_processes": return mockProcesses;
    case "get_process_details": {
      const process = mockProcesses.find((item) => item.pid === args?.pid) ?? mockProcesses[0];
      return { pid: process.pid, name: process.name, executable: `/usr/bin/${process.name}`, workingDirectory: "/opt/apps", command: process.command, environment: { HOME: "/root", LANG: "en_US.UTF-8", PATH: "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin" } } satisfies ProcessDetails;
    }
    case "list_socket_listeners": {
      const listeners = mockSockets.filter((socket) => socket.state === "LISTEN" || (socket.protocol === "udp" && socket.state === "UNCONN"));
      const groups = new Map<string, { summary: SocketListenerSummary; ips: Set<string> }>();
      mockSockets
        .filter((socket) => socket.state !== "LISTEN" && socket.state !== "UNCONN")
        .forEach((socket, index) => {
          const key = [socket.protocol, socket.addressFamily, socket.localAddress, socket.localPort].join("|");
          const group = groups.get(key) ?? {
            summary: { protocol: socket.protocol, addressFamily: socket.addressFamily, localAddress: socket.localAddress, localPort: socket.localPort!, connectionCount: 0, ipCount: 0, receivedBps: null, sentBps: null },
            ips: new Set<string>(),
          };
          group.summary.connectionCount += 1;
          group.ips.add(socket.remoteAddress);
          if (socket.sentBytes != null) group.summary.sentBps = (group.summary.sentBps ?? 0) + (index + 1) * 2_400;
          if (socket.receivedBytes != null) group.summary.receivedBps = (group.summary.receivedBps ?? 0) + (index + 1) * 1_700;
          groups.set(key, group);
        });
      const summaries = [...groups.values()].map(({ summary, ips }) => ({ ...summary, ipCount: ips.size }));
      return { listeners, summaries } satisfies SocketListenerSnapshot;
    }
    case "list_socket_connections": {
      mockSocketTick += 1;
      return mockSockets
        .filter((socket) => socket.state !== "LISTEN" && socket.state !== "UNCONN")
        .filter((socket) => socket.protocol === args?.protocol && socket.addressFamily === args?.addressFamily && socket.localPort === args?.localPort)
        .map((socket, index) => ({
          ...socket,
          sentBytes: socket.sentBytes == null ? null : socket.sentBytes + mockSocketTick * (index + 1) * 2_400,
          receivedBytes: socket.receivedBytes == null ? null : socket.receivedBytes + mockSocketTick * (index + 1) * 1_700,
        }));
    }
    case "trace_route": return {
      target: String(args?.target ?? "8.8.8.8"),
      remote: Boolean(args?.remote ?? true),
      output: [
        `tracepath to ${String(args?.target ?? "8.8.8.8")}, 30 hops max`,
        " 1?: [LOCALHOST]                      pmtu 1500",
        " 1:  10.0.0.1                         0.624ms",
        " 2:  100.64.0.1                       4.182ms",
        ` 3:  ${String(args?.target ?? "8.8.8.8")}                     18.731ms reached`,
      ].join("\n"),
    };
    case "create_remote_archive": {
      const archivePath = String(args?.archivePath ?? "");
      if (archivePath.startsWith("/root/")) {
        const name = archivePath.split("/").at(-1) ?? "archive.tar.gz";
        const entry: RemoteFileEntry = { name, path: archivePath, kind: "file", linkTarget: null, size: 4_096_000, modified: Math.floor(Date.now() / 1000), permissions: 0o644, user: "root", group: "root", userId: 0, groupId: 0 };
        const existing = mockRemoteFiles.findIndex((item) => item.path === archivePath);
        if (existing >= 0) mockRemoteFiles[existing] = entry;
        else mockRemoteFiles.push(entry);
      }
      return archivePath;
    }
    case "extract_remote_archive": return String(args?.destinationPath ?? "");
    case "inspect_local_upload": return { directory: false, fileCount: 1 };
    case "list_remote_files": {
      const path = String(args?.path ?? "/root");
      if (path === "/") return mockRootDirectories;
      if (path === "/root") return mockRemoteFiles;
      return [];
    }
    case "list_remote_identities": return {
      users: [{ name: "root", id: 0 }, { name: "www-data", id: 33 }, { name: "deploy", id: 1000 }],
      groups: [{ name: "root", id: 0 }, { name: "www-data", id: 33 }, { name: "release", id: 1000 }],
    } satisfies RemoteIdentities;
    case "read_remote_text": {
      const path = String(args?.path ?? "");
      return { path, content: `# FunShell demo editor\n# ${path}\n`, size: path.length };
    }
    case "list_command_history": {
      const connectionId = args?.connectionId as string | undefined;
      const search = String(args?.search ?? "").toLocaleLowerCase();
      return mockHistory.filter((entry) => (connectionId == null || entry.connectionId === connectionId) && entry.command.toLocaleLowerCase().includes(search));
    }
    case "list_transfer_history": return [...mockTransferHistory];
    case "mark_transfer_history_viewed": {
      mockTransferHistory.forEach((transfer) => { transfer.viewed = true; });
      return null;
    }
    case "clear_transfer_history": {
      for (let index = mockTransferHistory.length - 1; index >= 0; index -= 1) {
        if (mockTransferHistory[index].state !== "running") mockTransferHistory.splice(index, 1);
      }
      return null;
    }
    case "chown_remote_path": {
      const path = String(args?.path ?? "");
      const entries = mockRemoteFiles.filter((item) => item.path === path || (args?.recursive && item.path.startsWith(`${path.replace(/\/+$/, "")}/`)));
      for (const entry of entries) {
        entry.user = String(args?.owner ?? entry.user ?? "");
        entry.group = String(args?.group ?? entry.group ?? "");
      }
      return null;
    }
    case "chmod_remote_path": {
      const path = String(args?.path ?? "");
      const entries = mockRemoteFiles.filter((item) => item.path === path || (args?.recursive && item.path.startsWith(`${path.replace(/\/+$/, "")}/`) && item.kind !== "symlink"));
      for (const entry of entries) entry.permissions = Number(args?.mode ?? entry.permissions ?? 0);
      return null;
    }
    case "list_command_presets": return mockPresets;
    case "save_command_preset": {
      const preset = args?.preset as CommandPreset;
      const saved = { ...preset, id: preset.id || `preset-${Date.now()}` };
      const index = mockPresets.findIndex((item) => item.id === saved.id);
      if (index >= 0) mockPresets[index] = saved;
      else mockPresets.push(saved);
      return saved;
    }
    case "delete_command_preset": {
      const index = mockPresets.findIndex((item) => item.id === args?.id);
      if (index >= 0) mockPresets.splice(index, 1);
      return null;
    }
    case "set_command_favorite": {
      const entry = mockHistory.find((item) => item.id === args?.id);
      if (entry) entry.favorite = Boolean(args?.favorite);
      return null;
    }
    case "clear_command_history": {
      const connectionId = args?.connectionId as string | undefined;
      for (let index = mockHistory.length - 1; index >= 0; index -= 1) {
        const entry = mockHistory[index];
        if (!entry.favorite && (connectionId == null || entry.connectionId === connectionId)) mockHistory.splice(index, 1);
      }
      return null;
    }
    case "record_command_history": {
      recordMockHistory((args?.connectionId as string | null | undefined) ?? null, String(args?.command ?? ""));
      return null;
    }
    case "submit_terminal_command": {
      recordMockHistory(mockSessionConnections.get(String(args?.sessionId ?? "")) ?? null, String(args?.command ?? ""));
      return null;
    }
    case "move_connection": return null;
    case "save_connection": return { ...mockConnections[0], ...(args?.input as object), id: (args?.input as SaveConnectionInput)?.id ?? `connection-${Date.now()}` };
    default: return null;
  }
}

export async function onEvent<T>(name: string, callback: EventCallback<T>): Promise<UnlistenFn> {
  if (isWails()) {
    const { Events } = await wailsRuntime();
    return Events.On(name, (event) => callback({ event: name, id: 0, payload: event.data as T }));
  }
  if (!isTauri()) return () => undefined;
  return listen(name, callback);
}

export const api = {
  capabilities: () => isWails() ? call<BackendCapabilities>("get_backend_capabilities") : Promise.resolve({ ...fullCapabilities }),
  getSettings: () => call<AppSettings>("get_settings"),
  saveSettings: (settings: AppSettings) => call<AppSettings>("save_settings", { settings }),
  saveQuickConnectionCollapsedFolders: (folderIds: string[]) => call<AppSettings>("save_quick_connection_collapsed_folders", { folderIds }),
  saveProcessSort: (key: AppSettings["processSortKey"], direction: AppSettings["processSortDirection"]) => call<AppSettings>("save_process_sort", { key, direction }),
  saveTheme: (theme: AppSettings["theme"]) => call<AppSettings>("save_theme", { theme }),
  geoIp: (ip: string) => call<GeoIpInfo>("lookup_geo_ip", { ip }),
  listConnections: (includeDeleted = false) => call<ConnectionProfile[]>("list_connections", { includeDeleted }),
  saveConnection: (input: SaveConnectionInput) => call<ConnectionProfile>("save_connection", { input }),
  deleteConnection: (id: string, deleted = true) => call<void>("delete_connection", { id, deleted }),
  moveConnection: (id: string, folderId: string | null) => call<void>("move_connection", { id, folderId }),
  listFolders: (includeDeleted = false) => call<ConnectionFolder[]>("list_folders", { includeDeleted }),
  saveFolder: (folder: ConnectionFolder) => call<ConnectionFolder>("save_folder", { folder }),
  deleteFolder: (id: string, deleted = true) => call<void>("delete_folder", { id, deleted }),
  listKeys: () => call<KeyProfile[]>("list_keys"),
  importKey: (name: string, privateKey: string, passphrase?: string) => call<KeyProfile>("import_private_key", { name, privateKey, passphrase }),
  importKeyFile: (name: string, path: string, passphrase?: string) => call<KeyProfile>("import_private_key_file", { name, path, passphrase }),
  generateKey: (name: string, algorithm: string) => call<KeyProfile>("generate_private_key", { name, algorithm }),
  deleteKey: (id: string) => call<void>("delete_key", { id }),
  listProxies: () => call<ProxyProfile[]>("list_proxies"),
  saveProxy: (input: { id?: string; name: string; kind: "http_connect" | "socks5"; host: string; port: number; username?: string | null; password?: string | null }) => call<ProxyProfile>("save_proxy", { input }),
  listRoutes: () => call<RouteProfile[]>("list_routes"),
  saveRoute: (route: RouteProfile) => call<RouteProfile>("save_route", { route }),
  connectSession: (connectionId: string, columns = 120, rows = 32, requestedSessionId?: string) => call<SessionDescriptor>("connect_session", { connectionId, columns, rows, requestedSessionId }),
  disconnectSession: (sessionId: string) => call<void>("disconnect_session", { sessionId }),
  terminalInput: (sessionId: string, dataBase64: string) => serializeTerminalWrite(sessionId, () => call<void>("send_terminal_input", { sessionId, dataBase64 })),
  terminalCommand: (sessionId: string, command: string) => serializeTerminalWrite(sessionId, () => call<void>("submit_terminal_command", { sessionId, command })),
  activateTerminal: (sessionId: string) => isWails() ? call<void>("activate_terminal_output", { sessionId }) : Promise.resolve(),
  resizeTerminal: (sessionId: string, columns: number, rows: number) => call<void>("resize_terminal", { sessionId, columns, rows }),
  trustHost: (host: string, port: number, algorithm: string, fingerprint: string) => call<void>("trust_host_key", { info: { host, port, algorithm, fingerprint } }),
  snapshot: (sessionId: string) => call<ServerSnapshot>("collect_server_snapshot", { sessionId }),
  sessionLatency: (sessionId: string) => call<number>("measure_session_latency", { sessionId }),
  systemInfo: (sessionId: string) => call<SystemInfo>("get_system_info", { sessionId }),
  processes: (sessionId: string) => call<ProcessInfo[]>("list_processes", { sessionId }),
  processDetails: (sessionId: string, pid: number) => call<ProcessDetails>("get_process_details", { sessionId, pid }),
  terminateProcess: (sessionId: string, pid: number, force = false) => call<void>("terminate_process", { sessionId, pid, force }),
  socketListeners: (sessionId: string) => call<SocketListenerSnapshot>("list_socket_listeners", { sessionId }),
  socketConnections: (sessionId: string, protocol: string, addressFamily: string, localPort: number) => call<SocketInfo[]>("list_socket_connections", { sessionId, protocol, addressFamily, localPort }),
  remoteFiles: (sessionId: string, path: string) => call<RemoteFileEntry[]>("list_remote_files", { sessionId, path }),
  remoteIdentities: (sessionId: string) => call<RemoteIdentities>("list_remote_identities", { sessionId }),
  readRemoteText: (sessionId: string, path: string) => call<{ path: string; content: string; size: number }>("read_remote_text", { sessionId, path }),
  writeRemoteText: (sessionId: string, path: string, content: string) => call<void>("write_remote_text", { sessionId, path, content }),
  createRemoteFile: (sessionId: string, path: string) => call<void>("create_remote_file", { sessionId, path }),
  createRemoteDirectory: (sessionId: string, path: string) => call<void>("create_remote_directory", { sessionId, path }),
  renameRemotePath: (sessionId: string, from: string, to: string) => call<void>("rename_remote_path", { sessionId, from, to }),
  deleteRemotePath: (sessionId: string, path: string, directory: boolean, recursive = false) => call<void>("delete_remote_path", { sessionId, path, directory, recursive }),
  chmodRemotePath: (sessionId: string, path: string, mode: number, recursive = false) => call<void>("chmod_remote_path", { sessionId, path, mode, recursive }),
  chownRemotePath: (sessionId: string, path: string, owner: string, group: string, recursive = false) => call<void>("chown_remote_path", { sessionId, path, owner, group, recursive }),
  createRemoteArchive: (sessionId: string, sourcePath: string, archivePath: string) => call<string>("create_remote_archive", { sessionId, sourcePath, archivePath }),
  extractRemoteArchive: (sessionId: string, archivePath: string, destinationPath: string) => call<string>("extract_remote_archive", { sessionId, archivePath, destinationPath }),
  uploadRemoteFile: (sessionId: string, localPath: string, remotePath: string) => call<string>("upload_remote_file", { sessionId, localPath, remotePath }),
  inspectLocalUpload: (localPath: string) => call<{ directory: boolean; fileCount: number }>("inspect_local_upload", { localPath }),
  uploadRemoteDirectory: (sessionId: string, localPath: string, remotePath: string, confirmed = false) => call<void>("upload_remote_directory", { sessionId, localPath, remotePath, confirmed }),
  downloadRemoteFile: (sessionId: string, remotePath: string, localPath: string) => call<string>("download_remote_file", { sessionId, remotePath, localPath }),
  cancelTransfer: (taskId: string) => call<void>("cancel_file_transfer", { taskId }),
  transferHistory: () => call<TransferProgressEvent[]>("list_transfer_history"),
  markTransferHistoryViewed: () => call<void>("mark_transfer_history_viewed"),
  clearTransferHistory: () => call<void>("clear_transfer_history"),
  openRemoteFile: (sessionId: string, remotePath: string) => call<string>("open_remote_file", { sessionId, remotePath }),
  history: (connectionId?: string, search?: string) => call<CommandHistoryEntry[]>("list_command_history", { connectionId, search, limit: 300 }),
  favoriteHistory: (id: string, favorite: boolean) => call<void>("set_command_favorite", { id, favorite }),
  clearHistory: (connectionId?: string) => call<void>("clear_command_history", { connectionId }),
  recordHistory: (connectionId: string | null, command: string) => call<void>("record_command_history", { connectionId, command }),
  presets: () => call<CommandPreset[]>("list_command_presets"),
  savePreset: (preset: CommandPreset) => call<CommandPreset>("save_command_preset", { preset }),
  deletePreset: (id: string) => call<void>("delete_command_preset", { id }),
  tunnelProfiles: () => call<TunnelProfile[]>("list_tunnel_profiles"),
  saveTunnel: (profile: TunnelProfile) => call<TunnelProfile>("save_tunnel_profile", { profile }),
  deleteTunnel: (id: string) => call<void>("delete_tunnel_profile", { id }),
  startTunnel: (profileId: string, sessionId: string) => call<TunnelRuntime>("start_tunnel", { profileId, sessionId }),
  stopTunnel: (profileId: string) => call<void>("stop_tunnel", { profileId }),
  tunnelStatuses: () => call<TunnelRuntime[]>("list_tunnel_statuses"),
  vaultStatus: () => call<VaultStatus>("vault_status"),
  initializeMasterVault: (password: string) => call<void>("initialize_master_vault", { password }),
  unlockMasterVault: (password: string) => call<void>("unlock_master_vault", { password }),
  lockMasterVault: () => call<void>("lock_master_vault"),
  changeVaultMode: (mode: "dpapi" | "master_password", password?: string) => call<void>("change_vault_mode", { mode, password }),
  traceRoute: (sessionId: string, target: string, remote = true) => call<{ target: string; remote: boolean; output: string }>("trace_route", { sessionId, target, remote }),
};
