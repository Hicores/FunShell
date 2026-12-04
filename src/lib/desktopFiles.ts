import { open, save } from "@tauri-apps/plugin-dialog";
import { isTauri } from "./ipc";
import { invokeGo, isWails } from "./wails";

export async function chooseUploadFiles(): Promise<string[]> {
  if (isWails()) return (await invokeGo<string[] | null>("choose_upload_files")) ?? [];
  if (isTauri()) {
    const picked = await open({ multiple: true, directory: false });
    return Array.isArray(picked) ? picked : picked ? [picked] : [];
  }
  return [];
}

export async function chooseDownloadPath(name: string): Promise<string | null> {
  if (isWails()) return (await invokeGo<string>("choose_download_path", { name })) || null;
  return isTauri() ? save({ defaultPath: name }) : null;
}
