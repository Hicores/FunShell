import { open as tauriOpen, type OpenDialogOptions } from "@tauri-apps/plugin-dialog";
import { isWails, wailsRuntime } from "./wails";

export async function openLocalPath(options: OpenDialogOptions = {}): Promise<string | string[] | null> {
  if (!isWails()) return tauriOpen(options);
  const { Dialogs } = await wailsRuntime();
  const result = await Dialogs.OpenFile({
    Title: options.title,
    CanChooseDirectories: options.directory ?? false,
    CanChooseFiles: !options.directory,
    AllowsMultipleSelection: options.multiple ?? false,
    Directory: options.defaultPath,
    Filters: options.filters?.map((filter) => ({ DisplayName: filter.name, Pattern: filter.extensions.map((extension) => `*.${extension}`).join(";") })),
  });
  return result === "" || (Array.isArray(result) && result.length === 0) ? null : result;
}
