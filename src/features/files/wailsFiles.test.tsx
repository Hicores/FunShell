import { createRef } from "react";
import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "../../lib/ipc";
import { chooseDownloadPath, chooseUploadFiles, revealLocalFile } from "../../lib/desktopFiles";
import { EditorWindow } from "./EditorWindow";
import { openRemoteEditorWindow } from "./openEditorWindow";
import { useFileDrop } from "./useFileDrop";

const host = vi.hoisted(() => ({ invoke: vi.fn(), callbacks: new Map<string, (event: { data?: unknown }) => void>(), off: vi.fn() }));
vi.mock("../../lib/wails", () => ({
  isWails: () => true,
  invokeGo: host.invoke,
  wailsRuntime: async () => ({ Events: { On: (name: string, callback: (event: { data?: unknown }) => void) => { host.callbacks.set(name, callback); return host.off; } } }),
}));

beforeEach(() => {
  host.invoke.mockReset().mockResolvedValue(undefined);
  host.callbacks.clear();
  host.off.mockClear();
});

describe("Wails file desktop integration", () => {
  it("reveals a completed local download through the native Go host", async () => {
    await revealLocalFile("C:\\downloads\\中文.txt");
    expect(host.invoke).toHaveBeenCalledWith("reveal_local_file", { path: "C:\\downloads\\中文.txt" });
    host.invoke.mockRejectedValueOnce(new Error("missing local file"));
    await expect(revealLocalFile("C:\\missing.txt")).rejects.toThrow("missing local file");
  });
  it("routes upload/save dialogs and treats cancellation as an empty selection", async () => {
    host.invoke.mockResolvedValueOnce(["C:\\files\\中文.txt"]).mockResolvedValueOnce("C:\\downloads\\中文.txt");
    expect(await chooseUploadFiles()).toEqual(["C:\\files\\中文.txt"]);
    expect(await chooseDownloadPath("中文.txt")).toBe("C:\\downloads\\中文.txt");
    expect(host.invoke).toHaveBeenNthCalledWith(1, "choose_upload_files");
    expect(host.invoke).toHaveBeenNthCalledWith(2, "choose_download_path", { name: "中文.txt" });
    host.invoke.mockResolvedValue(null);
    expect(await chooseUploadFiles()).toEqual([]);
    expect(await chooseDownloadPath("cancel.txt")).toBeNull();
  });

  it("opens the native editor and reports backend failures", async () => {
    const notify = vi.fn();
    expect(await openRemoteEditorWindow("session", "/srv/a b.txt", "a b.txt", "Server", notify)).toBe(true);
    expect(host.invoke).toHaveBeenCalledWith("open_editor_window", { sessionId: "session", path: "/srv/a b.txt", name: "a b.txt", serverName: "Server" });
    host.invoke.mockRejectedValueOnce(new Error("window failed"));
    expect(await openRemoteEditorWindow("session", "/srv/b", "b", "Server", notify)).toBe(false);
    expect(notify).toHaveBeenCalledWith(expect.stringContaining("window failed"));
  });

  it("uses native dropped paths only for the current target and unsubscribes", async () => {
    const target = createRef<HTMLDivElement>();
    const node = document.createElement("div"); node.id = "file-drop-current"; target.current = node;
    const paths = vi.fn();
    const hook = renderHook(() => useFileDrop(target, true, paths, vi.fn()));
    await waitFor(() => expect(host.callbacks.has("funshell-files-dropped")).toBe(true));
    act(() => host.callbacks.get("funshell-files-dropped")!({ data: { targetId: "other", paths: ["C:\\wrong.txt"] } }));
    expect(paths).not.toHaveBeenCalled();
    act(() => host.callbacks.get("funshell-files-dropped")!({ data: { targetId: node.id, paths: ["C:\\actual.txt"] } }));
    expect(paths).toHaveBeenCalledExactlyOnceWith(["C:\\actual.txt"]);
    hook.unmount();
    expect(host.off).toHaveBeenCalledOnce();
  });

  it("keeps an unsaved editor open on native close until the user accepts", async () => {
    vi.spyOn(api, "readRemoteText").mockResolvedValue({ path: "/root/app.conf", content: "before", size: 6 });
    vi.spyOn(api, "getSettings").mockRejectedValue(new Error("use system theme"));
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
    render(<EditorWindow sessionId="session" path="/root/app.conf" />);
    fireEvent.change(await screen.findByRole("textbox"), { target: { value: "unsaved" } });
    await waitFor(() => expect(host.callbacks.has("funshell-editor-close-requested")).toBe(true));
    await act(async () => host.callbacks.get("funshell-editor-close-requested")!({ data: { sessionId: "other", path: "/root/app.conf" } }));
    expect(confirm).not.toHaveBeenCalled();
    await act(async () => host.callbacks.get("funshell-editor-close-requested")!({ data: { sessionId: "session", path: "/root/app.conf" } }));
    expect(confirm).toHaveBeenCalledWith("文件有未保存修改，确认关闭？");
    expect(host.invoke).not.toHaveBeenCalledWith("close_editor_window");
    confirm.mockReturnValue(true);
    fireEvent.click(screen.getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(host.invoke).toHaveBeenCalledWith("close_editor_window"));
  });
});
