import { invokeGo, isWails } from "./wails";

export async function chooseUploadFiles(): Promise<string[]> {
  if (isWails()) return (await invokeGo<string[] | null>("choose_upload_files")) ?? [];
  return [];
}

export async function chooseDownloadPath(name: string): Promise<string | null> {
  if (isWails()) return (await invokeGo<string>("choose_download_path", { name })) || null;
  return null;
}

export async function revealLocalFile(path: string): Promise<void> {
  if (isWails()) await invokeGo("reveal_local_file", { path });
}
