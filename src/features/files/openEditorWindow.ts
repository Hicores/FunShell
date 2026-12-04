import { invokeGo, isWails } from "../../lib/wails";

export async function openRemoteEditorWindow(
  sessionId: string,
  path: string,
  name: string,
  serverName: string,
  onError: (message: string) => void,
) {
  if (isWails()) {
    try {
      await invokeGo("open_editor_window", { sessionId, path, name, serverName });
      return true;
    } catch (error) {
      onError(`打开文本编辑窗口失败：${String(error)}`);
      return false;
    }
  }
  return false;
}
