import { ListChecks } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { IconButton } from "../../components/common/IconButton";
import { api, isDesktop } from "../../lib/ipc";
import { revealLocalFile } from "../../lib/desktopFiles";
import { useAppStore } from "../../stores/appStore";
import type { TransferProgressEvent } from "../../types";
import { TransferPanel } from "./TransferPanel";
import { runningTransferCount, type TransferRateSample, useTransferStore } from "./transferStore";

export function TransferCenter() {
  const notify = useAppStore((state) => state.notify);
  const bySession = useTransferStore((state) => state.bySession);
  const rates = useTransferStore((state) => state.rates);
  const runningCount = useTransferStore(runningTransferCount);
  const clearCompleted = useTransferStore((state) => state.clearCompleted);
  const markViewed = useTransferStore((state) => state.markViewed);
  const setViewing = useTransferStore((state) => state.setViewing);
  const [open, setOpen] = useState(false);
  const [clock, setClock] = useState(() => Date.now());
  const [displayRates, setDisplayRates] = useState<Record<string, TransferRateSample>>({});
  const centerRef = useRef<HTMLDivElement>(null);
  const ratesRef = useRef(rates);
  ratesRef.current = rates;
  const transfers = useMemo(() => Object.values(bySession).flat().sort((left, right) => right.updatedAt.localeCompare(left.updatedAt)), [bySession]);
  const hasRunningTasks = runningCount > 0;

  useEffect(() => {
    if (!open || !hasRunningTasks) return;
    const refreshSpeedDisplay = () => {
      setDisplayRates(ratesRef.current);
      setClock(Date.now());
    };
    refreshSpeedDisplay();
    const timer = window.setInterval(refreshSpeedDisplay, 1000);
    return () => window.clearInterval(timer);
  }, [hasRunningTasks, open]);

  const retry = async (task: TransferProgressEvent) => {
    try {
      if (task.direction === "upload") await api.uploadRemoteFile(task.sessionId, task.source, task.destination);
      else await api.downloadRemoteFile(task.sessionId, task.source, task.destination);
    } catch (error) { notify(String(error)); }
  };

  const reveal = async (task: TransferProgressEvent) => {
    if (!isDesktop()) {
      notify(`演示模式：打开 ${task.destination} 所在文件夹`);
      return;
    }
    try {
      await revealLocalFile(task.destination);
    } catch (error) {
      notify(String(error));
    }
  };

  const toggle = () => {
    const nextOpen = !open;
    setOpen(nextOpen);
    setViewing(nextOpen);
    if (!nextOpen) return;
    if (runningCount === 0) {
      markViewed();
      void api.markTransferHistoryViewed().catch((error) => notify(String(error)));
    }
  };

  const close = () => {
    setOpen(false);
    setViewing(false);
  };

  useEffect(() => {
    if (!open) return;
    const closeOnOutsideClick = (event: MouseEvent) => {
      const target = event.target;
      if (target instanceof Node && !centerRef.current?.contains(target)) close();
    };
    const closeOnWindowBlur = () => close();
    document.addEventListener("click", closeOnOutsideClick);
    window.addEventListener("blur", closeOnWindowBlur);
    return () => {
      document.removeEventListener("click", closeOnOutsideClick);
      window.removeEventListener("blur", closeOnWindowBlur);
    };
  }, [open]);

  const clear = async () => {
    try {
      await api.clearTransferHistory();
      clearCompleted();
    } catch (error) {
      notify(String(error));
    }
  };

  return (
    <div ref={centerRef} className="transfer-center">
      <IconButton label="传输记录" className="transfer-toggle" active={open} onClick={toggle}><ListChecks size={18} />{runningCount > 0 && <span>{runningCount > 99 ? "99+" : runningCount}</span>}</IconButton>
      {open && <TransferPanel transfers={transfers} rates={displayRates} now={clock} onCancel={(taskId) => void api.cancelTransfer(taskId)} onRetry={(task) => void retry(task)} onReveal={(task) => void reveal(task)} onClear={() => void clear()} onClose={close} />}
    </div>
  );
}
