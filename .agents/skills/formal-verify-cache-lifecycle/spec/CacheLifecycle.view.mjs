export const title = "Encrypted Cache Lifecycle and ADR 0029 Removal";

export const colors = {
  idle: "blue",
  opening: "tan",
  open: "teal",
  removing: "orange",
  aborted: "pink",
};

export function group(v) {
  if (v.regSealed) return "aborted";
  if (Object.values(v.handleOpen).some(Boolean)) return "open";
  if (v.regRemoving) return "removing";
  if (v.dbFile === "none" && !v.walFile && !v.shmFile) return "idle";
  return "opening";
}

export function state(v) {
  const handles = Object.values(v.handleOpen).filter(Boolean).length;
  if (v.regSealed) {
    return handles > 0
      ? "Account sealed (lifecycle lock retained, handle open)"
      : "Account sealed (lifecycle lock retained)";
  }
  const dbLabel =
    v.dbFile === "none"
      ? v.secretKey === "none"
        ? "Clean slate"
        : "Files removed, key retained"
      : v.walFile || v.shmFile
      ? `Encrypted DB (${v.dbFile}) + WAL`
      : `Encrypted DB (${v.dbFile}) only`;

  const lockLabel =
    handles > 0
      ? `${handles} open lease(s)`
      : v.regRemoving
      ? "Removal gate held"
      : "No open lease";

  const marker = v.hasPendingMarker ? " [pending marker]" : "";
  return `${dbLabel} - ${lockLabel}${marker}`;
}

export function step(action, from, to) {
  if (action.includes("ConcurrentCloseOnRemovingHandle")) {
    return "concurrent Close() releases shared lease mid-removal";
  }
  if (action.includes("OpenStart")) return "begin opening cache";
  if (action.includes("OpenLockLifeShared")) return "acquire shared lifecycle lock";
  if (action.includes("OpenLockAcctShared")) return "acquire shared account lock";
  if (action.includes("OpenFailUnlockLife")) return "unlock lifecycle lock after account contention";
  if (action.includes("OpenUnlockLifeShared")) return "release shared lifecycle lock";
  if (action.includes("OpenRegisterReader")) return "register active handle in process";
  if (action.includes("OpenFailUnlockAcct")) return "unlock account lock after gate contention";
  if (action.includes("OpenAcquireInit")) return "acquire exclusive init lock";
  if (action.includes("OpenLoadKeyAndOpenDB")) return "load or create key and open encrypted DB";
  if (action.includes("OpenReleaseInitOK")) return "open completes and releases init lock";
  if (action.includes("OpenReleaseInitFail")) return "open fails and releases init lock";
  if (action.includes("OpenReleaseLease")) return "release shared lease after open error";
  if (action.includes("CloseHandle")) return "close cache handle and release shared lease";
  if (action.includes("RemBegin")) return "start cache removal from open handle";
  if (action.includes("RemLockLifeEx")) return "acquire exclusive lifecycle lock";
  if (action.includes("RemUpgradeAcctEx")) return "upgrade account lock to exclusive";
  if (action.includes("RemRollbackRestoreFail")) {
    return to.regSealed ? "restore shared lock fails; account sealed" : "abort removal";
  }
  if (action.includes("RemRollbackRestoreOK")) return "abort removal cleanly and restore shared lock";
  if (action.includes("RemVerifyRemovable")) return "check DB identity and pending recovery markers";
  if (action.includes("RemCloseDB")) return "close DB handle before unlinking files";
  if (action.includes("RemUnlinkWAL")) {
    return to.walFile === false ? "unlink -wal sidecar" : "unlink -wal fails";
  }
  if (action.includes("RemUnlinkSHM")) {
    return to.shmFile === false ? "unlink -shm sidecar" : "unlink -shm fails";
  }
  if (action.includes("RemUnlinkDB")) {
    return to.dbFile === "none" ? "unlink main mail DB" : "unlink main mail DB fails";
  }
  if (action.includes("RemDeleteKey")) {
    return to.secretKey === "none" ? "delete cache encryption key" : "delete key fails";
  }
  if (action.includes("RemComplete")) return "complete removal and release locks";
  if (action.includes("UnopenRemStart")) return "start unopened cache removal";
  if (action.includes("UnopenRemLockLife")) return "acquire exclusive lifecycle lock for key cleanup";
  if (action.includes("UnopenRemLockAcct")) return "acquire exclusive account lock for key cleanup";
  if (action.includes("UnopenRemRecheck")) return "recheck whether DB files exist";
  if (action.includes("UnopenRemDelKey")) return "delete encryption key for absent DB";
  if (action.includes("UnopenRemComplete")) return "complete unopened key cleanup";
  if (action.includes("TogglePendingMarker")) {
    return to.hasPendingMarker ? "add pending recovery marker" : "clear pending recovery marker";
  }
  if (action.includes("ExternalReplaceDB")) return "external process replaces DB file";
  if (action.includes("SealedQuiescent")) return null;
  return action;
}
