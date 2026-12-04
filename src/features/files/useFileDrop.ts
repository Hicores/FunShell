import { useEffect, useRef, useState, type DragEventHandler, type RefObject } from "react";
import { isWails, wailsRuntime } from "../../lib/wails";

function filePaths(event: DragEvent) {
  return Array.from(event.dataTransfer?.files ?? [])
    .map((file) => (file as File & { path?: string }).path)
    .filter((path): path is string => Boolean(path));
}

export function useFileDrop<T extends HTMLElement>(targetRef: RefObject<T | null>, enabled: boolean, onPaths: (paths: string[]) => void | Promise<void>, onUnsupported: () => void) {
  const [dropActive, setDropActive] = useState(false);
  const onPathsRef = useRef(onPaths);
  const onUnsupportedRef = useRef(onUnsupported);
  useEffect(() => { onPathsRef.current = onPaths; }, [onPaths]);
  useEffect(() => { onUnsupportedRef.current = onUnsupported; }, [onUnsupported]);

  useEffect(() => {
    if (!enabled || !isWails()) return;
    let disposed = false;
    let unlisten: (() => void) | undefined;
    void wailsRuntime().then(({ Events }) => {
      if (disposed) return;
      unlisten = Events.On("funshell-files-dropped", (event) => {
        const data = event.data as { targetId: string; paths: string[] };
        if (data.targetId === targetRef.current?.id && data.paths.length) {
          setDropActive(false);
          void onPathsRef.current(data.paths);
        }
      });
    });
    return () => { disposed = true; unlisten?.(); };
  }, [enabled, targetRef]);

  const onDragEnter: DragEventHandler<T> = (event) => {
    if (!event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    setDropActive(true);
  };
  const onDragOver: DragEventHandler<T> = (event) => {
    if (!event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "copy";
    setDropActive(true);
  };
  const onDragLeave: DragEventHandler<T> = (event) => {
    if (event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)) return;
    setDropActive(false);
  };
  const onDrop: DragEventHandler<T> = (event) => {
    event.preventDefault();
    setDropActive(false);
    if (isWails()) return; // The native event supplies actual Windows paths.
    const paths = filePaths(event.nativeEvent);
    if (paths.length) void onPathsRef.current(paths);
    else onUnsupportedRef.current();
  };

  return { dropActive, dropHandlers: { onDragEnter, onDragOver, onDragLeave, onDrop } };
}
