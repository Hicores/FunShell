import { isWails, wailsRuntime } from "./wails";

interface OpenDialogOptions {
  title?: string;
  directory?: boolean;
  multiple?: boolean;
  defaultPath?: string;
  filters?: { name: string; extensions: string[] }[];
}

export async function openLocalPath(options: OpenDialogOptions = {}): Promise<string | string[] | null> {
  if (!isWails()) return null;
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
