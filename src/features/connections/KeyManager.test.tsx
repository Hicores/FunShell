import { open as openDialog } from "@tauri-apps/plugin-dialog";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "../../lib/ipc";
import { useAppStore } from "../../stores/appStore";
import { KeyManager } from "./KeyManager";

vi.mock("@tauri-apps/plugin-dialog", () => ({ open: vi.fn() }));
const wailsDialog = vi.hoisted(() => vi.fn());
vi.mock("@wailsio/runtime", () => ({ Dialogs: { OpenFile: wailsDialog } }));

afterEach(() => {
  delete (window as Window & { __TAURI_INTERNALS__?: unknown }).__TAURI_INTERNALS__;
  Reflect.deleteProperty(window, "_wails");
});

describe("KeyManager", () => {
  it.each(["tauri", "wails"])("selects and imports a local private-key file in %s", async (host) => {
    Object.defineProperty(window, host === "tauri" ? "__TAURI_INTERNALS__" : "_wails", { value: {}, configurable: true });
    vi.mocked(openDialog).mockResolvedValue("C:\\Users\\me\\.ssh\\id_ed25519");
    wailsDialog.mockResolvedValue("C:\\Users\\me\\.ssh\\id_ed25519");
    const imported = { id: "key-local", name: "id_ed25519", algorithm: "ssh-ed25519", fingerprint: "SHA256:test", publicKey: "ssh-ed25519 AAAA", createdAt: new Date().toISOString() };
    const importFile = vi.spyOn(api, "importKeyFile").mockResolvedValue(imported);
    const refresh = vi.fn().mockResolvedValue(undefined);
    useAppStore.setState({ keyManagerOpen: true, keys: [], refreshConnections: refresh });
    render(<KeyManager />);

    fireEvent.click(screen.getByRole("button", { name: "导入私钥" }));
    fireEvent.click(screen.getByRole("button", { name: "选择本地文件" }));

    if (host === "tauri") {
      await waitFor(() => expect(openDialog).toHaveBeenCalledWith({ title: "选择私钥文件", multiple: false, directory: false }));
    } else {
      await waitFor(() => expect(wailsDialog).toHaveBeenCalledWith(expect.objectContaining({ Title: "选择私钥文件", AllowsMultipleSelection: false, CanChooseDirectories: false, CanChooseFiles: true })));
    }
    expect(screen.getByLabelText("名称")).toHaveValue("id_ed25519");
    expect(screen.getByText("C:\\Users\\me\\.ssh\\id_ed25519")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("私钥口令（可选）"), { target: { value: "secret" } });
    fireEvent.click(screen.getByRole("button", { name: "导入" }));

    await waitFor(() => expect(importFile).toHaveBeenCalledWith("id_ed25519", "C:\\Users\\me\\.ssh\\id_ed25519", "secret"));
    expect(refresh).toHaveBeenCalledOnce();
    expect(screen.queryByRole("dialog", { name: "导入私钥" })).not.toBeInTheDocument();
  });
});
