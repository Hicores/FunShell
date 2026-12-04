// Import lazily: the Wails runtime installs native event handlers at module load.
// Browser preview and the existing Tauri release must never initialise it.
export const isWails = () => "_wails" in window;

let runtime: Promise<typeof import("@wailsio/runtime")> | undefined;
export function wailsRuntime() {
  return runtime ??= import("@wailsio/runtime");
}

export async function invokeGo<T>(command: string, args?: Record<string, unknown>): Promise<T> {
  const { Call } = await wailsRuntime();
  return Call.ByName("main.Bridge.Invoke", command, args ?? {}) as Promise<T>;
}

export async function reportFrontendReady() {
  if (isWails()) {
    const { Events } = await wailsRuntime();
    await Events.Emit("funshell-ready");
  }
}
