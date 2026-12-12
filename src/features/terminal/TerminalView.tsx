import { Search, Settings, Zap } from "lucide-react";
import { useEffect, useRef, useState, type CSSProperties, type MouseEvent } from "react";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { Terminal } from "@xterm/xterm";
import { ContextMenu } from "../../components/common/ContextMenu";
import { bindAsyncDisposer } from "../../lib/asyncDisposer";
import { normalizeCommandText } from "../../lib/commandText";
import { api, isDesktop, onEvent } from "../../lib/ipc";
import { useAppStore } from "../../stores/appStore";
import type { TerminalOutputEvent, WorkspaceTab } from "../../types";
import { DEFAULT_TERMINAL_FONT_FAMILY, DEFAULT_TERMINAL_SCROLLBACK_LINES, TerminalSettingsDialog } from "./TerminalSettingsDialog";
import { TerminalRenderedHistory } from "./terminalRenderedHistory";

function encodeBase64(value: string) {
  const bytes = new TextEncoder().encode(value);
  let binary = "";
  bytes.forEach((byte) => { binary += String.fromCharCode(byte); });
  return window.btoa(binary);
}

function decodeBase64(value: string) {
  const binary = window.atob(value);
  return Uint8Array.from(binary, (character) => character.charCodeAt(0));
}

interface TerminalViewProps {
  tab: WorkspaceTab;
  active: boolean;
}

export type TerminalContextAction = "copy" | "paste";

type ClipboardContext = { x: number; y: number; text: string } & (
  | { target: "terminal"; action: TerminalContextAction }
  | { target: "command"; input: HTMLTextAreaElement }
);

function preserveInputFocus(event: MouseEvent<HTMLButtonElement>) {
  if (event.button === 0) event.preventDefault();
}

export function shouldWriteTerminalStatus(state: string) {
  return state !== "connected" && state !== "reconnected";
}

export function terminalContextAction(selection: string, clipboard: string): TerminalContextAction | null {
  if (selection) return "copy";
  return clipboard ? "paste" : null;
}

export function scheduleTerminalFocus(
  getTarget: () => { focus: () => void } | null,
  schedule: (callback: () => void) => void = (callback) => { window.requestAnimationFrame(() => callback()); },
) {
  schedule(() => getTarget()?.focus());
}

export function TerminalView({ tab, active }: TerminalViewProps) {
  const notify = useAppStore((state) => state.notify);
  const hostRef = useRef<HTMLDivElement>(null);
  const sessionIdRef = useRef(tab.sessionId);
  const connectionIdRef = useRef(tab.connectionId);
  const stateRef = useRef(tab.state);
  const terminalRef = useRef<Terminal | null>(null);
  const outputReadyRef = useRef<Promise<void>>(Promise.resolve());
  const fitRef = useRef<FitAddon | null>(null);
  const searchRef = useRef<SearchAddon | null>(null);
  const [command, setCommand] = useState("");
  const [searchOpen, setSearchOpen] = useState(false);
  const [search, setSearch] = useState("");
  const [history, setHistory] = useState<string[]>([]);
  const [historyIndex, setHistoryIndex] = useState<number | null>(null);
  const historyCaptureRef = useRef<TerminalRenderedHistory | null>(null);
  const [context, setContext] = useState<ClipboardContext | null>(null);
  const contextRequestRef = useRef(0);
  const [terminalFontFamily, setTerminalFontFamily] = useState(DEFAULT_TERMINAL_FONT_FAMILY);
  const [terminalFontSize, setTerminalFontSize] = useState(13);
  const [terminalScrollbackLines, setTerminalScrollbackLines] = useState(DEFAULT_TERMINAL_SCROLLBACK_LINES);
  const [terminalSettingsOpen, setTerminalSettingsOpen] = useState(false);
  const [savingTerminalSettings, setSavingTerminalSettings] = useState(false);
  sessionIdRef.current = tab.sessionId;
  connectionIdRef.current = tab.connectionId;
  stateRef.current = tab.state;

  useEffect(() => {
    if (!hostRef.current) return;
    const terminal = new Terminal({
      cursorBlink: true,
      cursorStyle: "block",
      allowProposedApi: false,
      convertEol: false,
      fontFamily: terminalFontFamily,
      fontSize: terminalFontSize,
      lineHeight: 1.18,
      scrollback: DEFAULT_TERMINAL_SCROLLBACK_LINES,
      theme: {
        background: "#173245",
        foreground: "#eef6f8",
        cursor: "#39d57d",
        cursorAccent: "#173245",
        selectionBackground: "#4b7f9a88",
        black: "#17242c",
        red: "#ff6b6b",
        green: "#62d890",
        yellow: "#ffd166",
        blue: "#65b5ed",
        magenta: "#d8a7ff",
        cyan: "#62d4d1",
        white: "#f4f7f8",
        brightBlack: "#71808a",
      },
    });
    const fit = new FitAddon();
    const searchAddon = new SearchAddon();
    terminal.loadAddon(fit);
    terminal.loadAddon(searchAddon);
    terminal.loadAddon(new WebLinksAddon());
    terminal.open(hostRef.current);
    fit.fit();
    terminalRef.current = terminal;
    fitRef.current = fit;
    searchRef.current = searchAddon;
    const historyCapture = new TerminalRenderedHistory(terminal);
    historyCaptureRef.current = historyCapture;

    if (tab.state === "connecting") {
      terminal.writeln(`\x1b[36m正在连接 ${tab.title}...\x1b[0m`);
    } else if (!isDesktop()) {
      terminal.writeln("\x1b[36m连接主机...\x1b[0m");
      terminal.writeln("\x1b[32m连接主机成功\x1b[0m");
      terminal.writeln("Last login: Fri Jul 18 09:18:32 2026 from 127.0.0.1");
      terminal.write("\x1b[32mroot@gateway-edge-01\x1b[0m:\x1b[34m~\x1b[0m# ");
    }

    const input = terminal.onData((data) => {
      if (stateRef.current !== "connected") return;
      const sessionId = sessionIdRef.current;
      const connectionId = connectionIdRef.current;
      historyCapture.input(data, (command) => {
        void api.recordHistory(connectionId, command)
          .then(() => window.dispatchEvent(new CustomEvent("funshell-command-executed", { detail: { sessionId } })))
          .catch((error) => notify(`保存命令历史失败: ${String(error)}`));
      });
      void api.terminalInput(sessionId, encodeBase64(data)).catch((error) => { if (stateRef.current === "connected") notify(String(error)); });
    });
    const resize = terminal.onResize(({ cols, rows }) => {
      if (stateRef.current === "connected") void api.resizeTerminal(sessionIdRef.current, cols, rows);
    });
    const observer = new ResizeObserver(() => {
      fit.fit();
      if (stateRef.current === "connected") void api.resizeTerminal(sessionIdRef.current, terminal.cols, terminal.rows);
    });
    observer.observe(hostRef.current);

    const outputSubscription = onEvent<TerminalOutputEvent>("terminal-output", (event) => {
      if (event.payload.sessionId === sessionIdRef.current) historyCapture.output(decodeBase64(event.payload.dataBase64));
    });
    outputReadyRef.current = outputSubscription.then(() => undefined);
    const disposeOutput = bindAsyncDisposer(outputSubscription);

    return () => {
      ++contextRequestRef.current;
      disposeOutput();
      observer.disconnect();
      input.dispose();
      resize.dispose();
      historyCapture.reset();
      historyCaptureRef.current = null;
      terminal.dispose();
      terminalRef.current = null;
    };
  }, []);

  useEffect(() => {
    if (tab.state === "connecting" || tab.state === "error") return;
    let active = true;
    void outputReadyRef.current.then(async () => {
      if (active) await api.activateTerminal(tab.sessionId);
    }).catch((error) => { if (active) notify(String(error)); });
    return () => { active = false; };
  }, [tab.sessionId, tab.state, notify]);

  const applyTerminalSettings = (fontFamily: string, fontSize: number, scrollbackLines: number) => {
    setTerminalFontFamily(fontFamily);
    setTerminalFontSize(fontSize);
    setTerminalScrollbackLines(scrollbackLines);
    const terminal = terminalRef.current;
    if (terminal) {
      terminal.options.fontFamily = fontFamily;
      terminal.options.fontSize = fontSize;
      terminal.options.scrollback = scrollbackLines;
      fitRef.current?.fit();
    }
  };

  useEffect(() => {
    const onTerminalStatus = (event: Event) => {
      const detail = (event as CustomEvent<{ tabId: string; state: string; message: string }>).detail;
      if (detail?.tabId !== tab.id || !detail.message || !terminalRef.current || !shouldWriteTerminalStatus(detail.state)) return;
      const color = detail.state === "error" ? "31" : "33";
      terminalRef.current.writeln(`\r\n\x1b[${color}m${detail.message}\x1b[0m`);
    };
    window.addEventListener("funshell-terminal-status", onTerminalStatus);
    return () => window.removeEventListener("funshell-terminal-status", onTerminalStatus);
  }, [tab.id]);

  useEffect(() => {
    let active = true;
    void api.getSettings().then((settings) => {
      if (active) applyTerminalSettings(settings.terminalFontFamily, settings.terminalFontSize, settings.terminalScrollbackLines);
    }).catch((error) => notify(String(error)));
    return () => { active = false; };
  }, [notify, tab.sessionId]);

  useEffect(() => {
    const onSettingsChanged = (event: Event) => {
      const detail = (event as CustomEvent<{ fontFamily: string; fontSize: number; scrollbackLines: number }>).detail;
      if (detail?.fontFamily && Number.isFinite(detail.fontSize) && Number.isFinite(detail.scrollbackLines)) {
        applyTerminalSettings(detail.fontFamily, detail.fontSize, detail.scrollbackLines);
      }
    };
    window.addEventListener("funshell-terminal-settings-changed", onSettingsChanged);
    return () => window.removeEventListener("funshell-terminal-settings-changed", onSettingsChanged);
  }, [tab.sessionId]);

  useEffect(() => {
    let disposed = false;
    let request = 0;
    const refreshHistory = async () => {
      const currentRequest = ++request;
      try {
        const entries = await api.history(tab.connectionId);
        if (!disposed && currentRequest === request) {
          setHistory(entries.map((entry) => entry.command));
          setHistoryIndex(null);
        }
      } catch (error) {
        if (!disposed && currentRequest === request) notify(`读取命令历史失败: ${String(error)}`);
      }
    };
    const onCommandExecuted = (event: Event) => {
      const detail = (event as CustomEvent<{ sessionId: string }>).detail;
      if (detail?.sessionId === tab.sessionId) void refreshHistory();
    };
    void refreshHistory();
    const insert = (event: Event) => {
      const detail = (event as CustomEvent<{ sessionId: string; command: string }>).detail;
      if (detail?.sessionId === sessionIdRef.current) {
        setCommand(detail.command);
        setHistoryIndex(null);
      }
    };
    window.addEventListener("funshell-command-executed", onCommandExecuted);
    window.addEventListener("funshell-insert-command", insert);
    return () => {
      disposed = true;
      window.removeEventListener("funshell-command-executed", onCommandExecuted);
      window.removeEventListener("funshell-insert-command", insert);
    };
  }, [notify, tab.connectionId, tab.sessionId]);

  useEffect(() => {
    historyCaptureRef.current?.reset();
  }, [tab.sessionId, tab.state]);

  useEffect(() => {
    ++contextRequestRef.current;
    setContext(null);
  }, [active, tab.sessionId, tab.state]);

  useEffect(() => {
    if (active) window.setTimeout(() => fitRef.current?.fit(), 0);
  }, [active]);

  useEffect(() => {
    if (tab.state !== "connected") return;
    const timer = window.setTimeout(() => {
      fitRef.current?.fit();
      const terminal = terminalRef.current;
      if (terminal) void api.resizeTerminal(sessionIdRef.current, terminal.cols, terminal.rows);
    }, 0);
    return () => window.clearTimeout(timer);
  }, [tab.state]);

  const submit = async () => {
    if (stateRef.current !== "connected") {
      notify("服务器仍在连接中");
      return;
    }
    const value = normalizeCommandText(command);
    if (!value) return;
    setCommand("");
    setHistory((current) => [value, ...current.filter((item) => item !== value)].slice(0, 300));
    setHistoryIndex(null);
    if (!isDesktop()) {
      terminalRef.current?.writeln(value);
      terminalRef.current?.writeln(`\x1b[90m[demo] command accepted: ${value}\x1b[0m`);
      terminalRef.current?.write("\x1b[32mroot@gateway-edge-01\x1b[0m:\x1b[34m~\x1b[0m# ");
    }
    try {
      await api.terminalCommand(sessionIdRef.current, value);
      window.dispatchEvent(new CustomEvent("funshell-command-executed", { detail: { sessionId: sessionIdRef.current } }));
    } catch (error) { notify(String(error)); }
  };

  const closeTerminalContextMenu = () => {
    ++contextRequestRef.current;
    setContext(null);
  };

  const editCommand = (value: string) => {
    setCommand(value);
    setHistoryIndex(null);
  };

  const openCommandContextMenu = (event: MouseEvent<HTMLTextAreaElement>) => {
    event.preventDefault();
    event.stopPropagation();
    const input = event.currentTarget;
    if (input.disabled || !active) return;
    ++contextRequestRef.current;
    input.focus();
    const text = input.value.slice(input.selectionStart, input.selectionEnd);
    setContext({ x: event.clientX, y: event.clientY, target: "command", input, text });
  };

  const openTerminalContextMenu = async (event: MouseEvent<HTMLDivElement>) => {
    event.preventDefault();
    event.stopPropagation();
    const request = ++contextRequestRef.current;
    const terminal = terminalRef.current;
    if (!terminal) return;
    const selection = terminal.hasSelection() ? terminal.getSelection() : "";
    if (selection) {
      setContext({ x: event.clientX, y: event.clientY, target: "terminal", action: "copy", text: selection });
      return;
    }
    let clipboard = "";
    try {
      clipboard = await navigator.clipboard.readText();
    } catch {
      clipboard = "";
    }
    if (request !== contextRequestRef.current) return;
    const action = terminalContextAction(selection, clipboard);
    setContext(action ? { x: event.clientX, y: event.clientY, target: "terminal", action, text: clipboard } : null);
  };

  const copySelection = async () => {
    if (!context?.text) return;
    try {
      await navigator.clipboard.writeText(context.text);
      if (context.target === "terminal") terminalRef.current?.clearSelection();
    } catch (error) {
      notify(`复制文本失败: ${String(error)}`);
    } finally {
      if (context.target === "terminal") scheduleTerminalFocus(() => terminalRef.current);
    }
  };

  const pasteClipboard = async () => {
    if (!context) return;
    if (context.target === "terminal") {
      terminalRef.current?.paste(context.text);
      scheduleTerminalFocus(() => terminalRef.current);
      return;
    }
    const { input } = context;
    const { value, selectionStart, selectionEnd } = input;
    try {
      const text = await navigator.clipboard.readText();
      if (!text || input.disabled || document.activeElement !== input || tab.sessionId !== sessionIdRef.current) return;
      if (input.value !== value || input.selectionStart !== selectionStart || input.selectionEnd !== selectionEnd) return;
      const insertion = text.replace(/\r\n?/g, "\n");
      // WebView2 records insertText in the textarea's native undo history.
      if (document.execCommand?.("insertText", false, insertion)) return;
      input.setRangeText(insertion, selectionStart, selectionEnd, "end");
      editCommand(input.value);
    } catch (error) {
      notify(`粘贴文本失败: ${String(error)}`);
    }
  };

  const saveTerminalSettings = async () => {
    const fontFamily = terminalFontFamily.trim();
    const fontSize = Math.round(terminalFontSize);
    const scrollbackLines = Math.round(terminalScrollbackLines);
    if (!fontFamily || !Number.isFinite(fontSize) || fontSize < 9 || fontSize > 32 || !Number.isFinite(scrollbackLines) || scrollbackLines < 500 || scrollbackLines > 50000) {
      notify("终端字体大小必须在 9 到 32 之间，滚屏行数必须在 500 到 50000 之间，字体名称不能为空");
      return;
    }
    setSavingTerminalSettings(true);
    try {
      const current = await api.getSettings();
      const saved = await api.saveSettings({ ...current, terminalFontFamily: fontFamily, terminalFontSize: fontSize, terminalScrollbackLines: scrollbackLines });
      applyTerminalSettings(saved.terminalFontFamily, saved.terminalFontSize, saved.terminalScrollbackLines);
      window.dispatchEvent(new CustomEvent("funshell-terminal-settings-changed", { detail: { fontFamily: saved.terminalFontFamily, fontSize: saved.terminalFontSize, scrollbackLines: saved.terminalScrollbackLines } }));
      setTerminalSettingsOpen(false);
      notify("终端设置已保存");
    } catch (error) {
      notify(String(error));
    } finally {
      setSavingTerminalSettings(false);
    }
  };

  const commandRows = Math.min(4, Math.max(1, command.split(/\r\n?|\n/).length));
  const terminalStyle = { "--command-bar-height": `${12 + commandRows * 20}px` } as CSSProperties;

  return (
    <div className="terminal-view" style={terminalStyle}>
      <div ref={hostRef} className="xterm-host" onContextMenu={(event) => void openTerminalContextMenu(event)} />
      {context && (
        <ContextMenu key={context.target} x={context.x} y={context.y} onClose={closeTerminalContextMenu}>
          {(context.target === "command" || context.action === "copy") && (
            <button type="button" disabled={!context.text} onMouseDown={preserveInputFocus} onClick={() => void copySelection()}>复制文本</button>
          )}
          {(context.target === "command" || context.action === "paste") && (
            <button type="button" onMouseDown={preserveInputFocus} onClick={() => void pasteClipboard()}>粘贴</button>
          )}
        </ContextMenu>
      )}
      <TerminalSettingsDialog
        open={terminalSettingsOpen}
        fontFamily={terminalFontFamily}
        fontSize={terminalFontSize}
        scrollbackLines={terminalScrollbackLines}
        saving={savingTerminalSettings}
        onFontFamilyChange={setTerminalFontFamily}
        onFontSizeChange={setTerminalFontSize}
        onScrollbackLinesChange={setTerminalScrollbackLines}
        onClose={() => setTerminalSettingsOpen(false)}
        onSave={() => void saveTerminalSettings()}
      />
      {searchOpen && (
        <div className="terminal-search">
          <input autoFocus placeholder="查找终端内容" value={search} onChange={(event) => { setSearch(event.target.value); searchRef.current?.findNext(event.target.value); }} />
          <button type="button" onClick={() => searchRef.current?.findPrevious(search)}>上一个</button>
          <button type="button" onClick={() => searchRef.current?.findNext(search)}>下一个</button>
          <button type="button" onClick={() => setSearchOpen(false)}>关闭</button>
        </div>
      )}
      <div className="command-bar">
        <textarea
          rows={commandRows}
          value={command}
          disabled={tab.state !== "connected"}
          onContextMenu={openCommandContextMenu}
          placeholder={tab.state === "connecting" ? "正在连接服务器..." : tab.state === "error" ? "连接失败，请重新连接" : "命令输入（Enter 执行，Shift+Enter 换行）"}
          onChange={(event) => editCommand(event.target.value)}
          onKeyDown={(event) => {
            if (context?.target === "command") closeTerminalContextMenu();
            if (event.key === "Enter" && !event.shiftKey) { event.preventDefault(); void submit(); return; }
            if (event.key === "ArrowUp" && !command.includes("\n") && history.length) {
              event.preventDefault();
              const next = Math.min((historyIndex ?? -1) + 1, history.length - 1);
              setHistoryIndex(next); setCommand(history[next]);
            }
            if (event.key === "ArrowDown" && !command.includes("\n") && historyIndex != null) {
              event.preventDefault();
              const next = historyIndex - 1;
              setHistoryIndex(next >= 0 ? next : null); setCommand(next >= 0 ? history[next] : "");
            }
          }}
        />
        <button type="button" title="执行" disabled={tab.state !== "connected"} onClick={() => void submit()}><Zap size={17} /></button>
        <button type="button" title="搜索" onClick={() => setSearchOpen((value) => !value)}><Search size={17} /></button>
        <button type="button" aria-label="终端设置" title="终端设置" onClick={() => setTerminalSettingsOpen(true)}><Settings size={17} /></button>
      </div>
    </div>
  );
}
