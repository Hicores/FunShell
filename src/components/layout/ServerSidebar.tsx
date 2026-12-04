import { useEffect, useState } from "react";
import { ArrowDown, ChevronDown, Copy, Eye, EyeOff, Network, ServerCog } from "lucide-react";
import { api } from "../../lib/ipc";
import { formatBytes, formatDuration, formatRate } from "../../lib/format";
import { displayIpAddress } from "../../lib/address";
import { useAppStore } from "../../stores/appStore";
import { ProgressBar } from "../common/ProgressBar";
import { appendNetworkRateSample, NetworkRateChart, type NetworkRateSample } from "./NetworkRateChart";
import type { ProcessInfo } from "../../types";

export type SidebarProcessSortKey = "memoryBytes" | "cpuPercent";

export function sortSidebarProcesses(processes: ProcessInfo[], key: SidebarProcessSortKey) {
  return [...processes].sort((left, right) => {
    const primary = right[key] - left[key];
    if (primary !== 0) return primary;
    const secondary = key === "cpuPercent" ? right.memoryBytes - left.memoryBytes : right.cpuPercent - left.cpuPercent;
    return secondary !== 0 ? secondary : left.pid - right.pid;
  });
}

export function ServerSidebar() {
  const tabs = useAppStore((state) => state.tabs);
  const monitorEnabled = useAppStore((state) => state.capabilities.monitor);
  const activeTabId = useAppStore((state) => state.activeTabId);
  const snapshots = useAppStore((state) => state.snapshots);
  const setSnapshot = useAppStore((state) => state.setSnapshot);
  const openWorkspace = useAppStore((state) => state.openWorkspace);
  const connections = useAppStore((state) => state.connections);
  const activeTab = tabs.find((tab) => tab.id === activeTabId);
  const sessionTab = activeTab && tabs.find((tab) => tab.sessionId === activeTab.sessionId && tab.kind === "terminal");
  const sessionConnected = sessionTab?.state === "connected";
  const connection = connections.find((item) => item.id === sessionTab?.connectionId);
  const snapshot = sessionConnected ? snapshots[sessionTab.sessionId] : undefined;
  const [selectedNetworkNames, setSelectedNetworkNames] = useState<Record<string, string>>({});
  const [networkHistory, setNetworkHistory] = useState<Record<string, NetworkRateSample[]>>({});
  const [latencies, setLatencies] = useState<Record<string, number>>({});
  const [revealedHosts, setRevealedHosts] = useState<Record<string, boolean>>({});
  const [processSortKey, setProcessSortKey] = useState<SidebarProcessSortKey>("cpuPercent");
  const selectedNetworkName = sessionTab ? selectedNetworkNames[sessionTab.id] : undefined;
  const selectedNetwork = snapshot?.interfaces.find((item) => item.name === selectedNetworkName)
    ?? snapshot?.interfaces.find((item) => item.name === snapshot.defaultNetworkInterface)
    ?? snapshot?.interfaces.find((item) => item.name !== "lo")
    ?? snapshot?.interfaces[0];
  const networkHistoryKey = sessionTab && selectedNetwork ? `${sessionTab.sessionId}:${selectedNetwork.name}` : "";
  const latency = sessionTab ? latencies[sessionTab.sessionId] : undefined;
  const hostRevealed = connection ? revealedHosts[connection.id] === true : false;
  const connectedSessionIds = [...new Set(tabs
    .filter((tab) => tab.kind === "terminal" && tab.state === "connected")
    .map((tab) => tab.sessionId))];
  const connectedSessionKey = connectedSessionIds.join("|");

  useEffect(() => {
    const terminalTabs = tabs.filter((tab) => tab.kind === "terminal");
    const liveTabIds = new Set(terminalTabs.map((tab) => tab.id));
    const liveSessionIds = new Set(terminalTabs.map((tab) => tab.sessionId));
    setSelectedNetworkNames((current) => {
      if (!Object.keys(current).some((tabId) => !liveTabIds.has(tabId))) return current;
      return Object.fromEntries(Object.entries(current).filter(([tabId]) => liveTabIds.has(tabId)));
    });
    setNetworkHistory((current) => {
      if (!Object.keys(current).some((key) => !liveSessionIds.has(key.split(":", 1)[0]))) return current;
      return Object.fromEntries(Object.entries(current).filter(([key]) => liveSessionIds.has(key.split(":", 1)[0])));
    });
    setLatencies((current) => {
      if (!Object.keys(current).some((sessionId) => !liveSessionIds.has(sessionId))) return current;
      return Object.fromEntries(Object.entries(current).filter(([sessionId]) => liveSessionIds.has(sessionId)));
    });
  }, [tabs]);

  useEffect(() => {
    if (!monitorEnabled || connectedSessionIds.length === 0) return;
    let disposed = false;
    const timers = new Map<string, number>();
    const refresh = async (sessionId: string) => {
      try {
        const nextSnapshot = await api.snapshot(sessionId);
        if (disposed) return;
        setSnapshot(sessionId, nextSnapshot);
        const sampledAt = Date.now();
        setNetworkHistory((current) => {
          const next = { ...current };
          nextSnapshot.interfaces.forEach((network) => {
            const key = `${sessionId}:${network.name}`;
            const sample: NetworkRateSample = { sampledAt, receiveBps: network.receiveBps, transmitBps: network.transmitBps };
            next[key] = appendNetworkRateSample(current[key] ?? [], sample);
          });
          return next;
        });
      } catch {
        // A transient monitor failure must not stop future samples for a live session.
      } finally {
        if (!disposed) timers.set(sessionId, window.setTimeout(() => void refresh(sessionId), 2200));
      }
    };
    connectedSessionIds.forEach((sessionId) => void refresh(sessionId));
    return () => {
      disposed = true;
      timers.forEach((timer) => window.clearTimeout(timer));
    };
  }, [connectedSessionKey, monitorEnabled, setSnapshot]);

  useEffect(() => {
    if (!sessionTab || !sessionConnected) return;
    let disposed = false;
    let timer: number | undefined;
    const refresh = async () => {
      try {
        const nextLatency = await api.sessionLatency(sessionTab.sessionId);
        if (!disposed) setLatencies((current) => ({ ...current, [sessionTab.sessionId]: nextLatency }));
      } catch {
        if (!disposed) {
          setLatencies((current) => {
            const next = { ...current };
            delete next[sessionTab.sessionId];
            return next;
          });
        }
      } finally {
        if (!disposed) timer = window.setTimeout(() => void refresh(), 2200);
      }
    };
    void refresh();
    return () => {
      disposed = true;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [sessionConnected, sessionTab?.sessionId]);

  const memoryPercent = snapshot?.memoryTotal ? snapshot.memoryUsed / snapshot.memoryTotal * 100 : 0;
  const swapPercent = snapshot?.swapTotal ? snapshot.swapUsed / snapshot.swapTotal * 100 : 0;
  const visibleProcesses = sortSidebarProcesses(snapshot?.topProcesses ?? [], processSortKey).slice(0, 5);

  return (
    <aside className="server-sidebar">
      <div className="sidebar-block identity-block">
        <div className="ip-row">
          <span>IP</span><strong>{connection ? displayIpAddress(connection.host, hostRevealed) : "-"}</strong>
          <button type="button" title={hostRevealed ? "隐藏完整 IP" : "显示完整 IP"} aria-label={hostRevealed ? "隐藏完整 IP" : "显示完整 IP"} disabled={!connection} aria-pressed={hostRevealed} onClick={() => connection && setRevealedHosts((current) => ({ ...current, [connection.id]: !hostRevealed }))}>{hostRevealed ? <EyeOff size={13} /> : <Eye size={13} />}</button>
          <button type="button" title="复制 IP" disabled={!connection} onClick={() => connection && void navigator.clipboard.writeText(connection.host)}><Copy size={13} /></button>
        </div>
        <button className="system-info-button" type="button" disabled={!sessionConnected || !monitorEnabled} onClick={() => openWorkspace("system")}>
          <ServerCog size={15} />系统信息
        </button>
      </div>

      {!monitorEnabled && <div className="mini-empty">当前版本暂不支持服务器监控</div>}
      <div className="sidebar-block metrics-block" hidden={!monitorEnabled}>
        <div className="metric-line"><span>运行</span><strong>{snapshot ? formatDuration(snapshot.uptimeSeconds) : "-"}</strong></div>
        <div className="metric-line"><span>负载</span><strong>{snapshot ? snapshot.loadAverage.map((item) => item.toFixed(2)).join(", ") : "-"}</strong></div>
        <div className="resource-row"><span>CPU</span><ProgressBar value={snapshot?.cpuPercent ?? 0} label={`${snapshot?.cpuPercent.toFixed(0) ?? 0}%`} /></div>
        <div className="resource-row"><span>内存</span><ProgressBar value={memoryPercent} tone="orange" label={<><span>{memoryPercent.toFixed(0)}%</span><span className="resource-detail">{snapshot ? `${formatBytes(snapshot.memoryUsed)}/${formatBytes(snapshot.memoryTotal)}` : "0/0"}</span></>} /></div>
        <div className="resource-row"><span>交换</span><ProgressBar value={swapPercent} tone="orange" label={<><span>{swapPercent.toFixed(0)}%</span><span className="resource-detail">{snapshot ? `${formatBytes(snapshot.swapUsed)}/${formatBytes(snapshot.swapTotal)}` : "0/0"}</span></>} /></div>
      </div>

      <div
        className={`sidebar-block process-mini ${sessionConnected ? "clickable" : ""}`}
        hidden={!monitorEnabled}
        role="button"
        tabIndex={sessionConnected ? 0 : -1}
        aria-label="打开进程管理"
        aria-disabled={!sessionConnected}
        onClick={() => sessionConnected && openWorkspace("processes")}
        onKeyDown={(event) => { if (sessionConnected && (event.key === "Enter" || event.key === " ")) { event.preventDefault(); openWorkspace("processes"); } }}
      >
        <div className="mini-table-head">
          <button type="button" className={processSortKey === "memoryBytes" ? "active" : ""} aria-pressed={processSortKey === "memoryBytes"} title="按内存占用从高到低排序" onClick={(event) => { event.stopPropagation(); setProcessSortKey("memoryBytes"); }} onKeyDown={(event) => event.stopPropagation()}><span>内存</span><ArrowDown size={12} /></button>
          <button type="button" className={processSortKey === "cpuPercent" ? "active" : ""} aria-pressed={processSortKey === "cpuPercent"} title="按 CPU 占用从高到低排序" onClick={(event) => { event.stopPropagation(); setProcessSortKey("cpuPercent"); }} onKeyDown={(event) => event.stopPropagation()}><span>CPU</span><ArrowDown size={12} /></button>
          <span>命令</span>
        </div>
        {visibleProcesses.map((process) => (
          <div className="process-mini-row" key={process.pid}>
            <span>{formatBytes(process.memoryBytes)}</span><span>{process.cpuPercent.toFixed(1)}</span><strong>{process.name}</strong>
          </div>
        ))}
        {!snapshot && <div className="mini-empty">连接后显示进程摘要</div>}
      </div>

      <div
        className={`sidebar-block network-mini ${sessionConnected ? "clickable" : ""}`}
        hidden={!monitorEnabled}
        role="button"
        tabIndex={sessionConnected ? 0 : -1}
        aria-label="打开网络监听"
        aria-disabled={!sessionConnected}
        onClick={() => sessionConnected && openWorkspace("network")}
        onKeyDown={(event) => { if (sessionConnected && (event.key === "Enter" || event.key === " ")) { event.preventDefault(); openWorkspace("network"); } }}
      >
        <div className="network-summary">
          <span className="upload">↑ {formatRate(selectedNetwork?.transmitBps ?? 0)}</span>
          <span className="download">↓ {formatRate(selectedNetwork?.receiveBps ?? 0)}</span>
          <label>
            <select
              aria-label="网卡"
              value={selectedNetwork?.name ?? ""}
              disabled={!selectedNetwork}
              onClick={(event) => event.stopPropagation()}
              onKeyDown={(event) => event.stopPropagation()}
              onChange={(event) => {
                if (!sessionTab) return;
                const name = event.target.value;
                setSelectedNetworkNames((current) => ({ ...current, [sessionTab.id]: name }));
              }}
            >
              {selectedNetwork ? snapshot?.interfaces.map((item) => <option key={item.name}>{item.name}</option>) : <option value="">-</option>}
            </select><ChevronDown size={13} />
          </label>
        </div>
        <NetworkRateChart samples={networkHistory[networkHistoryKey] ?? []} />
      </div>

      <button className="latency-block" type="button" disabled={!sessionConnected} title="SSH 数据往返延迟" onClick={() => monitorEnabled && openWorkspace("network")}>
        <Network size={15} /><strong>{latency == null ? "-" : `${latency} ms`}</strong><span>数据往返</span>
      </button>

      <div className="filesystem-list" hidden={!monitorEnabled}>
        <div className="filesystem-head"><span>路径</span><span>可用/大小</span></div>
        {(snapshot?.filesystems ?? []).map((filesystem) => (
          <div key={`${filesystem.device}-${filesystem.mountPoint}`} className="filesystem-row">
            <span>{filesystem.mountPoint}</span>
            <span>{formatBytes(filesystem.available)}/{formatBytes(filesystem.total)}</span>
            <i style={{ width: `${filesystem.usagePercent}%` }} />
          </div>
        ))}
      </div>

      <footer className="sidebar-footer">FunShell 0.1.0</footer>
    </aside>
  );
}
