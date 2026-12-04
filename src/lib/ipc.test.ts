import { afterEach, describe, expect, it, vi } from "vitest";
import { api, isDesktop, onEvent } from "./ipc";

const runtime = vi.hoisted(() => ({
  invoke: vi.fn(),
  listen: vi.fn(),
  byName: vi.fn(),
  on: vi.fn(),
}));

vi.mock("@tauri-apps/api/core", () => ({ invoke: runtime.invoke }));
vi.mock("@tauri-apps/api/event", () => ({ listen: runtime.listen }));
vi.mock("@wailsio/runtime", () => ({ Call: { ByName: runtime.byName }, Events: { On: runtime.on } }));

afterEach(() => {
  Reflect.deleteProperty(window, "_wails");
  Reflect.deleteProperty(window, "__TAURI_INTERNALS__");
  vi.clearAllMocks();
});

describe("desktop host routing", () => {
  it("keeps browser preview separate from desktop hosts", async () => {
    expect(isDesktop()).toBe(false);
    expect((await api.listConnections()).length).toBeGreaterThan(0);
    expect(runtime.byName).not.toHaveBeenCalled();
    expect(runtime.invoke).not.toHaveBeenCalled();
  });

  it("retains Tauri command names and arguments", async () => {
    Object.assign(window, { __TAURI_INTERNALS__: {} });
    runtime.invoke.mockResolvedValue([]);
    await expect(api.listConnections(true)).resolves.toEqual([]);
    expect(runtime.invoke).toHaveBeenCalledWith("list_connections", { includeDeleted: true });
    expect(runtime.byName).not.toHaveBeenCalled();
  });

  it("uses the Go binding and preserves backend failures", async () => {
    Object.assign(window, { _wails: {} });
    expect(isDesktop()).toBe(true);
    runtime.byName.mockRejectedValue(new Error("Go 后端尚未迁移此功能: connect_session"));
    await expect(api.connectSession("saved", 90, 24, "pending")).rejects.toThrow("尚未迁移");
    expect(runtime.byName).toHaveBeenCalledWith("main.Bridge.Invoke", "connect_session", { connectionId: "saved", columns: 90, rows: 24, requestedSessionId: "pending" });
    expect(runtime.invoke).not.toHaveBeenCalled();
  });

  it("adapts Go event data to the existing payload contract and returns cleanup", async () => {
    Object.assign(window, { _wails: {} });
    const cleanup = vi.fn();
    const callback = vi.fn();
    runtime.on.mockImplementation((name: string, handler: (event: { data: unknown }) => void) => {
      handler({ data: { sessionId: "s", state: "connected" } });
      expect(name).toBe("session-status");
      return cleanup;
    });
    const unlisten = await onEvent("session-status", callback);
    expect(callback).toHaveBeenCalledWith({ event: "session-status", id: 0, payload: { sessionId: "s", state: "connected" } });
    unlisten();
    expect(cleanup).toHaveBeenCalledOnce();
  });

  it("serializes terminal input and command submission without blocking other sessions", async () => {
    Object.assign(window, { _wails: {} });
    let finishFirst!: () => void;
    runtime.byName.mockImplementation((_binding: string, _command: string, args: { dataBase64?: string }) => args.dataBase64 === "first" ? new Promise<void>((resolve) => { finishFirst = resolve; }) : Promise.resolve());
    const first = api.terminalInput("ordered", "first");
    const second = api.terminalCommand("ordered", "command");
    const other = api.terminalInput("other", "independent");
    await other;
    expect(runtime.byName).toHaveBeenCalledTimes(2);
    finishFirst();
    await Promise.all([first, second]);
    expect(runtime.byName.mock.calls.map((call) => call[1])).toEqual(["send_terminal_input", "send_terminal_input", "submit_terminal_command"]);
  });
});
